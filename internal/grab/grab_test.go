package grab

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/store"
)

func TestExtractURLs(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"https://x.com/a/status/1", []string{"https://x.com/a/status/1"}},
		{"look at this https://www.reddit.com/r/x/comments/abc/title/. and https://redgifs.com/watch/foo, wow",
			[]string{"https://www.reddit.com/r/x/comments/abc/title/", "https://redgifs.com/watch/foo"}},
		{"x.com/user/status/123456\nwww.reddit.com/r/a/comments/b/c", []string{"https://x.com/user/status/123456", "https://www.reddit.com/r/a/comments/b/c"}},
		{"(https://en.wikipedia.org/wiki/Foo_(bar))", []string{"https://en.wikipedia.org/wiki/Foo_(bar)"}},
		{"<https://a.example/x> https://a.example/x", []string{"https://a.example/x"}},
		{"no links here, just v1.2 and e.g. words", nil},
		{"https://v.redd.it/abc123?x=1&y=2#frag", []string{"https://v.redd.it/abc123?x=1&y=2#frag"}},
		{"“https://x.com/i/status/9”", []string{"https://x.com/i/status/9"}},
	}
	for _, c := range cases {
		if got := ExtractURLs(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ExtractURLs(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestCleanURL(t *testing.T) {
	good := []string{"https://x.com/a/status/1", "http://example.com/a.mp4", "x.com/a/status/1", "https://1.1.1.1/x"}
	for _, u := range good {
		if _, err := CleanURL(u); err != nil {
			t.Errorf("CleanURL(%q): %v", u, err)
		}
	}
	bad := []string{
		"", "ftp://example.com/x", "file:///etc/passwd", "javascript:alert(1)", "https://user:pw@example.com/",
		"http://localhost/x", "http://127.0.0.1/x", "http://10.0.0.5/x", "http://192.168.1.1/", "http://169.254.169.254/latest/meta-data",
		"http://[::1]/", "http://100.64.0.1/", "http://intranet/", "http://printer.local/", "http://0.0.0.0/", "http://[fd00::1]/",
		"http://" + strings.Repeat("a", 5000) + ".com/",
	}
	for _, u := range bad {
		if got, err := CleanURL(u); err == nil {
			t.Errorf("CleanURL(%q) accepted as %q", u, got)
		}
	}
}

func TestPublicIP(t *testing.T) {
	for ip, want := range map[string]bool{
		"8.8.8.8": true, "1.1.1.1": true, "2606:4700::1111": true,
		"127.0.0.1": false, "10.1.2.3": false, "172.16.0.1": false, "192.168.0.1": false, "169.254.169.254": false,
		"100.100.100.100": false, "0.1.2.3": false, "224.0.0.1": false, "::1": false, "fe80::1": false, "fc00::1": false,
		"::ffff:10.0.0.1": false, "255.255.255.255": false, "198.18.0.1": false,
	} {
		if got := PublicIP(net.ParseIP(ip)); got != want {
			t.Errorf("PublicIP(%s) = %v, want %v", ip, got, want)
		}
	}
}

func TestDialPublicRefusesLoopback(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "secret") }))
	defer ts.Close()
	if c, err := DialPublic(context.Background(), "tcp", ts.Listener.Addr().String()); err == nil {
		c.Close()
		t.Fatal("dialled loopback")
	}
	if c, err := DialPublic(context.Background(), "tcp", "localhost:80"); err == nil {
		c.Close()
		t.Fatal("dialled localhost")
	}
}

func TestProxyRefusesPrivateTargetsAndNeedsCredentials(t *testing.T) {
	p, err := StartProxy()
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	secret := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "secret") }))
	defer secret.Close()

	addr := strings.SplitN(p.URL(), "@", 2)[1]
	via := func() *http.Client {
		return &http.Client{Transport: &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return url.Parse("http://" + addr) }}}
	}

	// With the right credential, a plain request to a loopback server is refused
	// by the proxy itself (403 or 502), never answered with the server's body.
	req, _ := http.NewRequest("GET", secret.URL, nil)
	req.Header.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("hh:"+p.token)))
	resp, err := via().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if (resp.StatusCode != http.StatusBadGateway && resp.StatusCode != http.StatusForbidden) || strings.Contains(string(b), "secret") {
		t.Fatalf("proxy reached loopback: %d %s", resp.StatusCode, b)
	}

	// Without credentials the proxy answers 407 before doing anything.
	req2, _ := http.NewRequest("GET", secret.URL, nil)
	resp2, err := via().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusProxyAuthRequired {
		t.Fatalf("status %d, want 407", resp2.StatusCode)
	}

	// CONNECT to loopback is refused too.
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	auth := base64.StdEncoding.EncodeToString([]byte("hh:" + p.token))
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\nProxy-Authorization: Basic %s\r\n\r\n", secret.Listener.Addr(), secret.Listener.Addr(), auth)
	buf := make([]byte, 64)
	n, _ := conn.Read(buf)
	if !strings.Contains(string(buf[:n]), "403") {
		t.Fatalf("CONNECT to loopback answered %q", buf[:n])
	}
}

