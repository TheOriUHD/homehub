package switchuitest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// writeState is what the fake's writes change, the way the switch keeps it:
// MCP port changes are live at once and undone after 120 s without
// confirm_change; port rules are staged for 60 s and undone without
// runtime_confirm, whose ok:true proves nothing (as on the switch).
type writeState struct {
	disabled map[string]bool
	desc     map[string]string
	vlans    map[string][]member // nil until a VLAN write
	aliases  map[string]string

	mcpPending *mcpPending

	rules     rules
	confirmed rules
	staged    *staged

	// Tools and Confirms record the MCP calls.
	tools    []string
	confirms []string
	notes    []string
	writes   []string
	// NoBridge keeps a turned-on port out of the bridge, as netifd sometimes does.
	noBridge map[string]bool
	// ignore makes MCP changes report success without doing anything.
	ignore bool
	next   int
}

type member struct {
	ID     int  `json:"id"`
	Tagged bool `json:"tagged"`
	Pvid   bool `json:"pvid"`
}

type mcpPending struct {
	token, what string
	expires     time.Time
	undo        func()
}

type rules struct {
	Ports  map[string]map[string]any `json:"ports"`
	Pins   []map[string]any          `json:"pins"`
	Blocks []map[string]any          `json:"blocks"`
}

type staged struct {
	tokens  []string
	prev    rules
	expires time.Time
}

func (r rules) clone() rules {
	raw, _ := json.Marshal(r)
	var out rules
	_ = json.Unmarshal(raw, &out)
	if out.Ports == nil {
		out.Ports = map[string]map[string]any{}
	}
	if out.Pins == nil {
		out.Pins = []map[string]any{}
	}
	if out.Blocks == nil {
		out.Blocks = []map[string]any{}
	}
	return out
}

func (w *writeState) init() {
	if w.disabled == nil {
		w.disabled, w.desc, w.aliases, w.noBridge = map[string]bool{}, map[string]string{}, map[string]string{}, map[string]bool{}
		w.rules = rules{}.clone()
		w.confirmed = w.rules.clone()
	}
}

func (w *writeState) aliasMap() map[string]string {
	w.init()
	out := map[string]string{}
	for k, v := range w.aliases {
		out[k] = v
	}
	return out
}

// expire undoes what nobody kept in time. Called with s.mu held.
func (s *Switch) expire() {
	s.w.init()
	now := s.Now()
	if p := s.w.mcpPending; p != nil && !now.Before(p.expires) {
		p.undo()
		s.w.mcpPending = nil
	}
	if st := s.w.staged; st != nil && !now.Before(st.expires) {
		s.w.rules = st.prev.clone()
		s.w.staged = nil
	}
}

// Called with s.mu held.
func (s *Switch) vlansAnswer() any {
	var v map[string]any
	_ = json.Unmarshal([]byte(vlansJSON), &v)
	if s.w.vlans != nil {
		ports := map[string]any{}
		for k, m := range s.w.vlans {
			ports[k] = m
		}
		v["ports"] = ports
	}
	return v
}

// Called with s.mu held.
func (s *Switch) stpAnswer() any {
	var v map[string]any
	_ = json.Unmarshal([]byte(stpJSON), &v)
	kept := []any{}
	for _, p := range v["ports"].([]any) {
		name := p.(map[string]any)["port"].(string)
		if s.w.disabled[name] || s.w.noBridge[name] {
			continue
		}
		kept = append(kept, p)
	}
	v["ports"] = kept
	return v
}

func (s *Switch) currentVlans() map[string][]member {
	if s.w.vlans == nil {
		var v struct {
			Ports map[string][]member `json:"ports"`
		}
		_ = json.Unmarshal([]byte(vlansJSON), &v)
		s.w.vlans = v.Ports
	}
	return s.w.vlans
}

