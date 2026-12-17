package demo

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/TheOriUHD/homehub/internal/store"
)

// The simulators only start recording once the demo runs, so a fresh demo's
// charts would begin "now". backfillHistory waits until every system has
// recorded a few samples, then gives each series a past: raw samples for the
// last 6 hours and 5m/1h rollups for the last 30 days, wandering gently
// around the series' current value with a day/night swing. Series whose
// values are flags (only 0 and 1 seen) stay flat.
func init() {
	afterSeed = append(afterSeed, func(ctx context.Context, st *store.Store, logger *slog.Logger) error {
		go func() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(backfillDelay):
			}
			n, err := backfillHistory(ctx, st)
			if err != nil {
				logger.Warn("demo: history backfill failed", "error", err)
				return
			}
			logger.Info("demo: history backfilled", "series", n)
		}()
		return nil
	})
}

const backfillDelay = 90 * time.Second

func backfillHistory(ctx context.Context, st *store.Store) (int64, error) {
	tx, err := st.Pool().Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// base: per series its current level, whether it is a flag, and when
	// its real samples begin. Only series with no history yet are filled.
	const base = `
		create temp table demo_base on commit drop as
		select series_id,
		       avg(value) as v,
		       bool_and(value in (0, 1)) as flag,
		       min(ts) as first,
		       (abs(hashtext(series_id::text)) % 1000) / 1000.0 * 6.283 as phase
		from metric_samples
		group by series_id
		having min(ts) > now() - interval '1 hour'`
	if _, err := tx.Exec(ctx, base); err != nil {
		return 0, err
	}

	// shape(t) is the value at time t: the current level, a ±12% day/night
	// swing, a slower ±5% drift and ±3% noise. Percent-like series are kept
	// within 0..100 and nothing goes negative.
	const shape = `
		case when b.flag then b.v else greatest(0,
			case when b.v <= 100 and b.v >= 0 then least(100, {X}) else {X} end)
		end`
	const x = `b.v * (1
			+ 0.12 * sin(extract(epoch from t) / 86400.0 * 6.283 + b.phase)
			+ 0.05 * sin(extract(epoch from t) / 21600.0 * 6.283 + b.phase * 2)
			+ 0.03 * (random() - 0.5) * 2)`
	expr := strings.ReplaceAll(shape, "{X}", "("+x+")")

	raw := `
		insert into metric_samples (series_id, ts, value)
		select b.series_id, t, ` + expr + `
		from demo_base b,
		     generate_series(now() - interval '6 hours', b.first - interval '1 minute', interval '1 minute') t`
	if _, err := tx.Exec(ctx, raw); err != nil {
		return 0, err
	}
	for _, r := range []struct{ bucket, step, span string }{
		{"5m", "5 minutes", "4 days"},
		{"1h", "1 hour", "30 days"},
	} {
		q := `
			insert into metric_rollups (series_id, bucket, ts, avg_value, min_value, max_value, sample_count)
			select series_id, '` + r.bucket + `', t, v, v * 0.94, v * 1.06, 5
			from (
				select b.series_id, t, ` + expr + ` as v
				from demo_base b,
				     generate_series(date_trunc('hour', now() - interval '` + r.span + `'),
				                     b.first - interval '` + r.step + `', interval '` + r.step + `') t
			) s
			on conflict do nothing`
		if _, err := tx.Exec(ctx, q); err != nil {
			return 0, err
		}
	}
	// The dashboard's availability bars: every tile up for the past 30 days,
	// with one short dip on one tile so the bars look lived in.
	if _, err := tx.Exec(ctx, `
		insert into landing_uptime (tile_key, hour, up, down)
		select k.tile_key, h, case when k.first_key and h = date_trunc('hour', now() - interval '9 hours') then 57 else 60 end,
		       case when k.first_key and h = date_trunc('hour', now() - interval '9 hours') then 3 else 0 end
		from (select tile_key, tile_key = min(tile_key) over () as first_key, min(hour) as first
		      from landing_uptime group by tile_key) k,
		     generate_series(date_trunc('hour', now() - interval '30 days'), k.first - interval '1 hour', interval '1 hour') h
		on conflict do nothing`); err != nil {
		return 0, err
	}
	var n int64
	if err := tx.QueryRow(ctx, `select count(*) from demo_base`).Scan(&n); err != nil {
		return 0, err
	}
	return n, tx.Commit(ctx)
}
