// Package pbssim is a simulated Proxmox Backup Server for the demo: two
// datastores, backup groups for the Proxmox demo's guests (pvesim) with a
// daily snapshot over the last two weeks, and the task list a nightly
// schedule leaves behind (backups, prune, garbage collection, an off-site
// sync and a weekly verify). It serves the read-only subset of /api2/json
// the pbs driver reads, with PBS's envelopes and API-token header.
//
// Everything is worked out from the clock, so the newest backup, the running
// task and the datastores' fill level follow the time of day.
package pbssim

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	// TokenID and TokenSecret are the demo's read-only API token.
	TokenID     = "homehub@pbs!monitor"
	TokenSecret = "5c0b8e2a-4d17-4f6e-9a31-d3m0d3m0d3m0"

	node = "pbs-01"
	gib  = int64(1) << 30
	tib  = int64(1) << 40
	keep = 14 // prune keeps 14 dailies
)

type group struct {
	store, typ, id, comment string
	weekly                  bool  // only on Sundays
	size                    int64 // bytes of one snapshot
	offset                  time.Duration
}

type store struct {
	name        string
	total, used int64
	growth      int64 // bytes per day
}

// Sim is one simulated server.
type Sim struct {
	start  time.Time
	stores []store
	groups []group
}

// New builds the server.
func New() *Sim {
	m := time.Minute
	return &Sim{
		start: time.Now(),
		stores: []store{
			{name: "backup-main", total: 7*tib + 300*gib, used: 3*tib + 410*gib, growth: 9 * gib},
			{name: "offsite-usb", total: 4 * tib, used: 1*tib + 120*gib, growth: 3 * gib},
		},
		groups: []group{
			{store: "backup-main", typ: "vm", id: "101", comment: "web-01", size: 34 * gib, offset: 0},
			{store: "backup-main", typ: "vm", id: "102", comment: "db-01", size: 71 * gib, offset: 3 * m},
			{store: "backup-main", typ: "vm", id: "103", comment: "k8s-master", size: 66 * gib, offset: 9 * m},
			{store: "backup-main", typ: "vm", id: "104", comment: "k8s-worker-1", size: 131 * gib, offset: 14 * m},
			{store: "backup-main", typ: "vm", id: "105", comment: "win11-play", weekly: true, size: 132 * gib, offset: 26 * m},
			{store: "backup-main", typ: "ct", id: "200", comment: "proxy", size: 3 * gib, offset: 22 * m},
			{store: "backup-main", typ: "ct", id: "201", comment: "pihole", size: 2 * gib, offset: 23 * m},
			{store: "backup-main", typ: "ct", id: "202", comment: "media-tools", size: 9 * gib, offset: 24 * m},
			{store: "backup-main", typ: "host", id: "pve1", comment: "pve1 /etc", size: gib / 4, offset: 40 * m},
			{store: "offsite-usb", typ: "vm", id: "102", comment: "db-01", size: 71 * gib, offset: 150 * m},
			{store: "offsite-usb", typ: "ct", id: "201", comment: "pihole", size: 2 * gib, offset: 151 * m},
		},
	}
}

// day is local midnight d days before now.
func day(now time.Time, d int) time.Time {
	y, mo, dd := now.Date()
	return time.Date(y, mo, dd-d, 0, 0, 0, 0, now.Location())
}

// backupAt is when the nightly run starts on a day: 02:30.
func backupAt(midnight time.Time) time.Time { return midnight.Add(2*time.Hour + 30*time.Minute) }

// snapshots of one group, newest first, as of now.
func (s *Sim) snapshots(g group, now time.Time) []time.Time {
	var out []time.Time
	for d := 0; len(out) < keep && d < 60; d++ {
		mid := day(now, d)
		if g.weekly && mid.Weekday() != time.Sunday {
			continue
		}
		t := backupAt(mid).Add(g.offset)
		if t.Add(s.duration(g)).After(now) {
			continue // not finished yet
		}
		out = append(out, t)
		if g.weekly && len(out) == 4 {
			break
		}
	}
	return out
}

// duration is how long one backup of a group takes: incremental, so short.
func (s *Sim) duration(g group) time.Duration {
	return 40*time.Second + time.Duration(g.size/gib)*1500*time.Millisecond
}

// ---- tasks -----------------------------------------------------------------

type task struct {
	typ, id string
	start   time.Time
	dur     time.Duration
	status  string
}

