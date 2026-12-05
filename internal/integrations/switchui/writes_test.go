package switchui

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TheOriUHD/homehub/internal/integrations/switchui/switchuitest"
)

func adminConn(t *testing.T, role string) (*switchuitest.Switch, *clock, *Conn) {
	t.Helper()
	sw := switchuitest.New(t)
	sw.Set(func(s *switchuitest.Switch) { s.Role = role })
	ck := &clock{t: time.Now()}
	conn := testConn(t, sw, ck, nil)
	conn.verifyEvery = 2 * time.Millisecond
	conn.round(context.Background())
	return sw, ck, conn
}

// waitState waits for the open change to reach a state, moving the clock
// on by step each try.
func waitState(t *testing.T, conn *Conn, ck *clock, step time.Duration, states ...string) *Change {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p := conn.Pending()
		if p.Change != nil && slices.Contains(states, p.Change.State) {
			return p.Change
		}
		ck.Add(step)
		time.Sleep(3 * time.Millisecond)
	}
	t.Fatalf("change never reached %v: %+v", states, conn.Pending().Change)
	return nil
}

func TestGuardProtectsUplinkAndOwnPort(t *testing.T) {
	sw, _, conn := adminConn(t, "admin")
	w := conn.Writable()
	if !w.Allowed || !w.Admin || *w.UplinkPort != 3 || *w.HomehubPort != 2 || *w.ManagementVlan != 20 || !slices.Equal(w.ProtectedPorts, []int{2, 3}) {
		t.Fatalf("writable = %+v", w)
	}
	ctx := context.Background()
	for _, n := range []int{2, 3} {
		var g *GuardError
		if _, err := conn.SetPortEnabled(ctx, "owner", n, false); !errors.As(err, &g) || !strings.Contains(g.Message, "switch's own UI") {
			t.Fatalf("port %d: %v", n, err)
		}
		if _, err := conn.SetPortRules(ctx, "owner", 4, 0, 0, n); !errors.As(err, &g) {
			t.Fatalf("mirroring port %d: %v", n, err)
		}
	}
	var in *InputError
	if _, err := conn.SetPortEnabled(ctx, "owner", 9, false); !errors.As(err, &in) {
		t.Fatalf("port 9: %v", err)
	}
	var g *GuardError
	for _, mac := range []string{"02:00:00:00:00:01", "02:00:00:00:00:26", "02:00:00:00:00:AA"} {
		if _, err := conn.Block(ctx, "owner", mac, ""); !errors.As(err, &g) {
			t.Fatalf("block %s: %v", mac, err)
		}
		if _, err := conn.Pin(ctx, "owner", mac, 4, 20); !errors.As(err, &g) {
			t.Fatalf("pin %s: %v", mac, err)
		}
	}
	// A device behind the uplink is not blocked either.
	if _, err := conn.Block(ctx, "owner", "02:00:00:00:00:22", ""); !errors.As(err, &g) {
		t.Fatalf("block behind the uplink: %v", err)
	}
	if len(sw.Tools()) != 0 || len(sw.WritesMade()) != 0 {
		t.Fatalf("a refused write reached the switch: %v %v", sw.Tools(), sw.WritesMade())
	}
}

func TestGuardRefusesWhenTheUplinkIsInDoubt(t *testing.T) {
	_, _, conn := adminConn(t, "admin")
	var d map[string]any
	_ = json.Unmarshal(conn.readings["devices"].raw, &d)
	rows := d["devices"].([]any)
	for _, mac := range []string{"02:00:00:00:00:31", "02:00:00:00:00:32", "02:00:00:00:00:33"} {
		rows = append(rows, map[string]any{"mac": mac, "vlan": 20, "port": "lan1", "first": 1, "last": 2})
	}
	d["devices"] = rows
	raw, _ := json.Marshal(d)
	conn.readings["devices"] = reading{raw: raw, at: time.Now()}
	if g := conn.guard(); !strings.Contains(g.problem, "disagree") {
		t.Fatalf("problem = %q", g.problem)
	}
	if w := conn.Writable(); w.Allowed || w.Reason == nil {
		t.Fatalf("writable = %+v", w)
	}
	// No gateway in the names: unknown uplink, nothing changes.
	delete(d, "names")
	raw, _ = json.Marshal(d)
	conn.readings["devices"] = reading{raw: raw, at: time.Now()}
	if err := conn.guard().checkPort(4); err == nil || !strings.Contains(err.Error(), "gateway") {
		t.Fatalf("unknown uplink: %v", err)
	}
}

