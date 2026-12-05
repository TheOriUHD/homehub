package patchpilot

import (
	"context"
	"fmt"
	"time"

	"github.com/TheOriUHD/homehub/internal/store"
)

// A reboot can take HomeHub down with it: HomeHub runs on the host, or in a
// guest of the Proxmox node being patched. The run cannot wait for the new
// boot ID then, and a restart used to close it as "interrupted", a failure
// with a signal, after a patch and reboot that in fact went fine.
//
// So the reboot is recorded before it goes out (MarkPatchpilotRebootSent),
// RecoverPatchpilotRuns leaves such a run open, and ResumeRebootHandoffs
// finishes it on the next start: wait for the new boot ID, run the health
// check, close the host and the run. Hosts after it in the run were never
// started and are closed as skipped; the next scheduled run covers them.

// ResumeRebootHandoffs picks up every run whose reboot was sent before this
// process started. Call it once at startup, after RecoverPatchpilotRuns.
func (r *Registry) ResumeRebootHandoffs(ctx context.Context) {
	handoffs, err := r.store.PatchpilotRebootHandoffs(ctx)
	if err != nil {
		r.logger.Error("listing patchpilot reboot handoffs failed", "error", err)
		return
	}
	for _, hd := range handoffs {
		r.mu.Lock()
		if r.running[hd.IntegrationID] {
			r.mu.Unlock()
			continue
		}
		r.running[hd.IntegrationID] = true
		r.mu.Unlock()
		go r.resumeHandoff(hd)
	}
}

func (r *Registry) resumeHandoff(hd store.PatchpilotRebootHandoff) {
	defer r.clearRunning(hd.IntegrationID)
	bg := context.Background()
	run, err := r.store.GetPatchpilotRun(bg, hd.RunID)
	if err != nil {
		r.logger.Error("patchpilot handoff: run", "run", hd.RunID, "error", err)
		return
	}
	host, err := r.store.GetPatchpilotHost(bg, hd.HostID)
	if err != nil {
		r.logger.Error("patchpilot handoff: host", "host", hd.HostID, "error", err)
		r.closeHandoff(run, hd, nil, "failed", "The host was removed while HomeHub was restarting")
		return
	}
	r.logger.Info("resuming patchpilot run after its reboot", "run", run.ID, "host", host.Name)
	log := func(text string) { r.appendLog(run, hd.HostRunID, *host, text) }
	log("[patchpilot] HomeHub restarted after the reboot was sent (it runs on this host or in a guest of it); finishing the run\n")
	r.hostEvent(run.IntegrationID, run.ID, hd.HostRunID, *host, "running", "")

	if err := r.waitForReboot(bg, host, hd.BootID); err != nil {
		r.closeHandoff(run, hd, host, "failed",
			fmt.Sprintf("Did not come back within %d minutes of HomeHub's restart after the reboot", int(r.timing.rebootWait.Minutes())))
		return
	}
	log("[patchpilot] host is back\n")
	if problems := r.runHealthCheck(bg, host, hd.Baseline, log); problems != "" {
		r.closeHandoff(run, hd, host, "failed", "Health check failed: "+problems)
		return
	}
	r.save("health state", func(ctx context.Context) error {
		return r.store.SetPatchpilotHostRunHealth(ctx, hd.HostRunID, healthPassed, "")
	})
	r.closeHandoff(run, hd, host, "success", "")
}

// closeHandoff ends the resumed host run, then the run, the way executeRun
// would have.
func (r *Registry) closeHandoff(run *store.PatchpilotRun, hd store.PatchpilotRebootHandoff, host *store.PatchpilotHost, status, summary string) {
	r.flushLog(hd.HostRunID)
	code0 := 0
	if status == "failed" {
		// The host was patched and rebooted: whatever failed is the owner's to judge.
		r.save("health state", func(ctx context.Context) error {
			return r.store.SetPatchpilotHostRunHealth(ctx, hd.HostRunID, healthFailed, summary)
		})
	}
	r.save("host run result", func(ctx context.Context) error {
		return r.store.FinishPatchpilotHostRun(ctx, hd.HostRunID, status, &code0, hd.Packages, false, summary)
	})
	if host != nil {
		r.save("host status", func(ctx context.Context) error {
			return r.store.SetPatchpilotHostRunStatus(ctx, host.ID, status, time.Now())
		})
		if status == "success" {
			r.save("host facts", func(ctx context.Context) error {
				return r.store.SetPatchpilotHostSnapshot(ctx, host.ID, hd.Packages, false, time.Now())
			})
		}
		r.hostEvent(run.IntegrationID, run.ID, hd.HostRunID, *host, status, summary)
	}

	var statuses []string
	r.save("run hosts", func(ctx context.Context) error {
		var err error
		statuses, err = r.store.PatchpilotHostRunStatuses(ctx, run.ID)
		return err
	})
	var success, failed, skipped int
	for _, st := range statuses {
		switch st {
		case "success":
			success++
		case "skipped":
			skipped++
		default:
			failed++
		}
	}
	runStatus := "success"
	switch {
	case failed > 0 && success == 0:
		runStatus = "failed"
	case failed > 0 || skipped > 0:
		runStatus = "partial"
	}
	runSummary := fmt.Sprintf("%d succeeded, %d failed, %d skipped. Finished after HomeHub restarted with the reboot", success, failed, skipped)
	r.save("run result", func(ctx context.Context) error {
		return r.store.FinishPatchpilotRun(ctx, run.ID, runStatus, runSummary)
	})
	r.publish(run.IntegrationID, "run.event", map[string]any{
		"runId": run.ID, "runStatus": runStatus, "summary": runSummary,
	})
}
