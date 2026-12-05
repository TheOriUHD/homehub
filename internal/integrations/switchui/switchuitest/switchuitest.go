// Package switchuitest is a fake OpenWrt switchui switch for tests: the
// API-key sign-in CGI and the /ubus JSON-RPC endpoint, answering with the
// shapes the real switch sent (captured read-only on 2026-11-15), with every
// value made up. It fails the test on any call outside the read methods
// HomeHub may use, and on two calls in flight at once.
package switchuitest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// Key is the read-only key the fake accepts.
const Key = "swui_0a1b2c3d_00112233445566778899aabbccddeeff0011223344556677"

// Allowed is every method HomeHub may call (DESIGN.md §4.0).
var Allowed = map[string]bool{
	"switchui.status": true, "switchui.ports": true, "switchui.vlans": true, "switchui.lldp": true,
	"switchui.optics":        true,
	"switchui-stats.history": true, "switchui-stats.events": true, "switchui-stats.log": true, "switchui-stats.devices": true,
	"switchui.ctl.stp_status": true, "switchui.ctl.fan_status": true, "switchui.ctl.health": true,
	"switchui.ctl.history_list": true, "switchui.ctl.vendor_lookup": true,
	"switchui.ctl.state": true, "switchui.ctl.runtime_state": true,
}

// Writes are the switchui.ctl writes an admin key may make through HomeHub.
var Writes = map[string]bool{
	"switchui.ctl.alias": true, "switchui.ctl.locate": true, "switchui.ctl.fan_save": true, "switchui.ctl.wake": true,
	"switchui.ctl.port_runtime_set": true, "switchui.ctl.pin": true, "switchui.ctl.unpin": true,
	"switchui.ctl.block": true, "switchui.ctl.unblock": true, "switchui.ctl.runtime_confirm": true,
	"switchui.ctl.runtime_discard": true, "switchui.ctl.history_note": true,
}

// Forbidden are methods §5 names; calling one fails the test even before the
// allow-list check, with a clearer message.
var Forbidden = []string{
	"switchui.ctl.unifi_clients", "switchui.ctl.vendor_download", "switchui.ctl.vendor_status",
	"switchui.ctl.tls_status", "session.login", "session.list", "session.destroy", "session.access",
	"uci.set", "uci.commit", "uci.apply", "system.reboot", "rpc-sys.reboot", "rpc-sys.factory",
	"switchui.ctl.ssh_keys_set", "switchui.ctl.apikey_create", "switchui.ctl.job_start", "switchui.ctl.restore_backup",
	"switchui.ctl.git_save", "switchui.ctl.tls_save", "switchui.ctl.sso_save", "switchui.ctl.mqtt_save",
}

// Switch is the fake.
type Switch struct {
	*httptest.Server
	t testing.TB

	mu sync.Mutex
	// SignInStatus answers the next sign-ins (0 means 200).
	SignInStatus int
	// Role is the key's role (default readonly).
	Role string
	// Denied methods always answer -32002, as for a key without the grant.
	Denied map[string]bool
	// Delay holds every /ubus answer, to make overlapping calls visible.
	Delay time.Duration
	// Now is the switch's clock.
	Now func() time.Time
	// Ports overrides the up state of ports by name.
	Down map[string]bool
	// Log and Events are the switch's lists; tests may append or edit.
	Log    []map[string]any
	Events []map[string]any

	signIns     int
	sids        map[string]bool
	next        int
	calls       []string
	args        []map[string]any
	inflight    int
	maxInflight int
	otherPaths  []string

	w writeState
}

// New starts a fake switch.
func New(t testing.TB) *Switch {
	t.Helper()
	s := &Switch{t: t, Role: "readonly", Denied: map[string]bool{}, Down: map[string]bool{}, sids: map[string]bool{}, Now: time.Now}
	now := s.Now().Unix()
	s.Log = []map[string]any{
		{"t": now - 7200, "type": "boot"},
		{"t": now - 3000, "type": "link-down", "port": "lan5", "speed": nil},
		{"t": now - 2900, "type": "link-up", "port": "lan5", "speed": 10000},
		{"t": now - 600, "type": "errors", "port": "lan2", "damaged": 0, "dropped": 186, "minutes": 10},
		{"t": now - 300, "type": "signin", "user": "HomeHub", "from": "10.20.0.26", "method": "apikey", "role": "readonly"},
		{"t": now - 120, "type": "temp-high", "sensor": "Port 5 module PHY", "celsius": 60.3, "limit": 60},
		{"t": now - 120, "type": "temp-high", "sensor": "Port 1 PHY", "celsius": 86, "limit": 85},
	}
	s.Events = []map[string]any{
		{"t": now - 7100, "type": "start"},
		{"t": now - 900, "type": "device-seen", "mac": "02:00:00:00:00:21", "vlan": 20, "port": "lan1"},
		{"t": now - 400, "type": "device-moved", "mac": "02:00:00:00:00:22", "vlan": 20, "port": "lan3", "from": "lan2"},
		{"t": now - 200, "type": "device-gone", "mac": "02:00:00:00:00:23", "vlan": 1, "port": "lan3"},
	}
	s.w.init()
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

// SignIns counts /key posts.
func (s *Switch) SignIns() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.signIns
}