func (s *Sim) tasks(now time.Time) []task {
	var out []task
	for d := 0; d < keep; d++ {
		mid := day(now, d)
		for _, g := range s.groups {
			if g.store != "backup-main" || (g.weekly && mid.Weekday() != time.Sunday) {
				continue
			}
			out = append(out, task{typ: "backup", id: g.store + ":" + g.typ + "/" + g.id, start: backupAt(mid).Add(g.offset), dur: s.duration(g), status: "OK"})
		}
		out = append(out,
			task{typ: "prunejob", id: "backup-main:daily", start: mid.Add(3*time.Hour + 30*time.Minute), dur: 38 * time.Second, status: "OK"},
			task{typ: "garbage_collection", id: "backup-main", start: mid.Add(4 * time.Hour), dur: 11*time.Minute + 24*time.Second, status: "OK"},
			task{typ: "syncjob", id: "offsite-usb:backup-main:offsite-usb:s-4f0e6a21-9b3c", start: mid.Add(5 * time.Hour), dur: 6*time.Minute + 10*time.Second, status: "OK"},
			task{typ: "prunejob", id: "offsite-usb:daily", start: mid.Add(5*time.Hour + 20*time.Minute), dur: 12 * time.Second, status: "OK"},
			task{typ: "garbage_collection", id: "offsite-usb", start: mid.Add(5*time.Hour + 30*time.Minute), dur: 4*time.Minute + 2*time.Second, status: "OK"},
		)
		if mid.Weekday() == time.Saturday {
			out = append(out, task{typ: "verificationjob", id: "backup-main:v-8d2c71e4-0a5b", start: mid.Add(6 * time.Hour), dur: 47 * time.Minute, status: "OK"})
		}
	}
	// One mild blemish: two nights ago the USB disk was slow to wake and the
	// sync retried a chunk.
	for i := range out {
		if out[i].typ == "syncjob" && sameDay(out[i].start, day(now, 2)) {
			out[i].status = "WARNINGS: 1"
		}
	}
	// A few things the owner did by hand.
	out = append(out,
		task{typ: "verify_snapshot", id: "backup-main:vm/102/" + strconv.FormatInt(backupAt(day(now, 3)).Add(3*time.Minute).Unix(), 16), start: day(now, 3).Add(18*time.Hour + 12*time.Minute), dur: 3*time.Minute + 40*time.Second, status: "OK"},
		task{typ: "download", id: "backup-main:ct/201", start: day(now, 5).Add(20*time.Hour + 4*time.Minute), dur: 9 * time.Second, status: "OK"},
	)
	kept := out[:0]
	for _, t := range out {
		if !t.start.After(now) {
			kept = append(kept, t)
		}
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].start.After(kept[j].start) })
	return kept
}

func sameDay(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay == by && am == bm && ad == bd
}

func upid(typ, id string, start time.Time) string {
	esc := strings.NewReplacer(":", `\x3a`, "/", `\x2f`).Replace(id)
	return fmt.Sprintf("UPID:%s:%08X:%08X:%08X:%08X:%s:%s:root@pam:", node, 1200+start.Unix()%50000, 0x2A1F0, start.Unix()%4096,
		start.Unix(), typ, esc)
}

