package grab

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func testMedia(t *testing.T) (*Media, string) {
	t.Helper()
	r := &Runner{logger: slog.Default()} // no privilege drop: tests run in a temp dir
	m := NewMedia(r)
	if m == nil {
		t.Skip("ffmpeg/ffprobe not installed")
	}
	return m, t.TempDir()
}

func ff(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("ffmpeg", append([]string{"-y", "-hide_banner", "-loglevel", "error", "-nostdin"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("ffmpeg cannot make the fixture (%v): %s", err, out)
	}
}

func normalize(t *testing.T, m *Media, dir, name string) (Result, string) {
	t.Helper()
	src := filepath.Join(dir, name)
	base := filepath.Join(dir, "out-"+name)
	res, err := m.Normalize(context.Background(), src, base)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res, base + "." + res.Ext
}

func TestKeepsCompatibleVideoUntouched(t *testing.T) {
	m, dir := testMedia(t)
	ff(t, dir, "-f", "lavfi", "-i", "testsrc=size=640x360:rate=24:duration=2", "-f", "lavfi", "-i", "sine=duration=2",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", "-shortest", filepath.Join(dir, "a.mp4"))
	before, _ := os.Stat(filepath.Join(dir, "a.mp4"))
	res, out := normalize(t, m, dir, "a.mp4")
	if res.Kind != KindVideo || res.Ext != "mp4" || !res.HasAudio || res.Width != 640 {
		t.Fatalf("unexpected result %+v", res)
	}
	if res.Note != "" {
		t.Fatalf("a compatible file must not be re-encoded: %q", res.Note)
	}
	after, _ := os.Stat(out)
	if after.Size() != before.Size() {
		t.Fatalf("file changed size: %d -> %d", before.Size(), after.Size())
	}
	if !res.HasThumb {
		t.Fatal("no thumbnail")
	}
}

func TestConvertsVP9OpusToH264AAC(t *testing.T) {
	m, dir := testMedia(t)
	ff(t, dir, "-f", "lavfi", "-i", "testsrc=size=320x240:rate=24:duration=1", "-f", "lavfi", "-i", "sine=duration=1",
		"-c:v", "libvpx-vp9", "-c:a", "libopus", "-shortest", filepath.Join(dir, "v.webm"))
	res, out := normalize(t, m, dir, "v.webm")
	if res.Kind != KindVideo || res.Ext != "mp4" || !res.HasAudio {
		t.Fatalf("unexpected result %+v", res)
	}
	p, err := m.ProbeFile(context.Background(), out)
	if err != nil {
		t.Fatal(err)
	}
	if p.video().CodecName != "h264" || p.audio().CodecName != "aac" || p.video().PixFmt != "yuv420p" {
		t.Fatalf("not phone-ready: %s/%s/%s", p.video().CodecName, p.audio().CodecName, p.video().PixFmt)
	}
}

func TestOnlyTheBadStreamIsReencoded(t *testing.T) {
	m, dir := testMedia(t)
	ff(t, dir, "-f", "lavfi", "-i", "testsrc=size=320x240:rate=24:duration=1", "-f", "lavfi", "-i", "sine=duration=1",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "libopus", "-shortest", filepath.Join(dir, "m.mkv"))
	res, out := normalize(t, m, dir, "m.mkv")
	p, _ := m.ProbeFile(context.Background(), out)
	if p.audio().CodecName != "aac" || p.video().CodecName != "h264" {
		t.Fatalf("got %s/%s", p.video().CodecName, p.audio().CodecName)
	}
	if res.Note != "audio converted to AAC" {
		t.Fatalf("note = %q (video must have been copied)", res.Note)
	}
}

func TestOversizeVideoIsScaledIntoPhoneLimits(t *testing.T) {
	m, dir := testMedia(t)
	// The shape of a real camera recording: 7680x2160, beyond any phone decoder.
	ff(t, dir, "-f", "lavfi", "-i", "testsrc=size=7680x2160:rate=5:duration=1", "-c:v", "libx264", "-preset", "ultrafast",
		"-pix_fmt", "yuv420p", filepath.Join(dir, "wide.mp4"))
	res, _ := normalize(t, m, dir, "wide.mp4")
	if res.Width != 3840 || res.Height != 1080 {
		t.Fatalf("size = %dx%d, want 3840x1080", res.Width, res.Height)
	}
	if res.HasAudio {
		t.Fatal("silent source must stay silent")
	}
}

func TestAudioOnly(t *testing.T) {
	m, dir := testMedia(t)
	ff(t, dir, "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "libopus", filepath.Join(dir, "s.opus"))
	res, out := normalize(t, m, dir, "s.opus")
	if res.Kind != KindAudio || res.Ext != "m4a" || res.Mime != "audio/mp4" {
		t.Fatalf("unexpected %+v", res)
	}
	if p, _ := m.ProbeFile(context.Background(), out); p.audio().CodecName != "aac" {
		t.Fatal("not aac")
	}
	ff(t, dir, "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "libmp3lame", filepath.Join(dir, "s.mp3"))
	if res, _ := normalize(t, m, dir, "s.mp3"); res.Ext != "mp3" || res.Note != "" {
		t.Fatalf("mp3 should be kept as is: %+v", res)
	}
}

func TestImages(t *testing.T) {
	m, dir := testMedia(t)
	ff(t, dir, "-f", "lavfi", "-i", "testsrc=size=200x100:duration=1", "-frames:v", "1", filepath.Join(dir, "p.jpg"))
	if res, _ := normalize(t, m, dir, "p.jpg"); res.Kind != KindImage || res.Ext != "jpg" || res.Note != "" || res.Width != 200 {
		t.Fatalf("jpg: %+v", res)
	}
	ff(t, dir, "-f", "lavfi", "-i", "testsrc=size=200x100:duration=1", "-frames:v", "1", filepath.Join(dir, "q.webp"))
	if res, out := normalize(t, m, dir, "q.webp"); res.Ext != "png" || filepath.Ext(out) != ".png" {
		t.Fatalf("webp should become png: %+v", res)
	}
	ff(t, dir, "-f", "lavfi", "-i", "testsrc=size=64x64:rate=10:duration=1", filepath.Join(dir, "g.gif"))
	if res, _ := normalize(t, m, dir, "g.gif"); res.Kind != KindImage || res.Ext != "gif" {
		t.Fatalf("gif kept: %+v", res)
	}
}

func TestRefusesNonMedia(t *testing.T) {
	m, dir := testMedia(t)
	if err := os.WriteFile(filepath.Join(dir, "x.mp4"), []byte("<html>not a video</html>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Normalize(context.Background(), filepath.Join(dir, "x.mp4"), filepath.Join(dir, "o")); err == nil {
		t.Fatal("expected an error")
	}
}

func TestDecideHDRStaysHDR(t *testing.T) {
	p := &Probe{Streams: []probeStream{{CodecType: "video", CodecName: "vp9", PixFmt: "yuv420p10le", Width: 3840, Height: 2160, ColorTransfer: "smpte2084"}}}
	p.Format.Name = "matroska,webm"
	pl := decide(p, "webm")
	found := false
	for _, a := range pl.args {
		if a == "libx265" {
			found = true
		}
	}
	if !found {
		t.Fatalf("HDR vp9 should go to 10-bit HEVC: %v", pl.args)
	}
}

func TestDecideHEVCIsTaggedForApple(t *testing.T) {
	p := &Probe{Streams: []probeStream{{CodecType: "video", CodecName: "hevc", PixFmt: "yuv420p", Width: 1920, Height: 1080}, {CodecType: "audio", CodecName: "aac"}}}
	p.Format.Name = "mov,mp4,m4a,3gp,3g2,mj2"
	pl := decide(p, "mp4")
	if !pl.keep {
		t.Fatal("hevc+aac mp4 is already right")
	}
	pl = decide(p, "mkv")
	joined := ""
	for _, a := range pl.args {
		joined += a + " "
	}
	if pl.keep || !contains(joined, "-tag:v hvc1") || !contains(joined, "-c:v copy") {
		t.Fatalf("hevc must be remuxed with hvc1: %s", joined)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
