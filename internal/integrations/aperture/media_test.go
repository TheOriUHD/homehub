package aperture

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/TheOriUHD/homehub/internal/aperturesim"
)

func TestCoverageSegmentsAndPlaylistAgree(t *testing.T) {
	conn, sim := newTestConn(t)
	ctx := context.Background()
	origin := sim.Origin()
	from, to := origin-90*60_000, origin

	cov, err := conn.Coverage(ctx, aperturesim.CamGarden, from, to)
	if err != nil {
		t.Fatalf("Coverage: %v", err)
	}
	// The sim's archive has one 5-minute hole, so two merged ranges.
	if len(cov) != 2 || cov[0].End >= cov[1].Start {
		t.Fatalf("coverage ranges: %+v", cov)
	}

	segs, err := conn.Segments(ctx, aperturesim.CamGarden, from, to)
	if err != nil {
		t.Fatalf("Segments: %v", err)
	}
	if len(segs) == 0 || segs[0].End <= segs[0].Start {
		t.Fatalf("segments: %+v", segs[:1])
	}

	const base = "/api/nvr/x/cameras/" + aperturesim.CamGarden + "/seg/"
	playlist, err := conn.Playlist(ctx, aperturesim.CamGarden, from, to, base)
	if err != nil {
		t.Fatalf("Playlist: %v", err)
	}
	if strings.Contains(playlist, "\nseg/") {
		t.Fatal("relative segment URIs left in the playlist")
	}
	if n := strings.Count(playlist, base); n != len(segs) {
		t.Fatalf("playlist has %d rewritten URIs, segments list has %d", n, len(segs))
	}
	if !strings.Contains(playlist, base+segs[0].ID+".ts") || !strings.Contains(playlist, "#EXT-X-DISCONTINUITY") {
		t.Fatalf("playlist shape:\n%s", playlist[:min(len(playlist), 600)])
	}

	// A second ask inside the TTL is served from HomeHub's cache.
	before := sim.Hits("segments")
	if _, err := conn.Segments(ctx, aperturesim.CamGarden, from, to); err != nil {
		t.Fatal(err)
	}
	if sim.Hits("segments") != before {
		t.Fatal("segments were refetched inside the cache TTL")
	}
}

func TestLiveOnlyCameraHasNoFootage(t *testing.T) {
	conn, sim := newTestConn(t)
	sim.SetRecordMode(aperturesim.CamDriveway, "never")
	ctx := context.Background()
	cov, err := conn.Coverage(ctx, aperturesim.CamDriveway, 0, 0)
	if err != nil || len(cov) != 0 {
		t.Fatalf("never camera coverage: %+v, %v", cov, err)
	}
	if _, err := conn.Frame(ctx, aperturesim.CamDriveway, sim.Origin()-60_000); err == nil {
		t.Fatal("a never camera has no frames")
	} else if apiErr, ok := AsAPIError(err); !ok || apiErr.Status != http.StatusNotFound {
		t.Fatalf("expected a 404 APIError, got %v", err)
	}
}

func TestRewritePlaylistRefusesForeignURIs(t *testing.T) {
	_, err := RewritePlaylist("#EXTM3U\n#EXTINF:10,\nhttps://evil.example/x.ts\n", "/b/")
	if err == nil {
		t.Fatal("a foreign URI must be refused")
	}
	out, err := RewritePlaylist("#EXTM3U\n#EXTINF:10,\n/api/v1/cameras/c/seg/0123456789abcdef0123456789abcdef.ts\n", "/b/")
	if err != nil || !strings.Contains(out, "\n/b/0123456789abcdef0123456789abcdef.ts") {
		t.Fatalf("absolute Aperture URI: %q %v", out, err)
	}
}

func TestMissingScopeNamesTheScope(t *testing.T) {
	conn, sim := newTestConn(t)
	sim.DenyScope("media:read")
	_, err := conn.Playlist(context.Background(), aperturesim.CamGarden, 0, 0, "/b/")
	apiErr, ok := AsAPIError(err)
	if !ok || !apiErr.ScopeMissing() || apiErr.Scope != ScopeMediaRead {
		t.Fatalf("expected forbidden.scope for media:read, got %#v", err)
	}
	if !strings.Contains(err.Error(), "needs the media:read scope") {
		t.Fatalf("message: %v", err)
	}
}

func TestRateLimitBacksOff(t *testing.T) {
	conn, sim := newTestConn(t)
	sim.ThrottleNext(1)
	ctx := context.Background()
	_, err := conn.Coverage(ctx, aperturesim.CamGarden, 1, 2)
	apiErr, ok := AsAPIError(err)
	if !ok || apiErr.Status != http.StatusTooManyRequests || apiErr.RetryAfter != time.Second {
		t.Fatalf("expected a 429 with Retry-After 1s, got %#v", err)
	}
	// Inside the back-off window HomeHub does not call Aperture at all.
	hits := sim.Hits("coverage")
	if _, err := conn.Coverage(ctx, aperturesim.CamGarden, 3, 4); err == nil {
		t.Fatal("expected the back-off to fail fast")
	}
	if sim.Hits("coverage") != hits {
		t.Fatal("a request went upstream during the back-off")
	}
}

