package forgejo

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream/upstreamtest"
)

func repo(name string, mirror bool, interval string, updated time.Time) string {
	m := "false"
	if mirror {
		m = "true"
	}
	return `{"name":"` + name + `","full_name":"ori/` + name + `","owner":{"login":"ori"},"mirror":` + m + `,"default_branch":"main","size":2048,` +
		`"updated_at":"2026-10-30T10:00:00Z","mirror_updated":"` + updated.Format(time.RFC3339) + `","mirror_interval":"` + interval + `","private":true}`
}

func serve(t *testing.T, repos ...string) *upstreamtest.Server {
	t.Helper()
	return upstreamtest.Serve(t, map[string]upstreamtest.Reply{
		"/api/healthz":    {Body: `{"status":"pass"}`},
		"/api/v1/version": {Body: `{"version":"13.0.1+gitea-1.22.0"}`},
		"/api/v1/repos/search?limit=50&page=1&sort=updated&order=desc": {Body: `{"ok":true,"data":[` + strings.Join(repos, ",") + `]}`},
		"/api/v1/repos/search?limit=50&page=2&sort=updated&order=desc": {Body: `{"ok":true,"data":[]}`},
		"/api/v1/repos/search?limit=1&page=1&sort=updated&order=desc":  {Body: `{"ok":true,"data":[]}`},
	})
}

func conn(t *testing.T, srv *upstreamtest.Server) *Conn {
	t.Helper()
	d, err := Driver{}.Open(context.Background(),
		integration.Instance{ID: uuid.New(), Type: TypeID, Config: map[string]any{"address": srv.URL}},
		integration.Deps{Secret: func(context.Context, string) (string, error) { return "tok", nil }})
	if err != nil {
		t.Fatal(err)
	}
	return d.(*Conn)
}

func TestOverviewAndFreshMirror(t *testing.T) {
	srv := serve(t, repo("homehub", false, "", time.Time{}), repo("upstream", true, "8h0m0s", time.Now().Add(-time.Hour)))
	c := conn(t, srv)
	o, err := c.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if srv.Seen.Get("Authorization") != "token tok" {
		t.Error("token header missing")
	}
	if len(o.Repositories) != 2 || o.Mirrors != 1 || o.Repositories[0].SizeBytes != 2048*1024 {
		t.Fatalf("overview = %+v", o)
	}
	if o.Repositories[0].MirroredAt != nil {
		t.Error("a zero mirror time is no mirror time")
	}
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
}

func TestDegradedStaleMirror(t *testing.T) {
	srv := serve(t, repo("upstream", true, "8h0m0s", time.Now().Add(-25*time.Hour)))
	h := conn(t, srv).Health(context.Background())
	if h.Status != integration.StatusDegraded || !strings.Contains(h.Message, "ori/upstream") {
		t.Fatalf("health = %+v", h)
	}
}

func TestOnDemandMirrorIsNeverStale(t *testing.T) {
	r := repoRow{Mirror: true, MirrorInterval: "0s"}
	long := time.Now().Add(-1000 * time.Hour)
	r.MirrorUpdated = &long
	if mirrorStale(r, time.Now()) {
		t.Fatal("interval 0 means on demand")
	}
}

func TestHealthNeedsNoTokenButTestDoes(t *testing.T) {
	srv := serve(t)
	srv.Set("/api/v1/version", upstreamtest.Reply{Code: 403, Body: `{"message":"Only signed in user is allowed to call APIs."}`})
	c := conn(t, srv)
	h := c.Health(context.Background())
	if h.Status != integration.StatusDegraded {
		t.Fatalf("a refused token is reachable with a problem: %+v", h)
	}
	r := Driver{}.Test(context.Background(), map[string]any{"address": srv.URL}, map[string]string{"token": "x"})
	if r.OK || !strings.Contains(r.Message, "read:repository") {
		t.Fatalf("test = %+v", r)
	}
	srv.Set("/api/healthz", upstreamtest.Reply{Code: 503})
	if h := c.Health(context.Background()); h.Status != integration.StatusUnreachable {
		t.Fatalf("health = %+v", h)
	}
}
