package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TheOriUHD/homehub/internal/api"
	"github.com/TheOriUHD/homehub/internal/audit"
	"github.com/TheOriUHD/homehub/internal/auth"
	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/landing"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/vault"
	"github.com/TheOriUHD/homehub/internal/ws"
)

// End to end through the real router, session middleware and store.
// Database-backed: run with HOMEHUB_DATABASE_URL set.

const (
	landingConfigHost   = "192.0.2.77:8006"
	landingConfigToken  = "root@pam!cfg-token-id"
	landingVaultSecret  = "vault-secret-value-5f2c"
	landingHiddenSystem = "Hidden system name"
	landingHiddenCustom = "Hidden custom title"
	landingHiddenURL    = "https://hidden-custom.example/admin"
	landingHiddenGroup  = "Group of hidden tiles"
)

// landingDriver has one stored secret and counts connections, without ever
// getting one.
type landingDriver struct{ opens *atomic.Int32 }

func (landingDriver) TypeID() string        { return "proxmox" }
func (landingDriver) DisplayName() string   { return "Proxmox" }
func (landingDriver) Description() string   { return "" }
func (landingDriver) SecretNames() []string { return []string{"token"} }
func (landingDriver) Test(context.Context, map[string]any, map[string]string) integration.TestResult {
	return integration.TestResult{OK: true}
}
func (d landingDriver) Open(context.Context, integration.Instance, integration.Deps) (integration.Connection, error) {
	d.opens.Add(1)
	return nil, errors.New("no connection in this test")
}

type landingEnv struct {
	*oidcEnv
	engine *rbac.Engine
	opens  atomic.Int32
}

func newLandingEnv(t *testing.T, pool *pgxpool.Pool) *landingEnv {
	t.Helper()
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
	env := &landingEnv{engine: engine}
	manager := integration.NewManager(st, vlt, nil, ws.NewHub(logger, nil, nil), logger)
	manager.Register(landingDriver{opens: &env.opens})
	t.Cleanup(manager.Stop)
	apiSrv := api.NewServer(st, authSvc, engine, aud, set, nil, nil, vlt, manager, nil, nil, nil, nil, nil, nil, nil, t.TempDir(), logger)
	srv := httptest.NewServer(Handler(Deps{Logger: logger, Auth: authSvc, API: apiSrv, Settings: set}))
	t.Cleanup(srv.Close)
	env.oidcEnv = &oidcEnv{t: t, pool: pool, st: st, set: set, vlt: vlt, auth: authSvc, srv: srv}
	return env
}

// grantedUser is a session holding exactly the given grants.
func (e *landingEnv) grantedUser(selector string, levels ...string) *browser {
	e.t.Helper()
	u := e.user("")
	err := e.st.ReplaceUserGrants(context.Background(), u.ID, []store.GrantSpec{{Selector: selector, Levels: levels, Effect: "allow"}})
	if err != nil {
		e.t.Fatal(err)
	}
	return e.signedIn(u)
}

func (e *landingEnv) editor() *browser { return e.grantedUser(api.ResSettings, "view", "configure") }

func (e *landingEnv) system(typ, name string, config map[string]any) *store.Integration {
	e.t.Helper()
	row, err := e.st.CreateIntegration(context.Background(), typ, name, config)
	if err != nil {
		e.t.Fatal(err)
	}
	return row
}

func (e *landingEnv) publicBytes(b *browser) (*http.Response, string) {
	e.t.Helper()
	res, body := b.send(http.MethodGet, e.srv.URL+"/api/public/landing", "")
	if res.StatusCode != http.StatusOK {
		e.t.Fatalf("public landing: %d %s", res.StatusCode, body)
	}
	return res, body
}

func (e *landingEnv) layout(b *browser) api.LandingLayout {
	e.t.Helper()
	res, body := b.send(http.MethodGet, e.srv.URL+"/api/landing/layout", "")
	if res.StatusCode != http.StatusOK {
		e.t.Fatalf("layout: %d %s", res.StatusCode, body)
	}
	var out api.LandingLayout
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *landingEnv) save(b *browser, updatedAt time.Time, items any) (*http.Response, string) {
	e.t.Helper()
	body, err := json.Marshal(map[string]any{"items": items, "updatedAt": updatedAt})
	if err != nil {
		e.t.Fatal(err)
	}
	return b.send(http.MethodPut, e.srv.URL+"/api/landing/layout", string(body))
}

