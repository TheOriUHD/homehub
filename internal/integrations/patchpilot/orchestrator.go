package patchpilot

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/store"
)

// ErrRunInProgress is returned when a run is already executing for a fleet.
type ErrRunInProgress struct{}

func (ErrRunInProgress) Error() string { return "a run is already in progress for this fleet" }

// StartRun admits and begins a run. Manual runs are rejected while another is
// active; scheduled runs skip (recorded on the schedule) — a human asking
// twice means twice; a cron firing mid-run means "you're already patching".
func (r *Registry) StartRun(ctx context.Context, integrationID uuid.UUID, trigger string, scheduleID *uuid.UUID, hostIDs []uuid.UUID, suppressReboot bool) (*store.PatchpilotRun, error) {
	r.mu.Lock()
	if r.running[integrationID] {
		r.mu.Unlock()
		if trigger == "scheduled" && scheduleID != nil {
			_ = r.store.MarkPatchpilotScheduleSkipped(context.Background(), *scheduleID, time.Now(), "a run was already in progress")
		}
		return nil, ErrRunInProgress{}
	}
	// Double-check the DB in case another process holds it.
	if active, _ := r.store.ActivePatchpilotRun(ctx, integrationID); active != nil {
		r.mu.Unlock()
		return nil, ErrRunInProgress{}
	}
	r.running[integrationID] = true
	r.mu.Unlock()

	// Resolve + order the hosts now so a bad host list fails synchronously.
	hosts, hostsErr := r.orderedHosts(ctx, integrationID, hostIDs)

	// A blocked run leaves no row: nothing happened, and a run in the history
	// would become "the last run" the signal reports on. A person gets the
	// reason back; a schedule keeps it and tries at its next cron time.
	if hostsErr == nil {
		if reason := r.preflight(ctx, hosts); reason != "" {
			r.clearRunning(integrationID)
			if scheduleID != nil {
				_ = r.store.MarkPatchpilotScheduleSkipped(context.Background(), *scheduleID, time.Now(), reason)
			}
			return nil, ErrPreflight{Reason: reason}
		}
	}

	run, err := r.store.CreatePatchpilotRun(ctx, store.PatchpilotRun{
		IntegrationID: integrationID, ScheduleID: scheduleID, Trigger: trigger, Status: "running",
	})
	if err != nil {
		r.clearRunning(integrationID)
		return nil, err
	}
	if hostsErr != nil {
		r.clearRunning(integrationID)
		_ = r.store.FinishPatchpilotRun(ctx, run.ID, "failed", hostsErr.Error())
		return nil, hostsErr
	}
	stopOnFailure := r.stopsOnFailure(ctx, scheduleID)

	// A dedicated cancellable context so an operator can abort the run; DB
	// bookkeeping inside executeRun uses context.Background() so it still
	// records the outcome after this ctx is cancelled.
	runCtx, cancel := context.WithCancel(context.Background())
	r.mu.Lock()
	r.cancels[run.ID] = cancel
	r.mu.Unlock()

	go r.executeRun(runCtx, run, hosts, suppressReboot, stopOnFailure)
	return run, nil
}

// stopsOnFailure reads the setting off the schedule. A run a person started
// has no schedule and gets the same default a new schedule does.
func (r *Registry) stopsOnFailure(ctx context.Context, scheduleID *uuid.UUID) bool {
	if scheduleID == nil {
		return true
	}
	sc, err := r.store.GetPatchpilotSchedule(ctx, *scheduleID)
	return err != nil || sc.StopOnFailure
}

// AbortRun cancels an in-progress run: it kills the active host's command and
// short-circuits the remaining hosts. Returns ErrNoActiveRun if nothing matches.
func (r *Registry) AbortRun(runID uuid.UUID) error {
	r.mu.Lock()
	cancel := r.cancels[runID]
	r.mu.Unlock()
	if cancel == nil {
		return ErrNoActiveRun{}
	}
	cancel()
	return nil
}

