package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// ---- hosts ------------------------------------------------------------------

type PatchpilotHost struct {
	ID             uuid.UUID  `db:"id"`
	IntegrationID  uuid.UUID  `db:"integration_id"`
	Name           string     `db:"name"`
	Hostname       string     `db:"hostname"`
	SSHPort        int        `db:"ssh_port"`
	SSHUser        string     `db:"ssh_user"`
	SSHHostID      *uuid.UUID `db:"ssh_host_id"` // bound registry entry; nil = manual host
	HostType       string     `db:"host_type"`
	HostKey        string     `db:"host_key"`
	PackageManager string     `db:"package_manager"`
	OSPretty       string     `db:"os_pretty"`
	Arch           string     `db:"arch"`
	IsProxmox      bool       `db:"is_proxmox"`
	Critical       bool       `db:"critical"`
	Enabled        bool       `db:"enabled"`
	AutoReboot     bool       `db:"auto_reboot"`
	Notes          string     `db:"notes"`
	UpdatesPending int        `db:"updates_pending"`
	RebootRequired bool       `db:"reboot_required"`
	LastCheckedAt  *time.Time `db:"last_checked_at"`
	LastRunStatus  string     `db:"last_run_status"`
	LastRunAt      *time.Time `db:"last_run_at"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`

	// The Proxmox guest behind this host. Nil for nodes, the Pi and anything
	// else outside Proxmox. The node is deliberately absent: HA moves guests.
	PVEIntegrationID *uuid.UUID `db:"pve_integration_id"`
	PVEKind          *string    `db:"pve_kind"`
	PVEVMID          *int       `db:"pve_vmid"`
	SnapshotEnabled  bool       `db:"snapshot_enabled"`
	HealthURL        string     `db:"health_url"`
	HealthPort       int        `db:"health_port"`
	IsSelf           bool       `db:"is_self"`
}

// PVELinked reports whether the host has a usable link to a Proxmox guest.
// Deleting the Proxmox integration nulls the integration id alone, so that is
// part of the check.
func (h PatchpilotHost) PVELinked() bool {
	return h.PVEIntegrationID != nil && h.PVEKind != nil && h.PVEVMID != nil
}

const ppHostCols = `id, integration_id, name, hostname, ssh_port, ssh_user, host_type, host_key,
	package_manager, os_pretty, arch, is_proxmox, critical, enabled, auto_reboot, notes,
	updates_pending, reboot_required, last_checked_at, last_run_status, last_run_at, created_at, updated_at,
	ssh_host_id, pve_integration_id, pve_kind, pve_vmid, snapshot_enabled, health_url, health_port, is_self`

func (s *Store) ListPatchpilotHosts(ctx context.Context, integrationID uuid.UUID) ([]PatchpilotHost, error) {
	return scanMany[PatchpilotHost](s.pool.Query(ctx,
		`select `+ppHostCols+` from patchpilot_hosts where integration_id = $1 order by name`, integrationID))
}

func (s *Store) GetPatchpilotHost(ctx context.Context, id uuid.UUID) (*PatchpilotHost, error) {
	return scanOne[PatchpilotHost](s.pool.Query(ctx,
		`select `+ppHostCols+` from patchpilot_hosts where id = $1`, id))
}

func (s *Store) CreatePatchpilotHost(ctx context.Context, h PatchpilotHost) (*PatchpilotHost, error) {
	return scanOne[PatchpilotHost](s.pool.Query(ctx, `
		insert into patchpilot_hosts
			(integration_id, name, hostname, ssh_port, ssh_user, host_type, host_key, package_manager,
			 os_pretty, arch, is_proxmox, enabled, auto_reboot, notes, ssh_host_id)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		returning `+ppHostCols,
		h.IntegrationID, h.Name, h.Hostname, h.SSHPort, h.SSHUser, h.HostType, h.HostKey, h.PackageManager,
		h.OSPretty, h.Arch, h.IsProxmox, h.Enabled, h.AutoReboot, h.Notes, h.SSHHostID))
}

