-- +goose Up
-- A link with several items (a gallery, a playlist) reports which one is
-- downloading: item of items. 0 of 0 while unknown or for a single item.
alter table grabs
  add column item integer not null default 0,
  add column items integer not null default 0;

-- +goose Down
alter table grabs drop column item, drop column items;