// ErrNoActiveRun is returned when an abort targets a run that isn't executing
// in this process (already finished, or a stale id).
type ErrNoActiveRun struct{}

func (ErrNoActiveRun) Error() string { return "no active run to abort" }

func (r *Registry) clearRunning(integrationID uuid.UUID) {
	r.mu.Lock()
	delete(r.running, integrationID)
	r.mu.Unlock()
}

func (r *Registry) isRunning(integrationID uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running[integrationID]
}

func (r *Registry) forgetCancel(runID uuid.UUID) {
	r.mu.Lock()
	delete(r.cancels, runID)
	delete(r.skips, runID)
	delete(r.hostCancels, runID)
	r.mu.Unlock()
}

// SkipHost takes one host out of an in-progress run: a queued host is never
// started, a host whose command is in flight has HomeHub stop waiting for it,
// and the run moves on to the next host either way. Returns ErrNoActiveRun
// when the run is not executing here.
func (r *Registry) SkipHost(runID, hostID uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cancels[runID] == nil {
		return ErrNoActiveRun{}
	}
	if r.skips[runID] == nil {
		r.skips[runID] = map[uuid.UUID]bool{}
	}
	r.skips[runID][hostID] = true
	if cancel := r.hostCancels[runID][hostID]; cancel != nil {
		cancel()
	}
	return nil
}

func (r *Registry) skipped(runID, hostID uuid.UUID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.skips[runID][hostID]
}

// hostContext derives the context one host's commands run under, registered
// so SkipHost can end it, and returns the matching cleanup.
func (r *Registry) hostContext(ctx context.Context, runID, hostID uuid.UUID) (context.Context, func()) {
	hctx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	if r.hostCancels[runID] == nil {
		r.hostCancels[runID] = map[uuid.UUID]context.CancelFunc{}
	}
	r.hostCancels[runID][hostID] = cancel
	r.mu.Unlock()
	return hctx, func() {
		cancel()
		r.mu.Lock()
		delete(r.hostCancels[runID], hostID)
		r.mu.Unlock()
	}
}

// orderedHosts loads the requested hosts (or all enabled if none named) and
// orders them: standard non-Proxmox first, then Proxmox hosts (their held
// kernels make ordering matter), and the host HomeHub runs on at the very end,
// so whatever patching it disturbs has nothing left to get in the way of.
// Disabled hosts are dropped.
func (r *Registry) orderedHosts(ctx context.Context, integrationID uuid.UUID, hostIDs []uuid.UUID) ([]store.PatchpilotHost, error) {
	all, err := r.store.ListPatchpilotHosts(ctx, integrationID)
	if err != nil {
		return nil, err
	}
	byID := map[uuid.UUID]store.PatchpilotHost{}
	for _, h := range all {
		byID[h.ID] = h
	}
	var hosts []store.PatchpilotHost
	if len(hostIDs) == 0 {
		for _, h := range all {
			if h.Enabled {
				hosts = append(hosts, h)
			}
		}
	} else {
		for _, id := range hostIDs {
			if h, ok := byID[id]; ok && h.Enabled {
				hosts = append(hosts, h)
			}
		}
	}
	if len(hosts) == 0 {
		return nil, fmt.Errorf("no enabled hosts to run")
	}
	sort.SliceStable(hosts, func(i, j int) bool {
		gi, gj := execGroup(hosts[i]), execGroup(hosts[j])
		if gi != gj {
			return gi < gj
		}
		return hosts[i].Name < hosts[j].Name
	})
	return hosts, nil
}

func execGroup(h store.PatchpilotHost) int {
	switch {
	case h.IsSelf:
		return 4
	case h.IsProxmox:
		return 3
	}
	return 0
}