// SetPatchpilotHostBinding points a host at a registry entry, or clears the
// binding (nil) so the host goes back to its address snapshot.
func (s *Store) SetPatchpilotHostBinding(ctx context.Context, id uuid.UUID, sshHostID *uuid.UUID) (*PatchpilotHost, error) {
	return scanOne[PatchpilotHost](s.pool.Query(ctx, `
		update patchpilot_hosts set ssh_host_id = $2, updated_at = now()
		where id = $1
		returning `+ppHostCols, id, sshHostID))
}

// SetPatchpilotHostEndpoint refreshes the address snapshot of a bound host from
// its registry entry, so lists and a later unbind show the current address.
func (s *Store) SetPatchpilotHostEndpoint(ctx context.Context, id uuid.UUID, hostname string, port int) error {
	_, err := s.pool.Exec(ctx, `
		update patchpilot_hosts set hostname = $2, ssh_port = $3, updated_at = now()
		where id = $1`, id, hostname, port)
	return err
}

// SetPatchpilotHostFacts records what a bootstrap re-run found on a host the
// fleet already knows: the pinned key and the OS / package-manager facts.
func (s *Store) SetPatchpilotHostFacts(ctx context.Context, id uuid.UUID, hostKey, packageManager, osPretty, arch string, isProxmox bool) error {
	_, err := s.pool.Exec(ctx, `
		update patchpilot_hosts
		set host_key = $2, package_manager = $3, os_pretty = $4, arch = $5, is_proxmox = $6, updated_at = now()
		where id = $1`, id, hostKey, packageManager, osPretty, arch, isProxmox)
	return err
}

// SetPatchpilotHostKey pins (or re-pins) a host's SSH host-key fingerprint.
// Used to trust-on-first-use: the first successful connection records the key,
// and every later connection is verified against it.
func (s *Store) SetPatchpilotHostKey(ctx context.Context, id uuid.UUID, hostKey string) error {
	_, err := s.pool.Exec(ctx,
		`update patchpilot_hosts set host_key = $2, updated_at = now() where id = $1`, id, hostKey)
	return err
}

// PatchpilotHostsAtAddress finds managed hosts reachable at an address, so a
// host key accepted for that address can be applied to their pins too.
// PatchPilot keeps its own pin per managed host, tied to that host's
// onboarding; leaving it stale after the operator has accepted the machine's
// new key would keep the runs failing with no visible reason.
func (s *Store) PatchpilotHostsAtAddress(ctx context.Context, hostname string, port int) ([]PatchpilotHost, error) {
	return scanMany[PatchpilotHost](s.pool.Query(ctx,
		`select `+ppHostCols+` from patchpilot_hosts where hostname = $1 and ssh_port = $2 order by name`,
		hostname, port))
}

// UpdatePatchpilotHost writes the operator-mutable fields.
func (s *Store) UpdatePatchpilotHost(ctx context.Context, id uuid.UUID, name string, enabled, autoReboot, critical bool, notes string) (*PatchpilotHost, error) {
	return scanOne[PatchpilotHost](s.pool.Query(ctx, `
		update patchpilot_hosts
		set name = $2, enabled = $3, auto_reboot = $4, critical = $5, notes = $6, updated_at = now()
		where id = $1
		returning `+ppHostCols, id, name, enabled, autoReboot, critical, notes))
}

// SetPatchpilotHostChecks writes the post-patch settings of a host.
func (s *Store) SetPatchpilotHostChecks(ctx context.Context, id uuid.UUID, snapshotEnabled bool, healthURL string, healthPort int, isSelf bool) (*PatchpilotHost, error) {
	return scanOne[PatchpilotHost](s.pool.Query(ctx, `
		update patchpilot_hosts
		set snapshot_enabled = $2, health_url = $3, health_port = $4, is_self = $5, updated_at = now()
		where id = $1
		returning `+ppHostCols, id, snapshotEnabled, healthURL, healthPort, isSelf))
}

