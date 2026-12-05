package httpserver

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/api"
	"github.com/TheOriUHD/homehub/internal/audit"
	"github.com/TheOriUHD/homehub/internal/auth"
	"github.com/TheOriUHD/homehub/internal/grab"
	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/metrics"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/vault"
	"github.com/TheOriUHD/homehub/internal/ws"
)

const fakeExtractor = `#!/bin/sh
if [ "$1" = "--version" ]; then echo 2099.01.01; exit 0; fi
for last; do :; done
case "$last" in
  *private*) echo "ERROR: [twitter] 1: This video is private" >&2; exit 1 ;;
esac
mkdir -p dl
echo "[HH] 500/1000/NA"
cp "FIXTURE" "dl/1-abc.mp4"
printf '{"id":"abc","title":"Funny cat","uploader":"someone","extractor_key":"Reddit"}' > "dl/1-abc.info.json"
`

// The downloader through the real router, sessions and database, with a
// stand-in extractor and the real ffmpeg, privilege-dropped to nobody as in
// production. Database-backed: run with HOMEHUB_DATABASE_URL set.
func TestGrabThroughTheRealRouter(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	pool := oidcDatabase(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := store.New(pool)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	vlt, err := vault.Open(pool, t.TempDir(), base64.StdEncoding.EncodeToString(key), logger)
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	aud := audit.New(st, logger)
	authSvc := auth.New(st, vlt, aud, set, logger)
	engine := rbac.NewEngine(st)
	manager := integration.NewManager(st, vlt, metrics.New(st, nil, logger), ws.NewHub(logger, nil, nil), logger)
	t.Cleanup(manager.Stop)

	// A fixture the unprivileged user can read, and a data directory with the
	// stand-in extractor installed where the real one would be.
	shared, err := os.MkdirTemp("/var/tmp", "hhgrabtest")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(shared) })
	_ = os.Chmod(shared, 0o755)
	fixture := filepath.Join(shared, "fixture.mp4")
	out, err := exec.Command("ffmpeg", "-y", "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=320x180:rate=24:duration=1",
		"-f", "lavfi", "-i", "sine=duration=1", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", fixture).CombinedOutput()
	if err != nil {
		t.Skipf("cannot make the fixture: %v %s", err, out)
	}
	_ = os.Chmod(fixture, 0o644)
	data := t.TempDir()
	_ = os.MkdirAll(filepath.Join(data, "engines"), 0o755)
	if err := os.WriteFile(filepath.Join(data, "engines", "yt-dlp"), []byte(strings.ReplaceAll(fakeExtractor, "FIXTURE", fixture)), 0o755); err != nil {
		t.Fatal(err)
	}

	svc, err := grab.NewService(st, data, logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	svc.Start(ctx)

	apiSrv := api.NewServer(st, authSvc, engine, aud, set, nil, nil, vlt, manager, nil, nil, nil, nil, nil, nil, nil, t.TempDir(), logger)
	apiSrv.SetGrab(svc)
	srv := httptest.NewServer(Handler(Deps{Logger: logger, Auth: authSvc, API: apiSrv, Settings: set}))
	t.Cleanup(srv.Close)
	e := &oidcEnv{t: t, pool: pool, st: st, set: set, vlt: vlt, auth: authSvc, srv: srv}
	alice, mallory := e.signedIn(e.user("")), e.signedIn(e.user(""))
	base := srv.URL + "/api/grab"

	// Anonymous callers get nothing.
	if res, _ := e.browser().send(http.MethodGet, base, ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous list: %d", res.StatusCode)
	}

	// Paste a messy blob: two real links, one a loopback address, and a repeat.
	paste := `{"text":"look https://www.reddit.com/r/x/comments/abc/t/ and https://x.com/a/status/1 and https://localhost/x\nhttps://x.com/a/status/1"}`
	res, body := alice.send(http.MethodPost, base, paste)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("add: %d %s", res.StatusCode, body)
	}
	var added []api.GrabAddResult
	_ = json.Unmarshal([]byte(body), &added)
	if len(added) != 3 || added[0].Id == nil || added[1].Id == nil || added[2].Error == nil || added[2].Id != nil {
		t.Fatalf("results: %s", body)
	}
	if res, body = alice.send(http.MethodPost, base, `{"text":"nothing to see here"}`); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("no links: %d %s", res.StatusCode, body)
	}

	// Wait for both to finish.
	var list []api.Grab
	deadline := time.Now().Add(60 * time.Second)
	for {
		_, body = alice.send(http.MethodGet, base, "")
		list = nil
		_ = json.Unmarshal([]byte(body), &list)
		done := 0
		for _, g := range list {
			if g.Status == "done" {
				done++
			}
			if g.Status == "failed" {
				t.Fatalf("failed: %s", body)
			}
		}
		if done == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never finished: %s", body)
		}
		time.Sleep(200 * time.Millisecond)
	}
	g := list[0]
	if len(g.Files) != 1 || g.Platform != "Reddit" || g.Title != "Funny cat" {
		t.Fatalf("grab: %+v", g)
	}
	f := g.Files[0]
	if f.Kind != "video" || f.Mime != "video/mp4" || !f.HasAudio || !f.HasThumb || f.Width != 320 || f.Name != "Funny cat.mp4" {
		t.Fatalf("file: %+v", f)
	}
	fileURL := base + "/" + g.Id.String() + "/files/" + f.Id.String()

	// The file: attachment by default, inline on request, Range works.
	r1, b1 := alice.send(http.MethodGet, fileURL, "")
	if r1.StatusCode != 200 || r1.Header.Get("Content-Type") != "video/mp4" || !strings.HasPrefix(r1.Header.Get("Content-Disposition"), "attachment") || int64(len(b1)) != f.Bytes {
		t.Fatalf("file: %d %s %s len=%d want %d", r1.StatusCode, r1.Header.Get("Content-Type"), r1.Header.Get("Content-Disposition"), len(b1), f.Bytes)
	}
	if r2, _ := alice.send(http.MethodGet, fileURL+"?inline=1", ""); !strings.HasPrefix(r2.Header.Get("Content-Disposition"), "inline") {
		t.Fatalf("inline: %s", r2.Header.Get("Content-Disposition"))
	}
	r3, b3 := alice.send(http.MethodGet, fileURL, "", "Range", "bytes=0-99")
	if r3.StatusCode != http.StatusPartialContent || len(b3) != 100 {
		t.Fatalf("range: %d len=%d", r3.StatusCode, len(b3))
	}
	if r4, b4 := alice.send(http.MethodGet, fileURL+"/thumb", ""); r4.StatusCode != 200 || r4.Header.Get("Content-Type") != "image/jpeg" || len(b4) < 100 {
		t.Fatalf("thumb: %d", r4.StatusCode)
	}

	// Nobody else can see, fetch, zip or delete it.
	_, body = mallory.send(http.MethodGet, base, "")
	if strings.TrimSpace(body) != "[]" {
		t.Fatalf("other user's list: %s", body)
	}
	if r, _ := mallory.send(http.MethodGet, fileURL, ""); r.StatusCode != http.StatusNotFound {
		t.Fatalf("other user's file: %d", r.StatusCode)
	}
	if r, _ := mallory.send(http.MethodGet, base+"/zip", ""); r.StatusCode != http.StatusNotFound {
		t.Fatalf("other user's zip: %d", r.StatusCode)
	}
	if r, _ := mallory.send(http.MethodDelete, base+"/"+g.Id.String(), ""); r.StatusCode != http.StatusNotFound {
		t.Fatalf("other user's delete: %d", r.StatusCode)
	}

	// The zip holds both files, stored, with distinct names.
	rz, bz := alice.send(http.MethodGet, base+"/zip", "")
	if rz.StatusCode != 200 || rz.Header.Get("Content-Type") != "application/zip" {
		t.Fatalf("zip: %d", rz.StatusCode)
	}
	zr, err := zip.NewReader(bytes.NewReader([]byte(bz)), int64(len(bz)))
	if err != nil || len(zr.File) != 2 {
		t.Fatalf("zip entries: %v %d", err, len(zr.File))
	}
	if zr.File[0].Name == zr.File[1].Name || zr.File[0].Method != zip.Store {
		t.Fatalf("zip names/method: %q %q %d", zr.File[0].Name, zr.File[1].Name, zr.File[0].Method)
	}
	// A narrowed zip holds just one.
	_, bz1 := alice.send(http.MethodGet, base+"/zip?file="+f.Id.String(), "")
	if zr1, err := zip.NewReader(bytes.NewReader([]byte(bz1)), int64(len(bz1))); err != nil || len(zr1.File) != 1 {
		t.Fatalf("narrowed zip: %v", err)
	}

	// The same link again is not queued twice.
	_, body = alice.send(http.MethodPost, base, `{"urls":["https://x.com/a/status/1"]}`)
	var again []api.GrabAddResult
	_ = json.Unmarshal([]byte(body), &again)
	if len(again) != 1 || !again[0].Existing {
		t.Fatalf("repeat: %s", body)
	}

	// A private post fails with a sentence a person can act on; retry works and fails again.
	_, body = alice.send(http.MethodPost, base, `{"urls":["https://x.com/a/private/9"]}`)
	var pr []api.GrabAddResult
	_ = json.Unmarshal([]byte(body), &pr)
	var failed api.Grab
	for time.Now().Before(deadline.Add(30 * time.Second)) {
		_, body = alice.send(http.MethodGet, base, "")
		list = nil
		_ = json.Unmarshal([]byte(body), &list)
		for _, x := range list {
			if pr[0].Id != nil && x.Id == *pr[0].Id && x.Status == "failed" {
				failed = x
			}
		}
		if failed.Error != nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if failed.Error == nil || *failed.Error != "This post needs a login or is private, so it cannot be downloaded" {
		t.Fatalf("failed grab: %+v", failed)
	}
	if r, _ := alice.send(http.MethodPost, base+"/"+failed.Id.String()+"/retry", ""); r.StatusCode != http.StatusNoContent {
		t.Fatalf("retry: %d", r.StatusCode)
	}
	if r, _ := alice.send(http.MethodPost, base+"/"+g.Id.String()+"/retry", ""); r.StatusCode != http.StatusNotFound {
		t.Fatalf("retrying a finished download: %d", r.StatusCode)
	}

	// Engines: visible to everyone, installable only with configure access.
	_, body = alice.send(http.MethodGet, base+"/status", "")
	var stt api.GrabEngineState
	_ = json.Unmarshal([]byte(body), &stt)
	if !stt.Ffmpeg || stt.CanManage || len(stt.Engines) != 2 || !stt.Engines[0].Installed || stt.Engines[0].Version == nil || *stt.Engines[0].Version != "2099.01.01" {
		t.Fatalf("status: %s", body)
	}
	if r, _ := alice.send(http.MethodPost, base+"/engines/update", ""); r.StatusCode != http.StatusForbidden {
		t.Fatalf("update without configure access: %d", r.StatusCode)
	}

	// Files whose row is gone are swept; files of a live row are not.
	orphan := filepath.Join(data, "grab", uuid.NewString())
	if err := os.MkdirAll(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	svc.Cleanup(ctx)
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphaned files survived the sweep: %v", err)
	}
	if _, err := os.Stat(svc.FilePath(g.Id, store.GrabFile{ID: f.Id, Name: f.Name})); err != nil {
		t.Fatalf("the sweep removed a live download: %v", err)
	}

	// Deleting removes the files from disk.
	stored := svc.FilePath(g.Id, store.GrabFile{ID: f.Id, Name: f.Name})
	if _, err := os.Stat(stored); err != nil {
		t.Fatalf("stored file: %v", err)
	}
	if r, _ := alice.send(http.MethodDelete, base+"/"+g.Id.String(), ""); r.StatusCode != http.StatusNoContent {
		t.Fatalf("delete: %d", r.StatusCode)
	}
	if _, err := os.Stat(stored); !os.IsNotExist(err) {
		t.Fatalf("file still on disk: %v", err)
	}
	if r, _ := alice.send(http.MethodDelete, base, ""); r.StatusCode != http.StatusNoContent {
		t.Fatalf("clear: %d", r.StatusCode)
	}
	_, body = alice.send(http.MethodGet, base, "")
	_ = json.Unmarshal([]byte(body), &list)
	for _, x := range list {
		if x.Status == "done" || x.Status == "failed" {
			t.Fatalf("finished downloads remain after clear: %s", body)
		}
	}
}
