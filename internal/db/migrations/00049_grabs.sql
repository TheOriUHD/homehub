-- +goose Up
-- The link downloader. One row per pasted link (a "grab"); a link can yield
-- several files (a gallery, a post with four photos), each its own grab_files
-- row. Personal data like conversions: every query is scoped by user_id and
-- there is no RBAC resource. Rows and working files expire after 24 hours.
create table grabs (
    id          uuid primary key,
    user_id     uuid not null references users (id) on delete cascade,
    url         text not null,
    status      text not null check (status in ('queued', 'running', 'done', 'failed')),
    stage       text not null default '',
    progress    real not null default 0,
    platform    text not null default '',
    title       text not null default '',
    uploader    text not null default '',
    error       text not null default '',
    created_at  timestamptz not null default now(),
    finished_at timestamptz,
    expires_at  timestamptz not null
);
create index grabs_user_idx on grabs (user_id, created_at desc);
create index grabs_expires_idx on grabs (expires_at);

create table grab_files (
    id          uuid primary key,
    grab_id     uuid not null references grabs (id) on delete cascade,
    position    integer not null,
    kind        text not null check (kind in ('video', 'audio', 'image')),
    name        text not null,
    mime        text not null,
    bytes       bigint not null,
    width       integer not null default 0,
    height      integer not null default 0,
    duration_ms bigint not null default 0,
    has_audio   boolean not null default false,
    has_thumb   boolean not null default false,
    note        text not null default ''
);
create index grab_files_grab_idx on grab_files (grab_id, position);

-- +goose Down
drop table grab_files;
drop table grabs;
