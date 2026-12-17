// Package adguardsim is an in-memory AdGuard Home control API used by the
// demo. It answers the reads the adguard driver makes — /control/status,
// /control/stats, /control/filtering/status, /control/querylog and
// /control/clients — behind HTTP Basic auth, in AdGuard's own shapes
// (leaderboards as [{"name": count}], hourly buckets oldest first, average
// processing time in seconds). Writes are refused: the demo is read-only.
package adguardsim

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	Username = "admin"
	Password = "homehub-demo-adguard"
	Version  = "v0.107.55"
)

// Sim is one fake AdGuard Home.
type Sim struct{}

func New() *Sim { return &Sim{} }

type client struct {
	ip, name string
	weight   float64 // share of the traffic
	tags     []string
	known    bool // a configured client (else discovered at runtime)
}

var clients = []client{
	{"192.168.50.31", "anna-macbook", 0.19, []string{"device_laptop", "user_admin"}, true},
	{"192.168.50.64", "pixel-8", 0.14, []string{"device_phone"}, true},
	{"192.168.50.65", "ben-iphone", 0.12, []string{"device_phone", "user_child"}, true},
	{"192.168.50.40", "living-room-tv", 0.16, []string{"device_tv"}, true},
	{"192.168.50.21", "docker-apps", 0.11, []string{"device_other"}, true},
	{"192.168.50.22", "docker-ops", 0.06, nil, false},
	{"192.168.50.10", "homeassistant", 0.08, nil, false},
	{"192.168.50.70", "ps5", 0.05, nil, false},
	{"192.168.50.81", "esp-kitchen-plug", 0.03, nil, false},
	{"192.168.50.30", "nas", 0.04, nil, false},
	{"192.168.50.66", "ipad-kids", 0.02, nil, false},
}

type domain struct {
	name   string
	weight float64
	rule   string // non-empty: blocked by this rule
	list   int    // filter list id that holds the rule (0 = user rules)
}

var domains = []domain{
	{"connectivitycheck.gstatic.com", 9, "", 0},
	{"www.google.com", 7, "", 0},
	{"api.github.com", 3, "", 0},
	{"i.ytimg.com", 6, "", 0},
	{"www.youtube.com", 5, "", 0},
	{"time.apple.com", 4, "", 0},
	{"gateway.icloud.com", 4, "", 0},
	{"push.services.mozilla.com", 2, "", 0},
	{"registry-1.docker.io", 2, "", 0},
	{"ghcr.io", 1.5, "", 0},
	{"api.themoviedb.org", 1.5, "", 0},
	{"nflxvideo.net", 3.5, "", 0},
	{"spclient.wg.spotify.com", 3, "", 0},
	{"weather.example.net", 0.8, "", 0},
	{"jellyfin.example.net", 1.2, "", 0},
	{"cloud.example.net", 2.2, "", 0},
	{"doubleclick.net", 3.2, "||doubleclick.net^", 1},
	{"googleads.g.doubleclick.net", 2.4, "||doubleclick.net^", 1},
	{"app-measurement.com", 2.1, "||app-measurement.com^", 1},
	{"telemetry.sdk.inmobi.com", 1.1, "||inmobi.com^", 2},
	{"samsungads.com", 1.5, "||samsungads.com^", 2},
	{"log.tv.example-vendor.com", 1.4, "||log.tv.example-vendor.com^", 0},
	{"graph.facebook.com", 1.3, "||graph.facebook.com^", 2},
	{"settings-win.data.microsoft.com", 0.9, "||data.microsoft.com^", 3},
	{"analytics.tiktok.com", 0.7, "||analytics.tiktok.com^", 1},
	{"ads.roku.com", 0.4, "/^ads?\\./", 0},
}

var upstreams = []struct {
	name   string
	weight float64
}{
	{"https://dns.quad9.net:443/dns-query", 0.58},
	{"https://cloudflare-dns.com:443/dns-query", 0.42},
}

