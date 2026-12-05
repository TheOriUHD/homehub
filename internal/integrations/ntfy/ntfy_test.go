package ntfy

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream/upstreamtest"
)

func serve(t *testing.T, health string) *upstreamtest.Server {
	t.Helper()
	return upstreamtest.Serve(t, map[string]upstreamtest.Reply{
		"/v1/health": {Body: health},
		"/v1/stats":  {Body: `{"messages":42,"messages_rate":0.5}`},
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

func TestHealthy(t *testing.T) {
	srv := serve(t, `{"healthy":true,"role":"active"}`)
	c := conn(t, srv)
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
	samples, err := c.Collect(context.Background())
	if err != nil || samples[0].Value != 42 || samples[1].Value != 30 {
		t.Fatalf("samples = %+v, %v", samples, err)
	}
	r := Driver{}.Test(context.Background(), map[string]any{"address": srv.URL}, nil)
	if !r.OK || !strings.Contains(r.Message, "42") {
		t.Fatalf("test = %+v", r)
	}
}

func TestDegraded(t *testing.T) {
	srv := serve(t, `{"healthy":false}`)
	if h := conn(t, srv).Health(context.Background()); h.Status != integration.StatusDegraded {
		t.Fatalf("health = %+v", h)
	}
	if r := (Driver{}).Test(context.Background(), map[string]any{"address": srv.URL}, nil); r.OK {
		t.Fatalf("test = %+v", r)
	}
}

func TestUnreachable(t *testing.T) {
	srv := serve(t, `{"healthy":true}`)
	c := conn(t, srv)
	srv.Close()
	if h := c.Health(context.Background()); h.Status != integration.StatusUnreachable {
		t.Fatalf("health = %+v", h)
	}
}
