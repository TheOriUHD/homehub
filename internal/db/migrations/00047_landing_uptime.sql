-- +goose Up
-- One row per tile per hour: how many one-minute samples found it up or down.
-- Samples with no verdict (a disabled system, a probe still pending) count for
-- neither, so a quiet tile reads as "no data", never as an outage.
create table landing_uptime (
    tile_key text not null,
    hour timestamptz not null,
    up integer not null default 0,
    down integer not null default 0,
    primary key (tile_key, hour)
);
create index landing_uptime_hour_idx on landing_uptime (hour);

-- +goose Down
drop table landing_uptime;
