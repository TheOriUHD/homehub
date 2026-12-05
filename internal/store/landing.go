package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// LandingLayout is the one shared landing page. Items is opaque here: its
// shape belongs to internal/landing.
type LandingLayout struct {
	Items     json.RawMessage `db:"items"`
	UpdatedAt time.Time       `db:"updated_at"`
	UpdatedBy *uuid.UUID      `db:"updated_by"`
}

// ErrLandingConflict means someone else saved since the given version.
var ErrLandingConflict = errors.New("landing layout changed since it was loaded")

const landingCols = `items, updated_at, updated_by`

func (s *Store) GetLandingLayout(ctx context.Context) (*LandingLayout, error) {
	return scanOne[LandingLayout](s.pool.Query(ctx, `select `+landingCols+` from landing_layout`))
}

// SaveLandingLayout replaces the layout if it is still at version, in one
// statement so two saves cannot both pass the check.
func (s *Store) SaveLandingLayout(ctx context.Context, items json.RawMessage, version time.Time, by uuid.UUID) (*LandingLayout, error) {
	saved, err := scanOne[LandingLayout](s.pool.Query(ctx, `
		update landing_layout
		set items = $1, updated_at = clock_timestamp(), updated_by = $2
		where updated_at = $3
		returning `+landingCols, items, by, version))
	if errors.Is(err, ErrNotFound) {
		return nil, ErrLandingConflict
	}
	return saved, err
}

// LandingUptimeHour is one tile's samples for one hour.
type LandingUptimeHour struct {
	TileKey string    `db:"tile_key"`
	Hour    time.Time `db:"hour"`
	Up      int       `db:"up"`
	Down    int       `db:"down"`
}

// RecordLandingUptime adds one sample per tile to the current hour.
func (s *Store) RecordLandingUptime(ctx context.Context, up, down []string) error {
	_, err := s.pool.Exec(ctx, `
		insert into landing_uptime (tile_key, hour, up, down)
		select key, date_trunc('hour', now()), sum(u), sum(d) from (
			select unnest($1::text[]) as key, 1 as u, 0 as d
			union all
			select unnest($2::text[]), 0, 1
		) samples group by key
		on conflict (tile_key, hour) do update
		set up = landing_uptime.up + excluded.up,
		    down = landing_uptime.down + excluded.down`, up, down)
	return err
}

// LandingUptimeSince reads every tile's hours from a point in time on.
func (s *Store) LandingUptimeSince(ctx context.Context, since time.Time) ([]LandingUptimeHour, error) {
	rows, err := s.pool.Query(ctx,
		`select tile_key, hour, up, down from landing_uptime where hour >= $1`, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[LandingUptimeHour])
}

// PruneLandingUptime drops hours older than the page shows.
func (s *Store) PruneLandingUptime(ctx context.Context, before time.Time) error {
	_, err := s.pool.Exec(ctx, `delete from landing_uptime where hour < $1`, before)
	return err
}

// LatestSample is a series' newest value.
type LatestSample struct {
	Resource string  `db:"resource"`
	Metric   string  `db:"metric"`
	Value    float64 `db:"value"`
}

// LatestSamplesSince reads each series' newest value, leaving out series that
// have gone quiet: their last number is history, not state.
func (s *Store) LatestSamplesSince(ctx context.Context, since time.Time) ([]LatestSample, error) {
	rows, err := s.pool.Query(ctx, `
		select series.resource, series.metric, latest.value
		from (
			select distinct on (series_id) series_id, value
			from metric_samples where ts >= $1
			order by series_id, ts desc
		) latest
		join metric_series series on series.id = latest.series_id`, since)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByName[LatestSample])
}
