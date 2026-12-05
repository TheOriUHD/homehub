package grab

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// MaxFileBytes caps one downloaded file. Long 4K recordings fit; a link to a
// disk image does not.
const MaxFileBytes = int64(4) << 30

const browserUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Safari/605.1.15"

var mediaExts = map[string]bool{
	"jpg": true, "jpeg": true, "png": true, "gif": true, "webp": true, "avif": true, "heic": true, "heif": true, "bmp": true, "tif": true, "tiff": true,
	"mp4": true, "m4v": true, "mov": true, "webm": true, "mkv": true, "avi": true, "ts": true,
	"mp3": true, "m4a": true, "aac": true, "flac": true, "wav": true, "ogg": true, "oga": true, "opus": true,
}

// looksDirect reports whether a link names a media file by its extension, so
// it can be fetched as it is, byte for byte, with no extractor in between.
func looksDirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(u.Path), "."))
	return mediaExts[ext]
}

// directClient fetches through the same public-only dialler as the proxy,
// re-checked on every redirect hop.
func directClient() *http.Client {
	return &http.Client{
		Timeout: 0, // large files; the caller's context bounds the transfer
		Transport: &http.Transport{
			DialContext:           DialPublic,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 45 * time.Second,
			Proxy:                 nil,
		},
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= 6 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}

// errNotMedia says a direct fetch returned something that is not a media file.
var errNotMedia = errors.New("the link does not lead to a photo, video or audio file")

// fetchDirect downloads url into dir keeping the bytes exactly as served. It
// returns the written path. A page that is not media (HTML, JSON) is refused
// with errNotMedia so the caller can try an extractor instead.
func fetchDirect(ctx context.Context, c *http.Client, raw, dir string, progress func(done, total int64)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Accept", "*/*")
	if u, err := url.Parse(raw); err == nil {
		req.Header.Set("Referer", u.Scheme+"://"+u.Host+"/")
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the server answered HTTP %d", resp.StatusCode)
	}
	ct, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	ct = strings.ToLower(ct)
	okType := strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "audio/")
	if !okType {
		// Generic binary types are fine when the name says it is media.
		generic := ct == "application/octet-stream" || ct == "binary/octet-stream" || ct == ""
		if !(generic && looksDirect(raw)) {
			return "", errNotMedia
		}
	}
	if resp.ContentLength > MaxFileBytes {
		return "", fmt.Errorf("the file is larger than %d GiB", MaxFileBytes>>30)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := directName(raw, resp.Header.Get("Content-Disposition"), ct)
	dst := filepath.Join(dir, name)
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", err
	}
	var done int64
	buf := make([]byte, 256<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			done += int64(n)
			if done > MaxFileBytes {
				f.Close()
				_ = os.Remove(dst)
				return "", fmt.Errorf("the file is larger than %d GiB", MaxFileBytes>>30)
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				_ = os.Remove(dst)
				return "", werr
			}
			if progress != nil {
				progress(done, resp.ContentLength)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			_ = os.Remove(dst)
			return "", rerr
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if done == 0 {
		_ = os.Remove(dst)
		return "", errors.New("the file was empty")
	}
	return dst, nil
}

var ctExt = map[string]string{
	"image/jpeg": "jpg", "image/png": "png", "image/gif": "gif", "image/webp": "webp", "image/avif": "avif",
	"image/heic": "heic", "image/heif": "heif", "image/bmp": "bmp", "image/tiff": "tiff",
	"video/mp4": "mp4", "video/quicktime": "mov", "video/webm": "webm", "video/x-matroska": "mkv", "video/mp2t": "ts",
	"audio/mpeg": "mp3", "audio/mp4": "m4a", "audio/aac": "aac", "audio/flac": "flac", "audio/wav": "wav", "audio/x-wav": "wav",
	"audio/ogg": "ogg", "audio/opus": "opus",
}

// directName picks a safe local file name. Only the extension matters to the
// pipeline (it decides what to do from what ffprobe finds), and a name that
// the server controls is never used as a path.
func directName(raw, disposition, ct string) string {
	base := ""
	if _, params, err := mime.ParseMediaType(disposition); err == nil {
		base = params["filename"]
	}
	if base == "" {
		if u, err := url.Parse(raw); err == nil {
			base = path.Base(u.Path)
		}
	}
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(base), "."))
	if !mediaExts[ext] {
		ext = ctExt[ct]
	}
	if ext == "" {
		ext = "bin"
	}
	stem := SafeName(strings.TrimSuffix(base, filepath.Ext(base)), 60)
	if stem == "" || stem == "." {
		stem = "download"
	}
	return stem + "." + ext
}

// SafeName turns arbitrary text into a file name stem that is safe on every
// phone and desktop file system and in a Content-Disposition header: no
// separators, quotes, control characters or reserved punctuation, trimmed to
// max characters (runes, not bytes).
func SafeName(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20 || r == 0x7f:
			return ' '
		case strings.ContainsRune(`/\:*?"<>|`+"`", r):
			return ' '
		case r >= 0x200b && r <= 0x200f, r >= 0x202a && r <= 0x202e, r == 0xfeff:
			return -1 // zero-width and bidi controls
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, ". ")
	if r := []rune(s); len(r) > max {
		s = strings.TrimSpace(string(r[:max]))
	}
	return s
}