// SetPatchpilotHostGuest links a host to a Proxmox guest, or clears the link
// (all nil).
func (s *Store) SetPatchpilotHostGuest(ctx context.Context, id uuid.UUID, integrationID *uuid.UUID, kind *string, vmid *int) (*PatchpilotHost, error) {
	return scanOne[PatchpilotHost](s.pool.Query(ctx, `
		update patchpilot_hosts
		set pve_integration_id = $2, pve_kind = $3, pve_vmid = $4, updated_at = now()
		where id = $1
		returning `+ppHostCols, id, integrationID, kind, vmid))
}

// SetPatchpilotHostSnapshot records the latest dry-run/run outcome for the grid.
func (s *Store) SetPatchpilotHostSnapshot(ctx context.Context, id uuid.UUID, pending int, rebootRequired bool, checkedAt time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update patchpilot_hosts
		set updates_pending = $2, reboot_required = $3, last_checked_at = $4, updated_at = now()
		where id = $1`, id, pending, rebootRequired, checkedAt)
	return err
}

// ClearPatchpilotHostReboot marks a host as no longer needing a reboot —
// called right after we reboot it, so the "reboot required" flag drops
// immediately instead of lingering until the next check.
func (s *Store) ClearPatchpilotHostReboot(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `update patchpilot_hosts set reboot_required = false, updated_at = now() where id = $1`, id)
	return err
}

func (s *Store) SetPatchpilotHostRunStatus(ctx context.Context, id uuid.UUID, status string, at time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update patchpilot_hosts set last_run_status = $2, last_run_at = $3, updated_at = now()
		where id = $1`, id, status, at)
	return err
}

func (s *Store) DeletePatchpilotHost(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `delete from patchpilot_hosts where id = $1`, id)
	return err
}

// ---- schedules --------------------------------------------------------------

type PatchpilotSchedule struct {
	ID             uuid.UUID  `db:"id"`
	IntegrationID  uuid.UUID  `db:"integration_id"`
	Name           string     `db:"name"`
	CronExpr       string     `db:"cron_expr"`
	Enabled        bool       `db:"enabled"`
	SuppressReboot bool       `db:"suppress_reboot"`
	StopOnFailure  bool       `db:"stop_on_failure"`
	LastRunAt      *time.Time `db:"last_run_at"`
	NextRunAt      *time.Time `db:"next_run_at"`
	LastSkippedAt  *time.Time `db:"last_skipped_at"`
	LastSkipReason string     `db:"last_skip_reason"`
	CreatedAt      time.Time  `db:"created_at"`
	UpdatedAt      time.Time  `db:"updated_at"`
	// A chained schedule has no cron time: it starts AfterDelayMinutes after
	// a scheduled run of AfterScheduleID ends in success (see 00051).
	AfterScheduleID   *uuid.UUID `db:"after_schedule_id"`
	AfterDelayMinutes int        `db:"after_delay_minutes"`
	ChainSince        *time.Time `db:"chain_since"`
}

// Chained reports whether the schedule follows another instead of a cron time.
func (sc *PatchpilotSchedule) Chained() bool { return sc.AfterScheduleID != nil }

const ppSchedCols = `id, integration_id, name, cron_expr, enabled, suppress_reboot, stop_on_failure,
	last_run_at, next_run_at, last_skipped_at, last_skip_reason, created_at, updated_at,
	after_schedule_id, after_delay_minutes, chain_since`

func (s *Store) ListPatchpilotSchedules(ctx context.Context, integrationID uuid.UUID) ([]PatchpilotSchedule, error) {
	return scanMany[PatchpilotSchedule](s.pool.Query(ctx,
		`select `+ppSchedCols+` from patchpilot_schedules where integration_id = $1 order by name`, integrationID))
}

func (s *Store) GetPatchpilotSchedule(ctx context.Context, id uuid.UUID) (*PatchpilotSchedule, error) {
	return scanOne[PatchpilotSchedule](s.pool.Query(ctx,
		`select `+ppSchedCols+` from patchpilot_schedules where id = $1`, id))
}

