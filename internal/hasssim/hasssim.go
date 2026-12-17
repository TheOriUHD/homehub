// Package hasssim is an in-memory Home Assistant that speaks the native
// WebSocket API (/api/websocket) the homeassistant driver uses: the auth
// handshake, get_config and get_states, event subscriptions with pushed
// state_changed events, the area/device/entity registries, Lovelace
// dashboards, recorder history and statistics, and call_service with real
// effects on the simulated home. It is invented content for the demo and for
// tests, served on loopback only.
package hasssim

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const (
	// Token is the long-lived access token the simulator accepts.
	Token = "homehub-demo-ha-token"
	// Version is the Home Assistant version it reports.
	Version = "2026.12.1"
	// LocationName is the home's name.
	LocationName = "Maple Lane"
)

// Server is the simulated Home Assistant. Create with New; safe for
// concurrent use.
type Server struct {
	mu       sync.Mutex
	order    []string
	entities map[string]*entity
	devices  []device
	clients  map[*client]bool
	ctxSeq   uint64
	track    int
}

// New builds the home as it stands now.
func New() *Server {
	s := &Server{entities: map[string]*entity{}, clients: map[*client]bool{}}
	s.seed(time.Now())
	return s
}

// Run moves the clock-driven sensors every interval until ctx ends, pushing
// a state_changed for every entity whose state moved.
func (s *Server) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			s.Tick(now)
		}
	}
}

// Tick re-derives the clock-driven state at now.
func (s *Server) Tick(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range s.order {
		e := s.entities[id]
		old := e.snapshot()
		switch {
		case e.live != nil:
			if st := e.live(now); st != e.state {
				e.state = st
				e.changed, e.updated = now.UTC(), now.UTC()
			} else {
				continue
			}
		case strings.HasPrefix(id, "climate."):
			cur := round(roomTemp(strings.TrimPrefix(id, "climate."), now), 1)
			if cur == e.attrs["current_temperature"] {
				continue
			}
			e.attrs["current_temperature"] = cur
			climateAction(e)
			e.updated = now.UTC()
		case id == "weather.home":
			temp := round(roomTemp("garden", now), 1)
			if temp == e.attrs["temperature"] {
				continue
			}
			e.attrs["temperature"] = temp
			e.attrs["humidity"] = round(roomHumidity("garden", now), 0)
			e.updated = now.UTC()
		case id == "vacuum.robot":
			if !s.vacuumStep(e, now) {
				continue
			}
		default:
			continue
		}
		s.broadcastLocked(id, old, e.snapshot())
	}
}

// vacuumStep finishes a cleaning run: cleaning → returning → docked.
func (s *Server) vacuumStep(e *entity, now time.Time) bool {
	since := now.Sub(e.changed)
	switch {
	case e.state == "cleaning" && since > 3*time.Minute:
		e.state = "returning"
	case e.state == "returning" && since > 30*time.Second:
		e.state = "docked"
		e.attrs["battery_level"] = 94
	default:
		return false
	}
	e.changed, e.updated = now.UTC(), now.UTC()
	return true
}