// executeRun runs each host sequentially (concurrency deliberately off — two
// package managers fighting over a lock is worse than a slow run).
func (r *Registry) executeRun(ctx context.Context, run *store.PatchpilotRun, hosts []store.PatchpilotHost, suppressReboot, stopOnFailure bool) {
	defer r.clearRunning(run.IntegrationID)
	defer r.forgetCancel(run.ID)
	// DB/WS bookkeeping must survive an abort (which cancels ctx), so it uses a
	// fresh background context; ctx drives only the cancellable host commands.
	bg := context.Background()

	// Pre-create a pending host-run per host so the run shows its full roster
	// from the first tick — the progress denominator and the monitor's host
	// rail are correct immediately, not growing as hosts start.
	hostRuns := make([]*store.PatchpilotHostRun, len(hosts))
	for i, h := range hosts {
		hr, err := r.store.CreatePatchpilotHostRun(bg, store.PatchpilotHostRun{RunID: run.ID, HostID: &hosts[i].ID, HostName: h.Name})
		if err != nil {
			r.logger.Error("create host run", "host", h.Name, "error", err)
			continue
		}
		hostRuns[i] = hr
	}

	var success, failed, skipped int
	stopped := "" // why the hosts still to come are not being patched
	for i, h := range hosts {
		// A backup can start mid-run, so the cluster gets asked again before
		// each host. A host about to be skipped anyway needs no answer.
		if stopped == "" && ctx.Err() == nil && !r.skipped(run.ID, h.ID) {
			if reason := r.clusterBlock(ctx, hosts[i:i+1]); reason != "" && ctx.Err() == nil {
				stopped = reason
				if run.ScheduleID != nil {
					_ = r.store.MarkPatchpilotScheduleSkipped(bg, *run.ScheduleID, time.Now(), reason)
				}
			}
		}
		if stopped != "" {
			r.skipHostRun(run, hostRuns[i], h, stopped)
			skipped++
			continue
		}
		hctx, done := r.hostContext(ctx, run.ID, h.ID)
		outcome := r.executeHostRun(hctx, run, hostRuns[i], h, suppressReboot)
		done()
		switch outcome {
		case "success":
			success++
		case "skipped":
			skipped++
		case "failed":
			failed++
			if stopOnFailure && ctx.Err() == nil {
				stopped = "Stopped after " + h.Name + " failed"
			}
		default:
			failed++
		}
	}

	status := "success"
	switch {
	case failed > 0 && success == 0:
		status = "failed"
	case failed > 0 || skipped > 0:
		status = "partial"
	}
	summary := fmt.Sprintf("%d succeeded, %d failed, %d skipped", success, failed, skipped)
	if stopped != "" {
		summary += ". " + stopped
	}
	// An operator abort cancels ctx mid-run — surface that plainly instead of a
	// generic "failed", so the history reads honestly.
	if ctx.Err() != nil {
		status = "cancelled"
		summary = fmt.Sprintf("Aborted by operator — %d succeeded, %d before abort", success, failed+skipped)
	}
	r.save("run result", func(ctx context.Context) error {
		return r.store.FinishPatchpilotRun(ctx, run.ID, status, summary)
	})
	r.publish(run.IntegrationID, "run.event", map[string]any{
		"runId": run.ID, "runStatus": status, "summary": summary,
	})
}

// skipHostRun closes a host's slice without having touched the host.
func (r *Registry) skipHostRun(run *store.PatchpilotRun, hr *store.PatchpilotHostRun, h store.PatchpilotHost, why string) {
	if hr != nil {
		r.save("host run result", func(ctx context.Context) error {
			return r.store.FinishPatchpilotHostRun(ctx, hr.ID, "skipped", nil, 0, false, why)
		})
		r.hostEvent(run.IntegrationID, run.ID, hr.ID, h, "skipped", why)
	}
	r.save("host status", func(ctx context.Context) error {
		return r.store.SetPatchpilotHostRunStatus(ctx, h.ID, "skipped", time.Now())
	})
}

