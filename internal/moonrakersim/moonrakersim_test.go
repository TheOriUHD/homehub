package moonrakersim

import (
	"bytes"
	"context"
	"image/jpeg"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/moonraker"
)

// TestDriverAgainstSim runs the real moonraker driver against the sim: the
// connection is healthy, the snapshot shows a print mid-way with heaters on
// target, the chamber sensor, fans and a camera, the WebSocket goes live, and
// the camera's snapshot is a decodable JPEG.
func TestDriverAgainstSim(t *testing.T) {
	sim := New()
	srv := httptest.NewServer(sim.Handler())
	defer srv.Close()
	sim.SetBase(srv.URL)

	var mu sync.Mutex
	events := map[string]int{}
	deps := integration.Deps{
		Secret:        func(context.Context, string) (string, error) { return "", nil },
		Publish:       func(ev string, _ any) { mu.Lock(); events[ev]++; mu.Unlock() },
		PublishScoped: func(string, string, any) {},
	}
	ctx := context.Background()
	inst := integration.Instance{ID: uuid.New(), Type: moonraker.TypeID, Name: "Printer", Config: map[string]any{"baseUrl": srv.URL}}
	if res := (moonraker.Driver{}).Test(ctx, inst.Config, nil); !res.OK {
		t.Fatalf("test: %s", res.Message)
	}
	c, err := moonraker.Driver{}.Open(ctx, inst, deps)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	conn := c.(*moonraker.Conn)
	if h := conn.Health(ctx); h.Status != integration.StatusConnected {
		t.Fatalf("health: %+v", h)
	}
	snap, err := conn.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Klippy.State != "ready" || snap.Printer.Hostname != Hostname {
		t.Errorf("klippy/printer: %+v %+v", snap.Klippy, snap.Printer)
	}
	if snap.Print == nil || snap.Print.State != "printing" || snap.Print.Filename != JobFile {
		t.Fatalf("print: %+v", snap.Print)
	}
	if p := snap.Print.Progress; p < 0.59 || p > 0.62 {
		t.Errorf("progress %v, want ~0.6", p)
	}
	if snap.Print.CurrentLayer < 180 || snap.Print.TotalLayer != totalLayers {
		t.Errorf("layers %d/%d", snap.Print.CurrentLayer, snap.Print.TotalLayer)
	}
	for _, h := range snap.Heaters {
		if h.Target == 0 || h.Temp < h.Target-2 || h.Temp > h.Target+2 {
			t.Errorf("heater %s off target: %+v", h.Name, h)
		}
	}
	if len(snap.Heaters) != 2 || len(snap.Sensors) != 3 || len(snap.Fans) != 4 || len(snap.Macros) != 6 {
		t.Errorf("heaters %d sensors %d fans %d macros %d", len(snap.Heaters), len(snap.Sensors), len(snap.Fans), len(snap.Macros))
	}
	if len(snap.Cameras) != 1 || !snap.Cameras[0].Snapshot {
		t.Fatalf("cameras: %+v", snap.Cameras)
	}

	// The proxy target resolves onto the sim (absolute URL on the same host).
	u, ok := conn.WebcamSnapshotURL(ctx, CameraName)
	if !ok {
		t.Fatal("no snapshot url")
	}
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	img, err := jpeg.Decode(bytes.NewReader(body))
	if err != nil || img.Bounds().Dx() != camW {
		t.Fatalf("snapshot jpeg: %v", err)
	}

	// The subscription goes live and streams deltas.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := events["snapshot"]
		mu.Unlock()
		if n >= 2 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("no live snapshots over the websocket: %v", events)
}

func TestProgressAdvancesAndWraps(t *testing.T) {
	s := New()
	p0 := s.progress(s.start)
	p1 := s.progress(s.start.Add(10 * time.Minute))
	if p0 != startPercent || p1 <= p0 {
		t.Fatalf("progress %v -> %v", p0, p1)
	}
	if late := s.progress(s.start.Add(totalPrint)); late < startPercent || late >= endPercent {
		t.Fatalf("progress after a full print time %v, want it wrapped into [%v,%v)", late, startPercent, endPercent)
	}
}
