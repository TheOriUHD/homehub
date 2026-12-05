package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// patchpilotHandoffWindow is how long after a sent reboot a restart still
// picks the run up. Past it the run is closed as interrupted, as before.
const patchpilotHandoffWindow = "3 hours"

// handoffOpen matches a host run that is still running and sent its reboot
// recently: the one case a restart resumes instead of failing.
const handoffOpen = `status='running' and reboot_sent_at is not null and reboot_sent_at > now() - interval '` + patchpilotHandoffWindow + `'`

// PatchpilotRebootHandoff is a host run whose reboot was sent before HomeHub
// stopped: everything the restart needs to finish it.
type PatchpilotRebootHandoff struct {
	HostRunID     uuid.UUID `db:"id"`
	RunID         uuid.UUID `db:"run_id"`
	IntegrationID uuid.UUID `db:"integration_id"`
	HostID        uuid.UUID `db:"host_id"`
	BootID        string    `db:"reboot_boot_id"`
	Baseline      []string  `db:"baseline_units"`
	Packages      int       `db:"packages_upgraded"`
	SentAt        time.Time `db:"reboot_sent_at"`
}

// MarkPatchpilotRebootSent records, before the reboot goes out, that it is
// about to and which boot ID it should replace.
func (s *Store) MarkPatchpilotRebootSent(ctx context.Context, hostRunID uuid.UUID, bootID string, packages int) error {
	_, err := s.pool.Exec(ctx,
		`update patchpilot_host_runs set reboot_boot_id=$2, reboot_sent_at=now(), packages_upgraded=$3 where id=$1`,
		hostRunID, bootID, packages)
	return err
}

// PatchpilotRebootHandoffs lists the host runs a restart should finish.
func (s *Store) PatchpilotRebootHandoffs(ctx context.Context) ([]PatchpilotRebootHandoff, error) {
	rows, err := s.pool.Query(ctx, `
		select hr.id, hr.run_id, r.integration_id, hr.host_id, hr.reboot_boot_id, hr.baseline_units,
		       hr.packages_upgraded, hr.reboot_sent_at
		from patchpilot_host_runs hr join patchpilot_runs r on r.id = hr.run_id
		where hr.`+handoffOpen+` and hr.host_id is not null and r.status='running'
		order by hr.reboot_sent_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PatchpilotRebootHandoff
	for rows.Next() {
		var h PatchpilotRebootHandoff
		if err := rows.Scan(&h.HostRunID, &h.RunID, &h.IntegrationID, &h.HostID, &h.BootID, &h.Baseline, &h.Packages, &h.SentAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// PatchpilotHostRunStatuses is every host run's status in a run.
func (s *Store) PatchpilotHostRunStatuses(ctx context.Context, runID uuid.UUID) ([]string, error) {
	rows, err := s.pool.Query(ctx, `select status from patchpilot_host_runs where run_id=$1`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var st string
		if err := rows.Scan(&st); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}
