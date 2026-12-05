package landing

import (
	"sort"
	"strings"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/store"
)

// Stat is one figure on a tile. Unit tells the page how to write Value; Total,
// when set, is what Value is out of.
type Stat struct {
	Key   string
	Unit  string
	Value float64
	Total *float64
}

const (
	UnitPercent = "percent"
	UnitBytes   = "bytes"
	UnitCount   = "count"
	UnitRate    = "rate" // per minute
	UnitPerSec  = "persec"
	UnitBits    = "bps"
)

// bucket gathers one system's latest samples by metric and sub-resource kind:
// "node" for proxmox/<id>/node/x, "" for the system itself.
type bucket map[string][]float64

func (b bucket) add(kind, metric string, v float64) {
	b[kind+"/"+metric] = append(b[kind+"/"+metric], v)
}

func (b bucket) sum(kind, metric string) (float64, int) {
	var total float64
	vals := b[kind+"/"+metric]
	for _, v := range vals {
		total += v
	}
	return total, len(vals)
}

// SystemStats turns the latest stored samples into the figures each tile shows,
// keyed like the layout. A system with nothing fresh gets no figures, so a dead
// system shows its state rather than old numbers.
func SystemStats(samples []store.LatestSample) map[string][]Stat {
	systems := map[string]bucket{}
	types := map[string]string{}
	for _, s := range samples {
		parts := strings.Split(s.Resource, "/")
		if len(parts) < 2 {
			continue
		}
		id, err := uuid.Parse(parts[1])
		if err != nil {
			continue
		}
		key := IntegrationKey(id)
		if systems[key] == nil {
			systems[key] = bucket{}
			types[key] = parts[0]
		}
		kind := ""
		if len(parts) >= 4 {
			kind = parts[2]
		}
		systems[key].add(kind, s.Metric, s.Value)
	}
	out := make(map[string][]Stat, len(systems))
	for key, b := range systems {
		if stats := statsFor(types[key], b); len(stats) > 0 {
			out[key] = stats
		}
	}
	return out
}