func TestReadOnlyKeyWritesNothing(t *testing.T) {
	sw, _, conn := adminConn(t, "readonly")
	ctx := context.Background()
	if _, err := conn.SetPortEnabled(ctx, "owner", 4, false); !errors.Is(err, ErrReadOnlyKey) {
		t.Fatalf("err = %v", err)
	}
	if _, err := conn.Locate(ctx, 30); !errors.Is(err, ErrReadOnlyKey) {
		t.Fatalf("err = %v", err)
	}
	if w := conn.Writable(); w.Allowed || w.Admin {
		t.Fatalf("writable = %+v", w)
	}
	if len(sw.Tools()) != 0 || len(sw.WritesMade()) != 0 {
		t.Fatal("a read-only key wrote")
	}
}

// A port change is kept only after HomeHub saw it working, with the token
// it got back.
func TestPortChangeKeptAfterTheCheck(t *testing.T) {
	sw, ck, conn := adminConn(t, "admin")
	ch, err := conn.SetPortEnabled(context.Background(), "owner", 4, false)
	if err != nil || ch.State != StateVerifying || ch.ExpiresAt == nil || ch.Via != "mcp" || *ch.Port != 4 {
		t.Fatalf("change = %+v %v", ch, err)
	}
	kept := waitState(t, conn, ck, time.Second, StateKept)
	if kept.FinishedAt == nil || !sw.PortDisabled("lan4") || sw.MCPPending() {
		t.Fatalf("kept = %+v", kept)
	}
	if c := sw.Confirms(); len(c) != 1 || c[0] == "" {
		t.Fatalf("confirms = %v", c)
	}
	// Turning it back on waits for the port to rejoin the bridge.
	if _, err := conn.SetPortEnabled(context.Background(), "owner", 4, true); err != nil {
		t.Fatal(err)
	}
	waitState(t, conn, ck, time.Second, StateKept)
	if sw.PortDisabled("lan4") {
		t.Fatal("still off")
	}
}

// When the change does not show, HomeHub never confirms: the switch undoes it.
func TestPortChangeLeftToTheSwitchsUndo(t *testing.T) {
	sw, ck, conn := adminConn(t, "admin")
	sw.KeepOutOfBridge("lan4")
	ctx := context.Background()
	if _, err := conn.SetPortEnabled(ctx, "owner", 4, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, conn, ck, time.Second, StateKept)
	if _, err := conn.SetPortEnabled(ctx, "owner", 4, true); err != nil {
		t.Fatal(err)
	}
	// One change at a time.
	var busy *BusyError
	if _, err := conn.SetPortDescription(ctx, "owner", 5, "x"); !errors.As(err, &busy) {
		t.Fatalf("second change: %v", err)
	}
	ch := waitState(t, conn, ck, 5*time.Second, StateUndoing)
	if !strings.Contains(ch.Message, "bridge") {
		t.Fatalf("message = %q", ch.Message)
	}
	waitState(t, conn, ck, 5*time.Second, StateUndone)
	if len(sw.Confirms()) != 1 {
		t.Fatalf("confirms = %v (only the first change)", sw.Confirms())
	}
	if !sw.PortDisabled("lan4") {
		t.Fatal("the switch should have put the port back off")
	}
}

func TestVlanWritesKeepTheManagementVlan(t *testing.T) {
	sw, ck, conn := adminConn(t, "admin")
	ctx := context.Background()
	var g *GuardError
	if _, err := conn.SetPortVlans(ctx, "owner", 4, 1, nil); !errors.As(err, &g) || !strings.Contains(g.Message, "VLAN 20") {
		t.Fatalf("dropping VLAN 20: %v", err)
	}
	if _, err := conn.SetPortVlans(ctx, "owner", 4, 1, []int{20}); !errors.As(err, &g) {
		t.Fatalf("VLAN 20 tagged instead of untagged: %v", err)
	}
	var in *InputError
	if _, err := conn.SetPortVlans(ctx, "owner", 4, 20, []int{99}); !errors.As(err, &in) {
		t.Fatalf("unknown VLAN: %v", err)
	}
	if len(sw.Tools()) != 0 {
		t.Fatal("a refused VLAN change reached the switch")
	}
	if _, err := conn.SetPortVlans(ctx, "owner", 4, 20, []int{1}); err != nil {
		t.Fatal(err)
	}
	waitState(t, conn, ck, time.Second, StateKept)
	o := conn.Overview()
	members := o.Vlans["ports"].(map[string]any)["lan4"].([]any)
	if len(members) != 2 {
		t.Fatalf("lan4 = %v", members)
	}
}