// executeHostRun runs one host's slice and returns its terminal status.
func (r *Registry) executeHostRun(ctx context.Context, run *store.PatchpilotRun, hr *store.PatchpilotHostRun, h store.PatchpilotHost, suppressReboot bool) string {
	if hr == nil { // its row failed to create above
		return "failed"
	}
	// A host the operator skipped, or one queued behind an abort, is marked
	// skipped (not failed) — it was never attempted.
	if r.skipped(run.ID, h.ID) || ctx.Err() != nil {
		why := "Run aborted"
		if r.skipped(run.ID, h.ID) {
			why = "Skipped by operator"
		}
		r.skipHostRun(run, hr, h, why)
		return "skipped"
	}
	r.save("host run start", func(ctx context.Context) error { return r.store.StartPatchpilotHostRun(ctx, hr.ID) })
	r.hostEvent(run.IntegrationID, run.ID, hr.ID, h, "running", "")
	log := func(text string) { r.appendLog(run, hr.ID, h, text) }

	// From the moment the package manager starts the host may have changed,
	// so a failure past that point is the owner's to judge. Before it nothing
	// was touched, and the host simply failed to start.
	touched := false
	finish := func(status string, exitCode *int, packages int, rebootRequired bool, summary string) string {
		r.flushLog(hr.ID)
		if status == "failed" && touched {
			r.save("health state", func(ctx context.Context) error {
				return r.store.SetPatchpilotHostRunHealth(ctx, hr.ID, healthFailed, summary)
			})
		}
		r.save("host run result", func(ctx context.Context) error {
			return r.store.FinishPatchpilotHostRun(ctx, hr.ID, status, exitCode, packages, rebootRequired, summary)
		})
		r.save("host status", func(ctx context.Context) error {
			return r.store.SetPatchpilotHostRunStatus(ctx, h.ID, status, time.Now())
		})
		r.hostEvent(run.IntegrationID, run.ID, hr.ID, h, status, summary)
		return status
	}
	fail := func(summary string) string { return finish("failed", nil, 0, false, summary) }

	// interrupted closes the slice when the operator ended the wait, or returns
	// "" when they did not. The two read differently from a failure, so the
	// host does not look broken.
	interrupted := func(suffix string) string {
		switch {
		case r.skipped(run.ID, h.ID):
			return finish("skipped", nil, 0, false, "Skipped by operator"+suffix)
		case ctx.Err() != nil:
			return finish("cancelled", nil, 0, false, "Aborted by operator"+suffix)
		}
		return ""
	}

	dctx, dcancel := context.WithTimeout(ctx, 2*time.Minute)
	defer dcancel()
	conn, err := r.dial(dctx, &h)
	if err != nil {
		return fail(err.Error())
	}
	defer conn.Close()

	// Step 1: the baseline the post-patch checks compare against. A host that
	// cannot report it could not be checked afterwards, so it is not patched.
	bootID, err := readBootID(dctx, conn)
	if err != nil {
		return fail("Could not record a baseline: " + err.Error())
	}
	baseline, err := readFailedUnits(dctx, conn)
	if err != nil {
		return fail("Could not record a baseline: " + err.Error())
	}
	r.save("baseline", func(ctx context.Context) error {
		return r.store.SetPatchpilotHostRunBaseline(ctx, hr.ID, baseline)
	})

	// Step 2: the snapshot, or no patching at all.
	if h.PVELinked() && h.SnapshotEnabled {
		setSnapshot := func(state string, at *time.Time) {
			r.save("snapshot state", func(ctx context.Context) error {
				return r.store.SetPatchpilotHostRunSnapshot(ctx, hr.ID, snapshotName, state, at)
			})
		}
		setSnapshot(snapshotCreating, nil)
		log("[patchpilot] taking snapshot " + snapshotName + "\n")
		sctx, scancel := context.WithTimeout(ctx, 2*r.timing.taskWait)
		at, serr := r.takeSnapshot(sctx, &h, run.ID)
		scancel()
		if serr != nil {
			setSnapshot(snapshotFailed, nil)
			if msg := interrupted(" before the snapshot finished"); msg != "" {
				return msg
			}
			return fail("Snapshot failed, host not patched: " + serr.Error())
		}
		setSnapshot(snapshotCreated, &at)
	}

	rctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()

	paths := r.resolvedPaths(rctx, conn, h.PackageManager)

	// Step 3: stream the upgrade, tee-ing each chunk to the DB log and the WS topic.
	touched = true
	updateCmd := UpdateCommand(h.PackageManager, paths, "sudo -n ")
	log("$ " + redactCmd(updateCmd) + "\n")
	code, serr := conn.Stream(rctx, "sh -c "+shellSingleQuote(updateCmd), log)
	if serr != nil {
		// An abort or the deadline ends HomeHub's wait, not the command: the
		// package manager keeps running on the host, and killing dpkg
		// mid-configure would be the real damage. Say so, as its own outcome,
		// so the host does not read as broken.
		const keepsRunning = " — the package manager keeps running on the host until it finishes; the next run waits for it"
		if msg := interrupted(keepsRunning); msg != "" {
			return msg
		}
		if rctx.Err() != nil {
			return fail("Timed out after 30 minutes" + keepsRunning)
		}
		return fail("Update stream error: " + serr.Error())
	}
	if code != 0 {
		return fail(fmt.Sprintf("Package manager exited with code %d", code))
	}

	// Reboot detection. A host only reboots when it opted in (auto_reboot) and
	// the schedule didn't suppress it — otherwise we just report. The host
	// HomeHub runs on never does: the reboot would end the run it is part of.
	rebootRequired := false
	if !suppressReboot {
		_, rc, _ := conn.RunScript(rctx, RebootRequiredCommand(h.PackageManager, paths, "sudo -n "))
		rebootRequired = rc == 0
	}
	autoReboot := rebootRequired && h.AutoReboot && !suppressReboot && !h.IsSelf

	// Count what changed via a post-run simulate (cheap; advisory).
	pkgCount := 0
	if dryOut, _, derr := conn.Run(rctx, "sh -c "+shellSingleQuote(DryRunCommand(h.PackageManager, paths, "sudo -n "))); derr == nil {
		// After a successful upgrade the simulate should show ~0; the count
		// we care about is captured in the run log. Leave 0 unless parse finds some.
		pkgCount = ParseDryRun(h.PackageManager, dryOut).PackagesUpgraded
	}
	code0 := 0
	stillNeedsReboot := rebootRequired && !autoReboot
	failPatched := func(summary string) string {
		r.save("host facts", func(ctx context.Context) error {
			return r.store.SetPatchpilotHostSnapshot(ctx, h.ID, pkgCount, stillNeedsReboot, time.Now())
		})
		return finish("failed", &code0, pkgCount, stillNeedsReboot, summary)
	}

	// Step 4: reboot, and wait to see it happen. The boot ID is what shows it
	// did: SSH keeps answering for a moment after the command.
	if autoReboot {
		log("\n[patchpilot] reboot required — auto-rebooting this host\n")
		// On record before it goes out: if the reboot takes HomeHub down too
		// (it runs in a guest of this node), the next start finishes the run.
		r.flushLog(hr.ID)
		r.save("reboot handoff", func(ctx context.Context) error {
			return r.store.MarkPatchpilotRebootSent(ctx, hr.ID, bootID, pkgCount)
		})
		_, rc, rerr := conn.Run(rctx, RebootCommand(paths, "sudo -n "))
		conn.Close()
		// The reboot drops the connection, so a transport error is expected.
		if rerr == nil && rc != 0 {
			stillNeedsReboot = true
			return failPatched(fmt.Sprintf("The reboot command exited with code %d", rc))
		}
		log("[patchpilot] waiting for the host to come back\n")
		if werr := r.waitForReboot(ctx, &h, bootID); werr != nil {
			if msg := interrupted(" while waiting for the reboot"); msg != "" {
				return msg
			}
			return failPatched(fmt.Sprintf("Did not come back within %d minutes of the reboot", int(r.timing.rebootWait.Minutes())))
		}
		log("[patchpilot] host is back\n")
	}

	// Step 5: the health check, always over a fresh login.
	if problems := r.runHealthCheck(ctx, &h, baseline, log); problems != "" {
		if msg := interrupted(" before the health check finished"); msg != "" {
			return msg
		}
		return failPatched("Health check failed: " + problems)
	}
	r.save("health state", func(ctx context.Context) error {
		return r.store.SetPatchpilotHostRunHealth(ctx, hr.ID, healthPassed, "")
	})
	r.save("host facts", func(ctx context.Context) error {
		return r.store.SetPatchpilotHostSnapshot(ctx, h.ID, pkgCount, stillNeedsReboot, time.Now())
	})
	return finish("success", &code0, pkgCount, stillNeedsReboot, "")
}

