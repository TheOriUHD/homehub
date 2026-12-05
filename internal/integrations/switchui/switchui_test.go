package switchui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/switchui/switchuitest"
	"github.com/TheOriUHD/homehub/internal/store"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func testClient(sw *switchuitest.Switch, ck *clock) *client {
	c := newClient(sw.URL, switchuitest.Key)
	c.now, c.gap = ck.Now, 0
	return c
}

func status(t *testing.T, c *client) error {
	t.Helper()
	var out map[string]any
	return c.Call(context.Background(), "switchui", "status", nil, &out)
}

// One sign-in, its session reused; after the switch ends it (an rpcd
// restart), exactly one more.
func TestSessionReusedAndRenewedOnce(t *testing.T) {
	sw := switchuitest.New(t)
	ck := &clock{t: time.Now()}
	c := testClient(sw, ck)
	for range 5 {
		if err := status(t, c); err != nil {
			t.Fatal(err)
		}
	}
	if n := sw.SignIns(); n != 1 {
		t.Fatalf("sign-ins = %d, want 1", n)
	}
	// The editor's Test with the same key shares the session.
	if res := (Driver{}).Test(context.Background(), map[string]any{"baseUrl": sw.URL}, map[string]string{"apiKey": switchuitest.Key}); !res.OK {
		t.Fatalf("test: %s", res.Message)
	}
	if n := sw.SignIns(); n != 1 {
		t.Fatalf("Test signed in again: %d", n)
	}
	ck.Add(2 * time.Hour)
	sw.Expire()
	if err := status(t, c); err != nil {
		t.Fatal(err)
	}
	if n := sw.SignIns(); n != 2 {
		t.Fatalf("sign-ins after expiry = %d, want 2", n)
	}
	if n := sw.Count("switchui.status"); n != 8 {
		t.Fatalf("status calls = %d, want 8 (one retried)", n)
	}
}

// A method a fresh session is refused is not allowed for the key: it is
// dropped and never called again, and no sign-in is spent on it.
func TestRefusedMethodIsDropped(t *testing.T) {
	sw := switchuitest.New(t)
	ck := &clock{t: time.Now()}
	c := testClient(sw, ck)
	if err := status(t, c); err != nil {
		t.Fatal(err)
	}
	sw.Set(func(s *switchuitest.Switch) { s.Denied["switchui.ctl.health"] = true })
	// An old session: one sign-in and one retry, then dropped.
	ck.Add(10 * time.Minute)
	var out map[string]any
	err := c.Call(context.Background(), "switchui.ctl", "health", nil, &out)
	var denied *DeniedError
	if !errors.As(err, &denied) {
		t.Fatalf("err = %v", err)
	}
	if sw.SignIns() != 2 || sw.Count("switchui.ctl.health") != 2 {
		t.Fatalf("sign-ins %d, health calls %d", sw.SignIns(), sw.Count("switchui.ctl.health"))
	}
	for range 3 {
		_ = c.Call(context.Background(), "switchui.ctl", "health", nil, &out)
	}
	if sw.SignIns() != 2 || sw.Count("switchui.ctl.health") != 2 {
		t.Fatalf("a dropped method was called again: sign-ins %d, health calls %d", sw.SignIns(), sw.Count("switchui.ctl.health"))
	}
	// Refused on a fresh session: dropped at once, no sign-in.
	sw.Set(func(s *switchuitest.Switch) { s.Denied["switchui.ctl.fan_status"] = true })
	if err := c.Call(context.Background(), "switchui.ctl", "fan_status", nil, &out); !errors.As(err, &denied) {
		t.Fatalf("err = %v", err)
	}
	if sw.SignIns() != 2 || sw.Count("switchui.ctl.fan_status") != 1 {
		t.Fatalf("fresh refusal: sign-ins %d, fan calls %d", sw.SignIns(), sw.Count("switchui.ctl.fan_status"))
	}
	if err := status(t, c); err != nil {
		t.Fatalf("other methods still work: %v", err)
	}
}