func (s *Sim) taskRows(now time.Time, q map[string][]string) []map[string]any {
	limit := 50
	if v, err := strconv.Atoi(first(q["limit"])); err == nil && v > 0 {
		limit = v
	}
	var since int64
	if v, err := strconv.ParseInt(first(q["since"]), 10, 64); err == nil {
		since = v
	}
	errorsOnly := first(q["errors"]) == "1" || first(q["errors"]) == "true"
	out := []map[string]any{}
	for _, t := range s.tasks(now) {
		if since > 0 && t.start.Unix() < since {
			continue
		}
		end := t.start.Add(t.dur)
		running := end.After(now)
		if errorsOnly && (running || t.status == "OK") {
			continue
		}
		row := map[string]any{"upid": upid(t.typ, t.id, t.start), "node": node, "pid": 1200 + t.start.Unix()%50000, "pstart": 0x2A1F0,
			"starttime": t.start.Unix(), "worker_type": t.typ, "worker_id": t.id, "user": "root@pam"}
		if !running {
			row["endtime"], row["status"] = end.Unix(), t.status
		}
		out = append(out, row)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

// ---- answers ---------------------------------------------------------------

func (s *Sim) usage(now time.Time) []map[string]any {
	out := []map[string]any{}
	days := now.Sub(s.start).Hours() / 24
	for _, st := range s.stores {
		used := st.used + int64(days*float64(st.growth))
		hist := []any{}
		for d := 30; d >= 0; d-- {
			v := float64(used-int64(d)*st.growth) / float64(st.total)
			hist = append(hist, float64(int(v*10000))/10000)
		}
		left := float64(st.total-used) / float64(st.growth)
		out = append(out, map[string]any{
			"store": st.name, "total": st.total, "used": used, "avail": st.total - used,
			"history": hist, "history-start": day(now, 30).Unix(), "history-delta": 86400,
			"estimated-full-date": now.Add(time.Duration(left*24) * time.Hour).Unix(),
			"mount-status":        "nonremovable",
		})
	}
	return out
}

func (s *Sim) groupRows(name string, now time.Time) []map[string]any {
	out := []map[string]any{}
	for _, g := range s.groups {
		if g.store != name {
			continue
		}
		snaps := s.snapshots(g, now)
		row := map[string]any{"backup-type": g.typ, "backup-id": g.id, "backup-count": len(snaps), "owner": "root@pam",
			"comment": g.comment, "files": []any{"index.json.blob", "client.log.blob"}}
		if len(snaps) > 0 {
			row["last-backup"] = snaps[0].Unix()
		}
		out = append(out, row)
	}
	return out
}

func (s *Sim) snapshotRows(name string, now time.Time) []map[string]any {
	out := []map[string]any{}
	for _, g := range s.groups {
		if g.store != name {
			continue
		}
		for i, t := range s.snapshots(g, now) {
			row := map[string]any{"backup-type": g.typ, "backup-id": g.id, "backup-time": t.Unix(), "owner": "root@pam",
				"comment": g.comment, "size": g.size + int64(i)*gib/7, "protected": false,
				"files": []any{map[string]any{"filename": "index.json.blob", "crypt-mode": "none", "size": 712}}}
			// The weekly verify has seen everything older than its last run.
			row["verification"] = map[string]any{"state": "ok", "upid": upid("verificationjob", "backup-main:v-8d2c71e4-0a5b", t)}
			out = append(out, row)
		}
	}
	return out
}

func (s *Sim) gc(name string, now time.Time) map[string]any {
	at := day(now, 0).Add(4 * time.Hour)
	dur := 11*time.Minute + 24*time.Second
	if name == "offsite-usb" {
		at, dur = day(now, 0).Add(5*time.Hour+30*time.Minute), 4*time.Minute+2*time.Second
	}
	if at.Add(dur).After(now) {
		at = at.Add(-24 * time.Hour)
	}
	return map[string]any{"upid": upid("garbage_collection", name, at), "index-file-count": 3120, "index-data-bytes": 9 * tib,
		"disk-bytes": 3 * tib, "disk-chunks": 1_840_221, "removed-bytes": 61 * gib, "removed-chunks": 31_870,
		"pending-bytes": 12 * gib, "pending-chunks": 6_204, "removed-bad": 0, "still-bad": 0}
}

// ---- transport -------------------------------------------------------------

func write(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// Handler serves the API. Only the demo's token is accepted, and only GET.
func (s *Sim) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "PBSAPIToken="+TokenID+":"+TokenSecret {
			write(w, http.StatusUnauthorized, map[string]any{"data": nil, "message": "authentication failed - invalid credentials"})
			return
		}
		if r.Method != http.MethodGet {
			write(w, http.StatusForbidden, map[string]any{"data": nil, "message": "permission check failed"})
			return
		}
		now := time.Now()
		path := strings.TrimPrefix(r.URL.Path, "/api2/json")
		data, ok := s.route(path, r, now)
		if !ok {
			write(w, http.StatusNotImplemented, map[string]any{"data": nil, "message": "Method '" + r.Method + " " + r.URL.Path + "' not implemented"})
			return
		}
		write(w, http.StatusOK, map[string]any{"data": data})
	})
}

func (s *Sim) route(path string, r *http.Request, now time.Time) (any, bool) {
	switch path {
	case "/version":
		return map[string]any{"version": "4.0", "release": "16", "repoid": "8c4f1d2e9a"}, true
	case "/status/datastore-usage":
		return s.usage(now), true
	case "/nodes/localhost/tasks", "/nodes/" + node + "/tasks":
		return s.taskRows(now, r.URL.Query()), true
	case "/admin/datastore":
		out := []any{}
		for _, st := range s.stores {
			out = append(out, map[string]any{"store": st.name})
		}
		return out, true
	}
	rest, ok := strings.CutPrefix(path, "/admin/datastore/")
	if !ok {
		return nil, false
	}
	name, sub, _ := strings.Cut(rest, "/")
	found := false
	for _, st := range s.stores {
		found = found || st.name == name
	}
	if !found {
		return nil, false
	}
	switch sub {
	case "groups":
		return s.groupRows(name, now), true
	case "snapshots":
		return s.snapshotRows(name, now), true
	case "gc":
		return s.gc(name, now), true
	}
	return nil, false
}