var filters = []map[string]any{
	{"id": 1, "name": "AdGuard DNS filter", "url": "https://adguardteam.github.io/HostlistsRegistry/assets/filter_1.txt", "rules_count": 58214, "enabled": true},
	{"id": 2, "name": "AdAway Default Blocklist", "url": "https://adguardteam.github.io/HostlistsRegistry/assets/filter_2.txt", "rules_count": 6540, "enabled": true},
	{"id": 3, "name": "OISD Big", "url": "https://big.oisd.nl", "rules_count": 211893, "enabled": true},
	{"id": 4, "name": "Steven Black's List", "url": "https://adguardteam.github.io/HostlistsRegistry/assets/filter_33.txt", "rules_count": 79315, "enabled": false},
}

var userRules = []string{
	"||log.tv.example-vendor.com^",
	"@@||s.youtube.com^",
	"@@||cdn.example.net^",
	"/^ads?\\./",
	"||tracking.example.org^$important",
}

// ---- traffic model ------------------------------------------------------------

// hourly is the expected queries in the clock hour starting at t: a home's
// day — quiet at night, a morning bump, busy evenings.
func hourly(t time.Time) float64 {
	h := float64(t.Hour())
	base := 520 + 900*math.Exp(-math.Pow((h-20)/3.2, 2)) + 380*math.Exp(-math.Pow((h-7.5)/1.6, 2)) + 260*math.Exp(-math.Pow((h-13)/2.5, 2))
	return base * (1 + 0.08*noise("hour", t.Unix()/3600))
}

func blockedShare(t time.Time) float64 {
	return 0.142 + 0.02*noise("blocked", t.Unix()/3600)
}

func noise(seed string, slot int64) float64 {
	sum := sha256.Sum256([]byte(seed + "/" + strconv.FormatInt(slot, 10)))
	return float64(binary.BigEndian.Uint16(sum[:2]))/32767.5 - 1
}

// buckets are the 24 hourly buckets ending with the current, partial hour.
func buckets(now time.Time) (queries, blocked []int64) {
	cur := now.Truncate(time.Hour)
	frac := now.Sub(cur).Seconds() / 3600
	for i := 23; i >= 0; i-- {
		start := cur.Add(-time.Duration(i) * time.Hour)
		q := hourly(start)
		if i == 0 {
			q *= frac
		}
		queries = append(queries, int64(q))
		blocked = append(blocked, int64(q*blockedShare(start)))
	}
	return queries, blocked
}

func sum(xs []int64) int64 {
	var n int64
	for _, x := range xs {
		n += x
	}
	return n
}

// ---- HTTP ---------------------------------------------------------------------

func (s *Sim) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	if !ok || subtle.ConstantTimeCompare([]byte(user), []byte(Username)) != 1 || subtle.ConstantTimeCompare([]byte(pass), []byte(Password)) != 1 {
		w.Header().Set("WWW-Authenticate", `Basic realm="AdGuard Home"`)
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "this demo AdGuard Home is read-only", http.StatusMethodNotAllowed)
		return
	}
	switch strings.TrimSuffix(r.URL.Path, "/") {
	case "/control/status":
		reply(w, map[string]any{
			"version": Version, "language": "en", "running": true,
			"protection_enabled": true, "protection_disabled_duration": 0,
			"dns_addresses": []string{"127.0.0.1", "192.168.50.2", "::1"},
			"dns_port":      53, "http_port": 80, "dhcp_available": true,
		})
	case "/control/stats":
		reply(w, s.stats(time.Now()))
	case "/control/filtering/status":
		reply(w, map[string]any{
			"enabled": true, "interval": 24, "filters": filtersNow(), "whitelist_filters": []any{},
			"user_rules": userRules,
		})
	case "/control/querylog":
		reply(w, s.querylog(r, time.Now()))
	case "/control/clients":
		reply(w, s.clients())
	default:
		http.NotFound(w, r)
	}
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func filtersNow() []map[string]any {
	updated := time.Now().Truncate(24 * time.Hour).Add(-2 * time.Hour).Format(time.RFC3339)
	out := make([]map[string]any, 0, len(filters))
	for _, f := range filters {
		row := map[string]any{"last_updated": updated}
		for k, v := range f {
			row[k] = v
		}
		out = append(out, row)
	}
	return out
}