// DuePatchpilotSchedules returns enabled schedules whose next_run_at has passed.
func (s *Store) DuePatchpilotSchedules(ctx context.Context, now time.Time) ([]PatchpilotSchedule, error) {
	return scanMany[PatchpilotSchedule](s.pool.Query(ctx,
		`select `+ppSchedCols+` from patchpilot_schedules
		 where enabled and after_schedule_id is null and next_run_at is not null and next_run_at <= $1`, now))
}

func (s *Store) CreatePatchpilotSchedule(ctx context.Context, sc PatchpilotSchedule, hostIDs []uuid.UUID) (*PatchpilotSchedule, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	row, err := scanOne[PatchpilotSchedule](tx.Query(ctx, `
		insert into patchpilot_schedules (integration_id, name, cron_expr, enabled, suppress_reboot, stop_on_failure, next_run_at,
			after_schedule_id, after_delay_minutes, chain_since)
		values ($1,$2,$3,$4,$5,$6,$7,$8,$9, case when $8::uuid is null then null else now() end) returning `+ppSchedCols,
		sc.IntegrationID, sc.Name, sc.CronExpr, sc.Enabled, sc.SuppressReboot, sc.StopOnFailure, sc.NextRunAt,
		sc.AfterScheduleID, sc.AfterDelayMinutes))
	if err != nil {
		return nil, err
	}
	for i, hid := range hostIDs {
		if _, err := tx.Exec(ctx,
			`insert into patchpilot_schedule_hosts (schedule_id, host_id, order_index) values ($1,$2,$3)`,
			row.ID, hid, i); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Store) UpdatePatchpilotSchedule(ctx context.Context, id uuid.UUID, sc PatchpilotSchedule, hostIDs []uuid.UUID) (*PatchpilotSchedule, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	row, err := scanOne[PatchpilotSchedule](tx.Query(ctx, `
		update patchpilot_schedules
		set name=$2, cron_expr=$3, enabled=$4, suppress_reboot=$5, stop_on_failure=$6, next_run_at=$7,
			chain_since = case when $8::uuid is null then null
				when after_schedule_id is distinct from $8::uuid then now() else chain_since end,
			after_schedule_id=$8, after_delay_minutes=$9, updated_at=now()
		where id=$1 returning `+ppSchedCols,
		id, sc.Name, sc.CronExpr, sc.Enabled, sc.SuppressReboot, sc.StopOnFailure, sc.NextRunAt,
		sc.AfterScheduleID, sc.AfterDelayMinutes))
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `delete from patchpilot_schedule_hosts where schedule_id = $1`, id); err != nil {
		return nil, err
	}
	for i, hid := range hostIDs {
		if _, err := tx.Exec(ctx,
			`insert into patchpilot_schedule_hosts (schedule_id, host_id, order_index) values ($1,$2,$3)`,
			id, hid, i); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return row, nil
}

func (s *Store) MarkPatchpilotScheduleRun(ctx context.Context, id uuid.UUID, ranAt, nextRun time.Time) error {
	_, err := s.pool.Exec(ctx,
		`update patchpilot_schedules set last_run_at=$2, next_run_at=$3, updated_at=now() where id=$1`,
		id, ranAt, nextRun)
	return err
}

func (s *Store) SetPatchpilotScheduleNext(ctx context.Context, id uuid.UUID, next time.Time) error {
	_, err := s.pool.Exec(ctx, `update patchpilot_schedules set next_run_at=$2, updated_at=now() where id=$1`, id, next)
	return err
}

func (s *Store) MarkPatchpilotScheduleSkipped(ctx context.Context, id uuid.UUID, at time.Time, reason string) error {
	_, err := s.pool.Exec(ctx,
		`update patchpilot_schedules set last_skipped_at=$2, last_skip_reason=$3, updated_at=now() where id=$1`,
		id, at, reason)
	return err
}

// ChainedPatchpilotSchedules returns the enabled schedules that follow another.
func (s *Store) ChainedPatchpilotSchedules(ctx context.Context) ([]PatchpilotSchedule, error) {
	return scanMany[PatchpilotSchedule](s.pool.Query(ctx,
		`select `+ppSchedCols+` from patchpilot_schedules where enabled and after_schedule_id is not null`))
}

// NextPredecessorRun returns the earliest scheduled run of a schedule that
// started after since (all of them when since is nil), or nil. Runs a person
// started by hand do not count: a chain follows the timetable, not a test.
func (s *Store) NextPredecessorRun(ctx context.Context, scheduleID uuid.UUID, since *time.Time) (*PatchpilotRun, error) {
	runs, err := scanMany[PatchpilotRun](s.pool.Query(ctx,
		`select `+ppRunCols+` from patchpilot_runs
		 where schedule_id=$1 and trigger='scheduled' and ($2::timestamptz is null or started_at > $2)
		 order by started_at limit 1`, scheduleID, since))
	if err != nil || len(runs) == 0 {
		return nil, err
	}
	return &runs[0], nil
}

// MarkPatchpilotChainHandled records that the predecessor run that started at
// since was acted on: followed (ranAt set) or declined (skipReason set).
func (s *Store) MarkPatchpilotChainHandled(ctx context.Context, id uuid.UUID, since time.Time, ranAt *time.Time, skipReason string) error {
	_, err := s.pool.Exec(ctx, `
		update patchpilot_schedules set chain_since=$2,
			last_run_at = coalesce($3, last_run_at),
			last_skipped_at = case when $4 = '' then last_skipped_at else now() end,
			last_skip_reason = case when $4 = '' then last_skip_reason else $4 end,
			updated_at=now()
		where id=$1`, id, since, ranAt, skipReason)
	return err
}

func (s *Store) DeletePatchpilotSchedule(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `delete from patchpilot_schedules where id = $1`, id)
	return err
}

