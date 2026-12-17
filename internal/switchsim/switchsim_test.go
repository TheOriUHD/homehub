package switchsim

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/switchui"
)

// The real driver reads the sim: connected, the six ports the Network app
// draws (four copper, two SFP+) with the router on SFP+ port 5 as the
// uplink, clients with makers, and only the office cable's minor errors as
// a problem.
func TestDriverReadsSim(t *testing.T) {
	srv := httptest.NewServer(New().Handler())
	defer srv.Close()
	cfg := map[string]any{"baseUrl": srv.URL}
	if r := (switchui.Driver{}).Test(context.Background(), cfg, map[string]string{"apiKey": Key}); !r.OK {
		t.Fatalf("test = %+v", r)
	}
	inst := integration.Instance{ID: uuid.New(), Type: switchui.TypeID, Name: "Core switch", Config: cfg}
	c, err := switchui.Driver{}.Open(context.Background(), inst, integration.Deps{
		Secret: func(context.Context, string) (string, error) { return Key, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if h := c.Health(ctx); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
	conn := c.(*switchui.Conn)
	o := conn.Overview()
	if len(o.Ports) != 6 || o.UplinkPort == nil || *o.UplinkPort != 5 {
		t.Fatalf("ports = %d, uplink = %v", len(o.Ports), o.UplinkPort)
	}
	for i, p := range o.Ports {
		media := "rj45"
		if i >= 4 {
			media = "sfp"
		}
		if p["number"] != i+1 || p["media"] != media || p["up"] != true {
			t.Errorf("port %d = %v", i+1, p)
		}
	}
	if o.Status["model"] != Model {
		t.Errorf("model = %v", o.Status["model"])
	}
	if o.Lldp == nil || o.Vlans == nil || o.Stp == nil || o.Fan == nil || o.Health == nil || o.Optics == nil {
		t.Fatalf("missing parts: %+v", o)
	}
	cl := conn.Clients()
	if len(cl.Devices) < 30 {
		t.Fatalf("clients = %d", len(cl.Devices))
	}
	problems, ready := conn.Problems(time.Now())
	if !ready {
		t.Fatal("problems not ready")
	}
	if len(problems) != 1 || problems[0].Severity != "info" || problems[0].Port != 4 {
		t.Errorf("problems = %+v", problems)
	}
	samples, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	oldest := time.Now()
	for _, s := range samples {
		if s.TS.Before(oldest) {
			oldest = s.TS
		}
	}
	if time.Since(oldest) < 23*time.Hour {
		t.Errorf("history reaches back only to %v", oldest)
	}
}

func TestTrafficMovesAndAgrees(t *testing.T) {
	s := New()
	now := time.Now().Unix()
	a, _ := s.rate(2, now, false)
	b, _ := s.rate(2, now+600, false)
	if a == b || a <= 0 {
		t.Fatalf("rates %v, %v", a, b)
	}
	if r, x := s.rate(4, now, true); r <= 0 || x <= 0 {
		t.Fatal("the uplink carries no traffic")
	}
	h := s.history("coarse", 0, now)
	if n := len(h["samples"].([]map[string]any)); n < 1430 {
		t.Fatalf("coarse samples = %d", n)
	}
	if n := len(s.history("fine", now-60, now)["samples"].([]map[string]any)); n < 11 || n > 13 {
		t.Fatalf("fine samples since a minute = %d", n)
	}
	if s.Answer("switchui.ctl.alias", map[string]any{"mac": "x", "name": "y"}, time.Now()) != nil {
		t.Fatal("a write was answered")
	}
}
