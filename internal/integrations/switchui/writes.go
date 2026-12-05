package switchui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Writes, with an admin key, follow the switch's hand-off (DESIGN.md §4.5,
// §5.9–5.13):
//
//   - port settings go through the MCP write tools, which the switch undoes
//     after 120 s unless confirm_change follows; port rules (rate limits,
//     mirroring, pins, blocks) through switchui.ctl, undone after 60 s unless
//     runtime_confirm follows;
//   - HomeHub confirms only a change it made itself, only after it has read
//     the switch again and seen the change working, and otherwise lets the
//     switch undo it;
//   - one change waits at a time, per switch;
//   - HomeHub's own guard comes first, whatever the browser asks: never the
//     uplink, never the port HomeHub's host is on, never the management VLAN's
//     membership, and nothing at all while the switch's ways of finding its
//     uplink cannot tell or disagree.
//
// The management address, spanning tree, HTTPS, SSH keys, the root password,
// API keys, single sign-on, the integrations, firmware, reboot, reset,
// backups and raw uci are not here at all: they belong in the switch's own
// UI (§5.11), and client.go cannot even name them.

// Change states.
const (
	StateApplying  = "applying"
	StateVerifying = "verifying"
	StateKept      = "kept"
	StateUnchanged = "unchanged"
	StateUndoing   = "undoing"
	StateUndone    = "undone"
	StateDiscarded = "discarded"
	StateFailed    = "failed"
)

