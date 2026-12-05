package grafana

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream/upstreamtest"
)

const search = `[
	{"uid":"b","title":"Nodes","url":"/d/b/nodes","folderTitle":"Infra","type":"dash-db"},
	{"uid":"a","title":"Caddy","url":"/d/a/caddy","folderTitle":"Infra","type":"dash-db"},
	{"uid":"c","title":"Home","url":"/d/c/home","type":"dash-db"}]`

func serve(t *testing.T) *upstreamtest.Server {
	t.Helper()
	return upstreamtest.Serve(t, map[string]upstreamtest.Reply{
		"/api/health":                         {Body: `{"database":"ok","version":"13.3.0","commit":"abc"}`},
		"/api/search?type=dash-db&limit=5000": {Body: search},
		"/api/datasources":                    {Code: 403, Body: `{"message":"Permissions needed: datasources:read"}`},
	})
}

func conn(t *testing.T, srv *upstreamtest.Server) *Conn {
	t.Helper()
	d, err := Driver{}.Open(context.Background(),
		integration.Instance{ID: uuid.New(), Type: TypeID, Config: map[string]any{"address": srv.URL}},
		integration.Deps{Secret: func(context.Context, string) (string, error) { return "glsa_x", nil }})
	if err != nil {
		t.Fatal(err)
	}
	return d.(*Conn)
}

func TestViewerTokenLeavesDataSourcesOut(t *testing.T) {
	srv := serve(t)
	c := conn(t, srv)
	o, err := c.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if srv.Seen.Get("Authorization") != "Bearer glsa_x" {
		t.Error("token header missing")
	}
	if o.DataSources != nil {
		t.Fatalf("data sources = %+v", o.DataSources)
	}
	if o.Dashboards[0].Folder != "" || o.Dashboards[1].Title != "Caddy" {
		t.Fatalf("dashboards = %+v", o.Dashboards)
	}
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
}

func TestDataSourcesWhenAllowed(t *testing.T) {
	srv := serve(t)
	srv.Set("/api/datasources", upstreamtest.Reply{Body: `[{"name":"Prometheus","type":"prometheus","isDefault":true,"url":"http://secret"}]`})
	o, err := conn(t, srv).Overview(context.Background())
	if err != nil || len(o.DataSources) != 1 || !o.DataSources[0].Default {
		t.Fatalf("overview = %+v, %v", o, err)
	}
}

func TestDegradedDatabase(t *testing.T) {
	srv := serve(t)
	srv.Set("/api/health", upstreamtest.Reply{Body: `{"database":"failing","version":"13.3.0"}`})
	if h := conn(t, srv).Health(context.Background()); h.Status != integration.StatusDegraded {
		t.Fatalf("health = %+v", h)
	}
	srv.Set("/api/health", upstreamtest.Reply{Code: 503, Body: `{"database":"failing"}`})
	if h := conn(t, srv).Health(context.Background()); h.Status != integration.StatusDegraded {
		t.Fatalf("health = %+v", h)
	}
}

func TestBadTokenIsSpecific(t *testing.T) {
	srv := serve(t)
	srv.Set("/api/search?type=dash-db&limit=5000", upstreamtest.Reply{Code: 401, Body: `{"message":"Invalid API key"}`})
	r := Driver{}.Test(context.Background(), map[string]any{"address": srv.URL}, map[string]string{"token": "x"})
	if r.OK || !strings.Contains(r.Message, "token") {
		t.Fatalf("test = %+v", r)
	}
}

func TestUnreachable(t *testing.T) {
	srv := serve(t)
	c := conn(t, srv)
	srv.Close()
	if h := c.Health(context.Background()); h.Status != integration.StatusUnreachable {
		t.Fatalf("health = %+v", h)
	}
}