func TestRuleChangesKeptByState(t *testing.T) {
	sw, ck, conn := adminConn(t, "admin")
	ch, err := conn.Block(context.Background(), "owner", "02:00:00:00:00:21", "test")
	if err != nil || ch.Via != "rules" {
		t.Fatalf("%+v %v", ch, err)
	}
	waitState(t, conn, ck, time.Second, StateKept)
	if sw.RulesPending() || !slices.Equal(sw.Blocks(), []string{"02:00:00:00:00:21"}) {
		t.Fatalf("pending %v blocks %v", sw.RulesPending(), sw.Blocks())
	}
	writes := sw.WritesMade()
	if !slices.Equal(writes, []string{"history_note", "block", "runtime_confirm"}) {
		t.Fatalf("writes = %v", writes)
	}
	if n := sw.Notes(); len(n) != 1 || !strings.HasPrefix(n[0], "agent: ") || !strings.Contains(n[0], "HomeHub") {
		t.Fatalf("notes = %v", n)
	}
	if _, err := conn.SetPortRules(context.Background(), "owner", 4, 1000, 0, 0); err != nil {
		t.Fatal(err)
	}
	waitState(t, conn, ck, time.Second, StateKept)
}

// Someone else's staged rules: HomeHub stages nothing on top and confirms
// nothing.
func TestForeignPendingRulesAreLeftAlone(t *testing.T) {
	sw, _, conn := adminConn(t, "admin")
	sw.StageForeign()
	var busy *BusyError
	if _, err := conn.Block(context.Background(), "owner", "02:00:00:00:00:21", ""); !errors.As(err, &busy) {
		t.Fatalf("err = %v", err)
	}
	for _, w := range sw.WritesMade() {
		if w != "runtime_state" {
			t.Fatalf("wrote %s on top of someone else's change", w)
		}
	}
}

func TestDiscardUndoesRulesNow(t *testing.T) {
	sw, ck, conn := adminConn(t, "admin")
	conn.verifyEvery = time.Minute // the check has not come round yet
	if _, err := conn.Block(context.Background(), "owner", "02:00:00:00:00:21", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if p := conn.Pending(); p.Change == nil || p.Change.State != StateVerifying {
		t.Fatalf("pending = %+v", p.Change)
	}
	p, err := conn.Discard(context.Background())
	if err != nil || p.Change.State != StateDiscarded {
		t.Fatalf("%+v %v", p.Change, err)
	}
	if sw.RulesPending() || len(sw.Blocks()) != 0 || slices.Contains(sw.WritesMade(), "runtime_confirm") {
		t.Fatalf("pending %v blocks %v writes %v", sw.RulesPending(), sw.Blocks(), sw.WritesMade())
	}
	_ = ck
	// Port settings cannot be undone early.
	sw.IgnoreMCP()
	if _, err := conn.SetPortDescription(context.Background(), "owner", 4, "x"); err != nil {
		t.Fatal(err)
	}
	var busy *BusyError
	if _, err := conn.Discard(context.Background()); !errors.As(err, &busy) {
		t.Fatalf("discard of a port setting: %v", err)
	}
}

func TestImmediateWrites(t *testing.T) {
	sw, _, conn := adminConn(t, "admin")
	ctx := context.Background()
	if _, err := conn.Alias(ctx, "02-00-00-00-00-21", "Laptop"); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range conn.Clients().Devices {
		if d["mac"] == "02:00:00:00:00:21" {
			found = d["alias"] == "Laptop"
		}
	}
	if !found {
		t.Fatal("the alias does not show on the client")
	}
	if _, err := conn.Locate(ctx, 30); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Locate(ctx, 3); err == nil {
		t.Fatal("3 s accepted")
	}
	if _, err := conn.Wake(ctx, "02:00:00:00:00:21"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Fan(ctx, "fixed", "", 10, 0); err == nil {
		t.Fatal("10 % accepted")
	}
	if _, err := conn.Fan(ctx, "full", "", 0, 0); err != nil {
		t.Fatal(err)
	}
	if got := sw.WritesMade(); !slices.Equal(got, []string{"alias", "locate", "wake", "fan_save"}) {
		t.Fatalf("writes = %v", got)
	}
	// Immediate writes leave no settings note (it would label someone
	// else's next change).
	if len(sw.Notes()) != 0 {
		t.Fatal("note left")
	}
}
