package moonrakersim

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// static objects never change, so the per-second deltas leave them out.
var static = map[string]bool{
	"configfile": true, "mcu": true, "mcu EBBCan": true, "webhooks": true,
	"bed_mesh": true, "quad_gantry_level": true, "exclude_object": true,
	"firmware_retraction": true, "neopixel caselight": true, "output_pin beeper": true,
	"fan": true, "controller_fan electronics": true,
}

type rpcRequest struct {
	ID     *int64          `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// websocket speaks Moonraker's JSON-RPC 2.0: printer.objects.subscribe
// answers with the current state of the named objects, after which
// notify_status_update deltas arrive every second, plus the occasional
// notify_gcode_response console line.
func (s *Sim) websocket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	var writeMu sync.Mutex
	send := func(v any) error {
		raw, _ := json.Marshal(v)
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, c := context.WithTimeout(ctx, 10*time.Second)
		defer c()
		return conn.Write(wctx, websocket.MessageText, raw)
	}

	var subMu sync.Mutex
	subscribed := map[string]bool{}

	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		lastLayer := 0
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				subMu.Lock()
				want := len(subscribed) > 0
				names := make(map[string]bool, len(subscribed))
				for k := range subscribed {
					names[k] = true
				}
				subMu.Unlock()
				if !want {
					continue
				}
				all := s.state(now)
				delta := map[string]any{}
				for _, name := range sortedKeys(all) {
					if names[name] && !static[name] {
						delta[name] = all[name]
					}
				}
				if err := send(map[string]any{"jsonrpc": "2.0", "method": "notify_status_update",
					"params": []any{delta, s.eventtime(now)}}); err != nil {
					cancel()
					return
				}
				if line := s.consoleLine(now, &lastLayer); line != "" {
					_ = send(map[string]any{"jsonrpc": "2.0", "method": "notify_gcode_response", "params": []string{line}})
				}
			}
		}
	}()

	for {
		_, raw, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var req rpcRequest
		if json.Unmarshal(raw, &req) != nil || req.ID == nil {
			continue
		}
		reply := map[string]any{"jsonrpc": "2.0", "id": *req.ID}
		switch req.Method {
		case "printer.objects.subscribe", "printer.objects.query":
			var p struct {
				Objects map[string]json.RawMessage `json:"objects"`
			}
			_ = json.Unmarshal(req.Params, &p)
			now := time.Now()
			all := s.state(now)
			status := map[string]any{}
			subMu.Lock()
			for name := range p.Objects {
				if v, ok := all[name]; ok {
					status[name] = v
					if req.Method == "printer.objects.subscribe" {
						subscribed[name] = true
					}
				}
			}
			subMu.Unlock()
			reply["result"] = map[string]any{"eventtime": s.eventtime(now), "status": status}
		case "server.connection.identify":
			reply["result"] = map[string]any{"connection_id": 1730421}
		case "printer.objects.list":
			reply["result"] = map[string]any{"objects": objects}
		default:
			reply["error"] = map[string]any{"code": -32601, "message": "Method not found"}
		}
		if send(reply) != nil {
			return
		}
	}
}

// consoleLine is what Klipper would echo now: a layer change, or now and
// then a status line from a macro.
func (s *Sim) consoleLine(t time.Time, lastLayer *int) string {
	st := s.state(t)
	info, _ := st["print_stats"]["info"].(map[string]any)
	layer, _ := info["current_layer"].(int)
	if layer != *lastLayer {
		first := *lastLayer == 0
		*lastLayer = layer
		if !first {
			return fmt.Sprintf("// Layer %d of %d", layer, totalLayers)
		}
	}
	sec := int(t.Sub(s.start).Seconds())
	switch {
	case sec > 0 && sec%45 == 0:
		return fmt.Sprintf("// chamber %.1fC, nevermore 80%%", st["temperature_sensor chamber"]["temperature"])
	case sec > 0 && sec%73 == 0:
		return "// pressure_advance: 0.035000  pressure_advance_smooth_time: 0.040000"
	}
	return ""
}