// ServeHTTP serves the WebSocket API; everything else is a 404.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/websocket":
		s.serveSocket(w, r)
	case "/api/":
		if r.Header.Get("Authorization") != "Bearer "+Token {
			http.Error(w, "401: Unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":"API running."}`))
	default:
		http.NotFound(w, r)
	}
}

// ---- WebSocket protocol ------------------------------------------------------

type client struct {
	conn *websocket.Conn
	out  chan []byte // frames in order; the writer goroutine drains it
	gone chan struct{}
	// subs maps a subscription id to its event type ("" = every event).
	subs map[int64]string
}

// enqueue queues one frame. A client that stops reading is dropped rather
// than allowed to stall the home.
func (c *client) enqueue(v any) bool {
	raw, err := json.Marshal(v)
	if err != nil {
		return false
	}
	select {
	case c.out <- raw:
		return true
	case <-c.gone:
		return false
	default:
		go c.conn.Close(websocket.StatusPolicyViolation, "too slow")
		return false
	}
}

func (c *client) writer(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.gone:
			return
		case raw := <-c.out:
			wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := c.conn.Write(wctx, websocket.MessageText, raw)
			cancel()
			if err != nil {
				c.conn.Close(websocket.StatusGoingAway, "")
				return
			}
		}
	}
}

func writeJSON(ctx context.Context, conn *websocket.Conn, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, raw)
}

func (s *Server) serveSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(16 << 20)
	ctx := r.Context()
	defer conn.Close(websocket.StatusNormalClosure, "")

	if writeJSON(ctx, conn, map[string]any{"type": "auth_required", "ha_version": Version}) != nil {
		return
	}
	var auth struct {
		Type        string `json:"type"`
		AccessToken string `json:"access_token"`
	}
	_, data, err := conn.Read(ctx)
	if err != nil || json.Unmarshal(data, &auth) != nil {
		return
	}
	if auth.Type != "auth" || auth.AccessToken != Token {
		_ = writeJSON(ctx, conn, map[string]any{"type": "auth_invalid", "message": "Invalid access token or password"})
		return
	}
	if writeJSON(ctx, conn, map[string]any{"type": "auth_ok", "ha_version": Version}) != nil {
		return
	}

	c := &client{conn: conn, out: make(chan []byte, 512), gone: make(chan struct{}), subs: map[int64]string{}}
	go c.writer(ctx)
	s.mu.Lock()
	s.clients[c] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, c)
		s.mu.Unlock()
		close(c.gone)
	}()

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var msg map[string]json.RawMessage
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		var id int64
		var typ string
		_ = json.Unmarshal(msg["id"], &id)
		_ = json.Unmarshal(msg["type"], &typ)
		if reply := s.handle(c, id, typ, msg); reply != nil && !c.enqueue(reply) {
			return
		}
	}
}

func ok(id int64, result any) map[string]any {
	return map[string]any{"id": id, "type": "result", "success": true, "result": result}
}

func fail(id int64, code, message string) map[string]any {
	return map[string]any{"id": id, "type": "result", "success": false,
		"error": map[string]any{"code": code, "message": message}}
}

func (s *Server) handle(c *client, id int64, typ string, msg map[string]json.RawMessage) map[string]any {
	switch typ {
	case "ping":
		return map[string]any{"id": id, "type": "pong"}
	case "get_config":
		return ok(id, s.config())
	case "get_states":
		s.mu.Lock()
		defer s.mu.Unlock()
		out := make([]map[string]any, 0, len(s.order))
		for _, eid := range s.order {
			out = append(out, s.entities[eid].snapshot())
		}
		return ok(id, out)
	case "subscribe_events":
		var ev string
		_ = json.Unmarshal(msg["event_type"], &ev)
		// Answer under the lock so no event for this subscription can be
		// queued ahead of its result.
		s.mu.Lock()
		defer s.mu.Unlock()
		c.subs[id] = ev
		c.enqueue(ok(id, nil))
		return nil
	case "unsubscribe_events":
		var sub int64
		_ = json.Unmarshal(msg["subscription"], &sub)
		s.mu.Lock()
		_, found := c.subs[sub]
		delete(c.subs, sub)
		s.mu.Unlock()
		if !found {
			return fail(id, "not_found", "Subscription not found.")
		}
		return ok(id, nil)
	case "config/area_registry/list":
		return ok(id, s.areaRegistry())
	case "config/device_registry/list":
		return ok(id, s.deviceRegistry())
	case "config/entity_registry/list":
		return ok(id, s.entityRegistry())
	case "lovelace/dashboards/list":
		return ok(id, dashboards)
	case "lovelace/config":
		var urlPath *string
		_ = json.Unmarshal(msg["url_path"], &urlPath)
		key := ""
		if urlPath != nil {
			key = *urlPath
		}
		cfg, found := dashboardConfigs[key]
		if !found {
			return fail(id, "config_not_found", "No config found.")
		}
		return ok(id, cfg)
	case "history/history_during_period":
		return s.history(id, msg)
	case "recorder/statistics_during_period":
		return s.statistics(id, msg)
	case "call_service":
		return s.callService(id, msg)
	}
	return fail(id, "unknown_command", "Unknown command.")
}

func (s *Server) config() map[string]any {
	return map[string]any{
		"latitude": 52.52, "longitude": 13.40, "elevation": 38,
		"unit_system": map[string]any{"length": "km", "accumulated_precipitation": "mm", "mass": "g",
			"pressure": "Pa", "temperature": "°C", "volume": "L", "wind_speed": "m/s"},
		"location_name": LocationName, "time_zone": "Europe/Berlin", "components": []string{
			"automation", "climate", "cover", "hue", "light", "lovelace", "media_player", "netatmo", "recorder",
			"scene", "script", "shelly", "sonos", "sun", "switch", "vacuum", "weather", "zha"},
		"config_dir": "/config", "allowlist_external_dirs": []string{"/config/www", "/media"},
		"version": Version, "config_source": "storage", "recovery_mode": false, "safe_mode": false,
		"state": "RUNNING", "internal_url": nil, "external_url": nil, "currency": "EUR",
		"country": "DE", "language": "en",
	}
}

// snapshot is the wire state object.
func (e *entity) snapshot() map[string]any {
	attrs := make(map[string]any, len(e.attrs))
	for k, v := range e.attrs {
		attrs[k] = v
	}
	return map[string]any{
		"entity_id": e.id, "state": e.state, "attributes": attrs,
		"last_changed":  e.changed.UTC().Format(time.RFC3339Nano),
		"last_reported": e.updated.UTC().Format(time.RFC3339Nano),
		"last_updated":  e.updated.UTC().Format(time.RFC3339Nano),
		"context":       map[string]any{"id": fmt.Sprintf("01JF%022X", hash(e.id, e.updated.UnixNano())), "parent_id": nil, "user_id": nil},
	}
}

// broadcastLocked pushes a state_changed to every subscriber; s.mu held.
func (s *Server) broadcastLocked(entityID string, oldState, newState map[string]any) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for c := range s.clients {
		for sub, ev := range c.subs {
			if ev != "" && ev != "state_changed" {
				continue
			}
			msg := map[string]any{"id": sub, "type": "event", "event": map[string]any{
				"event_type": "state_changed",
				"data":       map[string]any{"entity_id": entityID, "old_state": oldState, "new_state": newState},
				"origin":     "LOCAL", "time_fired": now,
				"context": newState["context"],
			}}
			c.enqueue(msg)
		}
	}
}

// ---- registries ----------------------------------------------------------------

func (s *Server) areaRegistry() []map[string]any {
	out := make([]map[string]any, 0, len(areas))
	for _, a := range areas {
		out = append(out, map[string]any{"area_id": a.id, "name": a.name, "icon": a.icon, "aliases": []string{},
			"floor_id": nil, "labels": []string{}, "picture": nil, "humidity_entity_id": nil, "temperature_entity_id": nil,
			"created_at": 1.7e9, "modified_at": 1.7e9})
	}
	return out
}

func (s *Server) deviceRegistry() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]map[string]any, 0, len(s.devices))
	for _, d := range s.devices {
		out = append(out, map[string]any{"id": d.id, "area_id": d.area, "name": d.name, "name_by_user": nil,
			"manufacturer": d.manufacturer, "model": d.model, "sw_version": d.sw, "hw_version": nil,
			"config_entries": []string{"entry_" + d.id}, "connections": []any{}, "identifiers": [][]string{{"sim", d.id}},
			"disabled_by": nil, "entry_type": nil, "via_device_id": nil, "labels": []string{},
			"configuration_url": nil, "serial_number": nil, "created_at": 1.7e9, "modified_at": 1.7e9})
	}
	return out
}

func (s *Server) entityRegistry() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]map[string]any, 0, len(s.order))
	for _, id := range s.order {
		e := s.entities[id]
		var deviceID, areaID, category, hiddenBy any
		if e.device != "" {
			deviceID = e.device
		}
		if e.area != "" {
			areaID = e.area
		}
		if e.category != "" {
			category = e.category
		}
		if e.hidden {
			hiddenBy = "user"
		}
		out = append(out, map[string]any{"entity_id": id, "id": fmt.Sprintf("%08x", hash("reg", id)),
			"area_id": areaID, "device_id": deviceID, "platform": e.platform, "name": nil, "icon": nil,
			"disabled_by": nil, "hidden_by": hiddenBy, "entity_category": category, "has_entity_name": deviceID != nil,
			"labels": []string{}, "options": map[string]any{}, "translation_key": nil, "categories": map[string]any{}})
	}
	return out
}
