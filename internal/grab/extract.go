package grab

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Meta is what an extractor learned about a link.
type Meta struct {
	Platform string
	Title    string
	Uploader string
}

// raw is one file an engine produced, before it is made phone-ready.
type raw struct {
	path string
	meta Meta
}

const maxItemsPerLink = 20

// errUnsupported says the engine has no extractor for the link or found
// nothing in it, so the next engine should try.
var errUnsupported = errors.New("the engine found nothing to download here")

var (
	reProgress = regexp.MustCompile(`\[HH\]\s+([\d.]+|NA|None)/([\d.]+|NA|None)/([\d.]+|NA|None)(?:/([\d.]+|NA|None)/([\d.]+|NA|None))?`)
	reItem     = regexp.MustCompile(`Downloading item (\d+) of (\d+)`)
	reNoMedia  = regexp.MustCompile(`(?i)unsupported url|no video could be found|there'?s no video|no video formats|no media found|no suitable|unable to extract|no results|does not contain any (video|media)|is not a valid url|no (images|videos?) in this`)
)

// ytdlpArgs is the whole yt-dlp command line. The ordering is the quality
// policy: the highest resolution first, then frame rate, then H.264 and AAC
// among equals (so a phone needs no re-encode when a compatible stream of the
// top resolution exists), then bitrate. Audio-only links fall back to the best
// audio stream.
func ytdlpArgs(proxyURL, rawURL string, extra ...string) []string {
	args := []string{
		"--ignore-config", "--no-colors", "--newline", "--no-warnings",
		"--proxy", proxyURL,
		"--no-playlist", "--playlist-end", strconv.Itoa(maxItemsPerLink), "--max-downloads", strconv.Itoa(maxItemsPerLink),
		"-f", "bv*+ba/b",
		"-S", "res,fps,vcodec:h264,acodec:aac,br",
		"--merge-output-format", "mp4",
		"--max-filesize", strconv.FormatInt(MaxFileBytes, 10),
		"--socket-timeout", "30", "--retries", "5", "--fragment-retries", "10", "--concurrent-fragments", "4",
		"--retry-sleep", "http:exp=1:20", "--retry-sleep", "fragment:exp=1:20", // back off when a site says slow down
		"--no-mtime", "--no-cache-dir",
		"--write-info-json", "--no-write-playlist-metafiles",
		"--progress-template", "download:[HH] %(progress.downloaded_bytes)s/%(progress.total_bytes)s/%(progress.total_bytes_estimate)s/%(progress.fragment_index)s/%(progress.fragment_count)s",
		"-o", "dl/%(playlist_index|1)s-%(id).60B.%(ext)s",
	}
	args = append(args, extra...)
	return append(args, "--", rawURL)
}

func galleryArgs(proxyURL, rawURL string) []string {
	return []string{
		"--proxy", proxyURL,
		"-D", "dl", "-f", "{num:>03}_{filename}.{extension}",
		"--range", "1-" + strconv.Itoa(maxItemsPerLink*2),
		"--no-mtime",
		rawURL,
	}
}

// runYtDlp downloads a link with yt-dlp into dir/dl and returns its files.
// progressFunc gets the fraction of the whole link, and item of items when
// the link holds several (0 of 0 otherwise).
type progressFunc func(frac float32, item, items int)

func (s *Service) runYtDlp(ctx context.Context, bin, dir, rawURL string, progress progressFunc, extra ...string) ([]raw, error) {
	cmd := s.runner.Command(ctx, dir, Env(dir), bin, ytdlpArgs(s.proxy.URL(), rawURL, extra...)...)
	// A post with several items reports "item N of M"; each item's own
	// progress is bytes, or fragments when a stream's size is unknown.
	item, items := 1.0, 1.0
	err := s.runner.Run(ctx, cmd, func(_, line string) {
		if m := reItem.FindStringSubmatch(line); m != nil {
			item, _ = strconv.ParseFloat(m[1], 64)
			items, _ = strconv.ParseFloat(m[2], 64)
			items = max(items, 1)
			if progress != nil {
				progress(float32((item-1)/items), int(item), int(items))
			}
			return
		}
		if m := reProgress.FindStringSubmatch(line); m != nil && progress != nil {
			if f, ok := itemFraction(m); ok {
				progress(float32((item-1+f)/items), int(item), int(items))
			}
		}
	})
	files := collectYtDlp(filepath.Join(dir, "dl"))
	if err != nil {
		// --max-downloads makes yt-dlp exit non-zero once it has downloaded
		// its quota; files on disk mean it worked.
		if len(files) > 0 && strings.Contains(err.Error(), "max-downloads") {
			return files, nil
		}
		// One bad item in a many-item post keeps the ones that arrived.
		if len(files) > 0 && items > 1 {
			s.logger.Info("some items of the link did not download", "got", len(files), "of", int(items), "error", err)
			return files, nil
		}
		if reNoMedia.MatchString(err.Error()) {
			return nil, errUnsupported
		}
		if reRedditBlocked.MatchString(err.Error()) {
			return nil, errRedditBlocked
		}
		return nil, errors.New(Friendly(err.Error()))
	}
	if len(files) == 0 {
		return nil, errUnsupported
	}
	return files, nil
}

