-- +goose Up
-- A host run records the moment PatchPilot sent the reboot, with the boot ID
-- it saw before it. When HomeHub itself goes down with that reboot (it runs on
-- the host, or in a guest of it), the next start finds the marker and finishes
-- the run (wait for the new boot ID, health check) instead of failing it.
alter table patchpilot_host_runs
  add column reboot_boot_id text not null default '',
  add column reboot_sent_at timestamptz;

-- +goose Down
alter table patchpilot_host_runs
  drop column reboot_boot_id,
  drop column reboot_sent_at;