// Calls lists every /ubus method called, in order.
func (s *Switch) Calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.calls...)
}

// Count is how often one method was called.
func (s *Switch) Count(method string) int {
	n := 0
	for _, c := range s.Calls() {
		if c == method {
			n++
		}
	}
	return n
}

// LastArgs is the argument object of the newest call of a method.
func (s *Switch) LastArgs(method string) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.calls) - 1; i >= 0; i-- {
		if s.calls[i] == method {
			return s.args[i]
		}
	}
	return nil
}

// MaxInflight is the most calls the fake ever had open at once.
func (s *Switch) MaxInflight() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.maxInflight
}

// Expire ends every session, as an rpcd restart does.
func (s *Switch) Expire() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sids = map[string]bool{}
}

// Set changes the fake under its lock.
func (s *Switch) Set(fn func(s *Switch)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

func reply(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func (s *Switch) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/cgi-bin/switchui-auth/key" && r.Method == http.MethodPost:
		s.signIn(w, r)
	case r.URL.Path == "/ubus" && r.Method == http.MethodPost:
		s.ubus(w, r)
	case r.URL.Path == "/cgi-bin/switchui-mcp" && r.Method == http.MethodPost:
		s.mcp(w, r)
	default:
		s.t.Errorf("switch: unexpected request %s %s", r.Method, r.URL.Path)
		s.mu.Lock()
		s.otherPaths = append(s.otherPaths, r.URL.Path)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *Switch) signIn(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.signIns++
	if s.SignInStatus != 0 && s.SignInStatus != http.StatusOK {
		msg := "Unknown or revoked API key."
		if s.SignInStatus == http.StatusTooManyRequests {
			msg = "Too many wrong keys from this address; try again in ten minutes."
		}
		reply(w, s.SignInStatus, map[string]any{"error": msg})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+Key {
		reply(w, http.StatusUnauthorized, map[string]any{"error": "Unknown or revoked API key."})
		return
	}
	s.next++
	sid := fmt.Sprintf("%032x", s.next)
	s.sids[sid] = true
	reply(w, http.StatusOK, map[string]any{
		"ubus_rpc_session": sid, "timeout": 3600, "role": s.Role,
		"user": "API key “HomeHub”", "name": "HomeHub",
	})
}

func (s *Switch) ubus(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Method string            `json:"method"`
		Params []json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(raw, &req); err != nil || req.Method != "call" || len(req.Params) != 4 {
		s.t.Errorf("switch: unexpected JSON-RPC %s", raw)
		reply(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]any{"code": -32600, "message": "Invalid request"}})
		return
	}
	var sid, object, method string
	var args map[string]any
	_ = json.Unmarshal(req.Params[0], &sid)
	_ = json.Unmarshal(req.Params[1], &object)
	_ = json.Unmarshal(req.Params[2], &method)
	_ = json.Unmarshal(req.Params[3], &args)
	name := object + "." + method

	s.mu.Lock()
	s.inflight++
	if s.inflight > s.maxInflight {
		s.maxInflight = s.inflight
	}
	if s.inflight > 1 {
		s.t.Errorf("switch: %d calls in flight at once (%s)", s.inflight, name)
	}
	s.calls = append(s.calls, name)
	s.args = append(s.args, args)
	delay := s.Delay
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inflight--
		s.mu.Unlock()
	}()
	if delay > 0 {
		time.Sleep(delay)
	}

	for _, f := range Forbidden {
		if name == f {
			s.t.Errorf("switch: forbidden method %s called", name)
		}
	}
	if !Allowed[name] && !Writes[name] {
		s.t.Errorf("switch: method %s is not on HomeHub's lists", name)
	}
	s.mu.Lock()
	valid := s.sids[sid]
	denied := s.Denied[name] || (Writes[name] && s.Role != "admin")
	s.mu.Unlock()
	if !valid || denied {
		reply(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1, "error": map[string]any{"code": -32002, "message": "Access denied"}})
		return
	}
	body := s.answer(name, args)
	if Writes[name] || name == "switchui.ctl.runtime_state" {
		body = s.write(name, args)
	}
	if body == nil {
		reply(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1, "result": []any{3}})
		return
	}
	reply(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1, "result": []any{0, body}})
}