func (s *Switch) mcp(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.inflight++
	if s.inflight > s.maxInflight {
		s.maxInflight = s.inflight
	}
	if s.inflight > 1 {
		s.t.Errorf("switch: %d calls in flight at once (mcp)", s.inflight)
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.inflight--
		s.mu.Unlock()
	}()
	if r.Header.Get("Origin") != "" {
		s.t.Errorf("switch: MCP request with an Origin header")
	}
	if r.Header.Get("Authorization") != "Bearer "+Key {
		reply(w, http.StatusUnauthorized, map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32001, "message": "Unknown or revoked API key."}})
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Method string `json:"method"`
		Params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		} `json:"params"`
	}
	_ = json.Unmarshal(raw, &req)
	if req.Method != "tools/call" {
		s.t.Errorf("switch: MCP method %s", req.Method)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	s.w.tools = append(s.w.tools, req.Params.Name)
	out, msg := s.tool(req.Params.Name, req.Params.Arguments)
	if msg != "" {
		reply(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": msg}}, "isError": true}})
		return
	}
	text, _ := json.Marshal(out)
	reply(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": 1, "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": string(text)}}}})
}

// tool runs one MCP tool. Called with s.mu held.
func (s *Switch) tool(name string, args map[string]any) (map[string]any, string) {
	if s.Role != "admin" {
		return nil, "This API key is read-only: it can look but not change anything."
	}
	num := func(k string) int { v, _ := args[k].(float64); return int(v) }
	port := fmt.Sprintf("lan%d", num("port"))
	if name == "confirm_change" {
		tok, _ := args["token"].(string)
		s.w.confirms = append(s.w.confirms, tok)
		if p := s.w.mcpPending; p != nil && p.token == tok {
			s.w.mcpPending = nil
			return map[string]any{"kept": p.what}, ""
		}
		return nil, "No change waits for that token."
	}
	if p := s.w.mcpPending; p != nil {
		return nil, fmt.Sprintf("An earlier change (“%s”) still waits for confirm_change.", p.what)
	}
	// The switch's own protected_port: the gateway's port.
	if port == "lan3" {
		return nil, "Port 3 is the uplink (the gateway is behind it): agents can’t change it."
	}
	var undo func()
	what := name
	if !s.w.ignore {
		switch name {
		case "set_port_enabled":
			was := s.w.disabled[port]
			s.w.disabled[port] = args["enabled"] != true
			undo = func() { s.w.disabled[port] = was }
		case "set_port_description":
			was, had := s.w.desc[port]
			s.w.desc[port] = fmt.Sprint(args["description"])
			undo = func() {
				if had {
					s.w.desc[port] = was
				} else {
					delete(s.w.desc, port)
				}
			}
		case "set_port_vlans":
			vl := s.currentVlans()
			was := append([]member(nil), vl[port]...)
			ms := []member{{ID: num("native_vlan"), Pvid: true}}
			tagged, _ := args["tagged_vlans"].([]any)
			for _, t := range tagged {
				ms = append(ms, member{ID: int(t.(float64)), Tagged: true})
			}
			vl[port] = ms
			undo = func() { s.currentVlans()[port] = was }
		default:
			return nil, "Unknown tool: " + name
		}
	} else {
		undo = func() {}
	}
	s.w.next++
	tok := fmt.Sprintf("%016x", s.w.next)
	s.w.mcpPending = &mcpPending{token: tok, what: what, expires: s.Now().Add(120 * time.Second), undo: undo}
	return map[string]any{"applied": what, "confirm_token": tok, "undone_in_seconds": 120}, ""
}

// write answers the switchui.ctl writes and runtime_state.
func (s *Switch) write(name string, args map[string]any) any {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	method := strings.TrimPrefix(name, "switchui.ctl.")
	if method != "runtime_state" {
		s.w.writes = append(s.w.writes, method)
	}
	str := func(k string) string { v, _ := args[k].(string); return v }
	num := func(k string) float64 { v, _ := args[k].(float64); return v }
	stage := func(next rules) any {
		s.w.next++
		tok := fmt.Sprintf("%016x", s.w.next)
		if s.w.staged == nil {
			s.w.staged = &staged{prev: s.w.rules.clone()}
		}
		s.w.staged.tokens = append(s.w.staged.tokens, tok)
		s.w.staged.expires = s.Now().Add(60 * time.Second)
		s.w.rules = next
		return map[string]any{"token": tok, "timeout": 60}
	}
	switch method {
	case "runtime_state":
		r := s.w.rules.clone()
		return map[string]any{"ports": r.Ports, "pins": r.Pins, "blocks": r.Blocks, "pending": s.w.staged != nil, "tc": true, "bridge": true}
	case "history_note":
		s.w.notes = append(s.w.notes, str("source")+": "+str("what"))
		return map[string]any{"ok": true}
	case "alias":
		if str("name") == "" {
			delete(s.w.aliases, str("mac"))
		} else {
			s.w.aliases[str("mac")] = str("name")
		}
		return map[string]any{"profiles": []any{}, "assignments": map[string]any{}, "aliases": s.w.aliasMap()}
	case "locate":
		return map[string]any{"seconds": num("seconds")}
	case "wake":
		return map[string]any{"sent": true, "last_seen": map[string]any{"port": "lan1", "vlan": 20}}
	case "fan_save":
		v := raw(fanJSON).(map[string]any)
		v["config"].(map[string]any)["mode"] = str("mode")
		return v
	case "port_runtime_set":
		next := s.w.rules.clone()
		next.Ports[str("port")] = map[string]any{"egressKbps": num("egressKbps"), "ingressKbps": num("ingressKbps"), "mirrorFrom": str("mirrorFrom")}
		return stage(next)
	case "pin":
		next := s.w.rules.clone()
		next.Pins = append(next.Pins, map[string]any{"mac": str("mac"), "port": str("port"), "vlan": num("vlan")})
		return stage(next)
	case "unpin":
		next := s.w.rules.clone()
		entries, _ := args["entries"].([]any)
		keep := []map[string]any{}
		for _, p := range next.Pins {
			drop := false
			for _, e := range entries {
				em := e.(map[string]any)
				if em["mac"] == p["mac"] && em["vlan"] == p["vlan"] {
					drop = true
				}
			}
			if !drop {
				keep = append(keep, p)
			}
		}
		next.Pins = keep
		return stage(next)
	case "block":
		next := s.w.rules.clone()
		next.Blocks = append(next.Blocks, map[string]any{"mac": str("mac"), "note": str("note")})
		return stage(next)
	case "unblock":
		next := s.w.rules.clone()
		macs, _ := args["macs"].([]any)
		keep := []map[string]any{}
		for _, b := range next.Blocks {
			drop := false
			for _, m := range macs {
				if m == b["mac"] {
					drop = true
				}
			}
			if !drop {
				keep = append(keep, b)
			}
		}
		next.Blocks = keep
		return stage(next)
	case "runtime_confirm":
		if st := s.w.staged; st != nil {
			for _, t := range st.tokens {
				if t == str("token") {
					s.w.confirmed = s.w.rules.clone()
					s.w.staged = nil
				}
			}
		}
		return map[string]any{"ok": true} // the quirk: ok for any token
	case "runtime_discard":
		if st := s.w.staged; st != nil {
			for _, t := range st.tokens {
				if t == str("token") {
					s.w.rules = st.prev.clone()
					s.w.staged = nil
					return map[string]any{"discarded": true}
				}
			}
		}
		return map[string]any{"discarded": false}
	}
	return nil
}

// ---- test helpers ----------------------------------------------------------------

// Tools lists the MCP tools called.
func (s *Switch) Tools() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.w.tools...)
}