// runGalleryDl downloads a link's pictures with gallery-dl into dir/dl.
func (s *Service) runGalleryDl(ctx context.Context, bin, dir, rawURL string) ([]raw, error) {
	cmd := s.runner.Command(ctx, dir, Env(dir), bin, galleryArgs(s.proxy.URL(), rawURL)...)
	err := s.runner.Run(ctx, cmd, nil)
	var files []raw
	entries, _ := os.ReadDir(filepath.Join(dir, "dl"))
	for _, e := range entries {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.HasSuffix(e.Name(), ".part") {
			continue
		}
		files = append(files, raw{path: filepath.Join(dir, "dl", e.Name())})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].path < files[j].path })
	if len(files) > 0 {
		return files, nil
	}
	if err != nil {
		if reNoMedia.MatchString(err.Error()) {
			return nil, errUnsupported
		}
		if reRedditBlocked.MatchString(err.Error()) {
			return nil, errRedditBlocked
		}
		return nil, errors.New(Friendly(err.Error()))
	}
	return nil, errUnsupported
}

type infoJSON struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Uploader     string `json:"uploader"`
	Channel      string `json:"channel"`
	ExtractorKey string `json:"extractor_key"`
	Extractor    string `json:"extractor"`
}

// itemFraction reads one progress line: bytes when the size is known,
// otherwise fragments.
func itemFraction(m []string) (float64, bool) {
	done, _ := strconv.ParseFloat(m[1], 64)
	total, _ := strconv.ParseFloat(m[2], 64)
	if total == 0 {
		total, _ = strconv.ParseFloat(m[3], 64)
	}
	if total > 0 {
		return min(done/total, 1), true
	}
	fi, _ := strconv.ParseFloat(m[4], 64)
	fc, _ := strconv.ParseFloat(m[5], 64)
	if fc > 0 {
		return min(fi/fc, 1), true
	}
	return 0, false
}

// collectYtDlp pairs each media file in dir with its .info.json.
func collectYtDlp(dir string) []raw {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []raw
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		low := strings.ToLower(name)
		switch {
		case strings.Contains(low, ".part"), strings.Contains(low, "-frag"), strings.HasSuffix(low, ".ytdl"):
			continue // unfinished pieces of a download
		case strings.HasSuffix(low, ".json"),
			strings.HasSuffix(low, ".temp"), strings.HasSuffix(low, ".vtt"), strings.HasSuffix(low, ".srt"):
			continue
		}
		r := raw{path: filepath.Join(dir, name)}
		base := strings.TrimSuffix(name, filepath.Ext(name))
		if b, err := os.ReadFile(filepath.Join(dir, base+".info.json")); err == nil {
			var ij infoJSON
			if json.Unmarshal(b, &ij) == nil {
				r.meta = Meta{Platform: platformName(firstNonEmpty(ij.ExtractorKey, ij.Extractor)), Title: ij.Title, Uploader: firstNonEmpty(ij.Uploader, ij.Channel)}
			}
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// platformName tidies an extractor key for display.
func platformName(key string) string {
	key = strings.TrimSpace(key)
	for _, suffix := range []string{":tweet", ":status", "IE"} {
		key = strings.TrimSuffix(key, suffix)
	}
	switch strings.ToLower(key) {
	case "twitter", "twitterbroadcast", "twitterspaces":
		return "X"
	case "redgifs":
		return "RedGIFs"
	case "youtube":
		return "YouTube"
	case "tiktok":
		return "TikTok"
	case "reddit":
		return "Reddit"
	case "instagram":
		return "Instagram"
	case "generic":
		return ""
	}
	return key
}

var friendlyRules = []struct {
	re  *regexp.Regexp
	msg string
}{
	{regexp.MustCompile(`(?i)sign in to confirm|confirm you.?re not a bot|login required|log in|authentication|cookies|private (video|account|post)|this video is private|members-only|age.?restrict|nsfw.*login|requires? (a )?login`), "This post needs a login or is private, so it cannot be downloaded"},
	{regexp.MustCompile(`(?i)http error 429|too many requests|rate.?limit`), "The site is rate limiting this server; try again in a few minutes"},
	{regexp.MustCompile(`(?i)http error 404|not found|does not exist|has been (removed|deleted)|no longer available|video unavailable|account (has been )?suspended|this post was deleted`), "This post is gone or no longer available"},
	{regexp.MustCompile(`(?i)http error 403|forbidden|geo.?restrict|not available in your country`), "The site refused the download (blocked or region locked)"},
	{regexp.MustCompile(`(?i)larger than the max-filesize|file is larger`), "The file is larger than the 4 GiB limit"},
	{regexp.MustCompile(`(?i)is not a public address|not a public address`), "Only public websites can be downloaded"},
	{regexp.MustCompile(`(?i)timed out|timeout`), "The download took too long and was stopped"},
}

// Friendly turns an engine's raw complaint into one sentence a person can
// act on, falling back to the engine's own last line.
func Friendly(raw string) string {
	for _, r := range friendlyRules {
		if r.re.MatchString(raw) {
			return r.msg
		}
	}
	lines := strings.Split(strings.TrimSpace(raw), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	last = strings.TrimPrefix(last, "ERROR: ")
	if last == "" {
		return "The download failed"
	}
	if len(last) > 200 {
		last = last[:200] + "…"
	}
	return oneLine(last)
}