func top(rows []struct {
	name string
	n    int64
}, limit int) []map[string]int64 {
	sort.Slice(rows, func(i, j int) bool { return rows[i].n > rows[j].n })
	out := []map[string]int64{}
	for i, r := range rows {
		if i == limit || r.n <= 0 {
			break
		}
		out = append(out, map[string]int64{r.name: r.n})
	}
	return out
}

func (s *Sim) stats(now time.Time) map[string]any {
	queries, blocked := buckets(now)
	total, totalBlocked := sum(queries), sum(blocked)
	// The safe-browsing and parental shares are tiny on a home network.
	safe := make([]int64, len(queries))
	parental := make([]int64, len(queries))
	for i := range queries {
		if queries[i] > 600 && i%5 == 2 {
			safe[i] = 1
		}
		if i%7 == 3 {
			parental[i] = queries[i] / 900
		}
	}
	type row = struct {
		name string
		n    int64
	}
	var allowedW, blockedW float64
	for _, d := range domains {
		if d.rule == "" {
			allowedW += d.weight
		} else {
			blockedW += d.weight
		}
	}
	var topQ, topB []row
	for _, d := range domains {
		if d.rule == "" {
			topQ = append(topQ, row{d.name, int64(float64(total-totalBlocked) * 0.55 * d.weight / allowedW)})
		} else {
			topB = append(topB, row{d.name, int64(float64(totalBlocked) * d.weight / blockedW)})
		}
	}
	var topC []row
	for _, c := range clients {
		topC = append(topC, row{c.ip, int64(float64(total) * c.weight)})
	}
	var topU []row
	answered := float64(total-totalBlocked) * 0.62 // the rest is cached
	for _, u := range upstreams {
		topU = append(topU, row{u.name, int64(answered * u.weight)})
	}
	return map[string]any{
		"time_units":                "hours",
		"num_dns_queries":           total,
		"num_blocked_filtering":     totalBlocked,
		"num_replaced_safebrowsing": sum(safe),
		"num_replaced_safesearch":   0,
		"num_replaced_parental":     sum(parental),
		"avg_processing_time":       0.0142 + 0.003*noise("avg", now.Unix()/300),
		"top_queried_domains":       top(topQ, 10),
		"top_blocked_domains":       top(topB, 10),
		"top_clients":               top(topC, 10),
		"top_upstreams_responses":   top(topU, 10),
		"top_upstreams_avg_time": []map[string]float64{
			{upstreams[0].name: 0.0231}, {upstreams[1].name: 0.0187},
		},
		"dns_queries":           queries,
		"blocked_filtering":     blocked,
		"replaced_safebrowsing": safe,
		"replaced_parental":     parental,
	}
}

// pick draws an index weighted by w from a deterministic value in [0, 1).
func pick(u float64, n int, w func(int) float64) int {
	var total float64
	for i := 0; i < n; i++ {
		total += w(i)
	}
	x := u * total
	for i := 0; i < n; i++ {
		x -= w(i)
		if x < 0 {
			return i
		}
	}
	return n - 1
}

func unit(seed string, slot int64) float64 { return (noise(seed, slot) + 1) / 2 * 0.99999 }

