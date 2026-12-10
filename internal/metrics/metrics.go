// Package metrics is history engine v1: raw samples recorded by integration
// drivers, rolled up into 5m and 1h tiers, queried by the graphs API. The
// full correlation/scrubbing UI arrives in a later phase on top of the same
// tables.
package metrics

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/TheOriUHD/homehub/internal/store"
)

// Sample is one metric observation for a resource.
type Sample struct {
	Resource string
	Metric   string
	Unit     string
	TS       time.Time
	Value    float64
}

const (
	watermarkKey  = "metrics_rollup_watermark"
	rollupLagSlop = 2 * time.Minute
)

// Retention is admin-configurable; the service reads it per maintenance run.
type RetentionFunc func(ctx context.Context) (raw, fiveMin, hour time.Duration)

type Service struct {
	store     *store.Store
	logger    *slog.Logger
	retention RetentionFunc

	mu     sync.Mutex
	series map[seriesKey]int64
}

type seriesKey struct{ resource, metric string }

func New(st *store.Store, retention RetentionFunc, logger *slog.Logger) *Service {
	return &Service{
		store:     st,
		retention: retention,
		logger:    logger.With("component", "metrics"),
		series:    map[seriesKey]int64{},
	}
}

// Record persists a batch of samples.
func (s *Service) Record(ctx context.Context, samples []Sample) error {
	rows := make([][]any, 0, len(samples))
	for _, sample := range samples {
		id, err := s.seriesID(ctx, sample.Resource, sample.Metric, sample.Unit)
		if err != nil {
			return err
		}
		ts := sample.TS
		if ts.IsZero() {
			ts = time.Now()
		}
		rows = append(rows, []any{id, ts, sample.Value})
	}
	return s.store.InsertMetricSamples(ctx, rows)
}

func (s *Service) seriesID(ctx context.Context, resource, metric, unit string) (int64, error) {
	key := seriesKey{resource, metric}
	s.mu.Lock()
	id, ok := s.series[key]
	s.mu.Unlock()
	if ok {
		return id, nil
	}
	id, err := s.store.EnsureMetricSeries(ctx, resource, metric, unit)
	if err != nil {
		return 0, err
	}
	s.mu.Lock()
	s.series[key] = id
	s.mu.Unlock()
	return id, nil
}

// Point is one graph point.
type Point struct {
	TS  time.Time `json:"ts"`
	Avg float64   `json:"avg"`
	Min float64   `json:"min"`
	Max float64   `json:"max"`
}

// Query returns points for a resource metric over [from, to], choosing the
// storage tier by span: raw under 6h, 5m rollups under 4 days, 1h beyond.
func (s *Service) Query(ctx context.Context, resource, metric string, from, to time.Time) ([]Point, error) {
	seriesID, err := s.store.MetricSeriesID(ctx, resource, metric)
	if err != nil {
		if err == store.ErrNotFound {
			return []Point{}, nil
		}
		return nil, err
	}
	span := to.Sub(from)
	var rows []store.MetricPoint
	var bucket time.Duration
	switch {
	case span <= 6*time.Hour:
		rows, err = s.store.QueryMetricRaw(ctx, seriesID, from, to)
	case span <= 4*24*time.Hour:
		bucket = 5 * time.Minute
		rows, err = s.store.QueryMetricRollup(ctx, seriesID, "5m", from, to)
	default:
		bucket = time.Hour
		rows, err = s.store.QueryMetricRollup(ctx, seriesID, "1h", from, to)
	}
	if err != nil {
		return nil, err
	}
	if bucket > 0 {
		// Rollups cover completed windows only: the newest stretch (and
		// everything on a fresh install) is still raw. Bucket it here so the
		// chart reaches now.
		tailFrom := from
		if len(rows) > 0 {
			tailFrom = rows[len(rows)-1].TS.Add(bucket)
		}
		if tailFrom.Before(to) {
			raw, err := s.store.QueryMetricRaw(ctx, seriesID, tailFrom, to)
			if err != nil {
				return nil, err
			}
			rows = append(rows, bucketPoints(raw, bucket)...)
		}
	}
	points := make([]Point, 0, len(rows))
	for _, r := range rows {
		points = append(points, Point{TS: r.TS, Avg: r.Avg, Min: r.Min, Max: r.Max})
	}
	return points, nil
}

// RunMaintenance rolls completed windows into both tiers and applies
// retention. Registered as the "metrics.maintenance" job, scheduled every
// five minutes.
func (s *Service) RunMaintenance(ctx context.Context) error {
	rawKeep, fiveMinKeep, hourKeep := s.retention(ctx)
	var watermark time.Time
	found, err := s.store.GetSettingInto(ctx, watermarkKey, &watermark)
	if err != nil {
		return err
	}
	if !found || watermark.IsZero() {
		watermark = time.Now().Add(-rawKeep)
	}
	// Only roll windows that are fully closed (with slop for late writers).
	until := time.Now().Add(-rollupLagSlop).Truncate(5 * time.Minute)
	if until.After(watermark) {
		if err := s.store.RollupMetrics(ctx, "5m", 5*time.Minute, watermark, until); err != nil {
			return err
		}
		hourUntil := until.Truncate(time.Hour)
		hourSince := watermark.Truncate(time.Hour)
		if hourUntil.After(hourSince) {
			if err := s.store.RollupMetrics(ctx, "1h", time.Hour, hourSince, hourUntil); err != nil {
				return err
			}
		}
		if err := s.store.SetSetting(ctx, watermarkKey, until); err != nil {
			return err
		}
	}
	if err := s.store.PruneMetrics(ctx, rawKeep, fiveMinKeep, hourKeep); err != nil {
		return err
	}
	return s.pruneOrphans(ctx)
}

// pruneOrphans drops the series of integrations that no longer exist and
// forgets their cached ids, so a path that comes back gets a fresh row rather
// than inserting against one that is gone.
func (s *Service) pruneOrphans(ctx context.Context) error {
	gone, err := s.store.PruneOrphanMetricSeries(ctx)
	if err != nil || len(gone) == 0 {
		return err
	}
	s.mu.Lock()
	for _, ref := range gone {
		delete(s.series, seriesKey{ref.Resource, ref.Metric})
	}
	s.mu.Unlock()
	s.logger.Info("pruned orphaned metric series", "count", len(gone))
	return nil
}

// bucketPoints aggregates raw points (oldest first) into buckets of size d,
// stamped with the bucket start like the rollup tiers.
func bucketPoints(raw []store.MetricPoint, d time.Duration) []store.MetricPoint {
	var out []store.MetricPoint
	n := 0
	for _, p := range raw {
		ts := p.TS.Truncate(d)
		if len(out) == 0 || !out[len(out)-1].TS.Equal(ts) {
			if n > 0 {
				out[len(out)-1].Avg /= float64(n)
			}
			out = append(out, store.MetricPoint{TS: ts, Avg: 0, Min: p.Min, Max: p.Max})
			n = 0
		}
		b := &out[len(out)-1]
		b.Avg += p.Avg
		b.Min = min(b.Min, p.Min)
		b.Max = max(b.Max, p.Max)
		n++
	}
	if n > 0 {
		out[len(out)-1].Avg /= float64(n)
	}
	return out
}