// ScheduleHostIDs returns the ordered host ids attached to a schedule.
func (s *Store) PatchpilotScheduleHostIDs(ctx context.Context, scheduleID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx,
		`select host_id from patchpilot_schedule_hosts where schedule_id = $1 order by order_index`, scheduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ---- runs -------------------------------------------------------------------

type PatchpilotRun struct {
	ID            uuid.UUID  `db:"id"`
	IntegrationID uuid.UUID  `db:"integration_id"`
	ScheduleID    *uuid.UUID `db:"schedule_id"`
	Trigger       string     `db:"trigger"`
	Status        string     `db:"status"`
	StartedAt     time.Time  `db:"started_at"`
	FinishedAt    *time.Time `db:"finished_at"`
	Summary       string     `db:"summary"`
}

const ppRunCols = `id, integration_id, schedule_id, trigger, status, started_at, finished_at, summary`

func (s *Store) CreatePatchpilotRun(ctx context.Context, r PatchpilotRun) (*PatchpilotRun, error) {
	return scanOne[PatchpilotRun](s.pool.Query(ctx, `
		insert into patchpilot_runs (integration_id, schedule_id, trigger, status)
		values ($1,$2,$3,$4) returning `+ppRunCols,
		r.IntegrationID, r.ScheduleID, r.Trigger, r.Status))
}

func (s *Store) GetPatchpilotRun(ctx context.Context, id uuid.UUID) (*PatchpilotRun, error) {
	return scanOne[PatchpilotRun](s.pool.Query(ctx, `select `+ppRunCols+` from patchpilot_runs where id = $1`, id))
}

func (s *Store) ListPatchpilotRuns(ctx context.Context, integrationID uuid.UUID, limit int) ([]PatchpilotRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	return scanMany[PatchpilotRun](s.pool.Query(ctx,
		`select `+ppRunCols+` from patchpilot_runs where integration_id=$1 order by started_at desc limit $2`,
		integrationID, limit))
}

// ActivePatchpilotRun returns the integration's currently running run, if any.
func (s *Store) ActivePatchpilotRun(ctx context.Context, integrationID uuid.UUID) (*PatchpilotRun, error) {
	return scanOne[PatchpilotRun](s.pool.Query(ctx,
		`select `+ppRunCols+` from patchpilot_runs where integration_id=$1 and status='running' order by started_at limit 1`,
		integrationID))
}

func (s *Store) FinishPatchpilotRun(ctx context.Context, id uuid.UUID, status, summary string) error {
	_, err := s.pool.Exec(ctx,
		`update patchpilot_runs set status=$2, summary=$3, finished_at=now() where id=$1`, id, status, summary)
	return err
}

// RecoverPatchpilotRuns flips any run left 'running' (and its host runs) to
// failed at startup — a crash mid-run must not block future runs forever.
// The exception is a host whose reboot was already sent (handoffOpen): that
// restart is most likely the reboot itself taking HomeHub down, so the run
// stays open for the registry to finish, and only the hosts after it that
// never started are closed, as skipped.
func (s *Store) RecoverPatchpilotRuns(ctx context.Context) error {
	if _, err := s.pool.Exec(ctx, `
		update patchpilot_host_runs set status='skipped',
			error_summary='Not started: HomeHub restarted with the reboot of an earlier host in this run', finished_at=now()
		where status='pending' and run_id in (select run_id from patchpilot_host_runs where `+handoffOpen+`)`); err != nil {
		return err
	}
	// A host that had its snapshot taken may be half patched, so it gets the
	// same decision as a failed health check. A rollback cut off here is
	// unknown state: it is reported, and the buttons stay.
	if _, err := s.pool.Exec(ctx, `
		update patchpilot_host_runs
		set health_state='failed', health_detail='Interrupted by a HomeHub restart before the health check'
		where status='running' and snapshot_state='created' and not (`+handoffOpen+`)`); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `
		update patchpilot_host_runs
		set rollback_state='failed', rollback_detail='Interrupted by a HomeHub restart. Check the guest in Proxmox'
		where rollback_state='running'`); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `
		update patchpilot_host_runs set status='failed', error_summary='Interrupted by a HomeHub restart — the package manager may have kept running on the host', finished_at=now()
		where status in ('pending','running') and not (`+handoffOpen+`)`); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		update patchpilot_runs set status='failed', summary='Interrupted by a HomeHub restart — the package manager may have kept running on the host', finished_at=now()
		where status='running' and id not in (select run_id from patchpilot_host_runs where `+handoffOpen+`)`)
	return err
}

// PrunePatchpilotRuns removes finished runs older than the retention window;
// their host runs and captured package-manager logs (the bulk of the bytes)
// cascade. A run still going is never touched, however old.
func (s *Store) PrunePatchpilotRuns(ctx context.Context, olderThan time.Duration) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		delete from patchpilot_runs
		where status <> 'running' and coalesce(finished_at, started_at) < now() - $1::interval`,
		olderThan.String())
	return tag.RowsAffected(), err
}

