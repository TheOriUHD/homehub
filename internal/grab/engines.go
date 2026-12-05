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
	cache       map[string]cachedInfo
	good        map[string]EngineInfo // the last answer of a probe that worked
	probeMu     sync.Mutex            // one version probe at a time
	installMu   sync.Mutex            // one install at a time; a repeated tap waits for the first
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

// Info reports an engine's state, probing its version at most every few
// minutes. The probe runs detached from the caller's request, so a browser
// that gives up on a status call cannot kill it halfway and leave "not
// installed" behind, and only one probe runs at a time. A failed probe of a
// binary that answered before keeps the last good answer and is retried
// soon instead of being remembered for minutes.
func (e *Engines) Info(ctx context.Context, name string) EngineInfo {
	if v, ok := e.cached(name); ok {
		return v
	}
	e.probeMu.Lock()
	defer e.probeMu.Unlock()
	if v, ok := e.cached(name); ok { // another caller probed while this one waited
		return v
	}
	info := EngineInfo{Name: name}
	ttl := infoTTL
	if p, managed := e.path(name); p != "" {
		info.Path, info.Managed = p, managed
		pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
		v, err := e.version(pctx, p)
		cancel()
		switch {
		case err == nil:
			info.Installed, info.Version = true, v
		default:
			ttl = failTTL
			e.mu.Lock()
			last, ok := e.good[name]
			e.mu.Unlock()
			if ok && last.Path == p {
				info = last
			}
		}
	}
	e.mu.Lock()
	if e.cache == nil {
		e.cache = map[string]cachedInfo{}
	}
	if e.good == nil {
		e.good = map[string]EngineInfo{}
	}
	e.cache[name] = cachedInfo{info, time.Now().Add(ttl)}
	if info.Installed {
		e.good[name] = info
	} else if info.Path == "" {
		delete(e.good, name)
	}
	e.mu.Unlock()
	return info
}

const (
	infoTTL = 5 * time.Minute
	failTTL = 20 * time.Second
)

type cachedInfo struct {
	info  EngineInfo
	until time.Time
}

func (e *Engines) cached(name string) (EngineInfo, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if c, ok := e.cache[name]; ok && time.Now().Before(c.until) {
		return c.info, true
	}
	return EngineInfo{}, false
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
	sweepUnpacked(dir)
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

// sweepUnpacked removes what a killed probe left behind: the standalone
// yt-dlp unpacks itself into a _MEI folder in its TMPDIR on every start and
// only cleans up when it exits normally.
func sweepUnpacked(dir string) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, d := range ents {
		if !d.IsDir() || !strings.HasPrefix(d.Name(), "_MEI") {
			continue
		}
		if fi, err := d.Info(); err == nil && time.Since(fi.ModTime()) > time.Hour {
			_ = os.RemoveAll(filepath.Join(dir, d.Name()))
		}
	}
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
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	// A temporary name of its own: two downloads starting together after an
	// update must not write into the same half-copied file.
	out, err := os.CreateTemp(e.binDir, "."+filepath.Base(src)+"-*")
	if err != nil {
		return "", err
	}
	tmp := out.Name()
	defer os.Remove(tmp)
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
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
	e.installMu.Lock()
	defer e.installMu.Unlock()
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
