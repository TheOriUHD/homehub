package cloudflared

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream/upstreamtest"
)

const scrape = `# HELP build_info Build and version information
# TYPE build_info gauge
build_info{goversion="go1.27.3",revision="2026-10-29-12:12 UTC",type="",version="2026.10.6"} 1
# TYPE cloudflared_tunnel_ha_connections gauge
cloudflared_tunnel_ha_connections 4
cloudflared_tunnel_request_errors 84
cloudflared_tunnel_total_requests 7501
go_goroutines 90
`

func serve(t *testing.T) *upstreamtest.Server {
	t.Helper()
	return upstreamtest.Serve(t, map[string]upstreamtest.Reply{
		"/ready":   {Body: `{"status":200,"readyConnections":4,"connectorId":"a2687d76-7cff-45c2-9a74-28f740f68db8"}`},
		"/metrics": {Body: scrape},
	})
}

func conn(t *testing.T, srv *upstreamtest.Server) *Conn {
	t.Helper()
	d, err := Driver{}.Open(context.Background(), integration.Instance{ID: uuid.New(), Type: TypeID, Config: map[string]any{"address": srv.URL}}, integration.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	return d.(*Conn)
}

func TestOverview(t *testing.T) {
	c := conn(t, serve(t))
	o, err := c.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if o.Connections != 4 || o.Version != "2026.10.6" || o.Requests != 7501 || o.Errors != 84 || !o.Ready {
		t.Fatalf("overview = %+v", o)
	}
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
}

// /ready answers 503 at zero connections, with a body worth reading.
func TestDegradedAtZeroConnections(t *testing.T) {
	srv := serve(t)
	srv.Set("/ready", upstreamtest.Reply{Code: 503, Body: `{"status":503,"readyConnections":0,"connectorId":"x"}`})
	h := conn(t, srv).Health(context.Background())
	if h.Status != integration.StatusDegraded {
		t.Fatalf("health = %+v", h)
	}
	if r := (Driver{}).Test(context.Background(), map[string]any{"address": srv.URL}, nil); r.OK {
		t.Fatalf("test = %+v", r)
	}
}

func TestRequestRate(t *testing.T) {
	c := conn(t, serve(t))
	first, err := c.Collect(context.Background())
	if err != nil || len(first) != 2 {
		t.Fatalf("no rate from one reading: %+v, %v", first, err)
	}
	c.lastReqs, c.lastAt = 7401, time.Now().Add(-time.Minute)
	second, _ := c.Collect(context.Background())
	if len(second) != 3 || second[2].Value < 99 || second[2].Value > 101 {
		t.Fatalf("rate = %+v", second)
	}
	// A restart resets the counter; that must not read as a huge negative rate.
	c.lastReqs, c.lastAt = 999999, time.Now().Add(-time.Minute)
	if third, _ := c.Collect(context.Background()); len(third) != 2 {
		t.Fatalf("after restart = %+v", third)
	}
}

func TestWrongAddressIsSpecific(t *testing.T) {
	srv := upstreamtest.Serve(t, map[string]upstreamtest.Reply{"/ready": {Body: "<html>hello</html>"}})
	r := Driver{}.Test(context.Background(), map[string]any{"address": srv.URL}, nil)
	if r.OK || !strings.Contains(r.Message, "metrics") {
		t.Fatalf("test = %+v", r)
	}
}
