package pocketid

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream/upstreamtest"
)

func serve(t *testing.T) (id, gate *upstreamtest.Server) {
	t.Helper()
	id = upstreamtest.Serve(t, map[string]upstreamtest.Reply{"/healthz": {Code: 204}})
	gate = upstreamtest.Serve(t, map[string]upstreamtest.Reply{"/api/healthz": {Body: `{"message":"Healthy","status":200}`}})
	return id, gate
}

func conn(t *testing.T, cfg map[string]any) *Conn {
	t.Helper()
	d, err := Driver{}.Open(context.Background(), integration.Instance{ID: uuid.New(), Type: TypeID, Config: cfg}, integration.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	return d.(*Conn)
}

func TestBothUp(t *testing.T) {
	id, gate := serve(t)
	c := conn(t, map[string]any{"address": id.URL, "gateAddress": gate.URL})
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
	samples, err := c.Collect(context.Background())
	if err != nil || len(samples) != 2 || samples[0].Value != 1 || samples[1].Value != 1 {
		t.Fatalf("samples = %+v, %v", samples, err)
	}
}

func TestGateIsOptional(t *testing.T) {
	id, _ := serve(t)
	c := conn(t, map[string]any{"address": id.URL})
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
	if o, _ := c.Overview(context.Background()); o.Gate != nil {
		t.Fatal("no gate configured")
	}
}

func TestDegradedGateDown(t *testing.T) {
	id, gate := serve(t)
	c := conn(t, map[string]any{"address": id.URL, "gateAddress": gate.URL})
	gate.Set("/api/healthz", upstreamtest.Reply{Code: 502})
	h := c.Health(context.Background())
	if h.Status != integration.StatusDegraded || !strings.Contains(h.Message, "gate") {
		t.Fatalf("health = %+v", h)
	}
	o, err := c.Overview(context.Background())
	if err != nil || !o.PocketID || *o.Gate {
		t.Fatalf("overview = %+v, %v", o, err)
	}
	r := Driver{}.Test(context.Background(), map[string]any{"address": id.URL, "gateAddress": gate.URL}, nil)
	if r.OK || !strings.Contains(r.Message, "gate") {
		t.Fatalf("test = %+v", r)
	}
}

func TestUnreachableWhenPocketIDIsDown(t *testing.T) {
	id, gate := serve(t)
	c := conn(t, map[string]any{"address": id.URL, "gateAddress": gate.URL})
	id.Set("/healthz", upstreamtest.Reply{Code: 500})
	if h := c.Health(context.Background()); h.Status != integration.StatusUnreachable {
		t.Fatalf("health = %+v", h)
	}
}
