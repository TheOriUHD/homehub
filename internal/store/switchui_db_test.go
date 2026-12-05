package store_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/store"
)

func port(n int16) *int16 { return &n }

// The switch's log as HomeHub keeps it: one row per entry however often it is
// read, a rewritten entry updates its row, pages run newest first, and a
// caller sees only the ports it may. Database-backed.
func TestSwitchEntriesFoldAndPage(t *testing.T) {
	st := dbStore(t)
	ctx := context.Background()
	inst, err := st.CreateIntegration(ctx, "switchui", "Switch "+uuid.NewString(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.DeleteIntegration(context.Background(), inst.ID) })
	base := time.Now().Truncate(time.Second).Add(-time.Hour)
	entry := func(sec int, typ string, p *int16, raw string) store.SwitchEntry {
		return store.SwitchEntry{Stream: "log", T: base.Add(time.Duration(sec) * time.Second), Type: typ, Port: p,
			Dedup: typ + "|" + raw[:8], Entry: json.RawMessage(raw)}
	}
	first := []store.SwitchEntry{
		entry(1, "link-down", port(5), `{"t":1,"type":"link-down","port":"lan5"}`),
		entry(2, "signin", nil, `{"t":2,"type":"signin","user":"HomeHub"}`),
		entry(3, "errors", port(2), `{"t":3,"type":"errors","port":"lan2"}`),
	}
	if n, err := st.UpsertSwitchEntries(ctx, inst.ID, first); err != nil || n != 3 {
		t.Fatalf("first upsert: %d %v", n, err)
	}
	if n, err := st.UpsertSwitchEntries(ctx, inst.ID, first); err != nil || n != 0 {
		t.Fatalf("re-read changed %d rows (%v)", n, err)
	}
	rewritten := entry(2, "signin", nil, `{"t":2,"type":"signin","user":"HomeHub","count":3}`)
	rewritten.Dedup = first[1].Dedup
	if n, err := st.UpsertSwitchEntries(ctx, inst.ID, []store.SwitchEntry{rewritten}); err != nil || n != 1 {
		t.Fatalf("rewrite: %d %v", n, err)
	}

	all, err := st.ListSwitchEntries(ctx, inst.ID, store.SwitchEntryQuery{AllPorts: true, Limit: 10})
	if err != nil || len(all) != 3 {
		t.Fatalf("list: %d %v", len(all), err)
	}
	if all[0].Type != "errors" || all[2].Type != "link-down" {
		t.Fatalf("order: %s %s %s", all[0].Type, all[1].Type, all[2].Type)
	}
	var signin map[string]any
	_ = json.Unmarshal(all[1].Entry, &signin)
	if signin["count"] != float64(3) {
		t.Fatalf("the rewrite did not land: %s", all[1].Entry)
	}

	// Paging with the (t, id) cursor.
	page1, _ := st.ListSwitchEntries(ctx, inst.ID, store.SwitchEntryQuery{AllPorts: true, Limit: 2})
	last := page1[len(page1)-1]
	page2, _ := st.ListSwitchEntries(ctx, inst.ID, store.SwitchEntryQuery{AllPorts: true, Limit: 2, BeforeT: &last.T, BeforeID: last.ID})
	if len(page1) != 2 || len(page2) != 1 || page2[0].Type != "link-down" {
		t.Fatalf("pages %d %d", len(page1), len(page2))
	}

	// Port 2 only: its row and nothing without a port.
	scoped, _ := st.ListSwitchEntries(ctx, inst.ID, store.SwitchEntryQuery{Ports: []int16{2}, Limit: 10})
	if len(scoped) != 1 || scoped[0].Type != "errors" {
		t.Fatalf("scoped = %+v", scoped)
	}
	typed, _ := st.ListSwitchEntries(ctx, inst.ID, store.SwitchEntryQuery{AllPorts: true, Types: []string{"signin", "link-down"}, Since: base.Add(2 * time.Second), Limit: 10})
	if len(typed) != 1 || typed[0].Type != "signin" {
		t.Fatalf("types and since = %+v", typed)
	}
	if latest, err := st.LatestSwitchEntryTime(ctx, inst.ID, "log"); err != nil || !latest.Equal(base.Add(3*time.Second)) {
		t.Fatalf("latest = %v %v", latest, err)
	}
	if latest, err := st.LatestSwitchEntryTime(ctx, inst.ID, "events"); err != nil || !latest.IsZero() {
		t.Fatalf("latest events = %v %v", latest, err)
	}
	if n, err := st.PruneSwitchEntries(ctx, base.Add(2*time.Second)); err != nil || n < 1 {
		t.Fatalf("prune = %d %v", n, err)
	}
	if rest, _ := st.ListSwitchEntries(ctx, inst.ID, store.SwitchEntryQuery{AllPorts: true, Limit: 10}); len(rest) != 2 {
		t.Fatalf("after prune %d", len(rest))
	}
}

func TestMetricBucketsAndResumePoints(t *testing.T) {
	st := dbStore(t)
	ctx := context.Background()
	res := "switchui/" + uuid.NewString() + "/port/1"
	id, err := st.EnsureMetricSeries(ctx, res, "rx_bps", "bit/s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = st.Pool().Exec(context.Background(), `delete from metric_series where id = $1`, id) })
	start := time.Now().Truncate(time.Minute).Add(-10 * time.Minute)
	var rows [][]any
	for i := range 24 { // two minutes at 5 s
		rows = append(rows, []any{id, start.Add(time.Duration(i*5) * time.Second), float64(i)})
	}
	if err := st.InsertMetricSamples(ctx, rows); err != nil {
		t.Fatal(err)
	}
	latest, err := st.LatestMetricTime(ctx, res, "rx_bps")
	if err != nil || !latest.Equal(start.Add(115*time.Second)) {
		t.Fatalf("latest = %v %v", latest, err)
	}
	minutes, err := st.MetricMinutes(ctx, res, "rx_bps", start.Add(-time.Hour))
	if err != nil || len(minutes) != 2 {
		t.Fatalf("minutes = %v %v", minutes, err)
	}
	buckets, err := st.MetricBuckets(ctx, []string{res}, []string{"rx_bps", "tx_bps"}, start.Add(-time.Minute), time.Now(), time.Minute, "")
	if err != nil || len(buckets) != 2 || buckets[0].Avg != 5.5 || buckets[1].Avg != 17.5 {
		t.Fatalf("buckets = %+v %v", buckets, err)
	}
	if none, _ := st.LatestMetricTime(ctx, res, "tx_bps"); !none.IsZero() {
		t.Fatal("a series without samples has no latest time")
	}
}