func TestEventsFilterAndPaginate(t *testing.T) {
	conn, _ := newTestConn(t)
	ctx := context.Background()

	all, next, err := conn.Events(ctx, EventQuery{Limit: 100})
	if err != nil {
		t.Fatalf("Events: %v", err)
	}
	if len(all) != 30 || next != "" {
		t.Fatalf("expected 30 events and no cursor, got %d %q", len(all), next)
	}
	for i := 1; i < len(all); i++ {
		if all[i].Start > all[i-1].Start {
			t.Fatal("events must be newest first")
		}
	}
	if all[0].End != nil {
		t.Fatal("the newest sim event is ongoing: end must be nil")
	}

	people, _, err := conn.Events(ctx, EventQuery{Types: map[string]bool{"person": true}, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(people) != 5 {
		t.Fatalf("expected 5 person events, got %d", len(people))
	}
	for _, ev := range people {
		if ev.Category != "person" || ev.Confidence == nil || ev.Labels[0] != "person" {
			t.Fatalf("person event: %+v", ev)
		}
	}
	vehicles, _, _ := conn.Events(ctx, EventQuery{Types: map[string]bool{"vehicle": true}, Limit: 100})
	if len(vehicles) != 5 || vehicles[0].Category != "vehicle" {
		t.Fatalf("vehicles: %+v", vehicles)
	}

	// Camera filter plus permission filter.
	only, _, _ := conn.Events(ctx, EventQuery{
		Cameras: map[string]bool{aperturesim.CamGarden: true, aperturesim.CamGarage: true},
		Allowed: func(id string) bool { return id != aperturesim.CamGarage },
		Limit:   100,
	})
	if len(only) == 0 {
		t.Fatal("expected Zimmer events")
	}
	for _, ev := range only {
		if ev.CameraID != aperturesim.CamGarden {
			t.Fatalf("leaked event of camera %s", ev.CameraID)
		}
	}

	// Paging with a small limit walks every event exactly once.
	seen := map[string]bool{}
	cursor := ""
	for page := 0; page < 20; page++ {
		rows, next, err := conn.Events(ctx, EventQuery{Limit: 7, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range rows {
			if seen[ev.ID] {
				t.Fatalf("event %s returned twice", ev.ID)
			}
			seen[ev.ID] = true
		}
		if next == "" {
			break
		}
		cursor = next
	}
	if len(seen) != 30 {
		t.Fatalf("paging saw %d of 30 events", len(seen))
	}

	if _, _, err := conn.Events(ctx, EventQuery{Cursor: "!!"}); err != ErrBadCursor {
		t.Fatalf("expected ErrBadCursor, got %v", err)
	}
}

func TestStillsAndEventCamera(t *testing.T) {
	conn, sim := newTestConn(t)
	ctx := context.Background()
	events, _, err := conn.Events(ctx, EventQuery{Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	ev := events[0]
	camID, err := conn.EventCamera(ctx, ev.ID)
	if err != nil || camID != ev.CameraID {
		t.Fatalf("EventCamera: %q %v", camID, err)
	}
	if sim.Hits("event") != 0 {
		t.Fatal("EventCamera should come from the listed events, not a lookup")
	}
	thumb, err := conn.Thumb(ctx, ev.ID)
	if err != nil || thumb.ContentType != "image/jpeg" || len(thumb.Body) == 0 {
		t.Fatalf("Thumb: %+v %v", thumb, err)
	}
	if _, err := conn.Snapshot(ctx, aperturesim.CamGarden); err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if _, err := conn.Snapshot(ctx, "../system/status"); err == nil {
		t.Fatal("a non-hex camera id must be refused before any upstream call")
	}
}

func TestFrameQuantiseCacheAndConcurrency(t *testing.T) {
	conn, sim := newTestConn(t)
	ctx := context.Background()
	at := sim.Origin() - 30*60_000

	// Requests inside one second share one extraction.
	for _, dt := range []int64{0, 120, 999} {
		if _, err := conn.Frame(ctx, aperturesim.CamGarden, at+dt); err != nil {
			t.Fatalf("Frame: %v", err)
		}
	}
	if sim.Hits("frame") != 1 {
		t.Fatalf("expected one upstream extraction, got %d", sim.Hits("frame"))
	}

	// Many distinct seconds at once never run more than two extractions.
	var wg sync.WaitGroup
	for i := 1; i <= 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _ = conn.Frame(ctx, aperturesim.CamGarden, at+int64(i)*1000)
		}(i)
	}
	wg.Wait()
	if got := sim.MaxConcurrentFrames(); got > 2 {
		t.Fatalf("ran %d concurrent extractions; Aperture allows 2", got)
	}
}

func TestOpenSegmentForwardsRange(t *testing.T) {
	conn, sim := newTestConn(t)
	ctx := context.Background()
	segs, err := conn.Segments(ctx, aperturesim.CamGarden, sim.Origin()-60_000, sim.Origin())
	if err != nil || len(segs) == 0 {
		t.Fatalf("Segments: %v", err)
	}
	resp, err := conn.OpenSegment(ctx, aperturesim.CamGarden, segs[0].ID, "bytes=0-9")
	if err != nil {
		t.Fatalf("OpenSegment: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusPartialContent || len(body) != 10 {
		t.Fatalf("expected 206 with 10 bytes, got %d / %d", resp.StatusCode, len(body))
	}
}