func statsFor(kind string, b bucket) []Stat {
	var out []Stat
	add := func(key, unit string, value float64) { out = append(out, Stat{Key: key, Unit: unit, Value: value}) }
	of := func(key, unit string, value, total float64) {
		t := total
		out = append(out, Stat{Key: key, Unit: unit, Value: value, Total: &t})
	}
	switch kind {
	case "proxmox":
		if cpu, n := b.sum("node", "cpu"); n > 0 {
			add("cpu", UnitPercent, cpu/float64(n)*100)
		}
		used, _ := b.sum("node", "mem_used")
		if total, n := b.sum("node", "mem_total"); n > 0 {
			of("memory", UnitBytes, used, total)
			add("nodes", UnitCount, float64(n))
		}
		running := 0
		for _, v := range b["guest/mem_used"] {
			if v > 0 {
				running++
			}
		}
		if len(b["guest/mem_used"]) > 0 {
			of("guests", UnitCount, float64(running), float64(len(b["guest/mem_used"])))
		}
	case "docker":
		running := 0
		for _, v := range b["container/mem_used"] {
			if v > 0 {
				running++
			}
		}
		if len(b["container/mem_used"]) > 0 {
			add("containers", UnitCount, float64(running))
		}
		if cpu, n := b.sum("container", "cpu"); n > 0 {
			add("cpu", UnitPercent, cpu*100)
		}
		if mem, n := b.sum("container", "mem_used"); n > 0 {
			add("memoryUsed", UnitBytes, mem)
		}
	case "adguard":
		if v, n := b.sum("", "queries_per_min"); n > 0 {
			add("queries", UnitRate, v)
		}
		if v, n := b.sum("", "blocked_per_min"); n > 0 {
			add("blocked", UnitRate, v)
		}
		if v, n := b.sum("", "blocked_pct"); n > 0 {
			add("blockedShare", UnitPercent, v*100)
		}
	case "aperture":
		if rec, n := b.sum("camera", "recording"); n > 0 {
			of("recording", UnitCount, rec, float64(n))
		}
		if v, n := b.sum("", "bitrate_bps"); n > 0 {
			add("bitrate", UnitBits, v)
		}
		if v, n := b.sum("camera", "storage_bytes"); n > 0 {
			add("storage", UnitBytes, v)
		}
	case "caddy":
		if v, n := b.sum("", "sites_total"); n > 0 {
			add("sites", UnitCount, v)
		}
		if v, n := b.sum("", "sites_managed"); n > 0 {
			add("managed", UnitCount, v)
		}
	case "mysql":
		if v, n := b.sum("", "qps"); n > 0 {
			add("queriesSec", UnitPerSec, v)
		}
		if v, n := b.sum("", "threads_connected"); n > 0 {
			add("connections", UnitCount, v)
		}
		if v, n := b.sum("", "slow_queries_total"); n > 0 {
			add("slowQueries", UnitCount, v)
		}
	case "minecraft":
		if v, n := b.sum("server", "players_online"); n > 0 {
			add("players", UnitCount, v)
			add("servers", UnitCount, float64(n))
		}
		if tps := b["server/tps"]; len(tps) > 0 {
			sort.Float64s(tps)
			add("tps", "tps", tps[0])
		}
	case "patchpilot":
		if v, n := b.sum("host", "updates_pending"); n > 0 {
			add("updates", UnitCount, v)
			add("hosts", UnitCount, float64(n))
		}
	case "tailscale":
		online, n := b.sum("", "devices_online")
		if total, m := b.sum("", "devices_total"); n > 0 && m > 0 {
			of("devices", UnitCount, online, total)
		}
	case "amp":
		if v, n := b.sum("", "players"); n > 0 {
			add("players", UnitCount, v)
		}
		if v, n := b.sum("", "cpu"); n > 0 {
			add("cpu", UnitPercent, v*100)
		}
		used, _ := b.sum("", "mem_used")
		if total, n := b.sum("", "mem_total"); n > 0 {
			of("memory", UnitBytes, used, total)
		}
	case "truenas":
		if v, n := b.sum("", "used_pct"); n > 0 {
			add("storageUsed", UnitPercent, v)
		}
		if v, n := b.sum("", "free_bytes"); n > 0 {
			add("storageFree", UnitBytes, v)
		}
	case "pbs":
		used, _ := b.sum("datastore", "used_bytes")
		if total, n := b.sum("datastore", "total_bytes"); n > 0 && total > 0 {
			add("storageUsed", UnitPercent, used/total*100)
		}
		if v, n := b.sum("", "backup_groups"); n > 0 {
			add("backupGroups", UnitCount, v)
		}
	case "postgresql":
		if v, n := b.sum("", "databases"); n > 0 {
			add("databases", UnitCount, v)
		}
		if v, n := b.sum("", "connections"); n > 0 {
			add("connections", UnitCount, v)
		}
		if v, n := b.sum("", "size_bytes"); n > 0 {
			add("size", UnitBytes, v)
		}
	case "unraid":
		if v, n := b.sum("", "used_pct"); n > 0 {
			add("storageUsed", UnitPercent, v)
		}
		if v, n := b.sum("", "disks"); n > 0 {
			add("disks", UnitCount, v)
		}
	case "forgejo":
		if v, n := b.sum("", "repositories"); n > 0 {
			add("repositories", UnitCount, v)
		}
		if v, n := b.sum("", "mirrors"); n > 0 {
			add("mirrors", UnitCount, v)
		}
	case "prometheus":
		up, _ := b.sum("", "targets_up")
		if total, n := b.sum("", "targets_total"); n > 0 {
			of("targets", UnitCount, up, total)
		}
		if v, n := b.sum("", "alerts_firing"); n > 0 {
			add("firing", UnitCount, v)
		}
	case "grafana":
		if v, n := b.sum("", "dashboards"); n > 0 {
			add("dashboards", UnitCount, v)
		}
	case "uptimekuma":
		up, _ := b.sum("", "monitors_up")
		if total, n := b.sum("", "monitors_total"); n > 0 {
			of("monitors", UnitCount, up, total)
		}
	case "ntfy":
		if v, n := b.sum("", "messages"); n > 0 {
			add("messages", UnitCount, v)
		}
	case "cloudflared":
		if v, n := b.sum("", "connections"); n > 0 {
			add("connections", UnitCount, v)
		}
		if v, n := b.sum("", "requests_per_min"); n > 0 {
			add("requests", UnitRate, v)
		}
	}
	return out
}