// ---- host runs --------------------------------------------------------------

type PatchpilotHostRun struct {
	ID               uuid.UUID  `db:"id"`
	RunID            uuid.UUID  `db:"run_id"`
	HostID           *uuid.UUID `db:"host_id"`
	HostName         string     `db:"host_name"`
	Status           string     `db:"status"`
	ExitCode         *int       `db:"exit_code"`
	PackagesUpgraded int        `db:"packages_upgraded"`
	RebootRequired   bool       `db:"reboot_required"`
	ErrorSummary     string     `db:"error_summary"`
	Log              string     `db:"log"`
	StartedAt        *time.Time `db:"started_at"`
	FinishedAt       *time.Time `db:"finished_at"`

	SnapshotName   string     `db:"snapshot_name"`
	SnapshotState  string     `db:"snapshot_state"` // "", creating, created, failed
	SnapshotAt     *time.Time `db:"snapshot_at"`    // Proxmox's own time for it
	BaselineUnits  []string   `db:"baseline_units"` // failed units before patching
	HealthState    string     `db:"health_state"`   // "", passed, failed
	HealthDetail   string     `db:"health_detail"`
	RollbackState  string     `db:"rollback_state"` // "", running, done, failed
	RollbackDetail string     `db:"rollback_detail"`
	ResolvedAt     *time.Time `db:"resolved_at"`
	ResolvedBy     *uuid.UUID `db:"resolved_by"`
}

