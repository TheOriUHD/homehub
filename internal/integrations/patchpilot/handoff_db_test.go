package patchpilot

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TheOriUHD/homehub/internal/store"
)

// HomeHub runs in a guest of the node it reboots: the reboot ends this
// process before it can see the new boot ID. The run must be finished by the
// next start, not closed as a failure.
func TestRebootThatTakesHomeHubDownIsFinishedOnRestart(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	node := g.host("a-node", "", 0, func(h *store.PatchpilotHost) { h.IsProxmox, h.AutoReboot = true, true })
	later := g.host("b-node", "", 0, func(h *store.PatchpilotHost) { h.IsProxmox = true })

	// The state the old process left: the node patched, reboot sent, the
	// next host never started.
	run, err := g.st.CreatePatchpilotRun(ctx, store.PatchpilotRun{IntegrationID: g.fleet, Trigger: "scheduled", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	hr, _ := g.st.CreatePatchpilotHostRun(ctx, store.PatchpilotHostRun{RunID: run.ID, HostID: &node.ID, HostName: node.Name})
	hrLater, _ := g.st.CreatePatchpilotHostRun(ctx, store.PatchpilotHostRun{RunID: run.ID, HostID: &later.ID, HostName: later.Name})
	_ = g.st.StartPatchpilotHostRun(ctx, hr.ID)
	_ = g.st.SetPatchpilotHostRunBaseline(ctx, hr.ID, nil)
	if err := g.st.MarkPatchpilotRebootSent(ctx, hr.ID, "boot-1", 0); err != nil {
		t.Fatal(err)
	}
	// While HomeHub was down the node came back with a new boot ID.
	g.fakes["a-node"].bootID = "boot-2"

	if err := g.st.RecoverPatchpilotRuns(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := g.st.GetPatchpilotRun(ctx, run.ID); got.Status != "running" {
		t.Fatalf("recovery closed the handed-off run: %+v", got)
	}
	if got := g.hostRun(run, later); got.Status != "skipped" || !strings.Contains(got.ErrorSummary, "restarted") {
		t.Fatalf("later host: %+v", got)
	}
	_ = hrLater

	g.r.ResumeRebootHandoffs(ctx)
	done := g.waitRun(run)
	if done.Status != "partial" || !strings.Contains(done.Summary, "1 succeeded") {
		t.Fatalf("run: %+v", done)
	}
	got := g.hostRun(run, node)
	if got.Status != "success" || got.HealthState != healthPassed || !strings.Contains(got.Log, "finishing the run") {
		t.Fatalf("node: %+v", got)
	}
	if _, rebooted := g.fakes["a-node"].count(); rebooted != 0 {
		t.Fatal("the resumed run rebooted again")
	}
}

// A node that never came back fails the host as before, after the wait.
func TestHandedOffRebootThatNeverCompletesFails(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	node := g.host("node", "", 0, func(h *store.PatchpilotHost) { h.IsProxmox, h.AutoReboot = true, true })
	run, _ := g.st.CreatePatchpilotRun(ctx, store.PatchpilotRun{IntegrationID: g.fleet, Trigger: "manual", Status: "running"})
	hr, _ := g.st.CreatePatchpilotHostRun(ctx, store.PatchpilotHostRun{RunID: run.ID, HostID: &node.ID, HostName: node.Name})
	_ = g.st.StartPatchpilotHostRun(ctx, hr.ID)
	_ = g.st.MarkPatchpilotRebootSent(ctx, hr.ID, "boot-1", 0)
	_ = g.st.RecoverPatchpilotRuns(ctx)
	g.r.ResumeRebootHandoffs(ctx)
	done := g.waitRun(run)
	got := g.hostRun(run, node)
	if done.Status != "failed" || got.Status != "failed" || !strings.Contains(got.ErrorSummary, "Did not come back") {
		t.Fatalf("run %+v host %+v", done, got)
	}
}

// A handoff older than the window is closed as interrupted, the old way.
func TestStaleHandoffIsClosedAsInterrupted(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	node := g.host("node", "", 0)
	run, _ := g.st.CreatePatchpilotRun(ctx, store.PatchpilotRun{IntegrationID: g.fleet, Trigger: "manual", Status: "running"})
	hr, _ := g.st.CreatePatchpilotHostRun(ctx, store.PatchpilotHostRun{RunID: run.ID, HostID: &node.ID, HostName: node.Name})
	_ = g.st.StartPatchpilotHostRun(ctx, hr.ID)
	_ = g.st.MarkPatchpilotRebootSent(ctx, hr.ID, "boot-1", 0)
	pool, err := pgxpool.New(ctx, os.Getenv("HOMEHUB_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `update patchpilot_host_runs set reboot_sent_at = now() - interval '4 hours' where id=$1`, hr.ID); err != nil {
		t.Fatal(err)
	}
	_ = g.st.RecoverPatchpilotRuns(ctx)
	if got, _ := g.st.GetPatchpilotRun(ctx, run.ID); got.Status != "failed" {
		t.Fatalf("%+v", got)
	}
}

// The marker is on record before the reboot command goes out.
func TestRebootIsRecordedBeforeItIsSent(t *testing.T) {
	g := newRig(t)
	h := g.host("web", "", 0, func(h *store.PatchpilotHost) { h.AutoReboot = true })
	g.fakes["web"].rebootRequired = true
	run := g.run(h)
	pool, err := pgxpool.New(context.Background(), os.Getenv("HOMEHUB_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var boot string
	var sent *time.Time
	if err := pool.QueryRow(context.Background(), `select reboot_boot_id, reboot_sent_at from patchpilot_host_runs where run_id=$1`, run.ID).Scan(&boot, &sent); err != nil {
		t.Fatal(err)
	}
	if boot != "boot-1" || sent == nil {
		t.Fatalf("boot=%q sent=%v", boot, sent)
	}
}

// The second node follows the first once its scheduled run ended in success
// and the delay passed, exactly once; a failed first run skips the round.
func TestChainedScheduleFollowsOnlyASuccessfulRun(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	first := g.host("a-node", "", 0, func(h *store.PatchpilotHost) { h.IsProxmox = true })
	second := g.host("b-node", "", 0, func(h *store.PatchpilotHost) { h.IsProxmox = true })
	pred := g.schedule(true, first)
	chained, err := g.st.CreatePatchpilotSchedule(ctx, store.PatchpilotSchedule{
		IntegrationID: g.fleet, Name: "after", Enabled: true, StopOnFailure: true,
		AfterScheduleID: &pred.ID, AfterDelayMinutes: 15,
	}, ids(second))
	if err != nil {
		t.Fatal(err)
	}
	if msg := ChainProblem(ctx, g.st, g.fleet, pred.ID, chained.ID); msg == "" {
		t.Fatal("a loop was allowed")
	}

	// A run from before the chain existed is not followed, nor a manual one.
	time.Sleep(10 * time.Millisecond)
	manual, _ := g.r.StartRun(ctx, g.fleet, "manual", &pred.ID, ids(first), false)
	g.waitRun(manual)
	g.r.FollowChains(ctx, time.Now().Add(time.Hour))
	if g.patched("b-node") != 0 {
		t.Fatal("followed a manual run")
	}

	run, err := g.r.StartRun(ctx, g.fleet, "scheduled", &pred.ID, ids(first), false)
	if err != nil {
		t.Fatal(err)
	}
	g.r.FollowChains(ctx, time.Now())
	done := g.waitRun(run)
	if done.Status != "success" {
		t.Fatalf("first: %+v", done)
	}
	g.r.FollowChains(ctx, done.FinishedAt.Add(14*time.Minute))
	if g.patched("b-node") != 0 {
		t.Fatal("started before the delay")
	}
	g.r.FollowChains(ctx, done.FinishedAt.Add(16*time.Minute))
	runs, _ := g.st.ListPatchpilotRuns(ctx, g.fleet, 10)
	if len(runs) == 0 || runs[0].ScheduleID == nil || *runs[0].ScheduleID != chained.ID {
		t.Fatalf("chained run not started: %+v", runs)
	}
	g.waitRun(&runs[0])
	if g.patched("b-node") != 1 {
		t.Fatal("second node not patched")
	}
	g.r.FollowChains(ctx, done.FinishedAt.Add(30*time.Minute))
	if g.patched("b-node") != 1 {
		t.Fatal("followed the same run twice")
	}

	// A failed first run: the second is skipped, with the reason.
	g.fakes["a-node"].set(func(f *fakeHost) { f.patchExit = 100 })
	bad, _ := g.r.StartRun(ctx, g.fleet, "scheduled", &pred.ID, ids(first), false)
	g.waitRun(bad)
	g.r.FollowChains(ctx, time.Now().Add(time.Hour))
	got, _ := g.st.GetPatchpilotSchedule(ctx, chained.ID)
	if g.patched("b-node") != 1 || !strings.Contains(got.LastSkipReason, "ended failed") {
		t.Fatalf("after a failure: patched %d, reason %q", g.patched("b-node"), got.LastSkipReason)
	}
}

func (g *rig) patched(name string) int {
	n, _ := g.fakes[name].count()
	return n
}
