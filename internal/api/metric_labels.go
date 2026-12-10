package api

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/rbac"
)

// Human names for the metric catalog, so History reads "Proxmox › web-01 ›
// CPU" instead of "proxmox/<id>/guest/101 · cpu". System names come from the
// integrations, item names from each connection's own resource list (cached
// for a minute), metric labels from the table below.

type itemNames struct {
	mu   sync.Mutex
	at   map[uuid.UUID]time.Time
	byID map[uuid.UUID]map[string]string // integration -> resource path -> name
}

const itemNamesTTL = time.Minute

func (s *Server) itemNamesFor(ctx context.Context, id uuid.UUID) map[string]string {
	s.names.mu.Lock()
	if s.names.byID == nil {
		s.names.byID = map[uuid.UUID]map[string]string{}
		s.names.at = map[uuid.UUID]time.Time{}
	}
	if m, ok := s.names.byID[id]; ok && time.Since(s.names.at[id]) < itemNamesTTL {
		s.names.mu.Unlock()
		return m
	}
	old := s.names.byID[id]
	s.names.mu.Unlock()

	m := map[string]string{}
	if s.integrations != nil {
		if conn, err := s.integrations.Connection(id); err == nil {
			cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			res, err := conn.Resources(cctx)
			cancel()
			if err != nil {
				m = old // keep the last good names when the system hiccups
			}
			for _, r := range res {
				if r.Name != "" {
					m[r.Path] = r.Name
				}
			}
		} else {
			m = old
		}
	}
	if m == nil {
		m = map[string]string{}
	}
	s.names.mu.Lock()
	s.names.byID[id] = m
	s.names.at[id] = time.Now()
	s.names.mu.Unlock()
	return m
}

var metricLabels = map[string]string{
	"cpu": "CPU", "cpu_pct": "CPU", "mem_used": "Memory used", "mem_total": "Memory total", "mem_pct": "Memory",
	"temperature": "Temperature", "current_temperature": "Temperature", "target_temperature": "Target temperature",
	"rx_bps": "Download", "tx_bps": "Upload", "bitrate_bps": "Bitrate", "speed_mbps": "Link speed", "link": "Link up",
	"clients": "Clients", "fan_rpm": "Fan speed", "fan_duty": "Fan duty",
	"coverage_pct": "Recording coverage", "recording": "Recording", "retention_hours": "Retention", "storage_bytes": "Storage used",
	"players_online": "Players online", "players": "Players", "heap_used_mb": "Memory used", "tps": "Ticks per second", "mspt": "Tick time",
	"queries_per_min": "Queries per minute", "blocked_per_min": "Blocked per minute", "blocked_pct": "Blocked",
	"qps": "Queries per second", "slow_queries_total": "Slow queries", "threads_connected": "Connections",
	"sites_managed": "Managed sites", "sites_total": "Sites", "devices_online": "Devices online", "devices_total": "Devices",
	"disks": "Disks", "updates_pending": "Updates pending", "state": "State", "value": "Value",
	"humidity": "Humidity", "battery": "Battery", "power": "Power", "energy": "Energy", "voltage": "Voltage",
	"current": "Current", "illuminance": "Illuminance", "pressure": "Pressure", "atmospheric_pressure": "Air pressure",
	"signal_strength": "Signal strength", "pm25": "PM2.5", "duration": "Duration", "distance": "Distance",
	"weight": "Weight", "data_size": "Data size",
}

