-- +goose Up
-- A companion device (an Apple Watch) gets its own device session, issued by
-- the phone's device session it is paired with. Revoking or expiring the
-- phone's session ends the companion's too.
alter table sessions
  add column companion_of uuid references sessions(id) on delete cascade;
create index sessions_companion_of_idx on sessions (companion_of) where companion_of is not null;

-- +goose Down
drop index if exists sessions_companion_of_idx;
alter table sessions drop column companion_of;
