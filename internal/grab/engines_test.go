package grab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func releaseServer(t *testing.T, payload []byte, advertised string) *httptest.Server {
	t.Helper()
	asset := "yt-dlp_linux"
	if runtime.GOARCH == "arm64" {
		asset = "yt-dlp_linux_aarch64"
	}
	sum := sha256.Sum256(payload)
	if advertised == "" {
		advertised = hex.EncodeToString(sum[:])
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "SHA2-256SUMS"):
			fmt.Fprintf(w, "%s  %s\n%s  other-asset\n", advertised, asset, strings.Repeat("0", 64))
		case strings.HasSuffix(r.URL.Path, asset):
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
}

func testEngines(t *testing.T, base string) *Engines {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("managed install is Linux only")
	}
	e := NewEngines(t.TempDir(), &Runner{logger: slog.Default()})
	e.releaseBase = base + "/"
	e.http = http.DefaultClient // the real client dials only public addresses; the test server is on loopback
	return e
}

func TestInstallVerifiesChecksum(t *testing.T) {
	payload := []byte("#!/bin/sh\necho 2099.1.1\nexit 0\n" + strings.Repeat("x", 2<<20))
	good := releaseServer(t, payload, "")
	defer good.Close()
	e := testEngines(t, good.URL)

	changed, err := e.InstallYtDlp(context.Background())
	if err != nil || !changed {
		t.Fatalf("install: changed=%v err=%v", changed, err)
	}
	dst := filepath.Join(e.dir, EngineYtDlp)
	if st, err := os.Stat(dst); err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("not installed executable: %v", err)
	}
	// Installing the same release again changes nothing.
	if changed, err := e.InstallYtDlp(context.Background()); err != nil || changed {
		t.Fatalf("second install: changed=%v err=%v", changed, err)
	}
	// No temp files are left behind.
	entries, _ := os.ReadDir(e.dir)
	if len(entries) != 1 {
		t.Fatalf("leftovers: %v", entries)
	}
	if v, err := e.version(context.Background(), dst); err != nil || v != "2099.1.1" {
		t.Fatalf("version %q %v", v, err)
	}
}

func TestInstallRefusesATamperedBinary(t *testing.T) {
	payload := []byte(strings.Repeat("evil", 1<<20))
	bad := releaseServer(t, payload, strings.Repeat("a", 64)) // the published checksum is for something else
	defer bad.Close()
	e := testEngines(t, bad.URL)
	// An existing good install must survive a failed update.
	if err := os.MkdirAll(e.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(e.dir, EngineYtDlp)
	if err := os.WriteFile(keep, []byte("previous"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := e.InstallYtDlp(context.Background()); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected a checksum failure, got %v", err)
	}
	if b, _ := os.ReadFile(keep); string(b) != "previous" {
		t.Fatalf("the failed update replaced the installed engine: %q", b)
	}
	if entries, _ := os.ReadDir(e.dir); len(entries) != 1 {
		t.Fatalf("temp file left behind: %v", entries)
	}
}

func TestInstallNeedsAPublishedChecksum(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "SHA2-256SUMS") {
			fmt.Fprint(w, "deadbeef  something-else\n")
			return
		}
		_, _ = w.Write([]byte("binary"))
	}))
	defer srv.Close()
	e := testEngines(t, srv.URL)
	if _, err := e.InstallYtDlp(context.Background()); err == nil || !strings.Contains(err.Error(), "no checksum") {
		t.Fatalf("got %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.dir, EngineYtDlp)); !os.IsNotExist(err) {
		t.Fatal("installed without a checksum")
	}
}

// A status request the browser abandons must not leave "not installed"
// behind, and a probe that fails once keeps the last good answer.
func TestInfoSurvivesCancelAndFlakyProbe(t *testing.T) {
	data := t.TempDir()
	dir := filepath.Join(data, "engines")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, EngineYtDlp)
	flag := filepath.Join(data, "fail")
	script := "#!/bin/sh\nif [ -e " + flag + " ]; then exit 1; fi\nsleep 0.3\necho 2026.11.23\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	e := NewEngines(data, &Runner{logger: slog.Default()})

	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(50 * time.Millisecond); cancel() }()
	if info := e.Info(ctx, EngineYtDlp); !info.Installed || info.Version != "2026.11.23" {
		t.Fatalf("cancelled request: got %+v", info)
	}

	e.forget()
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if info := e.Info(context.Background(), EngineYtDlp); !info.Installed || info.Version != "2026.11.23" {
		t.Fatalf("flaky probe: got %+v", info)
	}
	e.mu.Lock()
	until := e.cache[EngineYtDlp].until
	e.mu.Unlock()
	if time.Until(until) > failTTL {
		t.Fatalf("a failed probe is remembered for %s", time.Until(until))
	}
}