func (e *landingEnv) mustSave(b *browser, items any) {
	e.t.Helper()
	res, body := e.save(b, e.layout(b).UpdatedAt, items)
	if res.StatusCode != http.StatusOK {
		e.t.Fatalf("save: %d %s", res.StatusCode, body)
	}
}

// fixture is a page with something of every kind hidden, and a system whose
// config and secret must never come out.
func (e *landingEnv) fixture() (shown, hidden *store.Integration) {
	e.t.Helper()
	ctx := context.Background()
	shown = e.system("proxmox", "Shown system", map[string]any{"host": landingConfigHost, "tokenId": landingConfigToken})
	hidden = e.system("docker", landingHiddenSystem, map[string]any{"host": "tcp://192.0.2.78:2375"})
	if err := e.vlt.Seal(ctx, "integration:"+shown.ID.String(), "token", []byte(landingVaultSecret)); err != nil {
		e.t.Fatal(err)
	}
	web := "https://node-a.homehub.example.com"
	if err := e.st.SetIntegrationWebURL(ctx, shown.ID, web); err != nil {
		e.t.Fatal(err)
	}
	e.mustSave(e.editor(), []landing.Item{
		{Type: landing.TypeTile, Key: landing.IntegrationKey(hidden.ID), Hidden: true},
		{Type: landing.TypeDivider, ID: "d1", Title: "Shown divider"},
		{Type: landing.TypeTile, Key: "custom:hidden", Title: landingHiddenCustom, URL: landingHiddenURL, Icon: "lock", Hidden: true},
		{Type: landing.TypeTile, Key: "custom:shown", Title: "Shown custom", URL: "https://shown.example", Icon: "film"},
		{Type: landing.TypeGroup, ID: "g1", Title: "Shown group", Tiles: []landing.Item{
			{Type: landing.TypeTile, Key: landing.IntegrationKey(shown.ID), Title: "Renamed system"},
			{Type: landing.TypeTile, Key: "custom:h2", Title: landingHiddenCustom + " 2", URL: "https://h2.example", Icon: "lock", Hidden: true},
		}},
		{Type: landing.TypeGroup, ID: "g2", Title: landingHiddenGroup, Tiles: []landing.Item{
			{Type: landing.TypeTile, Key: "custom:h3", Title: landingHiddenCustom + " 3", URL: "https://h3.example", Icon: "lock", Hidden: true},
		}},
	})
	return shown, hidden
}

func TestPublicLandingLeaksNothing(t *testing.T) {
	e := newLandingEnv(t, oidcDatabase(t))
	shown, hidden := e.fixture()

	res, body := e.publicBytes(e.browser())
	for name, secret := range map[string]string{
		"config host":      landingConfigHost,
		"config host part": "192.0.2.77",
		"config value":     landingConfigToken,
		"vault secret":     landingVaultSecret,
		"hidden system":    landingHiddenSystem,
		"hidden system id": hidden.ID.String(),
		"hidden config":    "192.0.2.78",
		"hidden custom":    landingHiddenCustom,
		"hidden key":       "custom:hidden",
		"hidden url":       landingHiddenURL,
		"second hidden":    "h2.example",
		"third hidden":     "h3.example",
		"empty group":      landingHiddenGroup,
		"group id":         "g2",
	} {
		if strings.Contains(body, secret) {
			t.Errorf("%s reached the public answer: %s", name, body)
		}
	}

	if cc := res.Header.Get("Cache-Control"); !strings.Contains(cc, "private") {
		t.Errorf("a shared cache may keep this: Cache-Control %q", cc)
	}

	// An allow-list, not a deny-list: no field beyond the agreed ones.
	var doc map[string]any
	if err := json.Unmarshal([]byte(body), &doc); err != nil {
		t.Fatal(err)
	}
	onlyKeys(t, doc, "appName", "items", "generatedAt")
	var tiles int
	checkTile := func(raw any) {
		tile := raw.(map[string]any)
		onlyKeys(t, tile, "key", "title", "icon", "serviceUrl", "status", "modulePath", "detail", "kind", "history", "uptime24h", "uptime7d", "stats")
		tiles++
	}
	for _, raw := range doc["items"].([]any) {
		item := raw.(map[string]any)
		onlyKeys(t, item, "type", "title", "tile", "tiles")
		if tile, ok := item["tile"]; ok {
			checkTile(tile)
		}
		if group, ok := item["tiles"].([]any); ok {
			for _, tile := range group {
				checkTile(tile)
			}
		}
	}
	if tiles != 2 {
		t.Errorf("%d tiles visible, want 2: %s", tiles, body)
	}

	var page api.PublicLanding
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatal(err)
	}
	if page.AppName != "HomeHub" || len(page.Items) != 3 {
		t.Fatalf("page: %s", body)
	}
	if page.Items[0].Type != "divider" || page.Items[1].Tile == nil || page.Items[2].Type != "group" {
		t.Fatalf("order lost: %s", body)
	}
	tile := (*page.Items[2].Tiles)[0]
	if tile.Title != "Renamed system" || tile.Icon != "server" || *tile.ModulePath != "/pve/"+shown.ID.String() ||
		*tile.ServiceUrl != "https://node-a.homehub.example.com" || tile.Status != "unknown" {
		t.Errorf("system tile: %+v", tile)
	}
}

