-- +goose Up
-- A schedule can start after another one instead of at a cron time: when a
-- scheduled run of after_schedule_id ends in success, this one starts
-- after_delay_minutes later; any other outcome skips it for that round.
-- chain_since is the start of the last predecessor run already acted on, so a
-- run is followed once, and an old run does not fire a freshly made chain.
alter table patchpilot_schedules
  add column after_schedule_id uuid references patchpilot_schedules(id) on delete set null,
  add column after_delay_minutes integer not null default 15,
  add column chain_since timestamptz;

-- +goose Down
alter table patchpilot_schedules
  drop column after_schedule_id,
  drop column after_delay_minutes,
  drop column chain_since;
