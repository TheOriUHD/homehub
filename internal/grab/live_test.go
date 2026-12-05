package grab

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Real network, real files. Off by default; run with HOMEHUB_GRAB_LIVE=1 to
// check the guarded dialler and the direct path against public servers.
func TestLiveDirectDownloads(t *testing.T) {
	if os.Getenv("HOMEHUB_GRAB_LIVE") != "1" {
		t.Skip("set HOMEHUB_GRAB_LIVE=1 to download from the internet")
	}
	m, dir := testMedia(t)
	client := directClient()
	for _, c := range []struct {
		url  string
		kind string
	}{
		{"https://upload.wikimedia.org/wikipedia/commons/4/47/PNG_transparency_demonstration_1.png", KindImage},
		{"https://www.w3schools.com/html/mov_bbb.mp4", KindVideo},
	} {
		p, err := fetchDirect(context.Background(), client, c.url, filepath.Join(dir, "dl"), nil)
		if err != nil {
			t.Errorf("%s: %v", c.url, err)
			continue
		}
		res, err := m.Normalize(context.Background(), p, filepath.Join(dir, "out-"+filepath.Base(p)))
		if err != nil {
			t.Errorf("%s: %v", c.url, err)
			continue
		}
		t.Logf("%s -> %s %dx%d %dms audio=%v %d bytes note=%q", c.url, res.Kind, res.Width, res.Height, res.DurationMs, res.HasAudio, res.Bytes, res.Note)
		if res.Kind != c.kind {
			t.Errorf("%s: kind %s, want %s", c.url, res.Kind, c.kind)
		}
	}
	// The guard holds against the real thing: the cloud metadata address and a LAN host.
	for _, bad := range []string{"http://169.254.169.254/latest/meta-data/", "http://192.168.1.1/", "http://127.0.0.1:8080/"} {
		if _, err := fetchDirect(context.Background(), client, bad, dir, nil); err == nil {
			t.Errorf("%s was fetched", bad)
		}
	}
}