func onlyKeys(t *testing.T, doc map[string]any, allowed ...string) {
	t.Helper()
	for key := range doc {
		if !slices.Contains(allowed, key) {
			t.Errorf("unexpected public field %q", key)
		}
	}
}

// A service URL is only ever the one set by hand: the address a driver
// connects to is config, and a visitor does not get it.
func TestPublicLandingNeverDerivesAServiceURL(t *testing.T) {
	e := newLandingEnv(t, oidcDatabase(t))
	e.system("proxmox", "No URL", map[string]any{"host": landingConfigHost})
	_, body := e.publicBytes(e.browser())
	var page api.PublicLanding
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].Tile.ServiceUrl != nil || page.Items[0].Tile.ModulePath == nil {
		t.Errorf("tile: %s", body)
	}
}

func TestPublicLandingSameWithAndWithoutSession(t *testing.T) {
	e := newLandingEnv(t, oidcDatabase(t))
	e.fixture()
	_, anonymous := e.publicBytes(e.browser())
	_, viewer := e.publicBytes(e.grantedUser("nothing", "view"))
	_, editor := e.publicBytes(e.editor())
	if anonymous != viewer || anonymous != editor {
		t.Errorf("the answer depends on the session:\n%s\n%s\n%s", anonymous, viewer, editor)
	}
}

