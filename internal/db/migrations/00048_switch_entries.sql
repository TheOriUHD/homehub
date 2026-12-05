-- +goose Up
-- The OpenWrt switch's own log and event list, kept by HomeHub. The switch
-- holds only its last 1000 log and 500 event entries; HomeHub re-reads with a
-- margin and folds repeats into one row by dedup, so a re-read entry, or one
-- the switch rewrote in place (sign-in counts), updates instead of adding.
create table switch_entries (
    id             bigint generated always as identity primary key,
    integration_id uuid not null references integrations (id) on delete cascade,
    stream         text not null check (stream in ('log', 'events')),
    t              timestamptz not null,
    type           text not null,
    port           smallint,
    dedup          text not null,
    entry          jsonb not null,
    recorded_at    timestamptz not null default now(),
    updated_at     timestamptz not null default now(),
    unique (integration_id, stream, dedup)
);
create index switch_entries_page_idx on switch_entries (integration_id, t desc, id desc);
create index switch_entries_t_idx on switch_entries (t);

-- +goose Down
drop table switch_entries;