// Change is one write the switch undoes unless HomeHub keeps it.
type Change struct {
	ID         string     `json:"id"`
	Action     string     `json:"action"`
	What       string     `json:"what"`
	Port       *int       `json:"port"`
	Via        string     `json:"via"` // "mcp" (port settings, 120 s) or "rules" (port rules, 60 s)
	State      string     `json:"state"`
	Message    string     `json:"message"`
	StartedAt  time.Time  `json:"startedAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	By         string     `json:"by"`

	token string
}

func (ch *Change) open() bool {
	return ch.State == StateApplying || ch.State == StateVerifying || ch.State == StateUndoing
}

// Pending is the switch's change in progress, and the one before it.
type Pending struct {
	Change *Change `json:"change"`
	Last   *Change `json:"last"`
}

type slot struct {
	mu        sync.Mutex
	cur, last *Change
}

var slots = map[string]*slot{}

// slotFor is per switch, so two instances of one switch share it.
func slotFor(base string) *slot {
	registryMu.Lock()
	defer registryMu.Unlock()
	s, ok := slots[base]
	if !ok {
		s = &slot{}
		slots[base] = s
	}
	return s
}

func copyChange(ch *Change) *Change {
	if ch == nil {
		return nil
	}
	out := *ch
	return &out
}

// Pending reports the change in progress, if any.
func (c *Conn) Pending() Pending {
	s := slotFor(c.c.base)
	s.mu.Lock()
	defer s.mu.Unlock()
	return Pending{Change: copyChange(s.cur), Last: copyChange(s.last)}
}

// GuardError is a write HomeHub's guard refuses.
type GuardError struct{ Message string }

func (e *GuardError) Error() string { return e.Message }

// BusyError is a write while another change waits.
type BusyError struct{ Message string }

func (e *BusyError) Error() string { return e.Message }

// InputError is a malformed request.
type InputError struct{ Message string }

func (e *InputError) Error() string { return e.Message }

const ownUI = " Use the switch's own UI for that."

// Writable tells the pages what HomeHub may change and why not.
type Writable struct {
	Admin          bool    `json:"admin"`
	Allowed        bool    `json:"allowed"`
	Reason         *string `json:"reason"`
	UplinkPort     *int    `json:"uplinkPort"`
	HomehubPort    *int    `json:"homehubPort"`
	ManagementVlan *int    `json:"managementVlan"`
	ProtectedPorts []int   `json:"protectedPorts"`
}

type guard struct {
	admin                          bool
	uplink, homehub, mgmtVlan      int
	gatewayMac, homehubMac, ownMac string
	problem                        string
	ports                          map[int]portReading
	vlans                          *vlansReading
}

type vlansReading struct {
	Vlans []struct {
		ID int `json:"id"`
	} `json:"vlans"`
	Ports map[string][]struct {
		ID     int  `json:"id"`
		Tagged bool `json:"tagged"`
		Pvid   bool `json:"pvid"`
	} `json:"ports"`
}

func (c *Conn) readingInto(name string, out any) bool {
	c.mu.Lock()
	r, ok := c.readings[name]
	c.mu.Unlock()
	return ok && json.Unmarshal(r.raw, out) == nil
}

// guard works out, from what the switch last said, which ports and MACs no
// write may touch.
func (c *Conn) guard() guard {
	g := guard{admin: c.c.Role() == "admin", ports: map[int]portReading{}}
	var status statusReading
	var ports portsReading
	var devices devicesReading
	haveStatus := c.readingInto("status", &status)
	havePorts := c.readingInto("ports", &ports)
	haveDevices := c.readingInto("devices", &devices)
	var vl vlansReading
	if c.readingInto("vlans", &vl) {
		g.vlans = &vl
	}
	for _, p := range ports.Ports {
		if n, ok := PortNumber(p.Name); ok {
			g.ports[n] = p
		}
	}
	if !haveStatus || !havePorts || !haveDevices {
		g.problem = "HomeHub has not read the switch yet, so it changes nothing. Try again in a minute."
		return g
	}
	g.ownMac = strings.ToLower(status.Mac)
	g.mgmtVlan = status.Management.Vlan
	gw, gwMac := gatewayPort(&status, &devices)
	g.gatewayMac = gwMac
	busiest := busiestPort(&ports, &devices)
	g.homehubMac = macOfIP(&devices, c.c.LocalIP())
	g.homehub = portOfMac(&devices, g.homehubMac)
	switch {
	case gw == 0:
		g.problem = "The switch cannot tell which port its gateway is behind right now, so HomeHub changes no ports. Try again in a minute."
	case busiest != 0 && busiest != gw:
		g.problem = fmt.Sprintf("The switch's ways of finding its uplink disagree (port %d by the gateway, port %d by the most devices), so HomeHub changes no ports."+ownUI, gw, busiest)
	case g.homehub == 0:
		g.problem = "The switch cannot tell which port HomeHub's own host is on, so HomeHub changes no ports. Try again in a minute."
	case g.mgmtVlan == 0:
		g.problem = "The switch did not report its management VLAN, so HomeHub changes no ports."
	}
	g.uplink = gw
	return g
}

// Writable is the guard as the pages see it.
func (c *Conn) Writable() Writable {
	g := c.guard()
	w := Writable{Admin: g.admin, ProtectedPorts: []int{}}
	if g.uplink != 0 {
		u := g.uplink
		w.UplinkPort = &u
		w.ProtectedPorts = append(w.ProtectedPorts, u)
	}
	if g.homehub != 0 {
		h := g.homehub
		w.HomehubPort = &h
		if h != g.uplink {
			w.ProtectedPorts = append(w.ProtectedPorts, h)
		}
	}
	if g.mgmtVlan != 0 {
		v := g.mgmtVlan
		w.ManagementVlan = &v
	}
	sort.Ints(w.ProtectedPorts)
	reason := g.problem
	if !g.admin {
		reason = ErrReadOnlyKey.Error()
	}
	if reason != "" {
		w.Reason = &reason
	} else {
		w.Allowed = true
	}
	return w
}

func (g guard) check() error {
	if !g.admin {
		return ErrReadOnlyKey
	}
	if g.problem != "" {
		return &GuardError{g.problem}
	}
	return nil
}

func (g guard) checkPort(n int) error {
	if err := g.check(); err != nil {
		return err
	}
	if _, ok := g.ports[n]; !ok {
		return &InputError{fmt.Sprintf("the switch has no port %d", n)}
	}
	if n == g.uplink {
		return &GuardError{fmt.Sprintf("Port %d is the uplink (the gateway is behind it). HomeHub never changes it, so the switch stays reachable.", n) + ownUI}
	}
	if n == g.homehub {
		return &GuardError{fmt.Sprintf("Port %d is where HomeHub's own host is connected. HomeHub never changes it, so it cannot cut itself off.", n) + ownUI}
	}
	return nil
}

var macRe = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

func normMac(mac string) (string, error) {
	m := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(mac), "-", ":"))
	if !macRe.MatchString(m) {
		return "", &InputError{fmt.Sprintf("%q is not a MAC address", mac)}
	}
	return m, nil
}

func (g guard) checkMac(mac string) error {
	if err := g.check(); err != nil {
		return err
	}
	switch mac {
	case g.gatewayMac:
		return &GuardError{"That is the gateway's MAC address. HomeHub never pins or blocks it." + ownUI}
	case g.homehubMac:
		return &GuardError{"That is the MAC address of HomeHub's own host. HomeHub never pins or blocks it." + ownUI}
	case g.ownMac:
		return &GuardError{"That is the switch's own MAC address." + ownUI}
	}
	return nil
}

// refresh reads what the guard needs again, so it judges by now.
func (c *Conn) refresh(ctx context.Context, steps ...string) error {
	for _, s := range steps {
		if err := c.runStep(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

func (c *Conn) lifetime() context.Context {
	if c.life != nil {
		return c.life
	}
	return context.Background()
}

// reserve takes the switch's single change slot.
func (c *Conn) reserve(ch *Change) error {
	s := slotFor(c.c.base)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur != nil && s.cur.open() {
		msg := fmt.Sprintf("An earlier change (%s) is still %s.", s.cur.What, s.cur.State)
		if s.cur.ExpiresAt != nil {
			msg += fmt.Sprintf(" It is settled by %s.", s.cur.ExpiresAt.Format("15:04:05"))
		}
		return &BusyError{msg}
	}
	if s.cur != nil {
		s.last = s.cur
	}
	s.cur = ch
	return nil
}

// update changes the slot's change under its lock; it reports false when the
// change is no longer the open one (discarded meanwhile).
func (c *Conn) update(ch *Change, fn func(ch *Change)) bool {
	s := slotFor(c.c.base)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur != ch {
		return false
	}
	fn(ch)
	return true
}

func (c *Conn) finish(ch *Change, state, msg string) {
	c.update(ch, func(ch *Change) {
		now := c.now()
		ch.State, ch.Message, ch.FinishedAt = state, msg, &now
	})
}

func newChange(c *Conn, action, what, via, by string, port int) *Change {
	ch := &Change{
		ID: strconv.FormatInt(c.now().UnixNano(), 36), Action: action, What: what, Via: via,
		State: StateApplying, StartedAt: c.now(), By: by,
	}
	if port != 0 {
		p := port
		ch.Port = &p
	}
	return ch
}

func (c *Conn) sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// ---- port settings, through MCP ---------------------------------------------

// portCheck says whether a port change is working, and if not, why.
type portCheck func(g guard) (bool, string)

func (c *Conn) portChange(ctx context.Context, by string, n int, action, what, tool string, args map[string]any, reads []string, works portCheck) (*Change, error) {
	if err := c.refresh(ctx, "ports", "devices", "vlans"); err != nil {
		return nil, err
	}
	g := c.guard()
	if err := g.checkPort(n); err != nil {
		return nil, err
	}
	ch := newChange(c, action, what, "mcp", by, n)
	if err := c.reserve(ch); err != nil {
		return nil, err
	}
	args["port"] = n
	out, err := c.c.MCP(ctx, tool, args)
	if err != nil {
		c.finish(ch, StateFailed, err.Error())
		return copyChange(ch), err
	}
	if out["unchanged"] == true {
		c.finish(ch, StateUnchanged, fmt.Sprint(out["message"]))
		return copyChange(ch), nil
	}
	token, _ := out["confirm_token"].(string)
	if token == "" {
		c.finish(ch, StateFailed, "the switch made the change but gave no token to keep it; it undoes it by itself in two minutes")
		return copyChange(ch), errors.New(ch.Message)
	}
	secs := 120.0
	if v, ok := out["undone_in_seconds"].(float64); ok && v > 0 {
		secs = v
	}
	msg := "HomeHub is checking that the change works before it keeps it."
	if w, ok := out["warning"].(string); ok && w != "" {
		msg = w
	}
	c.update(ch, func(ch *Change) {
		exp := ch.StartedAt.Add(time.Duration(secs) * time.Second)
		ch.token, ch.ExpiresAt, ch.State, ch.Message = token, &exp, StateVerifying, msg
	})
	go c.verifyPort(ch, reads, works)
	return copyChange(ch), nil
}

// verifyPort reads the switch again until the change shows working, then
// keeps it. If it never does, it lets the switch undo it.
func (c *Conn) verifyPort(ch *Change, reads []string, works portCheck) {
	ctx := c.lifetime()
	deadline := ch.ExpiresAt.Add(-c.keepMargin)
	why := "the switch did not show it"
	for c.now().Before(deadline) {
		if !c.sleep(ctx, c.verifyEvery) {
			return
		}
		if c.refresh(ctx, reads...) != nil {
			why = "HomeHub could not read the switch again"
			continue
		}
		g := c.guard()
		ok, reason := works(g)
		if ok {
			if up, ok := g.ports[g.uplink]; g.uplink == 0 || !ok || !up.Up {
				ok, reason = false, "the uplink lost its link"
			}
		}
		if !ok {
			why = reason
			continue
		}
		open := false
		c.update(ch, func(ch *Change) { open = ch.State == StateVerifying })
		if !open {
			return
		}
		// Only the token this very change gave back.
		out, err := c.c.MCP(ctx, "confirm_change", map[string]any{"token": ch.token})
		if err != nil {
			c.update(ch, func(ch *Change) {
				ch.State, ch.Message = StateUndoing, "HomeHub could not keep it ("+err.Error()+"); the switch undoes it by itself."
			})
			break
		}
		if _, kept := out["kept"]; !kept {
			c.update(ch, func(ch *Change) {
				ch.State, ch.Message = StateUndoing, "The switch did not say it kept the change; it undoes it by itself."
			})
			break
		}
		_ = c.refresh(ctx, reads...)
		c.finish(ch, StateKept, "HomeHub saw the change working and kept it.")
		return
	}
	c.update(ch, func(ch *Change) {
		if ch.State == StateVerifying {
			ch.State = StateUndoing
			ch.Message = "HomeHub did not see the change working (" + why + "), so it lets the switch put the old settings back at " + ch.ExpiresAt.Format("15:04:05") + "."
		}
	})
	for c.now().Before(ch.ExpiresAt.Add(c.keepMargin / 2)) {
		if !c.sleep(ctx, c.verifyEvery) {
			return
		}
	}
	_ = c.refresh(ctx, reads...)
	c.update(ch, func(ch *Change) {
		now := c.now()
		ch.State, ch.FinishedAt = StateUndone, &now
	})
}

// SetPortEnabled turns a port on or off.
func (c *Conn) SetPortEnabled(ctx context.Context, by string, n int, enabled bool) (*Change, error) {
	what := fmt.Sprintf("Port %d turned off", n)
	if enabled {
		what = fmt.Sprintf("Port %d turned on", n)
	}
	return c.portChange(ctx, by, n, "port-enabled", what, "set_port_enabled", map[string]any{"enabled": enabled}, []string{"ports", "stp"},
		func(g guard) (bool, string) {
			p, ok := g.ports[n]
			if !ok {
				return false, "the port is missing"
			}
			if !enabled {
				return !p.Enabled && !p.Up, "the port still shows on"
			}
			if !p.Enabled {
				return false, "the port still shows off"
			}
			// Back in the bridge: netifd has been seen to leave it out.
			var stp struct {
				Ports []struct {
					Port string `json:"port"`
				} `json:"ports"`
			}
			if c.readingInto("stp", &stp) {
				for _, sp := range stp.Ports {
					if m, ok := PortNumber(sp.Port); ok && m == n {
						return true, ""
					}
				}
			}
			return false, "the port has not rejoined the switch's bridge"
		})
}

// SetPortVlans sets a port's native and tagged VLANs. The management VLAN's
// membership of the port must stay as it is.
func (c *Conn) SetPortVlans(ctx context.Context, by string, n, native int, tagged []int) (*Change, error) {
	if native < 1 || native > 4094 {
		return nil, &InputError{"the native VLAN is a number from 1 to 4094"}
	}
	set := map[int]bool{}
	clean := []int{}
	for _, v := range tagged {
		if v < 1 || v > 4094 {
			return nil, &InputError{"tagged VLANs are numbers from 1 to 4094"}
		}
		if v != native && !set[v] {
			set[v] = true
			clean = append(clean, v)
		}
	}
	sort.Ints(clean)
	if len(clean) > 64 {
		return nil, &InputError{"at most 64 tagged VLANs"}
	}
	if err := c.refresh(ctx, "vlans", "status"); err != nil {
		return nil, err
	}
	g := c.guard()
	if err := g.checkPort(n); err != nil {
		return nil, err
	}
	if g.vlans == nil {
		return nil, &GuardError{"HomeHub has not read the switch's VLANs yet. Try again in a minute."}
	}
	exists := map[int]bool{}
	for _, v := range g.vlans.Vlans {
		exists[v.ID] = true
	}
	for _, v := range append([]int{native}, clean...) {
		if !exists[v] {
			return nil, &InputError{fmt.Sprintf("VLAN %d does not exist on the switch; create it in the switch's own UI first", v)}
		}
	}
	name := g.ports[n].Name
	now := "none"
	for _, m := range g.vlans.Ports[name] {
		if m.ID == g.mgmtVlan {
			now = "tagged"
			if !m.Tagged {
				now = "untagged"
			}
		}
	}
	want := "none"
	if native == g.mgmtVlan {
		want = "untagged"
	} else if set[g.mgmtVlan] {
		want = "tagged"
	}
	if now != want {
		return nil, &GuardError{fmt.Sprintf("That would change port %d's membership of VLAN %d, the switch's management VLAN. HomeHub never does.", n, g.mgmtVlan) + ownUI}
	}
	what := fmt.Sprintf("Port %d: VLAN %d untagged", n, native)
	if len(clean) > 0 {
		parts := make([]string, len(clean))
		for i, v := range clean {
			parts[i] = strconv.Itoa(v)
		}
		what += ", " + strings.Join(parts, ", ") + " tagged"
	} else {
		what += ", nothing tagged"
	}
	return c.portChange(ctx, by, n, "port-vlans", what, "set_port_vlans",
		map[string]any{"native_vlan": native, "tagged_vlans": clean}, []string{"ports", "vlans"},
		func(g guard) (bool, string) {
			if g.vlans == nil {
				return false, "the VLANs could not be read"
			}
			gotNative, gotTagged := 0, []int{}
			for _, m := range g.vlans.Ports[name] {
				if m.Tagged {
					gotTagged = append(gotTagged, m.ID)
				} else if m.Pvid || gotNative == 0 {
					gotNative = m.ID
				}
			}
			sort.Ints(gotTagged)
			if gotNative != native || fmt.Sprint(gotTagged) != fmt.Sprint(clean) {
				return false, "the port's VLANs do not show as asked"
			}
			return true, ""
		})
}

// SetPortDescription names a port; an empty text removes the name.
func (c *Conn) SetPortDescription(ctx context.Context, by string, n int, text string) (*Change, error) {
	text = strings.Join(strings.Fields(text), " ")
	if len([]rune(text)) > 64 {
		return nil, &InputError{"a port description has at most 64 characters"}
	}
	what := fmt.Sprintf("Port %d named “%s”", n, text)
	if text == "" {
		what = fmt.Sprintf("Port %d: description removed", n)
	}
	return c.portChange(ctx, by, n, "port-description", what, "set_port_description",
		map[string]any{"description": text}, []string{"ports"},
		func(g guard) (bool, string) {
			return g.ports[n].Description == text, "the description does not show as asked"
		})
}

// ---- port rules, through switchui.ctl ----------------------------------------

type runtimeState struct {
	Ports map[string]struct {
		EgressKbps  float64 `json:"egressKbps"`
		IngressKbps float64 `json:"ingressKbps"`
		MirrorFrom  string  `json:"mirrorFrom"`
	} `json:"ports"`
	Pins []struct {
		Mac  string `json:"mac"`
		Port string `json:"port"`
		Vlan int    `json:"vlan"`
	} `json:"pins"`
	Blocks []struct {
		Mac string `json:"mac"`
	} `json:"blocks"`
	Pending bool `json:"pending"`
	Tc      bool `json:"tc"`
}

func (c *Conn) runtimeState(ctx context.Context) (*runtimeState, error) {
	var raw json.RawMessage
	if err := c.call(ctx, "switchui.ctl", "runtime_state", nil, &raw); err != nil {
		return nil, err
	}
	var rs runtimeState
	if err := json.Unmarshal(raw, &rs); err != nil {
		return nil, fmt.Errorf("switchui.ctl.runtime_state: unexpected answer: %w", err)
	}
	c.mu.Lock()
	c.readings["runtime"] = reading{raw: raw, at: c.now()}
	c.mu.Unlock()
	return &rs, nil
}

func (c *Conn) ruleChange(ctx context.Context, by string, port int, action, what, method string, args map[string]any, present func(*runtimeState) bool) (*Change, error) {
	ch := newChange(c, action, what, "rules", by, port)
	if err := c.reserve(ch); err != nil {
		return nil, err
	}
	rs, err := c.runtimeState(ctx)
	if err != nil {
		c.finish(ch, StateFailed, err.Error())
		return copyChange(ch), err
	}
	if rs.Pending {
		// Someone else's staged rules: staging now would pile onto theirs, and
		// HomeHub's confirm would keep them too (§5.12).
		err := &BusyError{"Another port-rule change on the switch waits for its confirmation (from the switch's own UI or another client). HomeHub never confirms a change it did not make; try again in a minute."}
		c.finish(ch, StateFailed, err.Message)
		return copyChange(ch), err
	}
	// Labels the settings version this creates (runtime.json is in the
	// switch's history).
	if err := c.c.Write(ctx, "history_note", map[string]any{"what": what + " (HomeHub, " + by + ")", "source": "agent"}, nil); err != nil {
		c.finish(ch, StateFailed, err.Error())
		return copyChange(ch), err
	}
	var out struct {
		Token   string  `json:"token"`
		Timeout float64 `json:"timeout"`
	}
	if err := c.c.Write(ctx, method, args, &out); err != nil {
		c.finish(ch, StateFailed, err.Error())
		return copyChange(ch), err
	}
	if out.Token == "" {
		c.finish(ch, StateFailed, "the switch gave no token for the change; it undoes it by itself in a minute")
		return copyChange(ch), errors.New(ch.Message)
	}
	if out.Timeout <= 0 {
		out.Timeout = 60
	}
	c.update(ch, func(ch *Change) {
		exp := ch.StartedAt.Add(time.Duration(out.Timeout) * time.Second)
		ch.token, ch.ExpiresAt, ch.State, ch.Message = out.Token, &exp, StateVerifying, "HomeHub is checking that the rules work before it keeps them."
	})
	go c.verifyRules(ch, present)
	return copyChange(ch), nil
}

// verifyRules keeps staged rules once runtime_state shows them pending and
// in place and the uplink still has its link; runtime_confirm's ok:true is
// no proof (§4.5.2), so the state is read again after it.
func (c *Conn) verifyRules(ch *Change, present func(*runtimeState) bool) {
	ctx := c.lifetime()
	deadline := ch.ExpiresAt.Add(-c.keepMargin / 2)
	why := "the switch did not show them"
	for c.now().Before(deadline) {
		if !c.sleep(ctx, c.verifyEvery) {
			return
		}
		rs, err := c.runtimeState(ctx)
		if err != nil {
			why = "HomeHub could not read the switch again"
			continue
		}
		if !rs.Pending || !present(rs) {
			why = "the rules are not in place"
			if !rs.Pending {
				break // undone already, by the switch or someone
			}
			continue
		}
		if c.refresh(ctx, "ports", "devices") != nil {
			why = "HomeHub could not read the ports again"
			continue
		}
		g := c.guard()
		if up, ok := g.ports[g.uplink]; g.uplink == 0 || !ok || !up.Up {
			why = "the uplink lost its link"
			continue
		}
		open := false
		c.update(ch, func(ch *Change) { open = ch.State == StateVerifying })
		if !open {
			return
		}
		if err := c.c.Write(ctx, "runtime_confirm", map[string]any{"token": ch.token}, nil); err != nil {
			why = "the switch would not keep them: " + err.Error()
			break
		}
		after, err := c.runtimeState(ctx)
		if err == nil && !after.Pending && present(after) {
			c.finish(ch, StateKept, "HomeHub saw the rules working and kept them.")
			return
		}
		c.finish(ch, StateUndone, "The switch did not keep the rules (it had put the old ones back).")
		return
	}
	open := false
	c.update(ch, func(ch *Change) { open = ch.State == StateVerifying })
	if !open {
		return
	}
	var gone bool
	_ = c.c.Write(ctx, "runtime_discard", map[string]any{"token": ch.token}, &struct {
		Discarded *bool `json:"discarded"`
	}{&gone})
	c.finish(ch, StateUndone, "HomeHub did not see the rules working ("+why+"), so the old rules are back.")
}

// Discard undoes HomeHub's own pending rule change now. Port settings have
// no such call: the switch undoes them by itself when their time is up.
func (c *Conn) Discard(ctx context.Context) (Pending, error) {
	s := slotFor(c.c.base)
	s.mu.Lock()
	ch := s.cur
	if ch == nil || !ch.open() {
		s.mu.Unlock()
		return c.Pending(), &InputError{"no change of HomeHub's waits"}
	}
	if ch.Via != "rules" || ch.State != StateVerifying {
		s.mu.Unlock()
		return c.Pending(), &BusyError{"This change cannot be undone early; the switch puts the old settings back by itself at " + ch.ExpiresAt.Format("15:04:05") + " unless HomeHub keeps it."}
	}
	ch.State = StateUndoing
	token := ch.token
	s.mu.Unlock()
	if err := c.c.Write(ctx, "runtime_discard", map[string]any{"token": token}, nil); err != nil {
		c.finish(ch, StateUndoing, "HomeHub asked the switch to undo it and got: "+err.Error()+". The switch undoes it by itself when the time is up.")
		return c.Pending(), err
	}
	c.finish(ch, StateDiscarded, "Undone on request.")
	return c.Pending(), nil
}

// SetPortRules sets a port's rate limits and mirroring (0 means none).
func (c *Conn) SetPortRules(ctx context.Context, by string, n int, egressKbps, ingressKbps, mirrorFrom int) (*Change, error) {
	if egressKbps < 0 || ingressKbps < 0 || egressKbps > 100_000_000 || ingressKbps > 100_000_000 {
		return nil, &InputError{"rate limits are 0 (none) up to 100000000 kbit/s"}
	}
	if err := c.refresh(ctx, "ports", "devices"); err != nil {
		return nil, err
	}
	g := c.guard()
	if err := g.checkPort(n); err != nil {
		return nil, err
	}
	from := ""
	if mirrorFrom != 0 {
		if mirrorFrom == n {
			return nil, &InputError{"a port cannot mirror itself"}
		}
		if err := g.checkPort(mirrorFrom); err != nil {
			return nil, err
		}
		from = g.ports[mirrorFrom].Name
	}
	name := g.ports[n].Name
	parts := []string{}
	if egressKbps > 0 {
		parts = append(parts, fmt.Sprintf("out at most %d kbit/s", egressKbps))
	}
	if ingressKbps > 0 {
		parts = append(parts, fmt.Sprintf("in at most %d kbit/s", ingressKbps))
	}
	if from != "" {
		parts = append(parts, fmt.Sprintf("mirrors port %d", mirrorFrom))
	}
	what := fmt.Sprintf("Port %d: no rate limit, no mirroring", n)
	if len(parts) > 0 {
		what = fmt.Sprintf("Port %d: %s", n, strings.Join(parts, ", "))
	}
	return c.ruleChange(ctx, by, n, "port-rules", what, "port_runtime_set",
		map[string]any{"port": name, "egressKbps": egressKbps, "ingressKbps": ingressKbps, "mirrorFrom": from},
		func(rs *runtimeState) bool {
			p, ok := rs.Ports[name]
			return ok && int(p.EgressKbps) == egressKbps && int(p.IngressKbps) == ingressKbps && p.MirrorFrom == from
		})
}

// Pin fixes a MAC to a port in a VLAN.
func (c *Conn) Pin(ctx context.Context, by, mac string, n, vlan int) (*Change, error) {
	mac, err := normMac(mac)
	if err != nil {
		return nil, err
	}
	if vlan < 1 || vlan > 4094 {
		return nil, &InputError{"the VLAN is a number from 1 to 4094"}
	}
	if err := c.refresh(ctx, "ports", "devices"); err != nil {
		return nil, err
	}
	g := c.guard()
	if err := g.checkPort(n); err != nil {
		return nil, err
	}
	if err := g.checkMac(mac); err != nil {
		return nil, err
	}
	name := g.ports[n].Name
	return c.ruleChange(ctx, by, n, "pin", fmt.Sprintf("%s pinned to port %d in VLAN %d", mac, n, vlan), "pin",
		map[string]any{"mac": mac, "port": name, "vlan": vlan},
		func(rs *runtimeState) bool {
			for _, p := range rs.Pins {
				if strings.ToLower(p.Mac) == mac && p.Port == name && p.Vlan == vlan {
					return true
				}
			}
			return false
		})
}

// Unpin removes a pin.
func (c *Conn) Unpin(ctx context.Context, by, mac string, vlan int) (*Change, error) {
	mac, err := normMac(mac)
	if err != nil {
		return nil, err
	}
	if err := c.refresh(ctx, "ports", "devices"); err != nil {
		return nil, err
	}
	if err := c.guard().check(); err != nil {
		return nil, err
	}
	return c.ruleChange(ctx, by, 0, "unpin", fmt.Sprintf("%s no longer pinned in VLAN %d", mac, vlan), "unpin",
		map[string]any{"entries": []map[string]any{{"mac": mac, "vlan": vlan}}},
		func(rs *runtimeState) bool {
			for _, p := range rs.Pins {
				if strings.ToLower(p.Mac) == mac && p.Vlan == vlan {
					return false
				}
			}
			return true
		})
}

// Block drops a MAC's traffic.
func (c *Conn) Block(ctx context.Context, by, mac, note string) (*Change, error) {
	mac, err := normMac(mac)
	if err != nil {
		return nil, err
	}
	note = strings.Join(strings.Fields(note), " ")
	if len([]rune(note)) > 64 {
		return nil, &InputError{"a note has at most 64 characters"}
	}
	if err := c.refresh(ctx, "ports", "devices"); err != nil {
		return nil, err
	}
	g := c.guard()
	if err := g.checkMac(mac); err != nil {
		return nil, err
	}
	var devices devicesReading
	if c.readingInto("devices", &devices) {
		if p := portOfMac(&devices, mac); p != 0 && (p == g.uplink || p == g.homehub) {
			return nil, &GuardError{fmt.Sprintf("That device is behind port %d, which HomeHub never cuts off.", p) + ownUI}
		}
	}
	return c.ruleChange(ctx, by, 0, "block", mac+" blocked", "block", map[string]any{"mac": mac, "note": note},
		func(rs *runtimeState) bool {
			for _, b := range rs.Blocks {
				if strings.ToLower(b.Mac) == mac {
					return true
				}
			}
			return false
		})
}

// Unblock lets a MAC's traffic through again.
func (c *Conn) Unblock(ctx context.Context, by, mac string) (*Change, error) {
	mac, err := normMac(mac)
	if err != nil {
		return nil, err
	}
	if err := c.refresh(ctx, "ports", "devices"); err != nil {
		return nil, err
	}
	if err := c.guard().check(); err != nil {
		return nil, err
	}
	return c.ruleChange(ctx, by, 0, "unblock", mac+" unblocked", "unblock", map[string]any{"macs": []string{mac}},
		func(rs *runtimeState) bool {
			for _, b := range rs.Blocks {
				if strings.ToLower(b.Mac) == mac {
					return false
				}
			}
			return true
		})
}

// ---- immediate writes ----------------------------------------------------------

func (c *Conn) admin(ctx context.Context) error {
	if c.c.Role() == "" {
		// Not signed in yet: the first read tells the role.
		if err := c.refresh(ctx, "status"); err != nil {
			return err
		}
	}
	if c.c.Role() != "admin" {
		return ErrReadOnlyKey
	}
	return nil
}

// Locate blinks the switch's status light.
func (c *Conn) Locate(ctx context.Context, seconds int) (map[string]any, error) {
	if seconds < 5 || seconds > 600 {
		return nil, &InputError{"the light blinks for 5 to 600 seconds"}
	}
	if err := c.admin(ctx); err != nil {
		return nil, err
	}
	var out map[string]any
	return out, c.c.Write(ctx, "locate", map[string]any{"seconds": seconds}, &out)
}

// Alias names a device on the switch; an empty name removes it.
func (c *Conn) Alias(ctx context.Context, mac, name string) (map[string]any, error) {
	mac, err := normMac(mac)
	if err != nil {
		return nil, err
	}
	name = strings.Join(strings.Fields(name), " ")
	if len([]rune(name)) > 64 {
		return nil, &InputError{"a device name has at most 64 characters"}
	}
	if err := c.admin(ctx); err != nil {
		return nil, err
	}
	var state json.RawMessage
	if err := c.c.Write(ctx, "alias", map[string]any{"mac": mac, "name": name}, &state); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.readings["state"] = reading{raw: state, at: c.now()}
	c.mu.Unlock()
	return map[string]any{"mac": mac, "name": name}, nil
}

// Wake sends a Wake-on-LAN packet to a device the switch has seen.
func (c *Conn) Wake(ctx context.Context, mac string) (map[string]any, error) {
	mac, err := normMac(mac)
	if err != nil {
		return nil, err
	}
	if err := c.admin(ctx); err != nil {
		return nil, err
	}
	var out map[string]any
	return out, c.c.Write(ctx, "wake", map[string]any{"mac": mac, "by": "agent"}, &out)
}

// Fan sets the fan's mode; full is the safe fallback the switch also uses.
func (c *Conn) Fan(ctx context.Context, mode, profile string, fixed, pwm int) (map[string]any, error) {
	args := map[string]any{}
	switch mode {
	case "auto", "full":
	case "fixed":
		if fixed < 20 || fixed > 100 {
			return nil, &InputError{"a fixed fan speed is 20 to 100 percent"}
		}
		args["fixed"] = fixed
	default:
		return nil, &InputError{"the fan mode is auto, full or fixed"}
	}
	args["mode"] = mode
	if profile != "" {
		if profile != "quiet" && profile != "balanced" && profile != "cool" {
			return nil, &InputError{"the fan profile is quiet, balanced or cool"}
		}
		args["profile"] = profile
	}
	if pwm != 0 {
		if pwm < 1 || pwm > 3 {
			return nil, &InputError{"the fan output is 1, 2 or 3"}
		}
		args["pwm"] = pwm
	}
	if err := c.admin(ctx); err != nil {
		return nil, err
	}
	var out json.RawMessage
	if err := c.c.Write(ctx, "fan_save", args, &out); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.readings["fan"] = reading{raw: out, at: c.now()}
	c.mu.Unlock()
	return decodeObject(out), nil
}
