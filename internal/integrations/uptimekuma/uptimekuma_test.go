package uptimekuma

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream/upstreamtest"
)

const page = `{"config":{"slug":"lab","title":"Lab"},"incidents":[],"publicGroupList":[
	{"id":1,"name":"Cluster","weight":1,"monitorList":[{"id":2,"name":"node one","sendUrl":0,"type":"http"},{"id":3,"name":"node two","sendUrl":0,"type":"port"}]},
	{"id":2,"name":"Network","weight":2,"monitorList":[{"id":7,"name":"DNS","sendUrl":0,"type":"dns"}]}]}`

func beats(nodeTwo string) string {
	return `{"heartbeatList":{
		"2":[{"status":1,"time":"2026-11-01 11:09:37.960","msg":"","ping":8},{"status":1,"time":"2026-11-01 11:10:37.960","msg":"","ping":11}],
		"3":[{"status":1,"time":"2026-11-01 11:09:37.960","msg":"","ping":4},{"status":` + nodeTwo + `,"time":"2026-11-01 11:10:37.960","msg":"","ping":null}]},
		"uptimeList":{"2_24":1,"3_24":0.9931}}`
}

func serve(t *testing.T, nodeTwo string) *upstreamtest.Server {
	t.Helper()
	return upstreamtest.Serve(t, map[string]upstreamtest.Reply{
		"/api/status-page/lab":           {Body: page},
		"/api/status-page/heartbeat/lab": {Body: beats(nodeTwo)},
	})
}

func conn(t *testing.T, srv *upstreamtest.Server) *Conn {
	t.Helper()
	d, err := Driver{}.Open(context.Background(),
		integration.Instance{ID: uuid.New(), Type: TypeID, Config: map[string]any{"address": srv.URL, "slug": "lab"}}, integration.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	return d.(*Conn)
}

func TestOverview(t *testing.T) {
	c := conn(t, serve(t, "1"))
	o, err := c.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Groups) != 2 || o.Groups[0].Name != "Cluster" {
		t.Fatalf("groups = %+v", o.Groups)
	}
	first := o.Groups[0].Monitors[0]
	if first.Status != StatusUp || *first.PingMs != 11 || *first.Uptime24h != 1 || len(first.Beats) != 2 {
		t.Fatalf("monitor = %+v", first)
	}
	// A monitor without heartbeats is unknown, not down.
	if dns := o.Groups[1].Monitors[0]; dns.Status != StatusUnknown {
		t.Fatalf("dns = %+v", dns)
	}
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
	samples, err := c.Collect(context.Background())
	if err != nil || samples[0].Value != 2 || samples[1].Value != 3 {
		t.Fatalf("samples = %+v, %v", samples, err)
	}
}

func TestDegradedWhenDown(t *testing.T) {
	h := conn(t, serve(t, "0")).Health(context.Background())
	if h.Status != integration.StatusDegraded || !strings.Contains(h.Message, "node two") {
		t.Fatalf("health = %+v", h)
	}
}

func TestMaintenanceAndPendingAreNotDown(t *testing.T) {
	for _, status := range []string{"2", "3"} {
		if h := conn(t, serve(t, status)).Health(context.Background()); h.Status != integration.StatusConnected {
			t.Fatalf("status %s: health = %+v", status, h)
		}
	}
}

func TestWrongSlugIsNamed(t *testing.T) {
	srv := serve(t, "1")
	r := Driver{}.Test(context.Background(), map[string]any{"address": srv.URL, "slug": "nope"}, nil)
	if r.OK || !strings.Contains(r.Message, "nope") {
		t.Fatalf("test = %+v", r)
	}
	r = Driver{}.Test(context.Background(), map[string]any{"address": srv.URL, "slug": "lab"}, nil)
	if !r.OK || !strings.Contains(r.Message, "2 of 3") {
		t.Fatalf("test = %+v", r)
	}
}
