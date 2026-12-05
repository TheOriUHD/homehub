package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/TheOriUHD/homehub/internal/api"
	"github.com/TheOriUHD/homehub/internal/audit"
	"github.com/TheOriUHD/homehub/internal/auth"
	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/switchui"
	"github.com/TheOriUHD/homehub/internal/integrations/switchui/switchuitest"
	"github.com/TheOriUHD/homehub/internal/metrics"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/vault"
	"github.com/TheOriUHD/homehub/internal/ws"
)

// The Network app's four endpoints through the real router, sessions and
// RBAC, with the real switch driver polling the fake switch and storing into
// the real database. Database-backed: run with HOMEHUB_DATABASE_URL set.
func TestSwitchThroughTheRealRouter(t *testing.T) {
	pool := oidcDatabase(t)
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := store.New(pool)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	vlt, err := vault.Open(pool, t.TempDir(), base64.StdEncoding.EncodeToString(key), logger)
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	aud := audit.New(st, logger)
	authSvc := auth.New(st, vlt, aud, set, logger)
	engine := rbac.NewEngine(st)
	manager := integration.NewManager(st, vlt, metrics.New(st, nil, logger), ws.NewHub(logger, nil, nil), logger)
	manager.Register(switchui.Driver{Store: st, Logger: logger})
	t.Cleanup(manager.Stop)
	apiSrv := api.NewServer(st, authSvc, engine, aud, set, nil, nil, vlt, manager, nil, nil, nil, nil, nil, nil, nil, t.TempDir(), logger)
	srv := httptest.NewServer(Handler(Deps{Logger: logger, Auth: authSvc, API: apiSrv, Settings: set}))
	t.Cleanup(srv.Close)
	e := &oidcEnv{t: t, pool: pool, st: st, set: set, vlt: vlt, auth: authSvc, srv: srv}

	sw := switchuitest.New(t)
	row, err := st.CreateIntegration(ctx, switchui.TypeID, "Core", map[string]any{"baseUrl": sw.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := vlt.Seal(ctx, "integration:"+row.ID.String(), "apiKey", []byte(switchuitest.Key)); err != nil {
		t.Fatal(err)
	}
	manager.Apply(ctx, row.ID)

	resource := switchui.TypeID + "/" + row.ID.String()
	base := srv.URL + "/api/switch/" + row.ID.String()
	grant := func(selectors ...string) *browser {
		u := e.user("")
		specs := []store.GrantSpec{}
		for _, sel := range selectors {
			specs = append(specs, store.GrantSpec{Selector: sel, Levels: []string{"view"}, Effect: "allow"})
		}
		if err := st.ReplaceUserGrants(ctx, u.ID, specs); err != nil {
			t.Fatal(err)
		}
		return e.signedIn(u)
	}
	all := grant(resource)
	port1 := grant(resource + "/port/1")
	nobody := grant()
	get := func(b *browser, path string, out any) int {
		t.Helper()
		res, body := b.send(http.MethodGet, base+path, "")
		if strings.Contains(body, switchuitest.Key) || strings.Contains(body, "ubus_rpc_session") {
			t.Fatalf("%s leaked the key or a session", path)
		}
		if out != nil && res.StatusCode == http.StatusOK {
			if err := json.Unmarshal([]byte(body), out); err != nil {
				t.Fatalf("%s: %v %s", path, err, body)
			}
		}
		return res.StatusCode
	}

	// Wait for the first round and the first hand-over of samples.
	var ov api.SwitchOverview
	deadline := time.Now().Add(15 * time.Second)
	for {
		if get(all, "/overview", &ov) == http.StatusOK && len(ov.Ports) == 6 && ov.Status != nil {
			var tr api.SwitchTraffic
			if get(all, "/traffic?range=15m", &tr) == http.StatusOK && len(tr.Series) == 6 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("the switch never showed up: %+v", ov)
		}
		time.Sleep(100 * time.Millisecond)
	}

	if res, _ := e.browser().send(http.MethodGet, base+"/overview", ""); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", res.StatusCode)
	}
	for _, p := range []string{"/overview", "/clients", "/events", "/traffic"} {
		if code := get(nobody, p, nil); code != http.StatusNotFound {
			t.Fatalf("no grant %s: %d", p, code)
		}
	}

	// Overview: the whole switch, or one port and nothing that spans ports.
	if ov.UplinkPort == nil || *ov.UplinkPort != 3 || ov.Ports[0].Number != 1 || ov.Ports[0].AdditionalProperties["stats"] == nil {
		t.Fatalf("overview = %+v", ov)
	}
	if ov.Lldp == nil || ov.Vlans == nil || ov.Stp == nil || ov.Fan == nil || ov.Health == nil || ov.Optics == nil || ov.SettingsHistory == nil {
		t.Fatal("a part of the overview is missing")
	}
	var one api.SwitchOverview
	if get(port1, "/overview", &one) != http.StatusOK || len(one.Ports) != 1 || one.Ports[0].Number != 1 {
		t.Fatalf("port grant overview = %+v", one.Ports)
	}
	if one.Status != nil || one.Vlans != nil || one.Stp != nil || one.Fan != nil || one.Health != nil || one.UplinkPort != nil {
		t.Fatal("a port grant saw what spans ports")
	}
	if n := (*one.Lldp)["neighbors"].([]any); len(n) != 0 {
		t.Fatalf("a port grant saw port 3's neighbour: %v", n)
	}

	// Clients.
	var cl api.SwitchClients
	if get(all, "/clients", &cl) != http.StatusOK || len(cl.Devices) != 9 {
		t.Fatalf("clients = %d", len(cl.Devices))
	}
	if get(port1, "/clients", &cl) != http.StatusOK || len(cl.Devices) != 3 {
		t.Fatalf("port grant clients = %d", len(cl.Devices))
	}
	for _, d := range cl.Devices {
		if d["portNumber"] != float64(1) {
			t.Fatalf("another port's device: %v", d)
		}
	}

	// Events: from HomeHub's store, paged, cut to the grant.
	var ev api.SwitchEvents
	if get(all, "/events?limit=1000", &ev) != http.StatusOK || len(ev.Entries) != len(sw.Log)+len(sw.Events) || ev.NextCursor != nil {
		t.Fatalf("events = %d", len(ev.Entries))
	}
	seen := map[int64]bool{}
	cursor := ""
	for pages := 0; ; pages++ {
		var page api.SwitchEvents
		path := "/events?limit=4"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		if get(all, path, &page) != http.StatusOK {
			t.Fatal("page")
		}
		for _, entry := range page.Entries {
			if seen[entry.Seq] {
				t.Fatalf("entry %d on two pages", entry.Seq)
			}
			seen[entry.Seq] = true
		}
		if page.NextCursor == nil || pages > 10 {
			break
		}
		cursor = *page.NextCursor
	}
	if len(seen) != len(ev.Entries) {
		t.Fatalf("paged %d of %d", len(seen), len(ev.Entries))
	}
	if get(all, "/events?types=link-down,link-up&stream=log", &ev) != http.StatusOK || len(ev.Entries) != 2 || *ev.Entries[0].PortNumber != 5 {
		t.Fatalf("filtered events = %+v", ev.Entries)
	}
	if get(port1, "/events", &ev) != http.StatusOK || len(ev.Entries) != 1 || ev.Entries[0].Type != "device-seen" {
		t.Fatalf("port grant events = %+v", ev.Entries)
	}
	if code := get(all, "/events?cursor=nonsense", nil); code != http.StatusBadRequest {
		t.Fatalf("bad cursor: %d", code)
	}

	// Traffic, from the metric store.
	var tr api.SwitchTraffic
	if get(all, "/traffic?range=1h&port=all", &tr) != http.StatusOK || len(tr.Series) != 6 || len(tr.System) == 0 || tr.Step != 15 {
		t.Fatalf("traffic = %d series, %d system", len(tr.Series), len(tr.System))
	}
	if p := tr.Series[0].Points[len(tr.Series[0].Points)-1]; p.Rx == nil || *p.Rx != 35845489 {
		t.Fatalf("port 1 point = %+v", p)
	}
	if get(port1, "/traffic?range=15m", &tr) != http.StatusOK || len(tr.Series) != 1 || tr.Series[0].Port != 1 || len(tr.System) != 0 {
		t.Fatalf("port grant traffic = %+v", tr)
	}
	if code := get(port1, "/traffic?port=3", nil); code != http.StatusNotFound {
		t.Fatalf("hidden port's traffic: %d", code)
	}
	if code := get(all, "/traffic?range=1w", nil); code != http.StatusBadRequest {
		t.Fatalf("bad range: %d", code)
	}
	if code := get(all, "/traffic?range=1d&port=TE2", &tr); code != http.StatusOK || len(tr.Series) != 1 || tr.Series[0].Port != 2 {
		t.Fatalf("1d port 2: %d %+v", code, tr.Series)
	}

	// The switch saw one sign-in and never two calls at once.
	if n := sw.SignIns(); n != 1 {
		t.Fatalf("sign-ins = %d", n)
	}
	if m := sw.MaxInflight(); m != 1 {
		t.Fatalf("calls in flight = %d", m)
	}
	conn, err := manager.Connection(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if h := conn.Health(ctx); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
}

// Writes through the real router: configure is needed (on the port for port
// changes), confirm: true is needed, HomeHub's guard holds whatever the
// browser sends, a change is kept only after HomeHub saw it working, and
// every attempt is in the audit log. Database-backed.
func TestSwitchWritesThroughTheRealRouter(t *testing.T) {
	pool := oidcDatabase(t)
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := store.New(pool)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	vlt, err := vault.Open(pool, t.TempDir(), base64.StdEncoding.EncodeToString(key), logger)
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	aud := audit.New(st, logger)
	authSvc := auth.New(st, vlt, aud, set, logger)
	engine := rbac.NewEngine(st)
	manager := integration.NewManager(st, vlt, metrics.New(st, nil, logger), ws.NewHub(logger, nil, nil), logger)
	manager.Register(switchui.Driver{Store: st, Logger: logger})
	t.Cleanup(manager.Stop)
	apiSrv := api.NewServer(st, authSvc, engine, aud, set, nil, nil, vlt, manager, nil, nil, nil, nil, nil, nil, nil, t.TempDir(), logger)
	srv := httptest.NewServer(Handler(Deps{Logger: logger, Auth: authSvc, API: apiSrv, Settings: set}))
	t.Cleanup(srv.Close)
	e := &oidcEnv{t: t, pool: pool, st: st, set: set, vlt: vlt, auth: authSvc, srv: srv}

	sw := switchuitest.New(t)
	sw.Set(func(s *switchuitest.Switch) { s.Role = "admin" })
	row, err := st.CreateIntegration(ctx, switchui.TypeID, "Core", map[string]any{"baseUrl": sw.URL})
	if err != nil {
		t.Fatal(err)
	}
	if err := vlt.Seal(ctx, "integration:"+row.ID.String(), "apiKey", []byte(switchuitest.Key)); err != nil {
		t.Fatal(err)
	}
	manager.Apply(ctx, row.ID)
	resource := switchui.TypeID + "/" + row.ID.String()
	base := srv.URL + "/api/switch/" + row.ID.String()
	grant := func(levels []string, selectors ...string) *browser {
		u := e.user("")
		specs := []store.GrantSpec{}
		for _, sel := range selectors {
			specs = append(specs, store.GrantSpec{Selector: sel, Levels: levels, Effect: "allow"})
		}
		if err := st.ReplaceUserGrants(ctx, u.ID, specs); err != nil {
			t.Fatal(err)
		}
		return e.signedIn(u)
	}
	viewer := grant([]string{"view"}, resource)
	port4 := grant([]string{"view", "configure"}, resource+"/port/4")
	admin := grant([]string{"view", "configure"}, resource)
	post := func(b *browser, path, body string) (int, string) {
		t.Helper()
		res, out := b.send(http.MethodPost, base+path, body, "Content-Type", "application/json")
		if strings.Contains(out, switchuitest.Key) {
			t.Fatal("the key leaked")
		}
		return res.StatusCode, out
	}
	var ov api.SwitchOverview
	deadline := time.Now().Add(15 * time.Second)
	for {
		res, body := admin.send(http.MethodGet, base+"/overview", "")
		if res.StatusCode == http.StatusOK && json.Unmarshal([]byte(body), &ov) == nil && ov.Writable.Allowed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never writable: %+v", ov.Writable)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if *ov.Writable.UplinkPort != 3 || *ov.Writable.HomehubPort != 2 || ov.Runtime == nil {
		t.Fatalf("writable = %+v runtime %v", ov.Writable, ov.Runtime)
	}

	if code, _ := post(viewer, "/ports/4/enabled", `{"confirm":true,"enabled":false}`); code != http.StatusForbidden {
		t.Fatalf("view only: %d", code)
	}
	if code, _ := post(port4, "/ports/5/enabled", `{"confirm":true,"enabled":false}`); code != http.StatusForbidden {
		t.Fatalf("another port's grant: %d", code)
	}
	if code, body := post(port4, "/ports/4/enabled", `{"enabled":false}`); code != http.StatusBadRequest || !strings.Contains(body, "confirm_required") {
		t.Fatalf("no confirm: %d %s", code, body)
	}
	for _, p := range []string{"/ports/3/enabled", "/ports/2/enabled"} {
		if code, body := post(admin, p, `{"confirm":true,"enabled":false}`); code != http.StatusConflict || !strings.Contains(body, "switch_guard") {
			t.Fatalf("%s: %d %s", p, code, body)
		}
	}
	if code, body := post(admin, "/blocks", `{"confirm":true,"mac":"02:00:00:00:00:01"}`); code != http.StatusConflict || !strings.Contains(body, "switch_guard") {
		t.Fatalf("blocking the gateway: %d %s", code, body)
	}
	if code, body := post(admin, "/ports/4/vlans", `{"confirm":true,"native":1}`); code != http.StatusConflict || !strings.Contains(body, "VLAN 20") {
		t.Fatalf("dropping the management VLAN: %d %s", code, body)
	}
	if len(sw.Tools()) != 0 {
		t.Fatalf("a refused change reached the switch: %v", sw.Tools())
	}

	// A permitted change: live at once, kept after the check.
	code, body := post(port4, "/ports/4/description", `{"confirm":true,"description":"Printer"}`)
	var pend api.SwitchPending
	if code != http.StatusAccepted || json.Unmarshal([]byte(body), &pend) != nil || pend.Change == nil || pend.Change.State != "verifying" || pend.Change.ExpiresAt == nil {
		t.Fatalf("description: %d %s", code, body)
	}
	if code, body := post(admin, "/ports/5/description", `{"confirm":true,"description":"x"}`); code != http.StatusConflict || !strings.Contains(body, "switch_busy") {
		t.Fatalf("second change while one waits: %d %s", code, body)
	}
	deadline = time.Now().Add(20 * time.Second)
	for pend.Change.State != "kept" {
		if time.Now().After(deadline) {
			t.Fatalf("never kept: %+v", pend.Change)
		}
		time.Sleep(200 * time.Millisecond)
		res, b := port4.send(http.MethodGet, base+"/pending", "")
		if res.StatusCode != http.StatusOK || json.Unmarshal([]byte(b), &pend) != nil || pend.Change == nil {
			t.Fatalf("pending: %d %s", res.StatusCode, b)
		}
	}
	if sw.Description("lan4") != "Printer" || len(sw.Confirms()) != 1 || sw.MCPPending() {
		t.Fatalf("switch: %q %v", sw.Description("lan4"), sw.Confirms())
	}

	// Immediate writes.
	if code, body := post(admin, "/aliases", `{"confirm":true,"mac":"02:00:00:00:00:21","name":"Laptop"}`); code != http.StatusOK {
		t.Fatalf("alias: %d %s", code, body)
	}
	res, b := admin.send(http.MethodGet, base+"/clients", "")
	if res.StatusCode != http.StatusOK || !strings.Contains(b, `"alias":"Laptop"`) {
		t.Fatalf("clients after alias: %s", b)
	}
	if code, body := post(admin, "/locate", `{"confirm":true,"seconds":30}`); code != http.StatusOK {
		t.Fatalf("locate: %d %s", code, body)
	}
	if code, _ := post(port4, "/locate", `{"confirm":true,"seconds":30}`); code != http.StatusForbidden {
		t.Fatalf("locate with a port grant: %d", code)
	}
	if code, body := post(admin, "/pending/discard", `{"confirm":true}`); code != http.StatusBadRequest {
		t.Fatalf("discard with nothing pending: %d %s", code, body)
	}

	var n int
	if err := pool.QueryRow(ctx, `select count(*) from audit_log where action like 'switch.%'`).Scan(&n); err != nil || n < 10 {
		t.Fatalf("audit rows = %d %v", n, err)
	}
	if err := pool.QueryRow(ctx, `select count(*) from audit_log where action = 'switch.port.enabled' and outcome = 'denied'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("denied rows = %d %v", n, err)
	}
	if m := sw.MaxInflight(); m != 1 {
		t.Fatalf("calls in flight = %d", m)
	}
}
