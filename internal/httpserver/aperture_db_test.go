package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/TheOriUHD/homehub/internal/aperturesim"
	"github.com/TheOriUHD/homehub/internal/api"
	"github.com/TheOriUHD/homehub/internal/audit"
	"github.com/TheOriUHD/homehub/internal/auth"
	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/aperture"
	"github.com/TheOriUHD/homehub/internal/metrics"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/vault"
	"github.com/TheOriUHD/homehub/internal/ws"
)

// Recorded playback, detections and stills through the real router,
// session middleware, RBAC and the real Aperture driver against the sim.
// Database-backed: run with HOMEHUB_DATABASE_URL set.
func TestApertureMediaThroughTheRealRouter(t *testing.T) {
	pool := oidcDatabase(t)
	ctx := context.Background()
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
	manager.Register(aperture.Driver{})
	t.Cleanup(manager.Stop)
	apiSrv := api.NewServer(st, authSvc, engine, aud, set, nil, nil, vlt, manager, nil, nil, nil, nil, nil, nil, nil, t.TempDir(), logger)
	srv := httptest.NewServer(Handler(Deps{Logger: logger, Auth: authSvc, API: apiSrv, Settings: set}))
	t.Cleanup(srv.Close)
	e := &oidcEnv{t: t, pool: pool, st: st, set: set, vlt: vlt, auth: authSvc, srv: srv}

	sim := aperturesim.New()
	sim.SetRecordMode(aperturesim.CamDriveway, "never")
	simSrv := httptest.NewServer(sim)
	t.Cleanup(simSrv.Close)

	row, err := st.CreateIntegration(ctx, aperture.TypeID, "Aperture", map[string]any{"baseUrl": simSrv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := vlt.Seal(ctx, "integration:"+row.ID.String(), "apiKey", []byte(aperturesim.APIKey)); err != nil {
		t.Fatal(err)
	}
	manager.Apply(ctx, row.ID)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := manager.Connection(row.ID); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the Aperture connection never opened")
		}
		time.Sleep(50 * time.Millisecond)
	}

	resource := aperture.TypeID + "/" + row.ID.String()
	base := srv.URL + "/api/nvr/" + row.ID.String()
	zimmer := base + "/cameras/" + aperturesim.CamGarden
	grant := func(selectors ...string) *browser {
		u := e.user("")
		specs := []store.GrantSpec{}
		for _, sel := range selectors {
			specs = append(specs, store.GrantSpec{Selector: sel, Levels: []string{"view"}, Effect: "allow"})
		}
		if err := st.ReplaceUserGrants(ctx, u.ID, specs); err != nil {
			t.Fatal(err)
		}
		return e.signedIn(u)
	}
	all := grant(resource)
	onlyZimmer := grant(resource + "/camera/" + aperturesim.CamGarden)
	origin := sim.Origin()
	window := "?from=" + itoa(origin-90*60_000) + "&to=" + itoa(origin)

	// Signed out: nothing.
	anon := e.browser()
	if res, _ := anon.send(http.MethodGet, zimmer+"/hls"+window, ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous hls: %d", res.StatusCode)
	}

	// Coverage and segments, JSON.
	res, body := all.send(http.MethodGet, zimmer+"/coverage"+window, "")
	var cov api.ApertureCoverage
	if res.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &cov) != nil || len(cov.Ranges) != 2 {
		t.Fatalf("coverage: %d %s", res.StatusCode, body)
	}
	res, body = all.send(http.MethodGet, zimmer+"/segments"+window, "")
	var segs api.ApertureSegments
	if res.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &segs) != nil || len(segs.Segments) == 0 {
		t.Fatalf("segments: %d %s", res.StatusCode, body)
	}
	res, body = all.send(http.MethodGet, base+"/cameras/"+aperturesim.CamDriveway+"/coverage", "")
	if res.StatusCode != http.StatusOK || !strings.Contains(body, `"ranges":[]`) {
		t.Fatalf("live-only coverage: %d %s", res.StatusCode, body)
	}

	// The playlist points at HomeHub's own segment route.
	res, body = all.send(http.MethodGet, zimmer+"/hls"+window, "")
	segPath := "/api/nvr/" + row.ID.String() + "/cameras/" + aperturesim.CamGarden + "/seg/" + segs.Segments[0].Id + ".ts"
	if res.StatusCode != http.StatusOK || !strings.Contains(body, segPath) || res.Header.Get("Content-Type") != "application/vnd.apple.mpegurl" {
		t.Fatalf("hls: %d %s", res.StatusCode, body)
	}
	if strings.Count(body, "/seg/") != len(segs.Segments) {
		t.Fatal("playlist and segments disagree for the same window")
	}
	res, body = all.send(http.MethodGet, srv.URL+segPath, "", "Range", "bytes=0-9")
	if res.StatusCode != http.StatusPartialContent || len(body) != 10 || !strings.HasPrefix(res.Header.Get("Cache-Control"), "private") {
		t.Fatalf("segment: %d %q %q", res.StatusCode, body, res.Header.Get("Cache-Control"))
	}

	// A media token lets a player without headers read one camera.
	player := grant(resource + "/camera/" + aperturesim.CamGarden)
	res, body = player.send(http.MethodPost, zimmer+"/media-token", "")
	var mt struct{ Token string }
	if res.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &mt) != nil || mt.Token == "" {
		t.Fatalf("media token: %d %s", res.StatusCode, body)
	}
	if res, _ := player.send(http.MethodPost, base+"/cameras/"+aperturesim.CamDriveway+"/media-token", ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("media token for a camera not granted: %d", res.StatusCode)
	}
	res, body = anon.send(http.MethodGet, zimmer+"/hls"+window+"&mt="+mt.Token, "")
	if res.StatusCode != http.StatusOK || !strings.Contains(body, segPath+"?mt="+mt.Token) {
		t.Fatalf("hls with media token: %d %s", res.StatusCode, body)
	}
	if res, _ := anon.send(http.MethodGet, srv.URL+segPath+"?mt="+mt.Token, "", "Range", "bytes=0-9"); res.StatusCode != http.StatusPartialContent {
		t.Fatalf("segment with media token: %d", res.StatusCode)
	}
	if res, _ := anon.send(http.MethodGet, base+"/cameras/"+aperturesim.CamDriveway+"/snapshot.jpg?mt="+mt.Token, ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("media token on another camera: %d", res.StatusCode)
	}
	if res, _ := anon.send(http.MethodGet, srv.URL+"/api/auth/me?mt="+mt.Token, ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("media token outside the camera: %d", res.StatusCode)
	}
	if res, _ := anon.send(http.MethodPost, zimmer+"/media-token?mt="+mt.Token, ""); res.StatusCode == http.StatusOK {
		t.Fatal("a media token minted another")
	}
	_, _ = player.send(http.MethodPost, srv.URL+"/api/auth/logout", "")
	if res, _ := anon.send(http.MethodGet, zimmer+"/snapshot.jpg?mt="+mt.Token, ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("media token after sign-out: %d", res.StatusCode)
	}

	// Stills are re-marked private.
	for _, u := range []string{zimmer + "/snapshot.jpg", zimmer + "/frame.jpg?t=" + itoa(origin-30*60_000)} {
		res, _ = all.send(http.MethodGet, u, "")
		if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "image/jpeg" || !strings.HasPrefix(res.Header.Get("Cache-Control"), "private") {
			t.Fatalf("%s: %d %q", u, res.StatusCode, res.Header.Get("Cache-Control"))
		}
	}
	if res, _ = all.send(http.MethodGet, zimmer+"/frame.jpg", ""); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("frame without t: %d", res.StatusCode)
	}

	// Events: every camera for the full grant, only Zimmer for the other.
	res, body = all.send(http.MethodGet, base+"/events?types=person,vehicle&limit=50", "")
	var evs api.ApertureEvents
	if res.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &evs) != nil || len(evs.Events) != 10 {
		t.Fatalf("events: %d %s", res.StatusCode, body)
	}
	var foreignThumb string
	for _, ev := range evs.Events {
		if ev.Category != "person" && ev.Category != "vehicle" {
			t.Fatalf("filter leaked %+v", ev)
		}
		if ev.ThumbUrl != nil && ev.CameraId != aperturesim.CamGarden {
			foreignThumb = *ev.ThumbUrl
		}
	}
	res, body = onlyZimmer.send(http.MethodGet, base+"/events?limit=50", "")
	if err := json.Unmarshal([]byte(body), &evs); res.StatusCode != http.StatusOK || err != nil || len(evs.Events) == 0 {
		t.Fatalf("scoped events: %d %s", res.StatusCode, body)
	}
	for _, ev := range evs.Events {
		if ev.CameraId != aperturesim.CamGarden {
			t.Fatalf("a hidden camera's event leaked: %+v", ev)
		}
		if ev.ThumbUrl != nil {
			res, _ = onlyZimmer.send(http.MethodGet, srv.URL+*ev.ThumbUrl, "")
			if res.StatusCode != http.StatusOK || !strings.HasPrefix(res.Header.Get("Cache-Control"), "private") {
				t.Fatalf("own thumb: %d", res.StatusCode)
			}
		}
	}
	if foreignThumb == "" {
		t.Fatal("expected a thumbnail of another camera")
	}
	if res, _ = onlyZimmer.send(http.MethodGet, srv.URL+foreignThumb, ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("hidden camera's thumb: %d", res.StatusCode)
	}
	if res, _ = onlyZimmer.send(http.MethodGet, base+"/cameras/"+aperturesim.CamGarage+"/snapshot.jpg", ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("hidden camera's snapshot: %d", res.StatusCode)
	}
	if res, _ = all.send(http.MethodGet, base+"/cameras/..%2Fsystem/snapshot.jpg", ""); res.StatusCode != http.StatusNotFound {
		t.Fatalf("non-id camera: %d", res.StatusCode)
	}

	// A missing scope is a 403 that names it, on JSON and raw routes alike.
	sim.DenyScope("media:read")
	sim.DenyScope("coverage:read")
	res, body = all.send(http.MethodGet, zimmer+"/hls?from=1&to=2", "")
	if res.StatusCode != http.StatusForbidden || !strings.Contains(body, `"aperture_scope"`) || !strings.Contains(body, "media:read") {
		t.Fatalf("hls without media:read: %d %s", res.StatusCode, body)
	}
	res, body = all.send(http.MethodGet, zimmer+"/coverage?from=1&to=2", "")
	if res.StatusCode != http.StatusForbidden || !strings.Contains(body, "coverage:read") {
		t.Fatalf("coverage without coverage:read: %d %s", res.StatusCode, body)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