// Decidable reports whether this failure is the owner's to decide: a failed
// host with a pre_patch snapshot behind it. Only these show the buttons and
// hold back later runs. A failure with no snapshot offers no choice, so it
// must not block either: the next run's health check speaks for that host.
func (hr PatchpilotHostRun) Decidable() bool {
	return hr.HealthState == "failed" && hr.SnapshotState == "created" && hr.ResolvedAt == nil
}

const ppHostRunCols = `id, run_id, host_id, host_name, status, exit_code, packages_upgraded,
	reboot_required, error_summary, log, started_at, finished_at,
	snapshot_name, snapshot_state, snapshot_at, baseline_units, health_state, health_detail,
	rollback_state, rollback_detail, resolved_at, resolved_by`

func (s *Store) CreatePatchpilotHostRun(ctx context.Context, hr PatchpilotHostRun) (*PatchpilotHostRun, error) {
	return scanOne[PatchpilotHostRun](s.pool.Query(ctx, `
		insert into patchpilot_host_runs (run_id, host_id, host_name, status)
		values ($1,$2,$3,'pending') returning `+ppHostRunCols,
		hr.RunID, hr.HostID, hr.HostName))
}

func (s *Store) ListPatchpilotHostRuns(ctx context.Context, runID uuid.UUID) ([]PatchpilotHostRun, error) {
	return scanMany[PatchpilotHostRun](s.pool.Query(ctx,
		`select `+ppHostRunCols+` from patchpilot_host_runs where run_id=$1 order by started_at nulls last, host_name`, runID))
}

// RecentPatchpilotHostRuns lists a host's most recent slices across runs.
func (s *Store) RecentPatchpilotHostRuns(ctx context.Context, hostID uuid.UUID, limit int) ([]PatchpilotHostRun, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	return scanMany[PatchpilotHostRun](s.pool.Query(ctx,
		`select `+ppHostRunCols+` from patchpilot_host_runs where host_id=$1 order by started_at desc nulls last limit $2`,
		hostID, limit))
}

func (s *Store) StartPatchpilotHostRun(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `update patchpilot_host_runs set status='running', started_at=now() where id=$1`, id)
	return err
}

func (s *Store) AppendPatchpilotHostRunLog(ctx context.Context, id uuid.UUID, chunk string) error {
	_, err := s.pool.Exec(ctx, `update patchpilot_host_runs set log = log || $2 where id=$1`, id, chunk)
	return err
}

func (s *Store) FinishPatchpilotHostRun(ctx context.Context, id uuid.UUID, status string, exitCode *int, packages int, rebootRequired bool, errorSummary string) error {
	_, err := s.pool.Exec(ctx, `
		update patchpilot_host_runs
		set status=$2, exit_code=$3, packages_upgraded=$4, reboot_required=$5, error_summary=$6, finished_at=now()
		where id=$1`, id, status, exitCode, packages, rebootRequired, errorSummary)
	return err
}

// GetPatchpilotHostRun returns one host's slice of a run.
func (s *Store) GetPatchpilotHostRun(ctx context.Context, runID, hostID uuid.UUID) (*PatchpilotHostRun, error) {
	return scanOne[PatchpilotHostRun](s.pool.Query(ctx,
		`select `+ppHostRunCols+` from patchpilot_host_runs where run_id=$1 and host_id=$2`, runID, hostID))
}

// SetPatchpilotHostRunBaseline records the failed units found before patching.
// A rollback's health check compares against the same list, long after the
// run that took it.
func (s *Store) SetPatchpilotHostRunBaseline(ctx context.Context, id uuid.UUID, units []string) error {
	if units == nil {
		units = []string{}
	}
	_, err := s.pool.Exec(ctx, `update patchpilot_host_runs set baseline_units=$2 where id=$1`, id, units)
	return err
}

func (s *Store) SetPatchpilotHostRunSnapshot(ctx context.Context, id uuid.UUID, name, state string, at *time.Time) error {
	_, err := s.pool.Exec(ctx, `
		update patchpilot_host_runs set snapshot_name=$2, snapshot_state=$3, snapshot_at=$4 where id=$1`,
		id, name, state, at)
	return err
}

