package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// SwitchEntry is one line of an OpenWrt switch's log or event list as HomeHub
// keeps it. Entry is the switch's own JSON object, unchanged.
type SwitchEntry struct {
	ID         int64           `db:"id"`
	Stream     string          `db:"stream"`
	T          time.Time       `db:"t"`
	Type       string          `db:"type"`
	Port       *int16          `db:"port"`
	Dedup      string          `db:"dedup"`
	Entry      json.RawMessage `db:"entry"`
	RecordedAt time.Time       `db:"recorded_at"`
}

const switchEntryCols = `id, stream, t, type, port, dedup, entry, recorded_at`

// UpsertSwitchEntries stores entries, folding each into the row with the same
// dedup key. An entry the switch rewrote (a sign-in's count and until) replaces
// the stored copy; an identical one changes nothing. It returns how many rows
// were added or changed.
func (s *Store) UpsertSwitchEntries(ctx context.Context, integrationID uuid.UUID, entries []SwitchEntry) (int64, error) {
	if len(entries) == 0 {
		return 0, nil
	}
	batch := &pgx.Batch{}
	for _, e := range entries {
		batch.Queue(`
			insert into switch_entries (integration_id, stream, t, type, port, dedup, entry)
			values ($1, $2, $3, $4, $5, $6, $7)
			on conflict (integration_id, stream, dedup) do update
			set entry = excluded.entry, updated_at = now()
			where switch_entries.entry is distinct from excluded.entry`,
			integrationID, e.Stream, e.T, e.Type, e.Port, e.Dedup, e.Entry)
	}
	results := s.pool.SendBatch(ctx, batch)
	defer results.Close()
	var changed int64
	for range entries {
		tag, err := results.Exec()
		if err != nil {
			return changed, err
		}
		changed += tag.RowsAffected()
	}
	return changed, nil
}

// SwitchEntryQuery selects a page of entries, newest first.
type SwitchEntryQuery struct {
	Since time.Time // entries at or after; zero means everything kept
	// Before pages backwards: entries strictly older than (BeforeT, BeforeID).
	BeforeT  *time.Time
	BeforeID int64
	Types    []string // empty means every type
	Streams  []string // empty means both
	Limit    int
	// Visibility: AllPorts admits every row; otherwise rows without a port
	// need Instance, and rows with one need it in Ports.
	AllPorts bool
	Instance bool
	Ports    []int16
}

// ListSwitchEntries returns one page, newest first.
func (s *Store) ListSwitchEntries(ctx context.Context, integrationID uuid.UUID, q SwitchEntryQuery) ([]SwitchEntry, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = 200
	}
	var beforeT any
	if q.BeforeT != nil {
		beforeT = *q.BeforeT
	}
	types := q.Types
	if types == nil {
		types = []string{}
	}
	streams := q.Streams
	if streams == nil {
		streams = []string{}
	}
	ports := q.Ports
	if ports == nil {
		ports = []int16{}
	}
	return scanMany[SwitchEntry](s.pool.Query(ctx, `
		select `+switchEntryCols+` from switch_entries
		where integration_id = $1
		  and t >= $2
		  and ($3::timestamptz is null or (t, id) < ($3::timestamptz, $4::bigint))
		  and (cardinality($5::text[]) = 0 or type = any($5::text[]))
		  and (cardinality($6::text[]) = 0 or stream = any($6::text[]))
		  and ($7::boolean or (port is null and $8::boolean) or port = any($9::smallint[]))
		order by t desc, id desc
		limit $10`,
		integrationID, q.Since, beforeT, q.BeforeID, types, streams, q.AllPorts, q.Instance, ports, limit))
}

// LatestSwitchEntryTime is the newest stored t of one stream, zero when none.
func (s *Store) LatestSwitchEntryTime(ctx context.Context, integrationID uuid.UUID, stream string) (time.Time, error) {
	var t *time.Time
	err := s.pool.QueryRow(ctx,
		`select max(t) from switch_entries where integration_id = $1 and stream = $2`,
		integrationID, stream).Scan(&t)
	if err != nil || t == nil {
		return time.Time{}, err
	}
	return *t, nil
}

// PruneSwitchEntries drops entries older than the cutoff.
func (s *Store) PruneSwitchEntries(ctx context.Context, before time.Time) (int64, error) {
	tag, err := s.pool.Exec(ctx, `delete from switch_entries where t < $1`, before)
	return tag.RowsAffected(), err
}

// LatestMetricTime is the newest raw sample of one series, zero when none.
func (s *Store) LatestMetricTime(ctx context.Context, resource, metric string) (time.Time, error) {
	var t *time.Time
	err := s.pool.QueryRow(ctx, `
		select max(ms.ts) from metric_samples ms
		join metric_series s on s.id = ms.series_id
		where s.resource = $1 and s.metric = $2`, resource, metric).Scan(&t)
	if err != nil || t == nil {
		return time.Time{}, err
	}
	return *t, nil
}

// MetricMinutes lists the minutes since from that hold at least one raw
// sample of a series.
func (s *Store) MetricMinutes(ctx context.Context, resource, metric string, from time.Time) ([]time.Time, error) {
	rows, err := s.pool.Query(ctx, `
		select distinct date_bin('1 minute', ms.ts, timestamptz 'epoch') from metric_samples ms
		join metric_series s on s.id = ms.series_id
		where s.resource = $1 and s.metric = $2 and ms.ts >= $3`, resource, metric, from)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[time.Time])
}

// MetricBucket is one averaged point of one series.
type MetricBucket struct {
	Resource string    `db:"resource"`
	Metric   string    `db:"metric"`
	TS       time.Time `db:"ts"`
	Avg      float64   `db:"avg_value"`
}

// MetricBuckets averages raw samples of the given series into buckets over
// [from, to]. For spans the raw tier no longer holds, rollup selects the
// stored tier ("5m" or "1h") to fill in buckets the raw samples lack.
func (s *Store) MetricBuckets(ctx context.Context, resources, metrics []string, from, to time.Time, bucket time.Duration, rollup string) ([]MetricBucket, error) {
	rows, err := scanMany[MetricBucket](s.pool.Query(ctx, `
		select s.resource, s.metric, date_bin($4::interval, ms.ts, timestamptz 'epoch') as ts, avg(ms.value) as avg_value
		from metric_samples ms
		join metric_series s on s.id = ms.series_id
		where s.resource = any($1::text[]) and s.metric = any($2::text[]) and ms.ts >= $3 and ms.ts <= $5
		group by s.resource, s.metric, 3
		order by 3`, resources, metrics, from, bucket.String(), to))
	if err != nil || rollup == "" {
		return rows, err
	}
	// Fill from the rollup tier only before the first raw bucket, so the two
	// never overlap.
	first := to
	for _, r := range rows {
		if r.TS.Before(first) {
			first = r.TS
		}
	}
	if !first.After(from) {
		return rows, nil
	}
	older, err := scanMany[MetricBucket](s.pool.Query(ctx, `
		select s.resource, s.metric, date_bin($4::interval, r.ts, timestamptz 'epoch') as ts, avg(r.avg_value) as avg_value
		from metric_rollups r
		join metric_series s on s.id = r.series_id
		where s.resource = any($1::text[]) and s.metric = any($2::text[]) and r.bucket = $6
		  and r.ts >= $3 and r.ts < $5
		group by s.resource, s.metric, 3
		order by 3`, resources, metrics, from, bucket.String(), first, rollup))
	if err != nil {
		return nil, err
	}
	return append(older, rows...), nil
}