func metricLabel(metric string) string {
	if l, ok := metricLabels[metric]; ok {
		return l
	}
	s := strings.ReplaceAll(metric, "_", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func metricKind(metric, unit string) MetricSeriesInfoKind {
	u := strings.ToLower(strings.TrimSpace(unit))
	switch {
	case u == "fraction":
		return MetricSeriesInfoKindFraction
	case u == "percent" || u == "%" || strings.HasPrefix(u, "% "):
		return MetricSeriesInfoKindPercent
	case u == "bytes" || u == "b" || u == "kb" || u == "mb" || u == "gb" || u == "kib" || u == "mib" || u == "gib":
		return MetricSeriesInfoKindBytes
	case u == "bps" || u == "bit/s" || u == "mbit/s" || u == "kbit/s":
		return MetricSeriesInfoKindBitrate
	case u == "per_min" || u == "/min" || metric == "qps":
		return MetricSeriesInfoKindRate
	case u == "°c" || u == "°f" || u == "c":
		return MetricSeriesInfoKindTemperature
	case u == "ms" || u == "s" || u == "min" || u == "h" || u == "hours":
		return MetricSeriesInfoKindDuration
	case u == "bool":
		return MetricSeriesInfoKindBool
	case u == "w" || u == "kw":
		return MetricSeriesInfoKindPower
	case u == "wh" || u == "kwh":
		return MetricSeriesInfoKindEnergy
	case u == "count" || u == "":
		if metric == "state" || u == "" {
			return MetricSeriesInfoKindOther
		}
		return MetricSeriesInfoKindCount
	}
	return MetricSeriesInfoKindOther
}

var itemKinds = map[string]string{
	"guest": "vm", "node": "node", "container": "container", "camera": "camera",
	"sensor": "sensor", "binary_sensor": "sensor", "climate": "sensor",
	"port": "interface", "disk": "disk", "host": "host", "server": "server",
}

// splitResource reads "<type>/<id>[/<kind>/<leaf…>]".
func splitResource(resource string) (typ string, id uuid.UUID, kind, leaf string, ok bool) {
	parts := strings.SplitN(resource, "/", 4)
	if len(parts) < 2 {
		return "", uuid.Nil, "", "", false
	}
	id, err := uuid.Parse(parts[1])
	if err != nil {
		return "", uuid.Nil, "", "", false
	}
	if len(parts) >= 3 {
		kind = parts[2]
	}
	if len(parts) == 4 {
		leaf = parts[3]
	}
	return parts[0], id, kind, leaf, true
}

// labelSeries fills the human fields of catalog entries in place.
func (s *Server) labelSeries(ctx context.Context, out []MetricSeriesInfo) {
	systems := map[uuid.UUID]string{}
	if list, err := s.store.ListIntegrations(ctx); err == nil {
		for _, in := range list {
			systems[in.ID] = in.Name
		}
	}
	needed := map[uuid.UUID]bool{}
	for _, e := range out {
		if _, id, kind, _, ok := splitResource(e.Resource); ok && kind != "" {
			if _, known := systems[id]; known {
				needed[id] = true
			}
		}
	}
	names := map[uuid.UUID]map[string]string{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for id := range needed {
		wg.Add(1)
		go func(id uuid.UUID) {
			defer wg.Done()
			m := s.itemNamesFor(ctx, id)
			mu.Lock()
			names[id] = m
			mu.Unlock()
		}(id)
	}
	wg.Wait()

	for i := range out {
		e := &out[i]
		label := metricLabel(e.Metric)
		kind := metricKind(e.Metric, e.Unit)
		e.MetricLabel, e.Kind = &label, &kind
		_, id, k, leaf, ok := splitResource(e.Resource)
		if !ok {
			continue
		}
		if name, known := systems[id]; known {
			sid, sname := id, name
			e.SystemId, e.SystemName = &sid, &sname
		}
		if k == "" {
			continue
		}
		ik := itemKinds[k]
		if ik == "" {
			ik = k
		}
		e.ItemKind = &ik
		name := names[id][e.Resource]
		if name == "" {
			name = leaf
			if name == "" {
				name = k
			}
		}
		e.ItemName = &name
	}
}

// ---- presets -----------------------------------------------------------------

type presetSpec struct {
	key, label string
	typ        string // integration type, "" for any
	match      func(e MetricSeriesInfo) bool
}

func itemKindIs(kinds ...string) func(MetricSeriesInfo) bool {
	return func(e MetricSeriesInfo) bool {
		if e.ItemKind == nil {
			return false
		}
		for _, k := range kinds {
			if *e.ItemKind == k {
				return true
			}
		}
		return false
	}
}

func and(fs ...func(MetricSeriesInfo) bool) func(MetricSeriesInfo) bool {
	return func(e MetricSeriesInfo) bool {
		for _, f := range fs {
			if !f(e) {
				return false
			}
		}
		return true
	}
}

func metricIs(ms ...string) func(MetricSeriesInfo) bool {
	return func(e MetricSeriesInfo) bool {
		for _, m := range ms {
			if e.Metric == m {
				return true
			}
		}
		return false
	}
}

var systemLevel = func(e MetricSeriesInfo) bool { return e.ItemKind == nil }

var presetSpecs = []presetSpec{
	{"nodeCpu", "Node CPU", "proxmox", and(itemKindIs("node"), metricIs("cpu"))},
	{"nodeMemory", "Node memory", "proxmox", and(itemKindIs("node"), metricIs("mem_used"))},
	{"guestCpu", "VM and container CPU", "proxmox", and(itemKindIs("vm"), metricIs("cpu"))},
	{"containerCpu", "Container CPU", "docker", and(itemKindIs("container"), metricIs("cpu"))},
	{"containerMemory", "Container memory", "docker", and(itemKindIs("container"), metricIs("mem_used"))},
	{"throughput", "Network throughput", "switchui", and(itemKindIs("interface"), metricIs("rx_bps", "tx_bps"))},
	{"switchHealth", "Switch health", "switchui", and(systemLevel, metricIs("cpu_pct", "mem_pct", "temperature"))},
	{"diskTemperatures", "Disk temperatures", "unraid", and(itemKindIs("disk"), metricIs("temperature"))},
	{"temperatures", "Temperatures", "homeassistant", metricIs("temperature", "current_temperature")},
	{"players", "Players online", "minecraft", and(itemKindIs("server"), metricIs("players_online"))},
	{"tickRate", "Ticks per second", "minecraft", and(itemKindIs("server"), metricIs("tps"))},
	{"players", "Players online", "amp", metricIs("players_online", "players")},
	{"cameraStorage", "Camera storage", "aperture", and(itemKindIs("camera"), metricIs("storage_bytes"))},
	{"dnsQueries", "DNS queries", "adguard", metricIs("queries_per_min", "blocked_per_min")},
}

const presetMax = 6

type presetRef = struct {
	Metric   string `json:"metric"`
	Resource string `json:"resource"`
}

// buildPresets makes the starter and per-system sets from labelled, live
// entries (the caller filters by permission and freshness).
func buildPresets(live []MetricSeriesInfo) []MetricPreset {
	sort.SliceStable(live, func(i, j int) bool {
		a, b := live[i], live[j]
		if sa, sb := deref(a.SystemName), deref(b.SystemName); sa != sb {
			return sa < sb
		}
		if ia, ib := deref(a.ItemName), deref(b.ItemName); ia != ib {
			return ia < ib
		}
		return a.Metric < b.Metric
	})
	out := []MetricPreset{}

	// Starter: CPU and memory of the first host-like item, plus one temperature.
	var starter []presetRef
	pick := func(f func(MetricSeriesInfo) bool) *MetricSeriesInfo {
		for i := range live {
			if f(live[i]) {
				return &live[i]
			}
		}
		return nil
	}
	cpu := pick(and(itemKindIs("node"), metricIs("cpu")))
	if cpu == nil {
		cpu = pick(metricIs("cpu", "cpu_pct"))
	}
	if cpu != nil {
		starter = append(starter, presetRef{Resource: cpu.Resource, Metric: cpu.Metric})
		if mem := pick(func(e MetricSeriesInfo) bool {
			return e.Resource == cpu.Resource && (e.Metric == "mem_used" || e.Metric == "mem_pct")
		}); mem != nil {
			starter = append(starter, presetRef{Resource: mem.Resource, Metric: mem.Metric})
		} else if mem := pick(metricIs("mem_used", "mem_pct")); mem != nil {
			starter = append(starter, presetRef{Resource: mem.Resource, Metric: mem.Metric})
		}
	}
	if t := pick(func(e MetricSeriesInfo) bool {
		return e.Kind != nil && *e.Kind == MetricSeriesInfoKindTemperature && e.Metric != "target_temperature"
	}); t != nil {
		starter = append(starter, presetRef{Resource: t.Resource, Metric: t.Metric})
	}
	if len(starter) > 0 {
		yes := true
		out = append(out, MetricPreset{Id: "starter", Key: "starter", Label: "CPU, memory and temperature", Starter: &yes, Series: starter})
	}

	// Per system.
	type sys struct {
		id   uuid.UUID
		name string
		typ  string
	}
	var systems []sys
	seen := map[uuid.UUID]bool{}
	for _, e := range live {
		typ, id, _, _, ok := splitResource(e.Resource)
		if ok && e.SystemId != nil && !seen[id] {
			seen[id] = true
			systems = append(systems, sys{id, deref(e.SystemName), typ})
		}
	}
	for _, sy := range systems {
		for _, sp := range presetSpecs {
			if sp.typ != "" && sp.typ != sy.typ {
				continue
			}
			var refs []presetRef
			for _, e := range live {
				if e.SystemId == nil || *e.SystemId != sy.id || !sp.match(e) {
					continue
				}
				refs = append(refs, presetRef{Resource: e.Resource, Metric: e.Metric})
				if len(refs) == presetMax {
					break
				}
			}
			if len(refs) == 0 {
				continue
			}
			name := sy.name
			out = append(out, MetricPreset{
				Id: fmt.Sprintf("%s:%s", sp.key, sy.id), Key: sp.key,
				Label: sp.label, SystemName: &name, Series: refs,
			})
		}
	}
	return out
}

// visibleSeries is the labelled catalog the caller may view.
func (s *Server) visibleSeries(ctx context.Context) ([]MetricSeriesInfo, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	series, err := s.store.ListMetricSeries(ctx)
	if err != nil {
		return nil, err
	}
	out := []MetricSeriesInfo{}
	for _, info := range series {
		if !s.can(ctx, id, info.Resource, rbac.LevelView) {
			continue
		}
		out = append(out, MetricSeriesInfo{Resource: info.Resource, Metric: info.Metric, Unit: info.Unit, LastSeen: info.LastSeen})
	}
	s.labelSeries(ctx, out)
	return out, nil
}

func (s *Server) ListMetricPresets(ctx context.Context, _ ListMetricPresetsRequestObject) (ListMetricPresetsResponseObject, error) {
	all, err := s.visibleSeries(ctx)
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().Add(-24 * time.Hour)
	var live []MetricSeriesInfo
	for _, e := range all {
		if e.LastSeen != nil && e.LastSeen.After(cutoff) {
			live = append(live, e)
		}
	}
	return ListMetricPresets200JSONResponse(buildPresets(live)), nil
}