func (s *Store) SetPatchpilotHostRunHealth(ctx context.Context, id uuid.UUID, state, detail string) error {
	_, err := s.pool.Exec(ctx, `
		update patchpilot_host_runs set health_state=$2, health_detail=$3 where id=$1`, id, state, detail)
	return err
}

// ClaimPatchpilotRollback marks a decidable host run as rolling back. Only one
// caller can win it, so two clicks start one rollback.
func (s *Store) ClaimPatchpilotRollback(ctx context.Context, id uuid.UUID) (*PatchpilotHostRun, error) {
	return scanOne[PatchpilotHostRun](s.pool.Query(ctx, `
		update patchpilot_host_runs
		set rollback_state='running', rollback_detail=''
		where id=$1 and health_state='failed' and snapshot_state='created'
			and resolved_at is null and rollback_state <> 'running'
		returning `+ppHostRunCols, id))
}

// FinishPatchpilotRollback records a rollback's outcome. resolvedBy set means
// it healed the host, which ends the decision.
func (s *Store) FinishPatchpilotRollback(ctx context.Context, id uuid.UUID, state, detail, healthState, healthDetail string, resolvedBy *uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `
		update patchpilot_host_runs
		set rollback_state=$2, rollback_detail=$3, health_state=$4, health_detail=$5,
			resolved_by=$6, resolved_at=case when $6::uuid is null then null else now() end
		where id=$1`, id, state, detail, healthState, healthDetail, resolvedBy)
	return err
}

// ResolvePatchpilotHostRun keeps the current state of a failed host: the
// failure is closed and runs may include the host again.
func (s *Store) ResolvePatchpilotHostRun(ctx context.Context, id, by uuid.UUID) (*PatchpilotHostRun, error) {
	return scanOne[PatchpilotHostRun](s.pool.Query(ctx, `
		update patchpilot_host_runs set resolved_at=now(), resolved_by=$2
		where id=$1 and health_state='failed' and snapshot_state='created'
			and resolved_at is null and rollback_state <> 'running'
		returning `+ppHostRunCols, id, by))
}

// UnresolvedPatchpilotHostRuns returns the decidable failures among these hosts.
func (s *Store) UnresolvedPatchpilotHostRuns(ctx context.Context, hostIDs []uuid.UUID) ([]PatchpilotHostRun, error) {
	return scanMany[PatchpilotHostRun](s.pool.Query(ctx, `
		select `+ppHostRunCols+` from patchpilot_host_runs
		where host_id = any($1) and health_state='failed' and snapshot_state='created' and resolved_at is null
		order by host_name`, hostIDs))
}

// LatestSnapshotHostRun returns the host run whose snapshot is the one standing
// as pre_patch now: a later run has replaced any older one.
func (s *Store) LatestSnapshotHostRun(ctx context.Context, hostID uuid.UUID) (*PatchpilotHostRun, error) {
	return scanOne[PatchpilotHostRun](s.pool.Query(ctx, `
		select `+ppHostRunCols+` from patchpilot_host_runs
		where host_id=$1 and snapshot_state in ('creating', 'created')
		order by started_at desc nulls last limit 1`, hostID))
}

// LatestUnresolvedPatchpilotRun returns the newest run of a fleet still holding
// a decision, or ErrNotFound. A clean run of other hosts must not end the
// signal about a host still waiting.
func (s *Store) LatestUnresolvedPatchpilotRun(ctx context.Context, integrationID uuid.UUID) (*PatchpilotRun, error) {
	return scanOne[PatchpilotRun](s.pool.Query(ctx, `
		select `+ppRunCols+` from patchpilot_runs r
		where r.integration_id=$1 and r.finished_at is not null and exists (
			select 1 from patchpilot_host_runs hr
			where hr.run_id = r.id and hr.health_state='failed'
				and hr.snapshot_state='created' and hr.resolved_at is null)
		order by r.started_at desc limit 1`, integrationID))
}
