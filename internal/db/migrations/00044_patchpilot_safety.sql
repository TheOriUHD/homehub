-- +goose Up
-- PatchPilot safety: a host can be linked to its Proxmox guest for a pre_patch
-- snapshot, gets checked after patching, and a failure waits for the owner.
-- The guest's node is not stored: HA moves guests, so it is looked up each run.
alter table patchpilot_hosts
    add column pve_integration_id uuid references integrations (id) on delete set null,
    add column pve_kind text check (pve_kind in ('qemu', 'lxc')),
    add column pve_vmid integer,
    add column snapshot_enabled boolean not null default true,
    add column health_url text not null default '',
    add column health_port integer not null default 0,
    add column is_self boolean not null default false;

alter table patchpilot_schedules
    add column stop_on_failure boolean not null default true;

alter table patchpilot_host_runs
    add column snapshot_name text not null default '',
    add column snapshot_state text not null default '',
    add column snapshot_at timestamptz,
    add column baseline_units text[] not null default '{}',
    add column health_state text not null default '',
    add column health_detail text not null default '',
    add column rollback_state text not null default '',
    add column rollback_detail text not null default '',
    add column resolved_at timestamptz,
    add column resolved_by uuid references users (id) on delete set null;

-- Every run start asks whether any of its hosts is waiting on a decision.
create index patchpilot_host_runs_unresolved_idx on patchpilot_host_runs (host_id)
    where health_state = 'failed' and resolved_at is null;

-- +goose Down
drop index patchpilot_host_runs_unresolved_idx;
alter table patchpilot_host_runs
    drop column resolved_by,
    drop column resolved_at,
    drop column rollback_detail,
    drop column rollback_state,
    drop column health_detail,
    drop column health_state,
    drop column baseline_units,
    drop column snapshot_at,
    drop column snapshot_state,
    drop column snapshot_name;
alter table patchpilot_schedules drop column stop_on_failure;
alter table patchpilot_hosts
    drop column is_self,
    drop column health_port,
    drop column health_url,
    drop column snapshot_enabled,
    drop column pve_vmid,
    drop column pve_kind,
    drop column pve_integration_id;
