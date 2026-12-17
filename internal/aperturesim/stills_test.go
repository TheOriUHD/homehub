package aperturesim

import (
	"bytes"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStillsDecodeAtTheirSize(t *testing.T) {
	start := time.Now()
	Prerender()
	t.Logf("rendered %d cameras in %v", len(stills), time.Since(start))

	if len(stills) != len(defaultCameras) {
		t.Fatalf("expected a scene per camera, got %d", len(stills))
	}
	dump := os.Getenv("APERTURESIM_DUMP") // dir to write samples into
	for _, cam := range defaultCameras {
		set, ok := stills[cam.id]
		if !ok {
			t.Fatalf("%s: no stills", cam.name)
		}
		for _, c := range []struct {
			kind string
			body []byte
			w, h int
		}{{"still", set.still, StillW, StillH}, {"thumb", set.thumb, ThumbW, ThumbH}} {
			img, err := jpeg.Decode(bytes.NewReader(c.body))
			if err != nil {
				t.Fatalf("%s %s: %v", cam.name, c.kind, err)
			}
			if b := img.Bounds(); b.Dx() != c.w || b.Dy() != c.h {
				t.Fatalf("%s %s: %v, want %dx%d", cam.name, c.kind, b, c.w, c.h)
			}
			if dump != "" {
				if err := os.WriteFile(filepath.Join(dump, cam.handle+"_"+c.kind+".jpg"), c.body, 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		if bytes.Equal(set.still, stills[CamFrontDoor].still) && cam.id != CamFrontDoor {
			t.Fatalf("%s reuses another camera's picture", cam.name)
		}
	}
}
