package mcsim

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/TheOriUHD/homehub/internal/integrations/minecraft"
)

// TestCompanionProtocol plays HomeHub's side of the agent socket: the
// companion pairs with the code, streams backfill/players/status, answers a
// ping, a command and a player-detail request, then comes back with hello
// and its token after the socket drops.
func TestCompanionProtocol(t *testing.T) {
	network := DemoNetwork()
	survival := network[2]
	got := make(chan minecraft.Frame, 64)
	conns := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		conns++
		ctx := r.Context()
		readF := func() minecraft.Frame {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				return minecraft.Frame{}
			}
			f, _ := minecraft.Decode(raw)
			return *f
		}
		write := func(f minecraft.Frame) {
			raw, _ := json.Marshal(f)
			_ = conn.Write(ctx, websocket.MessageText, raw)
		}
		first := readF()
		got <- first
		if first.Type == minecraft.FramePair {
			write(minecraft.Frame{Type: minecraft.FramePaired, Token: "mcs1.x.secret"})
		} else {
			write(minecraft.Frame{Type: minecraft.FrameWelcome})
		}
		for i := 0; i < 3; i++ {
			got <- readF()
		}
		if conns > 1 {
			return
		}
		write(minecraft.Frame{Type: minecraft.FramePing})
		write(minecraft.Frame{Type: minecraft.FrameCmd, ID: 7, Command: "list"})
		write(minecraft.Frame{Type: minecraft.FramePlayerDetail, ID: 3, UUID: OfflineUUID("Kestrel_42")})
		for i := 0; i < 3; i++ {
			f := readF()
			if f.Type == minecraft.FrameConsole || f.Type == minecraft.FrameStatus || f.Type == minecraft.FramePlayers {
				i-- // live traffic interleaves; wait for the answers
				continue
			}
			got <- f
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := NewCompanion(survival, nil)
	go c.Run(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), func(context.Context) (string, error) { return "123456", nil })

	next := func() minecraft.Frame {
		select {
		case f := <-got:
			return f
		case <-ctx.Done():
			t.Fatal("timed out")
		}
		return minecraft.Frame{}
	}
	if f := next(); f.Type != minecraft.FramePair || f.Code != "123456" || f.ServerName != "survival" || f.Loader != "paper" {
		t.Fatalf("first frame %+v", f)
	}
	if f := next(); f.Type != minecraft.FrameBackfill || len(f.Lines) < 10 {
		t.Fatalf("backfill %+v", f.Type)
	}
	if f := next(); f.Type != minecraft.FramePlayers || len(f.Players) != 5 || f.Players[0].X == nil {
		t.Fatalf("players %+v", f)
	}
	if f := next(); f.Type != minecraft.FrameStatus || f.Status.TPS < 19.8 || f.Status.TPS > 20 || f.Status.PlayersOnline != 5 {
		t.Fatalf("status %+v", f.Status)
	}
	answers := map[string]minecraft.Frame{}
	for i := 0; i < 3; i++ {
		f := next()
		answers[f.Type] = f
	}
	if _, ok := answers[minecraft.FramePong]; !ok {
		t.Error("no pong")
	}
	if f := answers[minecraft.FrameCmdResult]; f.ID != 7 || !f.OK || !strings.Contains(f.Message, "Kestrel_42") {
		t.Errorf("cmd result %+v", f)
	}
	var detail map[string]any
	if f := answers[minecraft.FramePlayerDetailResult]; f.ID != 3 || !f.OK || json.Unmarshal(f.Detail, &detail) != nil || detail["name"] != "Kestrel_42" {
		t.Errorf("player detail %+v", f)
	}
	if c.Token() != "mcs1.x.secret" {
		t.Fatalf("token %q", c.Token())
	}
	// The server dropped the socket: the companion returns with its token.
	if f := next(); f.Type != minecraft.FrameHello || f.Token != "mcs1.x.secret" {
		t.Fatalf("reconnect %+v", f)
	}
}

func TestProxyStatus(t *testing.T) {
	proxy := DemoNetwork()[0]
	c := NewCompanion(proxy, nil)
	st := c.status(time.Now())
	if st.TPS != 0 || len(st.Downstream) != 2 || st.PlayersOnline != 7 {
		t.Fatalf("proxy status %+v", st)
	}
	if c.detail(OfflineUUID("pixelfuchs")) != nil {
		t.Fatal("a proxy has no player detail")
	}
}
