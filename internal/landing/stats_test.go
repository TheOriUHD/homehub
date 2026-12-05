package landing

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/store"
)

func TestSystemStats(t *testing.T) {
	pve, ts, gone := uuid.New(), uuid.New(), "not-a-uuid"
	got := SystemStats([]store.LatestSample{
		{Resource: "proxmox/" + pve.String() + "/node/a", Metric: "cpu", Value: 0.1},
		{Resource: "proxmox/" + pve.String() + "/node/b", Metric: "cpu", Value: 0.3},
		{Resource: "proxmox/" + pve.String() + "/node/a", Metric: "mem_used", Value: 10},
		{Resource: "proxmox/" + pve.String() + "/node/a", Metric: "mem_total", Value: 40},
		{Resource: "proxmox/" + pve.String() + "/guest/100", Metric: "mem_used", Value: 5},
		{Resource: "proxmox/" + pve.String() + "/guest/101", Metric: "mem_used", Value: 0},
		{Resource: "tailscale/" + ts.String(), Metric: "devices_online", Value: 3},
		{Resource: "tailscale/" + ts.String(), Metric: "devices_total", Value: 7},
		{Resource: "proxmox/" + gone + "/node/a", Metric: "cpu", Value: 1},
	})
	if len(got) != 2 {
		t.Fatalf("%d systems: %v", len(got), got)
	}
	by := map[string]Stat{}
	for _, s := range got[IntegrationKey(pve)] {
		by[s.Key] = s
	}
	if c := by["cpu"].Value; c < 19.99 || c > 20.01 {
		t.Errorf("cpu averages the nodes: %v", c)
	}
	if m := by["memory"]; m.Value != 10 || m.Total == nil || *m.Total != 40 {
		t.Errorf("memory = %+v", m)
	}
	if g := by["guests"]; g.Value != 1 || *g.Total != 2 {
		t.Errorf("guests counts running ones: %+v", g)
	}
	d := got[IntegrationKey(ts)][0]
	if d.Key != "devices" || d.Value != 3 || *d.Total != 7 {
		t.Errorf("devices = %+v", d)
	}
}

func TestSystemStatsNothingFresh(t *testing.T) {
	if got := SystemStats(nil); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

// The landing page is public: whatever a sample's resource is called, only
// counts, percentages and rates may come out.
func TestNewTypesPublishFiguresWithoutNames(t *testing.T) {
	id := uuid.New()
	cases := map[string]struct {
		rows []store.LatestSample
		keys []string
	}{
		"pbs": {[]store.LatestSample{
			{Resource: "pbs/" + id.String() + "/datastore/secret-store", Metric: "used_bytes", Value: 90},
			{Resource: "pbs/" + id.String() + "/datastore/secret-store", Metric: "total_bytes", Value: 100},
			{Resource: "pbs/" + id.String(), Metric: "backup_groups", Value: 4},
		}, []string{"storageUsed", "backupGroups"}},
		"postgresql": {[]store.LatestSample{
			{Resource: "postgresql/" + id.String(), Metric: "databases", Value: 3},
			{Resource: "postgresql/" + id.String(), Metric: "connections", Value: 9},
			{Resource: "postgresql/" + id.String(), Metric: "size_bytes", Value: 900},
		}, []string{"databases", "connections", "size"}},
		"unraid": {[]store.LatestSample{
			{Resource: "unraid/" + id.String(), Metric: "used_pct", Value: 40},
			{Resource: "unraid/" + id.String(), Metric: "disks", Value: 5},
			{Resource: "unraid/" + id.String() + "/disk/secret-disk", Metric: "temperature", Value: 31},
		}, []string{"storageUsed", "disks"}},
		"forgejo": {[]store.LatestSample{
			{Resource: "forgejo/" + id.String(), Metric: "repositories", Value: 12},
			{Resource: "forgejo/" + id.String(), Metric: "mirrors", Value: 3},
		}, []string{"repositories", "mirrors"}},
		"prometheus": {[]store.LatestSample{
			{Resource: "prometheus/" + id.String(), Metric: "targets_up", Value: 9},
			{Resource: "prometheus/" + id.String(), Metric: "targets_total", Value: 10},
			{Resource: "prometheus/" + id.String(), Metric: "alerts_firing", Value: 0},
		}, []string{"targets", "firing"}},
		"grafana": {[]store.LatestSample{{Resource: "grafana/" + id.String(), Metric: "dashboards", Value: 7}}, []string{"dashboards"}},
		"uptimekuma": {[]store.LatestSample{
			{Resource: "uptimekuma/" + id.String(), Metric: "monitors_up", Value: 7},
			{Resource: "uptimekuma/" + id.String(), Metric: "monitors_total", Value: 8},
		}, []string{"monitors"}},
		"ntfy": {[]store.LatestSample{
			{Resource: "ntfy/" + id.String(), Metric: "messages", Value: 42},
			{Resource: "ntfy/" + id.String(), Metric: "message_rate", Value: 1},
		}, []string{"messages"}},
		"pocketid": {[]store.LatestSample{{Resource: "pocketid/" + id.String(), Metric: "pocketid_up", Value: 1}}, nil},
		"cloudflared": {[]store.LatestSample{
			{Resource: "cloudflared/" + id.String(), Metric: "connections", Value: 4},
			{Resource: "cloudflared/" + id.String(), Metric: "requests_per_min", Value: 20},
		}, []string{"connections", "requests"}},
	}
	for typ, tc := range cases {
		stats := SystemStats(tc.rows)[IntegrationKey(id)]
		if len(stats) > 3 {
			t.Errorf("%s: %d figures", typ, len(stats))
		}
		var keys []string
		for _, s := range stats {
			keys = append(keys, s.Key)
		}
		if !slices.Equal(keys, tc.keys) {
			t.Errorf("%s: keys = %v, want %v", typ, keys, tc.keys)
		}
		raw, _ := json.Marshal(stats)
		if strings.Contains(string(raw), "secret") {
			t.Errorf("%s leaks a name: %s", typ, raw)
		}
		if SystemIcon(typ) == "boxes" || ModulePath(typ, id) == "/systems" {
			t.Errorf("%s is not wired into the landing page", typ)
		}
	}
}
