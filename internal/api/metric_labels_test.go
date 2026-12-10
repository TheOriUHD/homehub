package api

import (
	"testing"

	"github.com/google/uuid"
)

func TestMetricKind(t *testing.T) {
	cases := map[[2]string]MetricSeriesInfoKind{
		{"cpu", "fraction"}: MetricSeriesInfoKindFraction, {"cpu_pct", "%"}: MetricSeriesInfoKindPercent,
		{"mem_used", "bytes"}: MetricSeriesInfoKindBytes, {"rx_bps", "bit/s"}: MetricSeriesInfoKindBitrate,
		{"temperature", "°C"}: MetricSeriesInfoKindTemperature, {"players_online", "count"}: MetricSeriesInfoKindCount,
		{"state", ""}: MetricSeriesInfoKindOther, {"queries_per_min", "per_min"}: MetricSeriesInfoKindRate,
	}
	for in, want := range cases {
		if got := metricKind(in[0], in[1]); got != want {
			t.Errorf("metricKind(%q,%q) = %s, want %s", in[0], in[1], got, want)
		}
	}
	if metricLabel("cpu") != "CPU" || metricLabel("some_new_thing") != "Some new thing" {
		t.Error("metricLabel")
	}
}

func TestBuildPresets(t *testing.T) {
	pve, sw := uuid.New(), uuid.New()
	mk := func(typ string, id uuid.UUID, sys, kind, item, metric, unit string) MetricSeriesInfo {
		res := typ + "/" + id.String()
		e := MetricSeriesInfo{Metric: metric, Unit: unit, SystemId: &id, SystemName: &sys}
		if kind != "" {
			res += "/x/" + item
			k, n := kind, item
			e.ItemKind, e.ItemName = &k, &n
		}
		e.Resource = res
		k := metricKind(metric, unit)
		e.Kind = &k
		return e
	}
	live := []MetricSeriesInfo{
		mk("proxmox", pve, "Cluster", "node", "b", "cpu", "fraction"),
		mk("proxmox", pve, "Cluster", "node", "a", "cpu", "fraction"),
		mk("proxmox", pve, "Cluster", "node", "a", "mem_used", "bytes"),
		mk("switchui", sw, "Switch", "", "", "temperature", "°C"),
		mk("switchui", sw, "Switch", "interface", "1", "rx_bps", "bit/s"),
	}
	ps := buildPresets(live)
	if len(ps) == 0 || ps[0].Key != "starter" || len(ps[0].Series) != 3 {
		t.Fatalf("starter: %+v", ps)
	}
	if ps[0].Series[0].Metric != "cpu" || ps[0].Series[1].Metric != "mem_used" || ps[0].Series[0].Resource != ps[0].Series[1].Resource {
		t.Errorf("starter should pair cpu and memory of the same node: %+v", ps[0].Series)
	}
	keys := map[string]int{}
	for _, p := range ps {
		keys[p.Key] = len(p.Series)
	}
	if keys["nodeCpu"] != 2 || keys["nodeMemory"] != 1 || keys["throughput"] != 1 || keys["switchHealth"] != 1 {
		t.Errorf("per-system presets: %v", keys)
	}
}
