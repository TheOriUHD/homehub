-- +goose Up
-- The address a person opens a system at. Separate from config on purpose:
-- it says nothing about how HomeHub connects, so changing it never moves a
-- stored secret and never needs one entered again.
alter table integrations add column web_url text;

-- The landing page is one shared layout, so one row. updated_at doubles as the
-- version a save must name, which is how a save notices someone else's.
create table landing_layout (
    id         boolean primary key default true check (id),
    items      jsonb not null default '[]'::jsonb,
    updated_at timestamptz not null default clock_timestamp(),
    updated_by uuid references users (id) on delete set null
);
insert into landing_layout (id) values (true);

-- +goose Down
drop table landing_layout;
alter table integrations drop column web_url;