// Confirms lists the tokens confirm_change was called with.
func (s *Switch) Confirms() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.w.confirms...)
}

// Notes lists the history notes left.
func (s *Switch) Notes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.w.notes...)
}

// WritesMade lists the switchui.ctl writes made.
func (s *Switch) WritesMade() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.w.writes...)
}

// PortDisabled reports whether a port is switched off.
func (s *Switch) PortDisabled(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	return s.w.disabled[name]
}

// Description is a port's description as the fake holds it.
func (s *Switch) Description(name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	return s.w.desc[name]
}

// RulesKept is whether no rule change is pending (all kept or undone).
func (s *Switch) RulesPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	return s.w.staged != nil
}

// Blocks lists the blocked MACs in force.
func (s *Switch) Blocks() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	var out []string
	for _, b := range s.w.rules.Blocks {
		out = append(out, fmt.Sprint(b["mac"]))
	}
	sort.Strings(out)
	return out
}

// MCPPending is whether an MCP change waits for confirm_change.
func (s *Switch) MCPPending() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	return s.w.mcpPending != nil
}

// StageForeign stages a rule change as someone else would.
func (s *Switch) StageForeign() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expire()
	s.w.staged = &staged{prev: s.w.rules.clone(), tokens: []string{"foreign"}, expires: s.Now().Add(60 * time.Second)}
}

// KeepOutOfBridge makes a port stay out of the bridge after turning on.
func (s *Switch) KeepOutOfBridge(name string) {
	s.Set(func(s *Switch) { s.w.init(); s.w.noBridge[name] = true })
}

// IgnoreMCP makes MCP changes answer success without taking effect.
func (s *Switch) IgnoreMCP() { s.Set(func(s *Switch) { s.w.init(); s.w.ignore = true }) }
