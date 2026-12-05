package api

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"hash/crc32"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/httpctx"
)

// A zip download in two steps, the way phone browsers manage: the page asks
// for a link (POST /api/grab/zip-link, signed in), then navigates to it. The
// link carries an unguessable token instead of the session, because a phone's
// download manager fetches it on its own and may not send the cookie, and the
// response has an exact Content-Length, because a download without one shows
// "0 bytes" for as long as it runs and is easily given up on. The size is
// known in advance since entries are stored (media is already compressed)
// with their CRCs computed beforehand.

type zipEntry struct {
	path, name string
	size       int64
	when       time.Time
	crc        uint32
}

type zipLink struct {
	entries []zipEntry
	name    string
	size    int64
	expires time.Time
}

const zipLinkTTL = 6 * time.Hour

var zipLinks = struct {
	sync.Mutex
	m map[string]*zipLink
}{m: map[string]*zipLink{}}

// crcCache holds the CRC32 of finished files by path and size: files never
// change once written, so each is read once for its checksum.
var crcCache sync.Map

func fileCRC(path string, size int64) (uint32, error) {
	key := path + "|" + strconv.FormatInt(size, 10)
	if v, ok := crcCache.Load(key); ok {
		return v.(uint32), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	h := crc32.NewIEEE()
	if _, err := io.Copy(h, f); err != nil {
		return 0, err
	}
	sum := h.Sum32()
	crcCache.Store(key, sum)
	return sum, nil
}

type countWriter struct{ n int64 }

func (c *countWriter) Write(p []byte) (int, error) { c.n += int64(len(p)); return len(p), nil }

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// writeZip writes the archive; with data false it writes zeros in place of
// the file contents, which is how the exact length is measured.
func writeZip(w io.Writer, entries []zipEntry, data bool) error {
	zw := zip.NewWriter(w)
	for _, e := range entries {
		hdr := &zip.FileHeader{
			Name: e.name, Method: zip.Store, Modified: e.when,
			CRC32: e.crc, CompressedSize64: uint64(e.size), UncompressedSize64: uint64(e.size),
		}
		hdr.SetMode(0o644)
		out, err := zw.CreateRaw(hdr)
		if err != nil {
			return err
		}
		if !data {
			if _, err := io.CopyN(out, zeroReader{}, e.size); err != nil {
				return err
			}
			continue
		}
		f, err := os.Open(e.path)
		if err != nil {
			return err
		}
		_, err = io.CopyN(out, f, e.size)
		f.Close()
		if err != nil {
			return err
		}
	}
	return zw.Close()
}

// HandleGrabZipLink makes a download link for the caller's finished files,
// all of them or the ones named in {"files": [...]}.
func (s *Server) HandleGrabZipLink(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		http.Error(w, "sign in first", http.StatusUnauthorized)
		return
	}
	if s.grab == nil {
		http.NotFound(w, r)
		return
	}
	var body struct {
		Files []string `json:"files"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	want := map[uuid.UUID]bool{}
	for _, v := range body.Files {
		if u, err := uuid.Parse(v); err == nil {
			want[u] = true
		}
	}
	grabs, err := s.store.ListGrabs(ctx, id.User.ID)
	if err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	var entries []zipEntry
	seen := map[string]int{}
	for i := len(grabs) - 1; i >= 0; i-- { // oldest first, the order they were pasted
		g := grabs[i]
		if g.Status != "done" {
			continue
		}
		for _, f := range g.Files {
			if len(want) > 0 && !want[f.ID] {
				continue
			}
			p := s.grab.FilePath(g.ID, f)
			st, err := os.Stat(p)
			if err != nil {
				continue
			}
			crc, err := fileCRC(p, st.Size())
			if err != nil {
				continue
			}
			entries = append(entries, zipEntry{p, uniqueName(seen, f.Name), st.Size(), g.CreatedAt, crc})
		}
	}
	if len(entries) == 0 {
		http.NotFound(w, r)
		return
	}
	var cw countWriter
	if err := writeZip(&cw, entries, false); err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	token := hex.EncodeToString(b)
	name := "downloads-" + time.Now().Format("2006-01-02-1504") + ".zip"
	now := time.Now()
	zipLinks.Lock()
	for k, l := range zipLinks.m {
		if now.After(l.expires) {
			delete(zipLinks.m, k)
		}
	}
	zipLinks.m[token] = &zipLink{entries: entries, name: name, size: cw.n, expires: now.Add(zipLinkTTL)}
	zipLinks.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"url": "/api/grab/zip/" + token + "/" + name, "name": name, "bytes": cw.n, "count": len(entries),
	})
}

// HandleGrabZipToken serves a link made by HandleGrabZipLink. The token is
// the credential; the name in the path is only there so the URL ends in .zip.
func (s *Server) HandleGrabZipToken(w http.ResponseWriter, r *http.Request) {
	zipLinks.Lock()
	l := zipLinks.m[chi.URLParam(r, "token")]
	zipLinks.Unlock()
	if l == nil || time.Now().After(l.expires) {
		http.Error(w, "this download link has expired, make a new one", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Length", strconv.FormatInt(l.size, 10))
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": l.name}))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		return
	}
	_ = writeZip(w, l.entries, true) // an error means the client went away
}

// HandleGrabShareReport logs why a phone's share sheet failed: the browser's
// error, how many files and bytes, and the browser. No names: the page sends
// none, so nothing about the media reaches the log.
func (s *Server) HandleGrabShareReport(w http.ResponseWriter, r *http.Request) {
	if httpctx.IdentityFrom(r.Context()) == nil {
		http.Error(w, "sign in first", http.StatusUnauthorized)
		return
	}
	var body struct {
		Error string `json:"error"`
		Stage string `json:"stage"`
		Files int    `json:"files"`
		Bytes int64  `json:"bytes"`
	}
	_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
	if len(body.Error) > 300 {
		body.Error = body.Error[:300]
	}
	s.logger.Warn("downloader share failed", "stage", body.Stage, "error", body.Error,
		"files", body.Files, "bytes", body.Bytes, "ua", r.UserAgent())
	w.WriteHeader(http.StatusNoContent)
}
