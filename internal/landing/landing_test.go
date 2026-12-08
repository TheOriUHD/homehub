package landing

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/netguard"
	"github.com/TheOriUHD/homehub/internal/store"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestIconsMatchFrontend(t *testing.T) {
	raw, err := os.ReadFile("../../web/src/lib/landing-icons.ts")
	if err != nil {
		t.Fatal(err)
	}
	var front []string
	for _, m := range regexp.MustCompile(`(?m)^\s+"([a-z0-9-]+)":`).FindAllSubmatch(raw, -1) {
		front = append(front, string(m[1]))
	}
	slices.Sort(front)
	if !slices.Equal(front, Icons) {
		t.Errorf("icon lists differ:\n go: %v\n ts: %v", Icons, front)
	}
	if !slices.IsSorted(Icons) {
		t.Error("Icons must stay sorted: KnownIcon searches it")
	}
	for _, icon := range typeIcons {
		if !KnownIcon(icon) {
			t.Errorf("system icon %q is not in the curated list", icon)
		}
	}
	if !KnownIcon(DefaultIcon) || !KnownIcon(SystemIcon("something-new")) {
		t.Error("the fallback icons must be in the curated list")
	}
}

func TestParseServiceURL(t *testing.T) {
	kept := map[string]string{
		"https://node-a.homehub.example.com":     "https://node-a.homehub.example.com",
		"  https://node-a.homehub.example.com\n": "https://node-a.homehub.example.com",
		"http://192.168.1.67:8006":               "http://192.168.1.67:8006",
		"https://EXAMPLE.com/Path/?a=1#frag":     "https://EXAMPLE.com/Path/?a=1#frag",
		"HTTPS://example.com":                    "HTTPS://example.com",
		"https://example.com/":                   "https://example.com/",
		"":                                       "",
		"   ":                                    "",
	}
	for in, want := range kept {
		got, err := ParseServiceURL(in)
		if err != nil || got != want {
			t.Errorf("ParseServiceURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"example.com", "//example.com", "/relative", "ftp://example.com", "javascript:alert(1)",
		"data:text/html,x", "http://", "https://:8006", "http:example.com", "https://exa mple.com",
		"https://" + strings.Repeat("a", MaxURLLen),
	} {
		if got, err := ParseServiceURL(bad); err == nil {
			t.Errorf("ParseServiceURL(%q) = %q, want an error", bad, got)
		}
	}
}

func TestCleanAcceptsAndTrims(t *testing.T) {
	sys := IntegrationKey(uuid.New())
	got, err := Clean([]Item{
		{Type: TypeTile, Key: sys, Hidden: true, Title: "  Rack  "},
		{Type: TypeDivider, ID: "d1", Title: " Below "},
		{Type: TypeDivider, ID: "d2"},
		{Type: TypeGroup, ID: "g1", Title: "Media", Tiles: []Item{
			{Type: TypeTile, Key: "custom:abc", Title: "Plex", URL: " https://plex.lan ", Icon: "film"},
			{Type: TypeTile, Key: "caddy:app.example.com", URL: "https://app.example.com"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Title != "Rack" || got[1].Title != "Below" || got[3].Tiles[0].URL != "https://plex.lan" {
		t.Errorf("not cleaned: %+v", got)
	}
}

func TestCleanRefuses(t *testing.T) {
	sys := IntegrationKey(uuid.New())
	custom := func(mut func(*Item)) Item {
		item := Item{Type: TypeTile, Key: "custom:a", Title: "A", URL: "https://a.lan", Icon: "globe"}
		mut(&item)
		return item
	}
	longTitle := strings.Repeat("x", MaxTitleLen+1)
	cases := map[string][]Item{
		"unknown type":        {{Type: "hero"}},
		"tile without key":    {{Type: TypeTile}},
		"unknown key kind":    {{Type: TypeTile, Key: "module:pve"}},
		"bad system key":      {{Type: TypeTile, Key: "integration:not-a-uuid"}},
		"bad custom id":       {custom(func(i *Item) { i.Key = "custom:../x" })},
		"bad caddy host":      {{Type: TypeTile, Key: "caddy:a b", URL: "https://x"}},
		"duplicate key":       {custom(func(*Item) {}), custom(func(*Item) {})},
		"duplicate across":    {custom(func(*Item) {}), {Type: TypeGroup, ID: "g", Title: "G", Tiles: []Item{custom(func(*Item) {})}}},
		"custom no title":     {custom(func(i *Item) { i.Title = "  " })},
		"custom no url":       {custom(func(i *Item) { i.URL = "" })},
		"custom relative url": {custom(func(i *Item) { i.URL = "/admin" })},
		"custom script url":   {custom(func(i *Item) { i.URL = "javascript:alert(1)" })},
		"custom unknown icon": {custom(func(i *Item) { i.Icon = "not-an-icon" })},
		"custom no icon":      {custom(func(i *Item) { i.Icon = "" })},
		"caddy unknown icon":  {{Type: TypeTile, Key: "caddy:a.lan", URL: "https://a.lan", Icon: "../evil"}},
		"long title":          {custom(func(i *Item) { i.Title = longTitle })},
		"system with url":     {{Type: TypeTile, Key: sys, URL: "https://x.lan"}},
		"system with icon":    {{Type: TypeTile, Key: sys, Icon: "globe"}},
		"tile with tiles":     {custom(func(i *Item) { i.Tiles = []Item{} })},
		"divider without id":  {{Type: TypeDivider}},
		"divider with url":    {{Type: TypeDivider, ID: "d", URL: "https://x"}},
		"divider hidden":      {{Type: TypeDivider, ID: "d", Hidden: true}},
		"group without title": {{Type: TypeGroup, ID: "g"}},
		"group without id":    {{Type: TypeGroup, Title: "G"}},
		"duplicate ids":       {{Type: TypeDivider, ID: "x"}, {Type: TypeGroup, ID: "x", Title: "G"}},
		"group in group":      {{Type: TypeGroup, ID: "g", Title: "G", Tiles: []Item{{Type: TypeGroup, ID: "h", Title: "H"}}}},
		"divider in group":    {{Type: TypeGroup, ID: "g", Title: "G", Tiles: []Item{{Type: TypeDivider, ID: "h"}}}},
	}
	for name, items := range cases {
		if _, err := Clean(items); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestCleanBoundsItemCount(t *testing.T) {
	var flat []Item
	for i := range MaxItems + 1 {
		flat = append(flat, Item{Type: TypeDivider, ID: uuid.NewString()[:8] + string(rune('a'+i%26))})
	}
	if _, err := Clean(flat); err == nil {
		t.Error("a page over the limit was accepted")
	}
	if _, err := Clean(flat[:MaxItems]); err != nil {
		t.Errorf("a page at the limit was refused: %v", err)
	}
	// Nesting does not get around the bound.
	if _, err := Clean([]Item{{Type: TypeGroup, ID: "g", Title: "G", Tiles: make([]Item, MaxItems+1)}}); err == nil {
		t.Error("a group over the limit was accepted")
	}
}

func TestMerge(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	kept := store.Integration{ID: uuid.New(), Name: "Zulu", CreatedAt: t0}
	inGroup := store.Integration{ID: uuid.New(), Name: "Yankee", CreatedAt: t0}
	older := store.Integration{ID: uuid.New(), Name: "Whiskey", CreatedAt: t0.Add(time.Hour)}
	newer := store.Integration{ID: uuid.New(), Name: "Alpha", CreatedAt: t0.Add(2 * time.Hour)}
	gone := IntegrationKey(uuid.New())
	goneInGroup := IntegrationKey(uuid.New())

	stored := []Item{
		{Type: TypeTile, Key: gone},
		{Type: TypeTile, Key: IntegrationKey(kept.ID), Hidden: true, Title: "Mine"},
		{Type: TypeDivider, ID: "d"},
		{Type: TypeTile, Key: "custom:a", Title: "A", URL: "https://a.lan", Icon: "globe"},
		{Type: TypeGroup, ID: "g", Title: "G", Tiles: []Item{
			{Type: TypeTile, Key: goneInGroup},
			{Type: TypeTile, Key: IntegrationKey(inGroup.ID)},
		}},
		{Type: TypeGroup, ID: "e", Title: "Emptied", Tiles: []Item{{Type: TypeTile, Key: gone + "x"}}},
	}
	// Listed by name, as the store does, to prove the order is by age.
	got := Merge(stored, []store.Integration{newer, older, inGroup, kept})

	var keys []string
	for _, item := range got {
		keys = append(keys, item.Type+":"+item.Key)
	}
	want := []string{
		"tile:" + IntegrationKey(kept.ID), "divider:", "tile:custom:a", "group:", "group:",
		"tile:" + IntegrationKey(older.ID), "tile:" + IntegrationKey(newer.ID),
	}
	if !slices.Equal(keys, want) {
		t.Fatalf("merged\n got %v\nwant %v", keys, want)
	}
	if !got[0].Hidden || got[0].Title != "Mine" {
		t.Errorf("a kept tile lost its settings: %+v", got[0])
	}
	if len(got[3].Tiles) != 1 || got[3].Tiles[0].Key != IntegrationKey(inGroup.ID) {
		t.Errorf("group not reconciled: %+v", got[3].Tiles)
	}
	if stored[4].Tiles[0].Key != goneInGroup {
		t.Error("Merge changed the stored slice")
	}

	// Recreated means a new id, so the old tile and its settings do not return.
	again := Merge(got, []store.Integration{inGroup, older, newer, {ID: uuid.New(), Name: kept.Name, CreatedAt: t0.Add(3 * time.Hour)}})
	last := again[len(again)-1]
	if last.Key == IntegrationKey(kept.ID) || last.Hidden || last.Title != "" {
		t.Errorf("recreated system kept the old tile: %+v", last)
	}
	for _, item := range again {
		if item.Key == IntegrationKey(kept.ID) {
			t.Error("deleted system kept its tile")
		}
	}
}

func TestVisibleDropsHiddenAndEmptyGroups(t *testing.T) {
	got := Visible([]Item{
		{Type: TypeTile, Key: "custom:shown"},
		{Type: TypeTile, Key: "custom:hidden", Hidden: true},
		{Type: TypeDivider, ID: "d", Title: "Below"},
		{Type: TypeGroup, ID: "mixed", Title: "Mixed", Tiles: []Item{
			{Type: TypeTile, Key: "custom:h2", Hidden: true},
			{Type: TypeTile, Key: "custom:s2"},
		}},
		{Type: TypeGroup, ID: "secret", Title: "Secret", Tiles: []Item{{Type: TypeTile, Key: "custom:h3", Hidden: true}}},
		{Type: TypeGroup, ID: "empty", Title: "Empty"},
	})
	raw, _ := json.Marshal(got)
	for _, leak := range []string{"custom:hidden", "custom:h2", "custom:h3", "Secret", "Empty"} {
		if strings.Contains(string(raw), leak) {
			t.Errorf("%s survived: %s", leak, raw)
		}
	}
	if len(got) != 3 || len(got[2].Tiles) != 1 {
		t.Errorf("visible items wrong: %s", raw)
	}
}

func TestProbeTargetsAreSavedVisibleURLsOnly(t *testing.T) {
	got := ProbeTargets([]Item{
		{Type: TypeTile, Key: IntegrationKey(uuid.New())},
		{Type: TypeTile, Key: "custom:a", URL: "https://a.lan"},
		{Type: TypeTile, Key: "custom:h", URL: "https://hidden.lan", Hidden: true},
		{Type: TypeTile, Key: "custom:dup", URL: "https://a.lan"},
		{Type: TypeDivider, ID: "d"},
		{Type: TypeGroup, ID: "g", Title: "G", Tiles: []Item{{Type: TypeTile, Key: "caddy:b.lan", URL: "https://b.lan"}}},
	})
	if !slices.Equal(got, []string{"https://a.lan", "https://b.lan"}) {
		t.Errorf("targets: %v", got)
	}
}

func TestSuggestSite(t *testing.T) {
	good := map[string]Suggestion{
		"app.example.com":          {"app.example.com", "https://app.example.com"},
		"http://app.lan":           {"app.lan", "http://app.lan"},
		"https://app.example.com/": {"app.example.com", "https://app.example.com"},
		"app.example.com:8443":     {"app.example.com:8443", "https://app.example.com:8443"},
	}
	for in, want := range good {
		if got, ok := SuggestSite(in); !ok || got != want {
			t.Errorf("SuggestSite(%q) = %+v, %v", in, got, ok)
		}
	}
	for _, bad := range []string{"", ":80", ":443", "*.example.com", "{$SITE}", "http://", "ftp://x"} {
		if got, ok := SuggestSite(bad); ok {
			t.Errorf("SuggestSite(%q) = %+v", bad, got)
		}
	}
	// What it suggests must pass the save's own checks.
	s, _ := SuggestSite("app.example.com:8443")
	if _, err := Clean([]Item{{Type: TypeTile, Key: "caddy:" + s.Host, URL: s.URL}}); err != nil {
		t.Errorf("suggestion refused on save: %v", err)
	}
}

func TestModulePath(t *testing.T) {
	id := uuid.MustParse("00000000-0000-4000-8000-000000000001")
	cases := map[string]string{
		"proxmox": "/pve/" + id.String(), "docker": "/docker/" + id.String(), "mysql": "/db/" + id.String(),
		"mongodb": "/db/" + id.String(), "aperture": "/nvr/" + id.String(), "tailscale": "/ts/" + id.String(),
		"pihole": "/dns", "adguard": "/dns", "future-type": "/systems",
	}
	for typ, want := range cases {
		if got := ModulePath(typ, id); got != want {
			t.Errorf("ModulePath(%s) = %s, want %s", typ, got, want)
		}
	}
}

func TestSystemStatus(t *testing.T) {
	cases := []struct {
		enabled bool
		status  string
		want    Status
	}{
		{true, "connected", StatusUp}, {true, "degraded", StatusUp}, {true, "unreachable", StatusDown},
		{true, "pending", StatusUnknown}, {true, "connecting", StatusUnknown}, {true, "disabled", StatusUnknown},
		{false, "connected", StatusUnknown}, {false, "unreachable", StatusUnknown},
	}
	for _, c := range cases {
		if got := SystemStatus(c.enabled, c.status); got != c.want {
			t.Errorf("SystemStatus(%v, %s) = %s, want %s", c.enabled, c.status, got, c.want)
		}
	}
}

func TestClassify(t *testing.T) {
	for code, want := range map[int]Status{
		200: StatusUp, 204: StatusUp, 301: StatusUp, 302: StatusUp, 401: StatusUp, 403: StatusUp, 404: StatusUp, 499: StatusUp,
		500: StatusDown, 502: StatusDown, 503: StatusDown,
	} {
		if got := classify(code, nil); got != want {
			t.Errorf("classify(%d) = %s, want %s", code, got, want)
		}
	}
	if got := classify(0, errors.New("connection refused")); got != StatusDown {
		t.Errorf("a refused connection is %s", got)
	}
	if got := classify(0, &netguard.ErrBlocked{Addr: "127.0.0.1"}); got != StatusUnknown {
		t.Errorf("a blocked address is %s", got)
	}
}

// openProber skips the guard, because httptest only listens on loopback.
func openProber() *Prober {
	return newProber(quiet(), &http.Transport{DisableKeepAlives: true})
}

func TestProbeReadsRealAnswers(t *testing.T) {
	var redirected atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("/signin", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	mux.HandleFunc("/broken", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/target", http.StatusFound) })
	mux.HandleFunc("/target", func(http.ResponseWriter, *http.Request) { redirected.Store(true) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	closed := httptest.NewServer(mux)
	closedURL := closed.URL
	closed.Close()

	p := openProber()
	p.pass(context.Background(), []string{srv.URL + "/ok", srv.URL + "/signin", srv.URL + "/broken", srv.URL + "/redirect", closedURL})

	for url, want := range map[string]Status{
		srv.URL + "/ok": StatusUp, srv.URL + "/signin": StatusUp, srv.URL + "/broken": StatusDown,
		srv.URL + "/redirect": StatusUp, closedURL: StatusDown, "https://never-probed.lan": StatusUnknown,
	} {
		if got := p.Status(url); got != want {
			t.Errorf("%s: %s, want %s", url, got, want)
		}
	}
	if redirected.Load() {
		t.Error("the probe followed a redirect")
	}

	// A URL taken off the page is forgotten.
	p.pass(context.Background(), []string{srv.URL + "/ok"})
	if got := p.Status(srv.URL + "/signin"); got != StatusUnknown {
		t.Errorf("a dropped URL kept its status: %s", got)
	}
}

func TestProbeAcceptsSelfSignedThroughRealTransportOptions(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	// The guarded transport refuses loopback, so swap only the dialer.
	guarded := NewProber(quiet()).client.Transport.(*http.Transport).Clone()
	guarded.DialContext = (&net.Dialer{}).DialContext
	p := newProber(quiet(), guarded)
	p.pass(context.Background(), []string{srv.URL})
	if got := p.Status(srv.URL); got != StatusUp {
		t.Errorf("self-signed service: %s", got)
	}
}

func TestProbeCannotReachLoopback(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer srv.Close()

	p := NewProber(quiet())
	metadata := "http://169.254.169.254/latest/meta-data/"
	p.pass(context.Background(), []string{srv.URL, metadata, "http://[::1]:9/", "http://localhost:9/"})
	for _, url := range []string{srv.URL, metadata, "http://[::1]:9/", "http://localhost:9/"} {
		if got := p.Status(url); got != StatusUnknown {
			t.Errorf("%s: %s, want unknown", url, got)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("the probe reached loopback %d times", hits.Load())
	}
}

func TestProbeRedirectToLoopbackIsNotFollowed(t *testing.T) {
	var hits atomic.Int32
	inner := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer inner.Close()
	outer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, inner.URL, http.StatusFound)
	}))
	defer outer.Close()
	p := openProber()
	p.pass(context.Background(), []string{outer.URL})
	if hits.Load() != 0 {
		t.Error("a redirect reached a second address")
	}
}

func TestProbeBoundsConcurrency(t *testing.T) {
	var now, peak atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		n := now.Add(1)
		for {
			old := peak.Load()
			if n <= old || peak.CompareAndSwap(old, n) {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
		now.Add(-1)
	}))
	defer srv.Close()
	var urls []string
	for i := range 40 {
		urls = append(urls, srv.URL+"/"+string(rune('a'+i%26))+"/"+uuid.NewString())
	}
	openProber().pass(context.Background(), urls)
	if peak.Load() > probeConcurrency {
		t.Errorf("peak %d probes at once, limit %d", peak.Load(), probeConcurrency)
	}
}

func TestRunStopsWithItsContext(t *testing.T) {
	p := openProber()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	passes := make(chan struct{}, 4)
	go func() {
		p.Run(ctx, func(context.Context) ([]string, error) {
			passes <- struct{}{}
			return nil, nil
		})
		close(done)
	}()
	<-passes
	p.Wake()
	select {
	case <-passes:
	case <-time.After(5 * time.Second):
		t.Fatal("Wake did not run a pass")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestSummarizeUptime(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 30, 0, 0, time.UTC)
	hour := now.Truncate(time.Hour)
	rows := []store.LandingUptimeHour{
		{TileKey: "a", Hour: hour, Up: 30, Down: 0},
		{TileKey: "a", Hour: hour.Add(-time.Hour), Up: 30, Down: 30},
		{TileKey: "a", Hour: hour.Add(-48 * time.Hour), Up: 0, Down: 60},
		{TileKey: "a", Hour: hour.Add(-8 * 24 * time.Hour), Up: 0, Down: 60},
	}
	got := SummarizeUptime(rows, now)["a"]
	if len(got.Bars) != HistoryHours {
		t.Fatalf("%d bars", len(got.Bars))
	}
	if b := got.Bars[HistoryHours-1]; b == nil || *b != 100 {
		t.Fatalf("current hour = %v", b)
	}
	if b := got.Bars[HistoryHours-2]; b == nil || *b != 50 {
		t.Fatalf("last hour = %v", b)
	}
	if got.Bars[0] != nil {
		t.Fatal("an hour with no samples must read as no data, not as down")
	}
	if got.Day == nil || *got.Day != 200.0/3 {
		t.Fatalf("day = %v", got.Day)
	}
	// The 48-hour-old hour counts for the week; the 8-day-old one for nothing.
	if got.Week == nil || *got.Week != 40 {
		t.Fatalf("week = %v", *got.Week)
	}
}