func TestFileNames(t *testing.T) {
	for in, want := range map[string]string{
		"a/b\\c:d*e?f\"g<h>i|j": "a b c d e f g h i j",
		"  ..hidden.. ":         "hidden",
		"ok​name":               "okname",
		"tab\tand\nnewline":     "tab and newline",
	} {
		if got := SafeName(in, 80); got != want {
			t.Errorf("SafeName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := SafeName(strings.Repeat("é", 200), 10); len([]rune(got)) != 10 {
		t.Errorf("truncation by runes failed: %d", len([]rune(got)))
	}
	if got := fileName(Meta{Title: "Funny cat", Platform: "Reddit"}, Meta{}, "https://v.redd.it/x", 1, 3, "mp4"); got != "Funny cat (2).mp4" {
		t.Errorf("fileName = %q", got)
	}
	if got := fileName(Meta{}, Meta{}, "https://www.example.com/x", 0, 1, "jpg"); got != "example.com.jpg" {
		t.Errorf("fileName = %q", got)
	}
}

func TestDirectName(t *testing.T) {
	if got := directName("https://i.redd.it/abc.jpg?x=1", "", "image/jpeg"); got != "abc.jpg" {
		t.Errorf("got %q", got)
	}
	if got := directName("https://e.com/dl", `attachment; filename="../../etc/passwd.png"`, "image/png"); strings.Contains(got, "/") || !strings.HasSuffix(got, ".png") {
		t.Errorf("unsafe name %q", got)
	}
	if got := directName("https://e.com/x", "", "video/mp4"); got != "x.mp4" {
		t.Errorf("got %q", got)
	}
}

func TestFriendly(t *testing.T) {
	for in, want := range map[string]string{
		"ERROR: [twitter] 1: Sign in to confirm you're not a bot": "This post needs a login or is private, so it cannot be downloaded",
		"ERROR: HTTP Error 429: Too Many Requests":                "The site is rate limiting this server; try again in a few minutes",
		"ERROR: [Reddit] x: HTTP Error 404: Not Found":            "This post is gone or no longer available",
		"ERROR: something odd happened":                           "something odd happened",
	} {
		if got := Friendly(in); got != want {
			t.Errorf("Friendly(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFetchDirect(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pic.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			fmt.Fprint(w, "JPEGDATA")
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<html></html>")
		case "/blob.mp4":
			w.Header().Set("Content-Type", "application/octet-stream")
			fmt.Fprint(w, "MP4DATA")
		case "/missing.jpg":
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()
	dir := t.TempDir()
	p, err := fetchDirect(context.Background(), http.DefaultClient, ts.URL+"/pic.jpg", dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "JPEGDATA" || filepath.Base(p) != "pic.jpg" {
		t.Fatalf("got %q at %s", b, p)
	}
	if _, err := fetchDirect(context.Background(), http.DefaultClient, ts.URL+"/page", dir, nil); !errors.Is(err, errNotMedia) {
		t.Fatalf("html page: %v", err)
	}
	if _, err := fetchDirect(context.Background(), http.DefaultClient, ts.URL+"/blob.mp4", dir, nil); err != nil {
		t.Fatalf("octet-stream with media extension: %v", err)
	}
	if _, err := fetchDirect(context.Background(), http.DefaultClient, ts.URL+"/missing.jpg", dir, nil); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("404: %v", err)
	}
}

// ---- the pipeline with a stand-in extractor --------------------------------

const fakeYtDlp = `#!/bin/sh
if [ "$1" = "--version" ]; then echo 2099.01.01; exit 0; fi
for last; do :; done
case "$last" in
  *unsupported*) echo "ERROR: Unsupported URL: $last" >&2; exit 1 ;;
  *private*) echo "ERROR: [twitter] 1: This video is private" >&2; exit 1 ;;
  *gallery*) n=2 ;;
  *) n=1 ;;
esac
mkdir -p dl
i=1
while [ $i -le $n ]; do
  echo "[HH] 500/1000/NA"
  cp "FIXTURE" "dl/$i-abc$i.mp4"
  printf '{"id":"abc%s","title":"Funny cat: the \\"sequel\\"/2","uploader":"someone","extractor_key":"Reddit"}' "$i" > "dl/$i-abc$i.info.json"
  i=$((i+1))
done
echo "[HH] 1000/1000/NA"
`

func fakeService(t *testing.T) *Service {
	t.Helper()
	media, _ := testMedia(t)
	data := t.TempDir()
	fixture := filepath.Join(data, "fixture.mp4")
	ff(t, data, "-f", "lavfi", "-i", "testsrc=size=320x180:rate=24:duration=1", "-f", "lavfi", "-i", "sine=duration=1",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", fixture)
	if err := os.MkdirAll(filepath.Join(data, "engines"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := strings.ReplaceAll(fakeYtDlp, "FIXTURE", fixture)
	if err := os.WriteFile(filepath.Join(data, "engines", "yt-dlp"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &Runner{logger: slog.Default()}
	proxy, err := StartProxy()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(proxy.Close)
	s := &Service{dataDir: data, root: filepath.Join(data, "grab"), runner: runner, engines: NewEngines(data, runner), media: media, proxy: proxy, logger: slog.Default()}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPipelineWithFakeEngine(t *testing.T) {
	s := fakeService(t)
	g := &store.Grab{ID: uuid.New(), UserID: uuid.New(), URL: "https://www.reddit.com/r/x/comments/abc/gallery/"}
	files, meta, err := s.run(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || meta.Platform != "Reddit" {
		t.Fatalf("files=%d meta=%+v", len(files), meta)
	}
	f := files[0]
	if f.Kind != KindVideo || !f.HasAudio || !f.HasThumb || f.Mime != "video/mp4" || f.Width != 320 {
		t.Fatalf("file %+v", f)
	}
	if f.Name != "Funny cat the sequel 2 (1).mp4" {
		t.Fatalf("name %q", f.Name)
	}
	for _, f := range files {
		if st, err := os.Stat(s.FilePath(g.ID, f)); err != nil || st.Size() != f.Bytes {
			t.Fatalf("stored file missing or wrong size: %v", err)
		}
		if _, err := os.Stat(s.ThumbPath(g.ID, f.ID)); err != nil {
			t.Fatalf("thumb: %v", err)
		}
	}
	if _, err := os.Stat(filepath.Join(workRoot(), g.ID.String())); !os.IsNotExist(err) {
		t.Fatal("working directory was not cleaned up")
	}
}

func TestPipelineErrorsAreFriendly(t *testing.T) {
	s := fakeService(t)
	_, _, err := s.run(context.Background(), &store.Grab{ID: uuid.New(), URL: "https://x.com/a/private/1"})
	if err == nil || Friendly(err.Error()) != "This post needs a login or is private, so it cannot be downloaded" {
		t.Fatalf("private: %v", err)
	}
	// An unsupported link, no gallery-dl, and a host that is not media: nothing to do.
	_, _, err = s.run(context.Background(), &store.Grab{ID: uuid.New(), URL: "https://example.invalid/unsupported"})
	if err == nil {
		t.Fatal("expected failure")
	}
}

func TestProgressParsing(t *testing.T) {
	m := reProgress.FindStringSubmatch("[HH] 500/NA/1000")
	if m == nil || m[1] != "500" || m[2] != "NA" || m[3] != "1000" {
		t.Fatalf("%v", m)
	}
}

func TestMissingEngine(t *testing.T) {
	data := t.TempDir()
	r := &Runner{logger: slog.Default()}
	e := NewEngines(data, r)
	e.dir = filepath.Join(data, "none")
	t.Setenv("PATH", t.TempDir())
	if _, err := e.Exec(context.Background(), EngineYtDlp); err == nil {
		t.Fatal("expected a missing-engine error")
	}
}

func TestWatchSizeStopsARunawayDownload(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big.bin"), make([]byte, 200_000), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stopped := make(chan struct{})
	go watchSize(ctx, dir, 100_000, func() { close(stopped) })
	select {
	case <-stopped:
	case <-time.After(6 * time.Second):
		t.Fatal("a directory over the cap was not stopped")
	}
}

func TestFxMediaBestURL(t *testing.T) {
	var vid fxMedia
	_ = json.Unmarshal([]byte(`{"type":"video","url":"https://video.twimg.com/a/720","formats":[{"url":"https://v/m.m3u8","container":"m3u8"},{"url":"https://v/lo.mp4","container":"mp4","bitrate":632000},{"url":"https://v/hi.mp4","container":"mp4","bitrate":2176000}]}`), &vid)
	if got := vid.bestURL(); got != "https://v/hi.mp4" {
		t.Fatalf("video: %s", got)
	}
	var gif fxMedia
	_ = json.Unmarshal([]byte(`{"type":"gif","url":"https://video.twimg.com/tweet_video/x.mp4"}`), &gif)
	if got := gif.bestURL(); got != "https://video.twimg.com/tweet_video/x.mp4" {
		t.Fatalf("gif: %s", got)
	}
	var pic fxMedia
	_ = json.Unmarshal([]byte(`{"type":"photo","url":"https://pbs.twimg.com/media/abc.jpg"}`), &pic)
	if got := pic.bestURL(); got != "https://pbs.twimg.com/media/abc.jpg?name=orig" {
		t.Fatalf("photo: %s", got)
	}
	for in, want := range map[string]bool{"https://x.com/a/status/1": true, "https://www.twitter.com/a": true, "https://example.com/x.com": false} {
		if isTwitter(in) != want {
			t.Fatalf("isTwitter(%s)", in)
		}
	}
}

func TestTweetIDFromShareLink(t *testing.T) {
	m := reTweetID.FindStringSubmatch("https://x.com/u/status/2123404869340168387/video/1?a=b&s=46")
	if m == nil || m[1] != "2123404869340168387" {
		t.Fatalf("%v", m)
	}
}