func since(args map[string]any) int64 {
	v, _ := args["since"].(float64)
	return int64(v)
}

func after(list []map[string]any, since int64) []map[string]any {
	out := []map[string]any{}
	for _, e := range list {
		var t int64
		switch v := e["t"].(type) {
		case int64:
			t = v
		case float64:
			t = int64(v)
		case int:
			t = int64(v)
		}
		if since == 0 || t > since {
			out = append(out, e)
		}
	}
	return out
}

func (s *Switch) answer(name string, args map[string]any) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	now := s.Now().Unix()
	switch name {
	case "switchui.status":
		var v map[string]any
		_ = json.Unmarshal([]byte(statusJSON), &v)
		v["time"] = now
		return v
	case "switchui.ports":
		var v map[string]any
		_ = json.Unmarshal([]byte(portsJSON), &v)
		for _, p := range v["ports"].([]any) {
			port := p.(map[string]any)
			name := port["name"].(string)
			if s.w.disabled[name] {
				port["enabled"] = false
			}
			if s.Down[name] || s.w.disabled[name] {
				port["up"], port["speed"], port["duplex"] = false, nil, nil
			}
			if d, ok := s.w.desc[name]; ok {
				port["description"] = d
			}
		}
		return v
	case "switchui-stats.devices":
		var v map[string]any
		_ = json.Unmarshal([]byte(devicesJSON), &v)
		return v
	case "switchui-stats.history":
		step := int64(5)
		span := int64(60)
		if args["range"] == "coarse" {
			step, span = 60, 30*60
		}
		var samples []map[string]any
		for t := (now - span) / step * step; t <= now; t += step {
			if t <= since(args) {
				continue
			}
			samples = append(samples, map[string]any{
				"t": t, "rx": []any{35845489, 221582, 21018640, 821, 0, 581766},
				"tx": []any{21257077, 15976841, 2989410, 17241, 0, 17474338}, "cpu": 18.7, "mem": 56.2, "temp": 76,
			})
		}
		if samples == nil {
			samples = []map[string]any{}
		}
		return map[string]any{"ports": []string{"lan1", "lan2", "lan3", "lan4", "lan5", "lan6"}, "step": step, "samples": samples}
	case "switchui-stats.log":
		return map[string]any{"log": after(s.Log, since(args)), "boot": now - 7200}
	case "switchui-stats.events":
		return map[string]any{"events": after(s.Events, since(args))}
	case "switchui.lldp":
		return raw(lldpJSON)
	case "switchui.vlans":
		return s.vlansAnswer()
	case "switchui.ctl.stp_status":
		return s.stpAnswer()
	case "switchui.ctl.state":
		return map[string]any{"profiles": []any{}, "assignments": map[string]any{}, "aliases": s.w.aliasMap(), "unifi": map[string]any{"configured": false}}
	case "switchui.ctl.fan_status":
		return raw(fanJSON)
	case "switchui.optics":
		return raw(opticsJSON)
	case "switchui.ctl.health":
		return raw(healthJSON)
	case "switchui.ctl.history_list":
		return raw(historyListJSON)
	case "switchui.ctl.vendor_lookup":
		macs, _ := args["macs"].([]any)
		known := map[string]string{"02:00:00:00:00:01": "EXAMPLE NETWORKS INC.", "02:00:00:00:00:21": "EXAMPLE COMPUTERS LTD"}
		out := map[string]string{}
		for _, m := range macs {
			if v, ok := known[fmt.Sprint(m)]; ok {
				out[fmt.Sprint(m)] = v
			}
		}
		return map[string]any{"vendors": out}
	}
	return nil
}

func raw(s string) any {
	var v any
	_ = json.Unmarshal([]byte(s), &v)
	return v
}

// MethodsCalled is the sorted set of methods called.
func (s *Switch) MethodsCalled() []string {
	set := map[string]bool{}
	for _, c := range s.Calls() {
		set[c] = true
	}
	out := make([]string, 0, len(set))
	for m := range set {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

// PortsDown marks ports as down.
func (s *Switch) PortsDown(names ...string) {
	s.Set(func(s *Switch) {
		for _, n := range names {
			s.Down[strings.TrimSpace(n)] = true
		}
	})
}
