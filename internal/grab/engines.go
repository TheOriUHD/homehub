package grab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Engine names. yt-dlp resolves video, audio and most posts; gallery-dl
// resolves image posts and galleries yt-dlp has no extractor for.
const (
	EngineYtDlp     = "yt-dlp"
	EngineGalleryDl = "gallery-dl"
)

// EngineInfo says whether an engine is usable and which build.
type EngineInfo struct {
	Name      string
	Path      string
	Version   string
	Installed bool
	Managed   bool // lives in HomeHub's own engines directory, so it can be updated from the UI
}

// Engines finds and installs the third-party extractors. They are looked up in
// HomeHub's own data directory first, then on PATH, and never written
// anywhere else: HomeHub does not touch the host's packages.
type Engines struct {
	dir    string // <data>/engines
	binDir string // where a copy the unprivileged user can execute lives
	runner *Runner
	http   *http.Client
	// releaseBase is the download location (a variable only so tests can point it elsewhere).
	releaseBase string
	mu          sync.Mutex
	cache       map[string]EngineInfo
	cachedA     time.Time
}

// NewEngines prepares the engine manager. dataDir is HomeHub's data directory.
func NewEngines(dataDir string, runner *Runner) *Engines {
	return &Engines{
		dir:         filepath.Join(dataDir, "engines"),
		binDir:      filepath.Join(workRoot(), "bin"),
		runner:      runner,
		releaseBase: ytdlpRelease,
		http: &http.Client{
			Timeout:   10 * time.Minute,
			Transport: &http.Transport{DialContext: DialPublic, TLSHandshakeTimeout: 15 * time.Second},
		},
	}
}

// workRoot is where working files live: a disk-backed temporary area every
// user can traverse. /tmp is memory on many hosts and these files are large.
func workRoot() string {
	base := "/var/tmp"
	if st, err := os.Stat(base); err != nil || !st.IsDir() {
		base = os.TempDir()
	}
	return filepath.Join(base, "homehub-grab")
}

func (e *Engines) path(name string) (path string, managed bool) {
	p := filepath.Join(e.dir, name)
	if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0 {
		return p, true
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, false
	}
	return "", false
}

// Info reports an engine's state, probing its version at most every few minutes.
func (e *Engines) Info(ctx context.Context, name string) EngineInfo {
	e.mu.Lock()
	if e.cache != nil && time.Since(e.cachedA) < 5*time.Minute {
		if v, ok := e.cache[name]; ok {
			e.mu.Unlock()
			return v
		}
	}
	e.mu.Unlock()
	info := EngineInfo{Name: name}
	if p, managed := e.path(name); p != "" {
		info.Path, info.Managed = p, managed
		if v, err := e.version(ctx, p); err == nil {
			info.Installed, info.Version = true, v
		}
	}
	e.mu.Lock()
	if e.cache == nil || time.Since(e.cachedA) >= 5*time.Minute {
		e.cache, e.cachedA = map[string]EngineInfo{}, time.Now()
	}
	e.cache[name] = info
	e.mu.Unlock()
	return info
}

func (e *Engines) forget() {
	e.mu.Lock()
	e.cache = nil
	e.mu.Unlock()
}

func (e *Engines) version(ctx context.Context, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	exe, err := e.executable(path)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(workRoot(), "probe")
	if err := e.runner.Prepare(dir); err != nil {
		return "", err
	}
	var first string
	cmd := e.runner.Command(ctx, dir, Env(dir), exe, "--version")
	if err := e.runner.Run(ctx, cmd, func(stream, line string) {
		if stream == "stdout" && first == "" {
			first = strings.TrimSpace(line)
		}
	}); err != nil {
		return "", err
	}
	if first == "" {
		return "", errors.New("no version")
	}
	return first, nil
}

// executable returns a path the engines' user can execute. When HomeHub runs
// as root its data directory is usually private, so the binary is copied
// (once, re-copied if the original changes) to the shared work area.
func (e *Engines) executable(src string) (string, error) {
	if !e.runner.Dropped() {
		return src, nil
	}
	if err := os.MkdirAll(e.binDir, 0o755); err != nil {
		return "", err
	}
	if err := os.Chmod(e.binDir, 0o755); err != nil {
		return "", err
	}
	dst := filepath.Join(e.binDir, filepath.Base(src))
	si, err := os.Stat(src)
	if err != nil {
		return "", err
	}
	if di, err := os.Stat(dst); err == nil && di.Size() == si.Size() && !di.ModTime().Before(si.ModTime()) {
		return dst, nil
	}
	tmp := dst + ".new"
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return "", err
	}
	return dst, nil
}

// Exec resolves an installed engine to a runnable path.
func (e *Engines) Exec(ctx context.Context, name string) (string, error) {
	info := e.Info(ctx, name)
	if !info.Installed {
		return "", &MissingEngineError{Name: name}
	}
	return e.executable(info.Path)
}

// MissingEngineError says an engine is not installed.
type MissingEngineError struct{ Name string }

func (m *MissingEngineError) Error() string { return m.Name + " is not installed" }

// ytdlpRelease is where the current standalone yt-dlp release is published.
const ytdlpRelease = "https://github.com/yt-dlp/yt-dlp/releases/latest/download/"

// InstallYtDlp downloads the current standalone yt-dlp release into HomeHub's
// engines directory, verifying it against the release's published SHA-256
// list before it replaces anything. It reports whether the binary changed.
// yt-dlp tracks websites that change weekly, so this is the routine fix for
// "it stopped working on <platform>".
func (e *Engines) InstallYtDlp(ctx context.Context) (changed bool, err error) {
	asset := "yt-dlp_linux"
	if runtime.GOOS != "linux" {
		return false, errors.New("the managed install is for Linux hosts; install yt-dlp with your package manager")
	}
	switch runtime.GOARCH {
	case "amd64":
	case "arm64":
		asset = "yt-dlp_linux_aarch64"
	default:
		return false, fmt.Errorf("no prebuilt yt-dlp for %s; install it with your package manager", runtime.GOARCH)
	}
	sums, err := e.fetch(ctx, e.releaseBase+"SHA2-256SUMS", 1<<20)
	if err != nil {
		return false, fmt.Errorf("download the checksum list: %w", err)
	}
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == asset {
			want = strings.ToLower(f[0])
		}
	}
	if len(want) != 64 {
		return false, errors.New("the release has no checksum for " + asset)
	}
	if err := os.MkdirAll(e.dir, 0o755); err != nil {
		return false, err
	}
	dst := filepath.Join(e.dir, EngineYtDlp)
	if have, err := fileSHA256(dst); err == nil && have == want {
		return false, nil
	}
	tmp, err := os.CreateTemp(e.dir, ".yt-dlp-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.releaseBase+asset, nil)
	if err != nil {
		tmp.Close()
		return false, err
	}
	resp, err := e.http.Do(req)
	if err != nil {
		tmp.Close()
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		tmp.Close()
		return false, fmt.Errorf("download yt-dlp: HTTP %d", resp.StatusCode)
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, 200<<20))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return false, err
	}
	if n < 1<<20 {
		return false, errors.New("download yt-dlp: file too small")
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return false, errors.New("download yt-dlp: checksum mismatch, not installed")
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return false, err
	}
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return false, err
	}
	e.forget()
	return true, nil
}

func (e *Engines) fetch(ctx context.Context, url string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := e.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, max))
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