func TestPublicLandingAnswersAnAccountThatMustChangePassword(t *testing.T) {
	e := newLandingEnv(t, oidcDatabase(t))
	u := e.user("")
	if _, err := e.pool.Exec(context.Background(), `update users set must_change_password = true where id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	e.publicBytes(e.signedIn(u))
}

func TestPublicLandingCachesAndSaveRefreshes(t *testing.T) {
	e := newLandingEnv(t, oidcDatabase(t))
	b := e.browser()
	_, first := e.publicBytes(b)
	e.system("proxmox", "Added later", map[string]any{})
	if _, again := e.publicBytes(b); again != first {
		t.Errorf("not cached: %s", again)
	}
	e.mustSave(e.editor(), []landing.Item{})
	if _, fresh := e.publicBytes(b); !strings.Contains(fresh, "Added later") {
		t.Errorf("a save left the old page: %s", fresh)
	}
}

func TestPublicLandingIsRateLimited(t *testing.T) {
	e := newLandingEnv(t, oidcDatabase(t))
	b := e.browser()
	for i := range 200 {
		res, _ := b.send(http.MethodGet, e.srv.URL+"/api/public/landing", "")
		if res.StatusCode == http.StatusTooManyRequests {
			if i < 10 {
				t.Errorf("limited after only %d requests", i)
			}
			return
		}
	}
	t.Error("never limited")
}

func TestLandingLayoutEndpointsNeedConfigureOnSettings(t *testing.T) {
	e := newLandingEnv(t, oidcDatabase(t))
	layout := e.layout(e.editor())

	anonymous := e.browser()
	viewer := e.grantedUser(api.ResSettings, "view")
	for _, b := range []*browser{anonymous, viewer} {
		want := http.StatusForbidden
		if b == anonymous {
			want = http.StatusUnauthorized
		}
		if res, _ := b.send(http.MethodGet, e.srv.URL+"/api/landing/layout", ""); res.StatusCode != want {
			t.Errorf("read: %d, want %d", res.StatusCode, want)
		}
		if res, _ := e.save(b, layout.UpdatedAt, []landing.Item{}); res.StatusCode != want {
			t.Errorf("save: %d, want %d", res.StatusCode, want)
		}
		if res, _ := b.send(http.MethodGet, e.srv.URL+"/api/landing/caddy-suggestions", ""); res.StatusCode != want {
			t.Errorf("suggestions: %d, want %d", res.StatusCode, want)
		}
	}
	if n := e.count(`select count(*) from audit_log where action = 'landing.save' and outcome = 'success'`); n != 0 {
		t.Errorf("%d refused saves were recorded as saves", n)
	}
}

func TestLandingSaveMergesValidatesAndAudits(t *testing.T) {
	e := newLandingEnv(t, oidcDatabase(t))
	b := e.editor()
	first := e.system("proxmox", "First", map[string]any{})

	e.mustSave(b, []landing.Item{
		{Type: landing.TypeTile, Key: "custom:a", Title: "  Spaced  ", URL: "https://a.example", Icon: "film"},
		{Type: landing.TypeTile, Key: landing.IntegrationKey(first.ID), Hidden: true},
	})
	if n := e.count(`select count(*) from audit_log where action = 'landing.save' and resource = $1`, api.ResSettings); n != 1 {
		t.Errorf("%d audit rows", n)
	}

	// A system added after the save lands at the end, without any save.
	second := e.system("proxmox", "Second", map[string]any{})
	got := e.layout(b)
	if len(got.Items) != 3 || *got.Items[2].Key != landing.IntegrationKey(second.ID) {
		t.Fatalf("new system not at the end: %+v", got.Items)
	}
	if *got.Items[0].Title != "Spaced" || !*got.Items[1].Hidden || got.Items[2].Display.Title != "Second" {
		t.Errorf("layout: %+v", got.Items)
	}

	// Deleted disappears; what is stored is not rewritten by reading.
	if err := e.st.DeleteIntegration(context.Background(), first.ID); err != nil {
		t.Fatal(err)
	}
	got = e.layout(b)
	if len(got.Items) != 2 || *got.Items[0].Key != "custom:a" {
		t.Fatalf("deleted system kept: %+v", got.Items)
	}

	bad := []landing.Item{{Type: landing.TypeTile, Key: "custom:b", Title: "B", URL: "javascript:alert(1)", Icon: "film"}}
	if res, body := e.save(b, got.UpdatedAt, bad); res.StatusCode != http.StatusBadRequest {
		t.Errorf("a script URL: %d %s", res.StatusCode, body)
	}
}

func TestLandingSaveConflict(t *testing.T) {
	e := newLandingEnv(t, oidcDatabase(t))
	alice, bob := e.editor(), e.editor()
	loaded := e.layout(alice)

	if res, body := e.save(bob, loaded.UpdatedAt, []landing.Item{{Type: landing.TypeDivider, ID: "bob"}}); res.StatusCode != http.StatusOK {
		t.Fatalf("first save: %d %s", res.StatusCode, body)
	}
	res, body := e.save(alice, loaded.UpdatedAt, []landing.Item{{Type: landing.TypeDivider, ID: "alice"}})
	if res.StatusCode != http.StatusConflict || !strings.Contains(body, "layout_changed") {
		t.Fatalf("second save: %d %s", res.StatusCode, body)
	}
	after := e.layout(alice)
	if *after.Items[0].Id != "bob" {
		t.Errorf("the losing save landed: %+v", after.Items)
	}
	// The version a read hands out is exactly what a save needs.
	if res, body := e.save(alice, after.UpdatedAt, []landing.Item{{Type: landing.TypeDivider, ID: "alice"}}); res.StatusCode != http.StatusOK {
		t.Errorf("save from a fresh read: %d %s", res.StatusCode, body)
	}
}

func TestWebURLNeverAsksForAStoredSecret(t *testing.T) {
	e := newLandingEnv(t, oidcDatabase(t))
	ctx := context.Background()
	config := map[string]any{"host": landingConfigHost}
	row := e.system("proxmox", "Rack", config)
	if err := e.vlt.Seal(ctx, "integration:"+row.ID.String(), "token", []byte(landingVaultSecret)); err != nil {
		t.Fatal(err)
	}
	resource := "proxmox/" + row.ID.String()
	configurer := e.grantedUser(resource, "view", "configure")
	target := e.srv.URL + "/api/integrations/" + row.ID.String()
	stored := func() *string {
		t.Helper()
		fresh, err := e.st.GetIntegration(ctx, row.ID)
		if err != nil {
			t.Fatal(err)
		}
		return fresh.WebURL
	}

	// On its own: stored literally, no secret asked for, nothing reconnects.
	literal := "HTTPS://node-a.homehub.example.com/some/Path/"
	before := e.opens.Load()
	res, body := configurer.send(http.MethodPatch, target, `{"webUrl":"  `+literal+`  "}`)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("web URL alone: %d %s", res.StatusCode, body)
	}
	if got := stored(); got == nil || *got != literal {
		t.Fatalf("stored %v", got)
	}
	var api200 api.Integration
	if err := json.Unmarshal([]byte(body), &api200); err != nil {
		t.Fatal(err)
	}
	if api200.WebUrl == nil || *api200.WebUrl != literal {
		t.Errorf("answer: %s", body)
	}
	time.Sleep(50 * time.Millisecond)
	if e.opens.Load() != before {
		t.Error("setting a service URL reconnected the system")
	}

	// Saved by the edit form: the unchanged config comes along.
	res, body = configurer.send(http.MethodPatch, target,
		`{"name":"Rack","config":{"host":"`+landingConfigHost+`"},"secrets":{"token":""},"webUrl":"https://other.example"}`)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("with the form's payload: %d %s", res.StatusCode, body)
	}
	if got := stored(); got == nil || *got != "https://other.example" {
		t.Fatalf("stored %v", got)
	}

	// The rule itself is alive: a real address change still demands the secret.
	res, body = configurer.send(http.MethodPatch, target, `{"config":{"host":"192.0.2.99:8006"},"webUrl":"https://third.example"}`)
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(body, "secrets_required") {
		t.Fatalf("address change: %d %s", res.StatusCode, body)
	}
	if got := stored(); *got != "https://other.example" {
		t.Errorf("a refused edit still changed the URL: %v", *got)
	}

	for _, bad := range []string{"node-a.example", "ftp://x.example", "javascript:alert(1)", "/relative"} {
		res, body := configurer.send(http.MethodPatch, target, `{"webUrl":"`+bad+`"}`)
		if res.StatusCode != http.StatusBadRequest || !strings.Contains(body, "invalid_web_url") {
			t.Errorf("%s: %d %s", bad, res.StatusCode, body)
		}
	}

	// Empty clears, and view alone is not enough.
	if res, body := configurer.send(http.MethodPatch, target, `{"webUrl":""}`); res.StatusCode != http.StatusOK {
		t.Fatalf("clear: %d %s", res.StatusCode, body)
	}
	if got := stored(); got != nil {
		t.Errorf("not cleared: %q", *got)
	}
	viewer := e.grantedUser(resource, "view")
	if res, _ := viewer.send(http.MethodPatch, target, `{"webUrl":"https://nope.example"}`); res.StatusCode != http.StatusForbidden {
		t.Errorf("view only: %d", res.StatusCode)
	}
	other := e.grantedUser("proxmox/"+uuid.NewString(), "view", "configure")
	if res, _ := other.send(http.MethodPatch, target, `{"webUrl":"https://nope.example"}`); res.StatusCode != http.StatusForbidden {
		t.Errorf("configure on another system: %d", res.StatusCode)
	}
}
