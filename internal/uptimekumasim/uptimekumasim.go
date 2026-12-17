// Package uptimekumasim is one public Uptime Kuma status page, used by the
// demo. It serves the two unauthenticated reads the uptimekuma driver makes,
// /api/status-page/<slug> and /api/status-page/heartbeat/<slug>, in Kuma's
// shapes: monitors in publicGroupList, the last 100 heartbeats per monitor
// keyed by monitor id, and uptime keyed "<id>_24". Every monitor is up; one
// had a short outage half an hour ago, so the beat bars show a past incident.
package uptimekumasim

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Slug is the published status page.
const Slug = "home"

type monitor struct {
	id         int
	name, kind string
	group      string
	ping       float64 // typical response time, ms; 0 = no ping (push)
}

var monitors = []monitor{
	{1, "Jellyfin", "http", "Services", 18},
	{2, "Nextcloud", "http", "Services", 64},
	{3, "Vaultwarden", "http", "Services", 22},
	{4, "Immich", "http", "Services", 41},
	{5, "Paperless", "http", "Services", 37},
	{6, "Gitea", "http", "Services", 26},
	{7, "Home Assistant", "http", "Services", 33},
	{8, "AdGuard DNS", "dns", "Infrastructure", 4},
	{9, "Router", "ping", "Infrastructure", 1.2},
	{10, "NAS", "ping", "Infrastructure", 0.9},
	{11, "MQTT broker", "port", "Infrastructure", 2.1},
}

const (
	beats    = 100
	interval = 60 * time.Second
	// The outage: Nextcloud failed three checks, ending this many beats ago.
	incidentID     = 2
	incidentEndsAt = 28
	incidentBeats  = 3
)

// Sim is the fake Uptime Kuma.
type Sim struct{}

func New() *Sim { return &Sim{} }

func noise(seed string, slot int64) float64 {
	sum := sha256.Sum256([]byte(seed + "/" + strconv.FormatInt(slot, 10)))
	return float64(binary.BigEndian.Uint16(sum[:2]))/32767.5 - 1
}

func (s *Sim) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "this demo status page is read-only", http.StatusMethodNotAllowed)
		return
	}
	path := strings.TrimSuffix(r.URL.Path, "/")
	switch path {
	case "/api/status-page/" + Slug:
		reply(w, s.page())
	case "/api/status-page/heartbeat/" + Slug:
		reply(w, s.heartbeats(time.Now()))
	default:
		if strings.HasPrefix(path, "/api/status-page/") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"ok":false,"msg":"Status Page Not Found"}`))
			return
		}
		http.NotFound(w, r)
	}
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Sim) page() map[string]any {
	groups := []any{}
	index := map[string]int{}
	var lists [][]any
	var names []string
	for _, m := range monitors {
		i, ok := index[m.group]
		if !ok {
			i = len(names)
			index[m.group] = i
			names = append(names, m.group)
			lists = append(lists, []any{})
		}
		lists[i] = append(lists[i], map[string]any{"id": m.id, "name": m.name, "sendUrl": 0, "type": m.kind})
	}
	for i, name := range names {
		groups = append(groups, map[string]any{"id": i + 1, "name": name, "weight": i + 1, "monitorList": lists[i]})
	}
	return map[string]any{
		"config": map[string]any{
			"slug": Slug, "title": "Home services", "description": "Everything the house runs on.",
			"icon": "/icon.svg", "theme": "auto", "published": true, "showTags": false,
			"domainNameList": []string{}, "customCSS": "", "footerText": nil,
			"showPoweredBy": true, "googleAnalyticsId": nil, "showCertificateExpiry": false,
		},
		"incident":        nil,
		"publicGroupList": groups,
		"maintenanceList": []any{},
	}
}

func (s *Sim) heartbeats(now time.Time) map[string]any {
	last := now.Truncate(interval)
	list := map[string]any{}
	uptime := map[string]any{}
	for _, m := range monitors {
		key := strconv.Itoa(m.id)
		rows := make([]any, 0, beats)
		for i := beats - 1; i >= 0; i-- {
			at := last.Add(-time.Duration(i) * interval).Add(time.Duration(m.id*700) * time.Millisecond)
			slot := at.Unix() / int64(interval.Seconds())
			status, msg := 1, "200 - OK"
			switch m.kind {
			case "ping", "port", "dns":
				msg = ""
			}
			var ping any = math.Round(m.ping*(1+0.25*noise(m.name, slot))*10) / 10
			if m.ping >= 10 {
				ping = int(math.Round(m.ping * (1 + 0.3*noise(m.name, slot))))
			}
			if m.id == incidentID && i >= incidentEndsAt && i < incidentEndsAt+incidentBeats {
				status, ping = 0, nil
				msg = "Request failed with status code 502"
			}
			rows = append(rows, map[string]any{
				"status": status, "time": at.UTC().Format("2006-01-02 15:04:05.000"),
				"msg": msg, "ping": ping, "important": false, "duration": int(interval.Seconds()),
			})
		}
		list[key] = rows
		up := 1.0
		if m.id == incidentID {
			up = 1 - float64(incidentBeats)/float64(24*time.Hour/interval)
		}
		uptime[key+"_24"] = up
		uptime[fmt.Sprintf("%d_720", m.id)] = up - 0.0004*float64(m.id%3)
	}
	return map[string]any{"heartbeatList": list, "uptimeList": uptime}
}
