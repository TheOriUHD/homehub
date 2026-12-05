-- +goose Up
-- A device session is a session issued to an installed app (the iOS app)
-- instead of a browser. Its token is sent as "Authorization: Bearer", it is
-- named after the device, and it has no absolute lifetime cap: it lives while
-- it is used (a rolling idle limit) until it is revoked like any session.
alter table sessions
  add column device_name text not null default '',
  add column device_platform text not null default '',
  add column device_model text not null default '';

-- +goose Down
alter table sessions
  drop column device_name,
  drop column device_platform,
  drop column device_model;