// querylog is the newest entries first: one query every few seconds, the
// same entries for the same instant so paging and refreshes agree.
func (s *Sim) querylog(r *http.Request, now time.Time) map[string]any {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	search := strings.ToLower(q.Get("search"))
	status := q.Get("response_status")
	const step = 3 // seconds between entries
	slot := now.Unix() / step
	data := []any{}
	oldest := ""
	for i := int64(0); i < 4000 && len(data) < limit; i++ {
		n := slot - i
		at := time.Unix(n*step, 0).Add(time.Duration(unit("ms", n)*2900) * time.Millisecond)
		d := domains[pick(unit("domain", n), len(domains), func(k int) float64 { return domains[k].weight })]
		c := clients[pick(unit("client", n), len(clients), func(k int) float64 { return clients[k].weight })]
		blocked := d.rule != ""
		if search != "" && !strings.Contains(d.name, search) && !strings.Contains(c.ip, search) && !strings.Contains(c.name, search) {
			continue
		}
		switch status {
		case "blocked", "filtered":
			if !blocked {
				continue
			}
		case "processed", "whitelisted":
			if blocked {
				continue
			}
		}
		qtype := "A"
		if unit("type", n) < 0.3 {
			qtype = "AAAA"
		} else if unit("type", n) < 0.36 {
			qtype = "HTTPS"
		}
		entry := map[string]any{
			"time":      at.Format(time.RFC3339Nano),
			"client":    c.ip,
			"client_id": "", "client_proto": "",
			"client_info": map[string]any{"name": c.name, "whois": map[string]any{}, "disallowed": false, "disallowed_rule": ""},
			"question":    map[string]any{"name": d.name, "type": qtype, "class": "IN"},
			"elapsedMs":   strconv.FormatFloat(0.2+unit("elapsed", n)*38, 'f', 6, 64),
			"status":      "NOERROR", "answer_dnssec": false,
		}
		switch {
		case blocked:
			entry["reason"] = "FilteredBlackList"
			entry["rule"] = d.rule
			entry["rules"] = []any{map[string]any{"text": d.rule, "filter_list_id": d.list}}
			entry["filterId"] = d.list
			entry["cached"] = false
			entry["answer"] = []any{map[string]any{"type": qtype, "value": "0.0.0.0", "ttl": 10}}
		case unit("cache", n) < 0.38:
			entry["reason"] = "NotFilteredNotFound"
			entry["cached"] = true
			entry["upstream"] = ""
		default:
			entry["reason"] = "NotFilteredNotFound"
			entry["cached"] = false
			entry["upstream"] = upstreams[pick(unit("up", n), len(upstreams), func(k int) float64 { return upstreams[k].weight })].name
		}
		data = append(data, entry)
		oldest = at.Format(time.RFC3339Nano)
	}
	return map[string]any{"data": data, "oldest": oldest}
}

func (s *Sim) clients() map[string]any {
	configured := []any{}
	auto := []any{}
	for _, c := range clients {
		if c.known {
			configured = append(configured, map[string]any{
				"name": c.name, "ids": []string{c.ip}, "tags": c.tags,
				"use_global_settings": true, "use_global_blocked_services": true,
				"filtering_enabled": true, "parental_enabled": strings.Contains(strings.Join(c.tags, ","), "user_child"),
				"safebrowsing_enabled": true, "upstreams": []string{}, "blocked_services": []string{},
			})
			continue
		}
		source := "ARP"
		if strings.HasPrefix(c.name, "docker") || c.name == "nas" {
			source = "rDNS"
		}
		auto = append(auto, map[string]any{"name": c.name, "ip": c.ip, "source": source, "whois_info": map[string]any{}})
	}
	return map[string]any{
		"clients": configured, "auto_clients": auto,
		"supported_tags": []string{
			"device_audio", "device_camera", "device_gameconsole", "device_laptop", "device_nas",
			"device_other", "device_pc", "device_phone", "device_printer", "device_securityalarm",
			"device_tablet", "device_tv", "os_android", "os_ios", "os_linux", "os_macos", "os_windows",
			"user_admin", "user_child", "user_regular",
		},
	}
}