// appendLog persists a log chunk and streams it live.
func (r *Registry) appendLog(run *store.PatchpilotRun, hostRunID uuid.UUID, h store.PatchpilotHost, chunk string) {
	if chunk == "" {
		return
	}
	r.writeLog(hostRunID, chunk)
	r.publish(run.IntegrationID, "log.line", map[string]any{
		"runId": run.ID, "hostRunId": hostRunID, "hostId": h.ID, "line": chunk,
	})
}

func (r *Registry) hostEvent(integrationID, runID, hostRunID uuid.UUID, h store.PatchpilotHost, status, message string) {
	r.publish(integrationID, "run.event", map[string]any{
		"runId": runID, "hostRunId": hostRunID, "hostId": h.ID, "hostName": h.Name,
		"hostStatus": status, "message": message,
	})
}

// redactCmd shortens the noisy apt one-liner for the log header.
func redactCmd(cmd string) string {
	if i := strings.Index(cmd, "&&"); i > 0 && len(cmd) > 80 {
		return strings.TrimSpace(cmd[:i]) + " && …"
	}
	return cmd
}

// ---- one-off host actions ---------------------------------------------------

// DryRun connects to a host and reports available updates without changing it.
func (r *Registry) DryRun(ctx context.Context, h *store.PatchpilotHost) (*DryRunResult, error) {
	// Bound the whole probe: the caller's HTTP request context carries no
	// deadline, so without this a wedged apt (e.g. a stalled mirror) would keep
	// the handler goroutine alive as long as the client stays connected.
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	conn, err := r.connectHost(ctx, h)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	paths := r.resolvedPaths(ctx, conn, h.PackageManager)
	out, _, err := conn.Run(ctx, "sh -c "+shellSingleQuote(DryRunCommand(h.PackageManager, paths, "sudo -n ")))
	if err != nil {
		return nil, err
	}
	res := ParseDryRun(h.PackageManager, out)
	if _, rc, _ := conn.RunScript(ctx, RebootRequiredCommand(h.PackageManager, paths, "sudo -n ")); rc == 0 {
		res.RebootRequired = true
	}
	_ = r.store.SetPatchpilotHostSnapshot(ctx, h.ID, res.PackagesUpgraded, res.RebootRequired, time.Now())
	return &res, nil
}

// Reboot issues an explicit reboot (only ever on operator request).
func (r *Registry) Reboot(ctx context.Context, h *store.PatchpilotHost) error {
	// Reboot is quick; bound it so a hung transport can't pin the handler.
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	conn, err := r.connectHost(ctx, h)
	if err != nil {
		return err
	}
	defer conn.Close()
	paths := r.resolvedPaths(ctx, conn, h.PackageManager)
	// The reboot drops the connection; treat a transport error as success.
	_, _, err = conn.Run(ctx, RebootCommand(paths, "sudo -n "))
	if err == nil || strings.Contains(err.Error(), "EOF") {
		// We rebooted it — the pending reboot is resolved, so clear the flag
		// now instead of waiting for the next check.
		_ = r.store.ClearPatchpilotHostReboot(context.Background(), h.ID)
		r.publish(h.IntegrationID, "hosts-changed", map[string]any{"hostId": h.ID})
		return nil
	}
	return err
}