// A 401 stops everything for that key, the editor's Test included, and is
// never retried: wrong keys lock the address out for everyone.
func TestRevokedKeyStops(t *testing.T) {
	sw := switchuitest.New(t)
	ck := &clock{t: time.Now()}
	sw.Set(func(s *switchuitest.Switch) { s.SignInStatus = http.StatusUnauthorized })
	c := testClient(sw, ck)
	if err := status(t, c); !errors.Is(err, ErrRevoked) {
		t.Fatalf("err = %v", err)
	}
	ck.Add(time.Hour)
	for range 3 {
		if err := status(t, c); !errors.Is(err, ErrRevoked) {
			t.Fatalf("err = %v", err)
		}
	}
	res := (Driver{}).Test(context.Background(), map[string]any{"baseUrl": sw.URL}, map[string]string{"apiKey": switchuitest.Key})
	if res.OK || !strings.Contains(res.Message, "revoked or the switch was reset") {
		t.Fatalf("test: %+v", res)
	}
	if n := sw.SignIns(); n != 1 {
		t.Fatalf("sign-ins = %d, want 1", n)
	}
	if len(sw.Calls()) != 0 {
		t.Fatalf("calls after a 401: %v", sw.Calls())
	}

	// A connection on that key reports it and polls nothing.
	conn := newConn(integration.Instance{ID: uuid.New(), Type: TypeID, Name: "Core"}, c, nil, nil)
	conn.now = ck.Now
	conn.round(context.Background())
	close(conn.first)
	h := conn.Health(context.Background())
	if h.Status != integration.StatusUnreachable || !strings.Contains(h.Message, "revoked or the switch was reset") {
		t.Fatalf("health = %+v", h)
	}
	if sw.SignIns() != 1 || len(sw.Calls()) != 0 {
		t.Fatal("a revoked key was used again")
	}
}

// A 429 keeps HomeHub away for ten minutes.
func TestLockoutWaitsTenMinutes(t *testing.T) {
	sw := switchuitest.New(t)
	ck := &clock{t: time.Now()}
	sw.Set(func(s *switchuitest.Switch) { s.SignInStatus = http.StatusTooManyRequests })
	c := testClient(sw, ck)
	var locked *LockedOutError
	if err := status(t, c); !errors.As(err, &locked) {
		t.Fatalf("err = %v", err)
	}
	sw.Set(func(s *switchuitest.Switch) { s.SignInStatus = 0 })
	for _, wait := range []time.Duration{time.Second, 5 * time.Minute, 4 * time.Minute} {
		ck.Add(wait)
		if err := status(t, c); !errors.As(err, &locked) {
			t.Fatalf("after %s: err = %v", wait, err)
		}
	}
	if n := sw.SignIns(); n != 1 {
		t.Fatalf("sign-ins during the lock-out = %d", n)
	}
	ck.Add(2 * time.Minute)
	if err := status(t, c); err != nil {
		t.Fatal(err)
	}
	if n := sw.SignIns(); n != 2 {
		t.Fatalf("sign-ins = %d, want 2", n)
	}
}

// Every caller of one switch and key waits its turn: the poller, the
// editor's Test and the pages never overlap a call.
func TestCallsNeverOverlap(t *testing.T) {
	sw := switchuitest.New(t)
	sw.Set(func(s *switchuitest.Switch) { s.Delay = 15 * time.Millisecond })
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := newClient(sw.URL, switchuitest.Key)
			c.gap = 0
			for range 3 {
				if err := status(t, c); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_ = (Driver{}).Test(context.Background(), map[string]any{"baseUrl": sw.URL}, map[string]string{"apiKey": switchuitest.Key})
	}()
	wg.Wait()
	if m := sw.MaxInflight(); m != 1 {
		t.Fatalf("max calls in flight = %d", m)
	}
	if n := sw.SignIns(); n != 1 {
		t.Fatalf("sign-ins = %d", n)
	}
}

func TestOnlyReadMethodsLeaveHomeHub(t *testing.T) {
	sw := switchuitest.New(t)
	c := testClient(sw, &clock{t: time.Now()})
	for _, m := range switchuitest.Forbidden {
		object, method, _ := strings.Cut(m, ".")
		if i := strings.LastIndex(m, "."); i > 0 {
			object, method = m[:i], m[i+1:]
		}
		if err := c.Call(context.Background(), object, method, nil, nil); err == nil {
			t.Errorf("%s was allowed", m)
		}
	}
	if len(sw.Calls()) != 0 || sw.SignIns() != 0 {
		t.Fatalf("a refused method reached the switch: %v", sw.Calls())
	}
	for m := range readMethods {
		if !switchuitest.Allowed[m] {
			t.Errorf("%s is not on the §4.0 list", m)
		}
	}
}

func TestPortNumbers(t *testing.T) {
	for in, want := range map[string]int{"lan1": 1, "lan6": 6, "TE3": 3, "te4": 4, "Port 5": 5, "5": 5, "LAN2": 2} {
		if got, ok := PortNumber(in); !ok || got != want {
			t.Errorf("%q = %d %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "wan", "switch.20", "lan", "eth0x"} {
		if n, ok := PortNumber(in); ok {
			t.Errorf("%q = %d", in, n)
		}
	}
	for in, want := range map[string]int{"Port 5 module PHY": 5, "Port 1 PHY": 1, "Port 5 module": 5} {
		if got, ok := sensorPort(in); !ok || got != want {
			t.Errorf("sensor %q = %d", in, got)
		}
	}
	if _, ok := sensorPort("cpu-thermal"); ok {
		t.Error("cpu-thermal is no port")
	}
}

// memStore keeps entries the way the SQL does: one row per dedup key, a
// rewritten entry replaces the stored one.
type memStore struct {
	mu      sync.Mutex
	rows    map[string]store.SwitchEntry
	writes  int
	rollups int
}

func newMemStore() *memStore { return &memStore{rows: map[string]store.SwitchEntry{}} }

func (m *memStore) UpsertSwitchEntries(_ context.Context, _ uuid.UUID, entries []store.SwitchEntry) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var changed int64
	for _, e := range entries {
		k := e.Stream + "|" + e.Dedup
		old, ok := m.rows[k]
		if ok && string(old.Entry) == string(e.Entry) {
			continue
		}
		if !ok {
			e.ID = int64(len(m.rows) + 1)
		} else {
			e.ID = old.ID
		}
		m.rows[k] = e
		m.writes++
		changed++
	}
	return changed, nil
}

func (m *memStore) ListSwitchEntries(_ context.Context, _ uuid.UUID, q store.SwitchEntryQuery) ([]store.SwitchEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.SwitchEntry
	for _, r := range m.rows {
		if !r.T.Before(q.Since) {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memStore) LatestSwitchEntryTime(_ context.Context, _ uuid.UUID, stream string) (time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var t time.Time
	for _, r := range m.rows {
		if r.Stream == stream && r.T.After(t) {
			t = r.T
		}
	}
	return t, nil
}

func (m *memStore) PruneSwitchEntries(context.Context, time.Time) (int64, error) { return 0, nil }
func (m *memStore) LatestMetricTime(context.Context, string, string) (time.Time, error) {
	return time.Time{}, nil
}
func (m *memStore) MetricMinutes(context.Context, string, string, time.Time) ([]time.Time, error) {
	return nil, nil
}
func (m *memStore) RollupMetrics(context.Context, string, time.Duration, time.Time, time.Time) error {
	m.mu.Lock()
	m.rollups++
	m.mu.Unlock()
	return nil
}

func (m *memStore) count(stream string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, r := range m.rows {
		if r.Stream == stream {
			n++
		}
	}
	return n
}

func testConn(t *testing.T, sw *switchuitest.Switch, ck *clock, st Store) *Conn {
	t.Helper()
	c := testClient(sw, ck)
	conn := newConn(integration.Instance{ID: uuid.New(), Type: TypeID, Name: "Core"}, c, st, nil)
	conn.now = ck.Now
	sw.Set(func(s *switchuitest.Switch) { s.Now = ck.Now })
	return conn
}

// The whole plan run for an hour of simulated time: every call is on the
// §4.0 list, and none more often than the plan allows.
func TestPollingPlan(t *testing.T) {
	sw := switchuitest.New(t)
	ck := &clock{t: time.Now()}
	conn := testConn(t, sw, ck, newMemStore())
	ctx := context.Background()
	conn.resume(ctx)
	for range 360 { // one hour at the 10 s tick
		conn.round(ctx)
		ck.Add(tick)
	}
	limits := map[string]int{
		"switchui-stats.history": 360 + 1, "switchui.status": 120, "switchui.ports": 120, "switchui-stats.devices": 120,
		"switchui-stats.log": 120, "switchui-stats.events": 120, "switchui.lldp": 60, "switchui.vlans": 60,
		"switchui.ctl.stp_status": 60, "switchui.ctl.fan_status": 60, "switchui.optics": 12, "switchui.ctl.health": 12,
		"switchui.ctl.history_list": 12, "switchui.ctl.vendor_lookup": 2, "switchui.ctl.state": 12, "switchui.ctl.runtime_state": 60,
	}
	for m, n := range limits {
		if got := sw.Count(m); got > n || got == 0 {
			t.Errorf("%s called %d times in an hour, plan allows %d", m, got, n)
		}
	}
	for _, m := range sw.MethodsCalled() {
		if _, ok := limits[m]; !ok {
			t.Errorf("unplanned method %s", m)
		}
	}
	if n := sw.SignIns(); n != 1 {
		t.Errorf("sign-ins = %d", n)
	}
	// fine is incremental: the last call asked from the newest sample on.
	if args := sw.LastArgs("switchui-stats.history"); args == nil || args["since"].(float64) < float64(ck.Now().Add(-time.Minute).Unix()) {
		t.Errorf("fine since = %v", args)
	}
}

// Re-reading the log with a margin, and the switch rewriting a sign-in in
// place, keep one row per entry; the rewrite updates it.
func TestEntriesAreDeduplicated(t *testing.T) {
	sw := switchuitest.New(t)
	ck := &clock{t: time.Now()}
	st := newMemStore()
	conn := testConn(t, sw, ck, st)
	ctx := context.Background()
	conn.resume(ctx)
	conn.round(ctx)
	logs, events := st.count("log"), st.count("events")
	if logs != len(sw.Log) || events != len(sw.Events) {
		t.Fatalf("stored log %d events %d, switch has %d %d", logs, events, len(sw.Log), len(sw.Events))
	}
	// The next reads overlap (since = newest - margin).
	writes := st.writes
	ck.Add(31 * time.Second)
	conn.round(ctx)
	if args := sw.LastArgs("switchui-stats.log"); args["since"].(float64) == 0 {
		t.Fatal("the log is not read incrementally")
	}
	if st.count("log") != logs || st.writes != writes {
		t.Fatalf("re-read added rows: %d (%d writes)", st.count("log"), st.writes-writes)
	}
	// The switch folds a repeat sign-in into the same entry.
	sw.Set(func(s *switchuitest.Switch) {
		for _, e := range s.Log {
			if e["type"] == "signin" {
				e["count"], e["until"] = 3, ck.Now().Unix()
			}
		}
	})
	ck.Add(31 * time.Second)
	conn.round(ctx)
	if st.count("log") != logs || st.writes != writes+1 {
		t.Fatalf("rewritten entry: %d rows, %d writes", st.count("log"), st.writes-writes)
	}
	// Two entries of one type in the same second, for two sensors, are two.
	temps := 0
	for _, r := range st.rows {
		if r.Type == "temp-high" {
			temps++
		}
	}
	if temps != 2 {
		t.Fatalf("temp-high rows = %d", temps)
	}
	for _, r := range st.rows {
		if r.Type == "link-down" && (r.Port == nil || *r.Port != 5) {
			t.Fatalf("port number of %s", r.Entry)
		}
	}
}

func TestOverviewAndClients(t *testing.T) {
	sw := switchuitest.New(t)
	ck := &clock{t: time.Now()}
	conn := testConn(t, sw, ck, newMemStore())
	ctx := context.Background()
	conn.resume(ctx)
	conn.round(ctx)
	o := conn.Overview()
	if o.UplinkPort == nil || *o.UplinkPort != 3 || *o.UplinkBy != "gateway" {
		t.Fatalf("uplink = %v %v", o.UplinkPort, o.UplinkBy)
	}
	if len(o.Ports) != 6 || o.Ports[2]["number"] != 3 || o.Ports[2]["isUplink"] != true || o.Ports[0]["clients"] != 3 {
		t.Fatalf("ports = %v", o.Ports)
	}
	if o.Ports[0]["rxBps"] != float64(35845489) || o.Ports[0]["txBps"] != float64(21257077) || o.Ports[0]["rateAt"] != conn.fineSince {
		t.Fatalf("current rates = %v %v %v", o.Ports[0]["rxBps"], o.Ports[0]["txBps"], o.Ports[0]["rateAt"])
	}
	if o.Ports[0]["stats"] == nil || o.Ports[0]["media"] != "rj45" {
		t.Fatal("the switch's own port fields are passed through")
	}
	n := o.Lldp["neighbors"].([]any)[0].(map[string]any)
	if n["localPortNumber"] != 3 || n["name"] != "Example-Aggregation" {
		t.Fatalf("lldp = %v", n)
	}
	if o.Vlans["portNumbers"].(map[string]any)["lan3"] != 3 || o.Stp["ports"].([]any)[4].(map[string]any)["portNumber"] != 5 {
		t.Fatal("port numbers in vlans and stp")
	}
	if o.Optics["modules"].([]any)[0].(map[string]any)["portNumber"] != 5 || o.Fan == nil || o.Health == nil || o.History == nil || o.Status == nil {
		t.Fatal("optics, fan, health, history, status")
	}
	// A caller editing its copy does not touch the next one.
	o.Ports[0]["name"] = "changed"
	if conn.Overview().Ports[0]["name"] != "lan1" {
		t.Fatal("the overview shares maps with the cache")
	}

	cl := conn.Clients()
	if len(cl.Devices) != 9 {
		t.Fatalf("devices = %d", len(cl.Devices))
	}
	var gw, gone map[string]any
	for _, d := range cl.Devices {
		if d["mac"] == "02:00:00:00:00:01" && d["vlan"] == float64(20) {
			gw = d
		}
		if d["gone"] == true {
			gone = d
		}
	}
	if gw == nil || gw["vendor"] != "EXAMPLE NETWORKS INC." || gw["portNumber"] != 3 || gw["identity"] == nil || gw["ip"] != "10.20.0.1" {
		t.Fatalf("gateway row = %v", gw)
	}
	if gone == nil || gone["mac"] != "02:00:00:00:00:23" {
		t.Fatal("gone only as the switch says")
	}
	// A device the switch does not mark gone stays online however often
	// HomeHub reads.
	for _, d := range cl.Devices {
		if d["mac"] != "02:00:00:00:00:23" && d["gone"] != false {
			t.Fatalf("%v", d)
		}
	}
	raw, _ := json.Marshal(o)
	if strings.Contains(string(raw), switchuitest.Key) {
		t.Fatal("the key reached a page")
	}
}

func TestSamplesAndBackfill(t *testing.T) {
	sw := switchuitest.New(t)
	ck := &clock{t: time.Now().Truncate(time.Minute).Add(30 * time.Second)}
	st := newMemStore()
	conn := testConn(t, sw, ck, st)
	ctx := context.Background()
	conn.resume(ctx)
	conn.round(ctx)
	samples, _ := conn.Collect(ctx)
	byMetric := map[string]int{}
	for _, s := range samples {
		byMetric[s.Resource[strings.LastIndex(s.Resource, "/")+1:]+" "+s.Metric]++
	}
	// 13 fine samples in the last minute (the fake keeps 60 s) plus the
	// coarse minutes nothing covered (the fake keeps 30).
	if byMetric["3 rx_bps"] < 13 || byMetric["3 tx_bps"] != byMetric["3 rx_bps"] {
		t.Fatalf("port 3 = %v", byMetric)
	}
	for _, m := range []string{"3 link", "3 speed_mbps", "1 temperature", "5 temperature", "3 clients"} {
		if byMetric[m] != 1 {
			t.Errorf("%s = %d", m, byMetric[m])
		}
	}
	coarseMinutes := byMetric["3 rx_bps"] - 13
	if coarseMinutes < 20 {
		t.Fatalf("back-filled minutes = %d", coarseMinutes)
	}
	// The back-filled window gets rolled up on the next hand-over.
	_, _ = conn.Collect(ctx)
	if st.rollups == 0 {
		t.Fatal("back-filled samples were never rolled up")
	}
	// The next fine read starts after the newest sample: nothing repeats.
	ck.Add(tick)
	conn.round(ctx)
	more, _ := conn.Collect(ctx)
	seen := map[string]bool{}
	for _, s := range append(samples, more...) {
		if s.Metric != "rx_bps" {
			continue
		}
		k := s.Resource + s.TS.String()
		if seen[k] {
			t.Fatalf("sample repeated: %s %s", s.Resource, s.TS)
		}
		seen[k] = true
	}
}

func TestProblems(t *testing.T) {
	sw := switchuitest.New(t)
	ck := &clock{t: time.Now()}
	conn := testConn(t, sw, ck, newMemStore())
	ctx := context.Background()
	if _, ready := conn.Problems(ck.Now()); ready {
		t.Fatal("ready before the first read")
	}
	conn.resume(ctx)
	conn.round(ctx)
	problems, ready := conn.Problems(ck.Now())
	if !ready {
		t.Fatal("not ready")
	}
	keys := func(ps []Problem) []string {
		var out []string
		for _, p := range ps {
			out = append(out, p.Key[strings.Index(p.Key, ":")+38:]+"="+p.Severity)
		}
		sort.Strings(out)
		return out
	}
	got := strings.Join(keys(problems), " ")
	for _, want := range []string{"port:2:errors=info", "temp:Port 5 module PHY=warning", "temp:Port 1 PHY=warning", "health:backup=warning"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if strings.Contains(got, ":down") {
		t.Fatalf("no port is down: %s", got)
	}

	// The uplink loses its link: nothing for two minutes, then critical.
	now := ck.Now().Unix()
	sw.Set(func(s *switchuitest.Switch) {
		s.Log = append(s.Log, map[string]any{"t": now, "type": "link-down", "port": "lan3", "speed": nil})
		s.Down["lan3"] = true
	})
	ck.Add(31 * time.Second)
	conn.round(ctx)
	if got := strings.Join(keys(first(conn.Problems(ck.Now()))), " "); strings.Contains(got, "port:3:down") {
		t.Fatalf("down too early: %s", got)
	}
	ck.Add(2 * time.Minute)
	conn.round(ctx)
	if got := strings.Join(keys(first(conn.Problems(ck.Now()))), " "); !strings.Contains(got, "port:3:down=critical") {
		t.Fatalf("uplink down: %s", got)
	}
	// Back up: held for five minutes, so a bounce is one signal.
	sw.Set(func(s *switchuitest.Switch) {
		s.Log = append(s.Log, map[string]any{"t": ck.Now().Unix(), "type": "link-up", "port": "lan3", "speed": 10000})
		delete(s.Down, "lan3")
	})
	ck.Add(31 * time.Second)
	conn.round(ctx)
	if got := strings.Join(keys(first(conn.Problems(ck.Now()))), " "); !strings.Contains(got, "port:3:down") {
		t.Fatalf("released at once: %s", got)
	}
	ck.Add(6 * time.Minute)
	conn.round(ctx)
	if got := strings.Join(keys(first(conn.Problems(ck.Now()))), " "); strings.Contains(got, "port:3:down") {
		t.Fatalf("never released: %s", got)
	}
}

func first(p []Problem, _ bool) []Problem { return p }

func TestHealth(t *testing.T) {
	sw := switchuitest.New(t)
	ck := &clock{t: time.Now()}
	conn := testConn(t, sw, ck, nil)
	ctx := context.Background()
	conn.round(ctx)
	close(conn.first)
	if h := conn.Health(ctx); h.Status != integration.StatusConnected || h.Message != "" {
		t.Fatalf("health = %+v", h)
	}
	sw.Close()
	ck.Add(2 * time.Minute)
	conn.due = map[string]time.Time{}
	conn.round(ctx)
	if h := conn.Health(ctx); h.Status != integration.StatusUnreachable {
		t.Fatalf("health with the switch gone = %+v", h)
	}
}

func TestAdminKeyIsAccepted(t *testing.T) {
	sw := switchuitest.New(t)
	sw.Set(func(s *switchuitest.Switch) { s.Role = "admin" })
	res := (Driver{}).Test(context.Background(), map[string]any{"baseUrl": sw.URL}, map[string]string{"apiKey": switchuitest.Key})
	if !res.OK || !strings.Contains(res.Message, "admin key") {
		t.Fatalf("test = %+v", res)
	}
}
