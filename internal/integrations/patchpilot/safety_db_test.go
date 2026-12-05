package patchpilot

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TheOriUHD/homehub/internal/pve"
	"github.com/TheOriUHD/homehub/internal/pvesim"
	"github.com/TheOriUHD/homehub/internal/store"
)

// These run the real run flow against a real database (HOMEHUB_DATABASE_URL),
// the Proxmox simulator, and a fake SSH host. Each test works in its own fleet
// and removes it afterwards.
type rig struct {
	t       *testing.T
	st      *store.Store
	r       *Registry
	sim     *pvesim.Server
	client  *pve.Client
	fleet   uuid.UUID
	cluster uuid.UUID
	fakes   map[string]*fakeHost
	journal []string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dsn := os.Getenv("HOMEHUB_DATABASE_URL")
	if dsn == "" {
		t.Skip("HOMEHUB_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	st := store.New(pool)
	ctx := context.Background()
	fleet, err := st.CreateIntegration(ctx, TypeID, "Fleet "+uuid.NewString(), map[string]any{})
	if err != nil {
		t.Fatalf("fleet: %v", err)
	}
	cluster, err := st.CreateIntegration(ctx, proxmoxType, "Cluster "+uuid.NewString(), map[string]any{})
	if err != nil {
		t.Fatalf("cluster: %v", err)
	}
	t.Cleanup(func() {
		_ = st.DeleteIntegration(context.Background(), fleet.ID)
		_ = st.DeleteIntegration(context.Background(), cluster.ID)
	})
	sim, client := newSim(t)
	r := NewRegistry(st, nil, slog.New(slog.DiscardHandler))
	r.timing = fastTiming
	r.healthClient = http.DefaultClient
	r.PVE = func(uuid.UUID) (*pve.Client, error) { return client, nil }
	// Other packages' tests open critical signals in this same database, and
	// the one test about signals puts the real query back.
	r.openCritical = func(context.Context, string) ([]string, error) { return nil, nil }
	rg := &rig{t: t, st: st, r: r, sim: sim, client: client, fleet: fleet.ID, cluster: cluster.ID, fakes: map[string]*fakeHost{}}
	r.dial = dialFake(rg.fakes)
	return rg
}

// host adds a host and its fake machine. vmid 0 leaves it outside Proxmox.
func (g *rig) host(name, kind string, vmid int, edit ...func(*store.PatchpilotHost)) *store.PatchpilotHost {
	g.t.Helper()
	ctx := context.Background()
	h := store.PatchpilotHost{
		IntegrationID: g.fleet, Name: name, Hostname: "127.0.0.1", SSHPort: 22, SSHUser: "patchpilot",
		HostType: "standard", PackageManager: MgrApt, Enabled: true,
	}
	for _, fn := range edit {
		fn(&h)
	}
	row, err := g.st.CreatePatchpilotHost(ctx, h)
	if err != nil {
		g.t.Fatalf("create host: %v", err)
	}
	if vmid != 0 {
		if row, err = g.st.SetPatchpilotHostGuest(ctx, row.ID, &g.cluster, &kind, &vmid); err != nil {
			g.t.Fatalf("link host: %v", err)
		}
	}
	if row, err = g.st.SetPatchpilotHostChecks(ctx, row.ID, !strings.HasPrefix(name, "nosnap"), h.HealthURL, h.HealthPort, h.IsSelf); err != nil {
		g.t.Fatalf("host checks: %v", err)
	}
	g.fakes[name] = newFakeHost(name, &g.journal)
	return row
}

func (g *rig) schedule(stopOnFailure bool, hosts ...*store.PatchpilotHost) *store.PatchpilotSchedule {
	g.t.Helper()
	ids := make([]uuid.UUID, 0, len(hosts))
	for _, h := range hosts {
		ids = append(ids, h.ID)
	}
	sc, err := g.st.CreatePatchpilotSchedule(context.Background(), store.PatchpilotSchedule{
		IntegrationID: g.fleet, Name: "nightly", CronExpr: "0 3 * * *", Enabled: true, StopOnFailure: stopOnFailure,
	}, ids)
	if err != nil {
		g.t.Fatalf("schedule: %v", err)
	}
	return sc
}

func ids(hosts ...*store.PatchpilotHost) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, h.ID)
	}
	return out
}

func (g *rig) waitRun(run *store.PatchpilotRun) *store.PatchpilotRun {
	g.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		got, err := g.st.GetPatchpilotRun(context.Background(), run.ID)
		if err == nil && got.Status != "running" {
			// executeRun clears running after the last write.
			for g.r.isRunning(g.fleet) {
				time.Sleep(time.Millisecond)
			}
			return got
		}
		time.Sleep(5 * time.Millisecond)
	}
	g.t.Fatal("run did not finish")
	return nil
}

// run starts a manual run and waits for it.
func (g *rig) run(hosts ...*store.PatchpilotHost) *store.PatchpilotRun {
	g.t.Helper()
	run, err := g.r.StartRun(context.Background(), g.fleet, "manual", nil, ids(hosts...), false)
	if err != nil {
		g.t.Fatalf("start run: %v", err)
	}
	return g.waitRun(run)
}

func (g *rig) hostRun(run *store.PatchpilotRun, h *store.PatchpilotHost) *store.PatchpilotHostRun {
	g.t.Helper()
	hr, err := g.st.GetPatchpilotHostRun(context.Background(), run.ID, h.ID)
	if err != nil {
		g.t.Fatalf("host run %s: %v", h.Name, err)
	}
	return hr
}

func TestRunTakesSnapshotPatchesAndChecksHealth(t *testing.T) {
	g := newRig(t)
	h := g.host("web", "qemu", 101)

	first := g.run(h)
	if first.Status != "success" {
		t.Fatalf("run: %s %q", first.Status, first.Summary)
	}
	hr := g.hostRun(first, h)
	if hr.SnapshotName != snapshotName || hr.SnapshotState != snapshotCreated || hr.SnapshotAt == nil {
		t.Fatalf("snapshot fields: %+v", hr)
	}
	if hr.HealthState != healthPassed || hr.Status != "success" {
		t.Fatalf("health %q status %q", hr.HealthState, hr.Status)
	}
	if !strings.Contains(hr.Log, "taking snapshot") || !strings.Contains(hr.Log, "Reading package lists") {
		t.Fatalf("log: %q", hr.Log)
	}

	// Kept after a good run, and replaced by the next one.
	g.run(h)
	if got := g.sim.SnapshotNames(101); !slices.Equal(got, []string{"pre-upgrade", snapshotName}) {
		t.Fatalf("snapshots: %v", got)
	}
}

func TestHostWithoutLinkOrWithSnapshotOffPatchesWithoutSnapshot(t *testing.T) {
	g := newRig(t)
	pi := g.host("pi", "", 0)
	off := g.host("nosnap-web", "qemu", 101)
	run := g.run(pi, off)
	if run.Status != "success" {
		t.Fatalf("run: %s %q", run.Status, run.Summary)
	}
	for _, h := range []*store.PatchpilotHost{pi, off} {
		if hr := g.hostRun(run, h); hr.SnapshotState != "" || hr.HealthState != healthPassed {
			t.Fatalf("%s: %+v", h.Name, hr)
		}
	}
	if got := g.sim.SnapshotNames(101); slices.Contains(got, snapshotName) {
		t.Fatalf("snapshot switch off, but: %v", got)
	}
}

func TestPreflightSkipsARunAndSaysWhy(t *testing.T) {
	cases := []struct {
		name  string
		stage func(g *rig) (undo func())
		want  string
	}{
		{"backup", func(g *rig) func() { return g.sim.HoldBackup("pve2", 103) }, "backup is running"},
		{"quorum", func(g *rig) func() {
			g.sim.SetQuorate(false)
			return func() { g.sim.SetQuorate(true) }
		}, "not quorate"},
		{"replication", func(g *rig) func() {
			g.sim.SetReplicationJob("101-0", 101, "pve1", "pve2", 3, "out of space")
			return func() { g.sim.SetReplicationJob("101-0", 101, "pve1", "pve2", 0, "") }
		}, "Replication job 101-0"},
		{"node offline", func(g *rig) func() {
			g.sim.SetNodeOffline("pve2", true)
			return func() { g.sim.SetNodeOffline("pve2", false) }
		}, "node pve2 is offline"},
		{"critical signal", func(g *rig) func() {
			g.r.openCritical = func(context.Context, string) ([]string, error) { return []string{"Pool degraded"}, nil }
			return func() {
				g.r.openCritical = func(context.Context, string) ([]string, error) { return nil, nil }
			}
		}, "critical signal is open: Pool degraded"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newRig(t)
			h := g.host("web", "qemu", 101)
			sc := g.schedule(true, h)
			undo := tc.stage(g)

			_, err := g.r.StartRun(context.Background(), g.fleet, "scheduled", &sc.ID, ids(h), false)
			var pre ErrPreflight
			if !errors.As(err, &pre) || !strings.Contains(pre.Reason, tc.want) {
				t.Fatalf("want a preflight stop with %q, got %v", tc.want, err)
			}
			got, _ := g.st.GetPatchpilotSchedule(context.Background(), sc.ID)
			if !strings.Contains(got.LastSkipReason, tc.want) || got.LastSkippedAt == nil {
				t.Fatalf("skip reason: %q", got.LastSkipReason)
			}
			if runs, _ := g.st.ListPatchpilotRuns(context.Background(), g.fleet, 10); len(runs) != 0 {
				t.Fatalf("a skipped run leaves no row: %+v", runs)
			}
			if patched, _ := g.fakes["web"].count(); patched != 0 {
				t.Fatal("skipped run patched the host")
			}
			if _, err := g.r.StartRun(context.Background(), g.fleet, "manual", nil, ids(h), false); !errors.As(err, &pre) {
				t.Fatalf("a person's run gets the same answer: %v", err)
			}
			if g.r.isRunning(g.fleet) {
				t.Fatal("a skipped run must not hold the fleet")
			}

			undo()
			if run := g.run(h); run.Status != "success" {
				t.Fatalf("once clear the run goes: %s %q", run.Status, run.Summary)
			}
		})
	}
}

// A Pi has nothing to do with the cluster, but a node does even though it is
// linked to nothing.
func TestClusterChecksApplyToTheHostsTheyConcern(t *testing.T) {
	g := newRig(t)
	pi := g.host("pi", "", 0)
	node := g.host("pve1", "", 0, func(h *store.PatchpilotHost) { h.IsProxmox = true })
	release := g.sim.HoldBackup("pve2", 103)
	defer release()

	if run := g.run(pi); run.Status != "success" {
		t.Fatalf("Pi: %s %q", run.Status, run.Summary)
	}
	if _, err := g.r.StartRun(context.Background(), g.fleet, "manual", nil, ids(node), false); !errors.As(err, &ErrPreflight{}) {
		t.Fatalf("node during a backup: %v", err)
	}
}

func TestPreflightFailsClosedWhenProxmoxCannotBeAsked(t *testing.T) {
	g := newRig(t)
	h := g.host("web", "qemu", 101)
	g.r.PVE = func(uuid.UUID) (*pve.Client, error) { return nil, errors.New("connection down") }
	_, err := g.r.StartRun(context.Background(), g.fleet, "manual", nil, ids(h), false)
	var pre ErrPreflight
	if !errors.As(err, &pre) || !strings.Contains(pre.Reason, "Could not check Proxmox") {
		t.Fatalf("got %v", err)
	}
}

func TestOpenCriticalSignalsIgnorePatchPilotsOwn(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	own, other := "Own "+uuid.NewString(), "Other "+uuid.NewString()
	for _, s := range []store.Signal{
		{Key: "test:" + own, Collector: "patchpilot", SourceType: "patchpilot", Severity: "critical", Title: own},
		{Key: "test:" + other, Collector: "test-probe", SourceType: "system", Severity: "critical", Title: other},
	} {
		if _, err := g.st.UpsertSignal(ctx, s, false); err != nil {
			t.Fatalf("signal: %v", err)
		}
		key := s.Key
		t.Cleanup(func() { _, _ = g.st.Pool().Exec(context.Background(), `delete from signals where key = $1`, key) })
	}
	titles, err := g.st.OpenCriticalSignalTitles(ctx, TypeID)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(titles, own) || !slices.Contains(titles, other) {
		t.Fatalf("titles: %v", titles)
	}
	if _, err := g.st.Pool().Exec(ctx, `update signals set dismissed_at = now() where key = $1`, "test:"+other); err != nil {
		t.Fatal(err)
	}
	titles, _ = g.st.OpenCriticalSignalTitles(ctx, TypeID)
	if slices.Contains(titles, other) {
		t.Fatalf("a dismissed signal is not open: %v", titles)
	}
}

func TestSnapshotFailureFailsTheHostWithoutPatching(t *testing.T) {
	g := newRig(t)
	h := g.host("web", "qemu", 101)
	g.sim.FailNextTask("qmsnapshot", "storage does not support snapshots")

	run := g.run(h)
	hr := g.hostRun(run, h)
	if run.Status != "failed" || hr.Status != "failed" || hr.SnapshotState != snapshotFailed {
		t.Fatalf("run %s, host %+v", run.Status, hr)
	}
	if !strings.Contains(hr.ErrorSummary, "not patched") {
		t.Fatalf("summary: %q", hr.ErrorSummary)
	}
	if patched, _ := g.fakes["web"].count(); patched != 0 {
		t.Fatal("patched without a snapshot")
	}
	// Nothing was touched, so there is nothing to decide and nothing to block.
	if hr.HealthState != "" || hr.Decidable() {
		t.Fatalf("health %q", hr.HealthState)
	}
	if run := g.run(h); run.Status != "success" {
		t.Fatalf("next run: %s", run.Status)
	}
}

func TestBaselineFailureFailsTheHostWithoutPatching(t *testing.T) {
	g := newRig(t)
	h := g.host("web", "qemu", 101)
	g.fakes["web"].baselineErr = errors.New("permission denied")
	run := g.run(h)
	if hr := g.hostRun(run, h); hr.Status != "failed" || !strings.Contains(hr.ErrorSummary, "baseline") {
		t.Fatalf("%+v", hr)
	}
	if patched, _ := g.fakes["web"].count(); patched != 0 {
		t.Fatal("patched without a baseline")
	}
	if got := g.sim.SnapshotNames(101); slices.Contains(got, snapshotName) {
		t.Fatalf("snapshot before a baseline: %v", got)
	}
}

func TestRebootWaitsForTheNewBootID(t *testing.T) {
	g := newRig(t)
	h := g.host("web", "qemu", 101, func(h *store.PatchpilotHost) { h.AutoReboot = true })
	g.fakes["web"].rebootRequired = true

	run := g.run(h)
	hr := g.hostRun(run, h)
	if hr.Status != "success" || hr.HealthState != healthPassed || hr.RebootRequired {
		t.Fatalf("%+v", hr)
	}
	if _, rebooted := g.fakes["web"].count(); rebooted != 1 {
		t.Fatalf("reboots: %d", rebooted)
	}
}

func TestRebootThatNeverHappensFailsTheHost(t *testing.T) {
	g := newRig(t)
	h := g.host("web", "qemu", 101, func(h *store.PatchpilotHost) { h.AutoReboot = true })
	g.fakes["web"].rebootRequired = true
	g.fakes["web"].rebootChanges = false

	run := g.run(h)
	hr := g.hostRun(run, h)
	if hr.Status != "failed" || hr.HealthState != healthFailed || !strings.Contains(hr.ErrorSummary, "Did not come back") {
		t.Fatalf("%+v", hr)
	}
}

func TestRefusedRebootCommandFailsWithoutWaiting(t *testing.T) {
	g := newRig(t)
	h := g.host("web", "", 0, func(h *store.PatchpilotHost) { h.AutoReboot = true })
	g.fakes["web"].rebootRequired = true
	g.fakes["web"].rebootExit = 1
	hr := g.hostRun(g.run(h), h)
	if hr.Status != "failed" || !strings.Contains(hr.ErrorSummary, "reboot command") || !hr.RebootRequired {
		t.Fatalf("%+v", hr)
	}
}

func TestNoRebootWithoutAutoReboot(t *testing.T) {
	g := newRig(t)
	h := g.host("web", "qemu", 101)
	g.fakes["web"].rebootRequired = true
	hr := g.hostRun(g.run(h), h)
	if hr.Status != "success" || !hr.RebootRequired {
		t.Fatalf("%+v", hr)
	}
	if _, rebooted := g.fakes["web"].count(); rebooted != 0 {
		t.Fatalf("reboots: %d", rebooted)
	}
}

func TestHealthCheckBranches(t *testing.T) {
	var status atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(status.Load()))
	}))
	defer srv.Close()
	withURL := func(h *store.PatchpilotHost) { h.HealthURL = srv.URL }

	cases := []struct {
		name  string
		code  int
		stage func(f *fakeHost)
		edit  []func(*store.PatchpilotHost)
		fail  string
	}{
		{"clean", 200, nil, nil, ""},
		{"401 passes", 401, nil, []func(*store.PatchpilotHost){withURL}, ""},
		{"403 passes", 403, nil, []func(*store.PatchpilotHost){withURL}, ""},
		{"500 fails", 500, nil, []func(*store.PatchpilotHost){withURL}, "answered 500"},
		{"new unit fails", 200, func(f *fakeHost) { f.unitsPatched = []string{"nginx.service"} }, nil, "nginx.service"},
		{"baseline unit passes", 200, func(f *fakeHost) {
			f.units = []string{"old.service"}
			f.unitsPatched = []string{"old.service"}
		}, nil, ""},
		{"closed port fails", 200, nil, []func(*store.PatchpilotHost){func(h *store.PatchpilotHost) { h.HealthPort = 1 }}, "Port 1"},
		{"SSH lost fails", 200, func(f *fakeHost) {
			f.onStream = func() { f.set(func(f *fakeHost) { f.sshDown = true }) }
		}, nil, "SSH login failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := newRig(t)
			status.Store(int32(tc.code))
			h := g.host("web", "qemu", 101, tc.edit...)
			if tc.stage != nil {
				tc.stage(g.fakes["web"])
			}
			run := g.run(h)
			hr := g.hostRun(run, h)
			if tc.fail == "" {
				if hr.Status != "success" || hr.HealthState != healthPassed {
					t.Fatalf("%s %s: %s", hr.Status, hr.HealthState, hr.ErrorSummary)
				}
				return
			}
			if hr.Status != "failed" || hr.HealthState != healthFailed ||
				!strings.Contains(hr.HealthDetail, tc.fail) || !hr.Decidable() {
				t.Fatalf("%+v", hr)
			}
			// The owner decides. A failed check never rolls anything back.
			if got := g.sim.GuestPower(101); got != "running" {
				t.Fatalf("guest was touched: %s", got)
			}
			if got := g.sim.SnapshotNames(101); !slices.Contains(got, snapshotName) {
				t.Fatalf("snapshot gone: %v", got)
			}
		})
	}
}

func TestPackageManagerFailureIsTheOwnersToJudge(t *testing.T) {
	g := newRig(t)
	h := g.host("web", "qemu", 101)
	g.fakes["web"].patchExit = 100
	hr := g.hostRun(g.run(h), h)
	if hr.Status != "failed" || hr.HealthState != healthFailed || !hr.Decidable() {
		t.Fatalf("%+v", hr)
	}
}

func TestStopOnFailureSkipsTheRest(t *testing.T) {
	g := newRig(t)
	a, b, c := g.host("a", "", 0), g.host("b", "", 0), g.host("c", "", 0)
	sc := g.schedule(true, a, b, c)
	g.fakes["b"].patchExit = 1

	run, err := g.r.StartRun(context.Background(), g.fleet, "scheduled", &sc.ID, ids(a, b, c), false)
	if err != nil {
		t.Fatal(err)
	}
	run = g.waitRun(run)
	if run.Status != "partial" || !strings.Contains(run.Summary, "Stopped after b failed") {
		t.Fatalf("%s %q", run.Status, run.Summary)
	}
	hr := g.hostRun(run, c)
	if hr.Status != "skipped" || hr.ErrorSummary != "Stopped after b failed" {
		t.Fatalf("%+v", hr)
	}
	if patched, _ := g.fakes["c"].count(); patched != 0 {
		t.Fatal("host c was patched")
	}
}

func TestFirstHostFailingFinishesTheRunFailed(t *testing.T) {
	g := newRig(t)
	a, b := g.host("a", "", 0), g.host("b", "", 0)
	g.fakes["a"].patchExit = 1
	run := g.run(a, b) // a person's run stops too
	if run.Status != "failed" {
		t.Fatalf("%s %q", run.Status, run.Summary)
	}
	if hr := g.hostRun(run, b); hr.Status != "skipped" {
		t.Fatalf("%+v", hr)
	}
}

func TestStopOnFailureOffCarriesOn(t *testing.T) {
	g := newRig(t)
	a, b := g.host("a", "", 0), g.host("b", "", 0)
	sc := g.schedule(false, a, b)
	g.fakes["a"].patchExit = 1
	run, err := g.r.StartRun(context.Background(), g.fleet, "scheduled", &sc.ID, ids(a, b), false)
	if err != nil {
		t.Fatal(err)
	}
	run = g.waitRun(run)
	if run.Status != "partial" {
		t.Fatalf("%s", run.Status)
	}
	if hr := g.hostRun(run, b); hr.Status != "success" {
		t.Fatalf("%+v", hr)
	}
}

// A backup that starts while the run is going ends it before the next guest.
func TestBackupStartingMidRunStopsBeforeTheNextHost(t *testing.T) {
	g := newRig(t)
	a := g.host("a", "qemu", 101)
	b := g.host("b", "qemu", 102)
	pi := g.host("pi", "", 0)
	sc := g.schedule(true, a, b, pi)
	var release func()
	g.fakes["a"].onStream = func() { release = g.sim.HoldBackup("pve1", 101) }

	run, err := g.r.StartRun(context.Background(), g.fleet, "scheduled", &sc.ID, ids(a, b, pi), false)
	if err != nil {
		t.Fatal(err)
	}
	run = g.waitRun(run)
	defer release()
	if run.Status != "partial" {
		t.Fatalf("%s %q", run.Status, run.Summary)
	}
	if hr := g.hostRun(run, a); hr.Status != "success" {
		t.Fatalf("a: %+v", hr)
	}
	if hr := g.hostRun(run, b); hr.Status != "skipped" || !strings.Contains(hr.ErrorSummary, "backup") {
		t.Fatalf("b: %+v", hr)
	}
	if patched, _ := g.fakes["b"].count(); patched != 0 {
		t.Fatal("b was patched during a backup")
	}
	got, _ := g.st.GetPatchpilotSchedule(context.Background(), sc.ID)
	if !strings.Contains(got.LastSkipReason, "backup") {
		t.Fatalf("skip reason: %q", got.LastSkipReason)
	}
}

func TestThisHostRunsLastAndNeverReboots(t *testing.T) {
	g := newRig(t)
	self := g.host("a-homehub", "", 0, func(h *store.PatchpilotHost) { h.IsSelf, h.AutoReboot = true, true })
	node := g.host("b-node", "", 0, func(h *store.PatchpilotHost) { h.IsProxmox = true })
	web := g.host("c-web", "", 0)
	g.fakes["a-homehub"].rebootRequired = true

	run := g.run(self, node, web)
	want := []string{"patch:c-web", "patch:b-node", "patch:a-homehub"}
	if !slices.Equal(g.journal, want) {
		t.Fatalf("order: %v", g.journal)
	}
	hr := g.hostRun(run, self)
	if hr.Status != "success" || !hr.RebootRequired {
		t.Fatalf("%+v", hr)
	}
	if _, rebooted := g.fakes["a-homehub"].count(); rebooted != 0 {
		t.Fatal("HomeHub's own host rebooted itself")
	}
}

// Every write about this run fails for a moment, the way they do while
// PostgreSQL restarts, and all of them have to arrive anyway. Triggers limited
// to this fleet keep other packages' tests, sharing the database, out of it.
func TestRunResultSurvivesTheDatabaseGoingAway(t *testing.T) {
	g := newRig(t)
	self := g.host("self", "", 0, func(h *store.PatchpilotHost) { h.IsSelf = true })
	ctx := context.Background()
	exec := func(sql string) {
		if _, err := g.st.Pool().Exec(ctx, sql); err != nil {
			t.Errorf("%s: %v", sql, err)
		}
	}
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")
	fn, runs, hostRuns := "pp_down_"+suffix, "pp_down_runs_"+suffix, "pp_down_hosts_"+suffix
	restore := func() {
		exec(`drop trigger if exists ` + runs + ` on patchpilot_runs`)
		exec(`drop trigger if exists ` + hostRuns + ` on patchpilot_host_runs`)
	}
	exec(`create function ` + fn + `() returns trigger language plpgsql as $$
		begin raise exception 'the database system is shutting down'; end $$`)
	t.Cleanup(func() {
		restore()
		exec(`drop function if exists ` + fn)
	})
	g.fakes["self"].onStream = func() {
		exec(`create trigger ` + runs + ` before update on patchpilot_runs for each row
			when (new.integration_id = '` + g.fleet.String() + `') execute function ` + fn + `()`)
		exec(`create trigger ` + hostRuns + ` before update on patchpilot_host_runs for each row
			when (new.host_id = '` + self.ID.String() + `') execute function ` + fn + `()`)
		time.AfterFunc(300*time.Millisecond, restore)
	}

	run := g.run(self)
	if run.Status != "success" {
		t.Fatalf("%s %q", run.Status, run.Summary)
	}
	hr := g.hostRun(run, self)
	if hr.Status != "success" || hr.HealthState != healthPassed {
		t.Fatalf("%+v", hr)
	}
	if !strings.Contains(hr.Log, "Reading package lists") {
		t.Fatalf("output from the outage was lost: %q", hr.Log)
	}
}

// failed runs a health-failing patch of a guest and returns the host run.
func (g *rig) failed(name string, vmid int) (*store.PatchpilotHost, *store.PatchpilotRun, *store.PatchpilotHostRun) {
	g.t.Helper()
	h := g.host(name, "qemu", vmid)
	g.fakes[name].unitsPatched = []string{"nginx.service"}
	run := g.run(h)
	hr := g.hostRun(run, h)
	if !hr.Decidable() {
		g.t.Fatalf("expected a decidable failure: %+v", hr)
	}
	return h, run, hr
}

// rollback starts one and returns its result.
func (g *rig) rollback(hr *store.PatchpilotHostRun, h *store.PatchpilotHost) RollbackResult {
	g.t.Helper()
	done := make(chan RollbackResult, 1)
	by := g.user()
	if err := g.r.StartRollback(context.Background(), hr, h, by, func(res RollbackResult) { done <- res }); err != nil {
		g.t.Fatalf("start rollback: %v", err)
	}
	select {
	case res := <-done:
		return res
	case <-time.After(20 * time.Second):
		g.t.Fatal("rollback did not finish")
	}
	return RollbackResult{}
}

// user makes a throwaway account to be the one who decided.
func (g *rig) user() uuid.UUID {
	g.t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	err := g.st.Pool().QueryRow(ctx, `insert into users (username, password_hash) values ($1, 'x') returning id`,
		"pp-test-"+uuid.NewString()).Scan(&id)
	if err != nil {
		g.t.Fatalf("user: %v", err)
	}
	g.t.Cleanup(func() { _, _ = g.st.Pool().Exec(context.Background(), `delete from users where id = $1`, id) })
	return id
}

func TestUnresolvedFailureHoldsBackLaterRuns(t *testing.T) {
	g := newRig(t)
	h, _, _ := g.failed("web", 101)
	sc := g.schedule(true, h)
	_, err := g.r.StartRun(context.Background(), g.fleet, "scheduled", &sc.ID, ids(h), false)
	var pre ErrPreflight
	if !errors.As(err, &pre) || !strings.Contains(pre.Reason, "web has a failed health check") {
		t.Fatalf("got %v", err)
	}
}

// A failure with no snapshot offers no button, so it cannot be allowed to
// block: nobody could ever clear it.
func TestFailureWithoutSnapshotDoesNotBlock(t *testing.T) {
	g := newRig(t)
	h := g.host("pi", "", 0)
	g.fakes["pi"].unitsPatched = []string{"nginx.service"}
	hr := g.hostRun(g.run(h), h)
	if hr.HealthState != healthFailed || hr.Decidable() {
		t.Fatalf("%+v", hr)
	}
	g.fakes["pi"].set(func(f *fakeHost) { f.units, f.unitsPatched = nil, nil })
	if run := g.run(h); run.Status != "success" {
		t.Fatalf("%s %q", run.Status, run.Summary)
	}
}

func TestRollbackRestoresStartsAndResolves(t *testing.T) {
	g := newRig(t)
	h, run, hr := g.failed("web", 101)
	f := g.fakes["web"]
	f.set(func(f *fakeHost) { f.units, f.unitsPatched = nil, nil }) // the restored guest is clean

	res := g.rollback(hr, h)
	if !res.OK {
		t.Fatalf("result: %+v", res)
	}
	if got := g.sim.GuestPower(101); got != "running" {
		t.Fatalf("power: %s", got)
	}
	got := g.hostRun(run, h)
	if got.RollbackState != rollbackDone || got.HealthState != healthPassed || got.ResolvedAt == nil || got.ResolvedBy == nil {
		t.Fatalf("%+v", got)
	}
	host, _ := g.st.GetPatchpilotHost(context.Background(), h.ID)
	if host.LastRunStatus != "rolled_back" {
		t.Fatalf("host status: %q", host.LastRunStatus)
	}
	if !slices.Contains(g.sim.SnapshotNames(101), snapshotName) {
		t.Fatal("pre_patch stays until the next good run replaces it")
	}
	if run := g.run(h); run.Status != "success" {
		t.Fatalf("resolved host patches again: %s %q", run.Status, run.Summary)
	}
}

// The health check after a rollback compares with the run's own baseline.
func TestRollbackHealthUsesTheStoredBaseline(t *testing.T) {
	g := newRig(t)
	h := g.host("web", "qemu", 101)
	g.fakes["web"].units = []string{"old.service"}
	g.fakes["web"].unitsPatched = []string{"old.service", "nginx.service"}
	run := g.run(h)
	hr := g.hostRun(run, h)
	g.fakes["web"].set(func(f *fakeHost) { f.units = []string{"old.service"} })
	if res := g.rollback(hr, h); !res.OK {
		t.Fatalf("%+v", res)
	}
}

func TestRollbackOfAnHAGuestSurvivesTheRace(t *testing.T) {
	g := newRig(t)
	h, _, hr := g.failed("web", 101)
	g.sim.SetHAManaged(101, true)
	g.r.timing.startRetry = time.Hour // HA alone brings it back after our one try
	g.fakes["web"].set(func(f *fakeHost) { f.units = nil })
	if res := g.rollback(hr, h); !res.OK {
		t.Fatalf("%+v", res)
	}
	if got := g.sim.GuestPower(101); got != "running" {
		t.Fatalf("power: %s", got)
	}
}

func TestRollbackThatLeavesTheHostUnhealthyStaysOpen(t *testing.T) {
	g := newRig(t)
	h, run, hr := g.failed("web", 101)
	res := g.rollback(hr, h) // the fake still reports nginx failed
	if res.OK {
		t.Fatalf("%+v", res)
	}
	got := g.hostRun(run, h)
	if got.RollbackState != rollbackDone || got.HealthState != healthFailed || got.ResolvedAt != nil || !got.Decidable() {
		t.Fatalf("%+v", got)
	}
}

func TestRollbackTaskFailureCanBeRetried(t *testing.T) {
	g := newRig(t)
	h, run, hr := g.failed("web", 101)
	g.sim.FailNextTask("qmrollback", "VM is locked (snapshot)")
	if res := g.rollback(hr, h); res.OK || !strings.Contains(res.Detail, "locked") {
		t.Fatalf("%+v", res)
	}
	got := g.hostRun(run, h)
	if got.RollbackState != rollbackFailed || !got.Decidable() || got.HealthDetail == "" {
		t.Fatalf("%+v", got)
	}
	g.fakes["web"].set(func(f *fakeHost) { f.units = nil })
	if res := g.rollback(got, h); !res.OK {
		t.Fatalf("%+v", res)
	}
}

func TestRollbackRefusals(t *testing.T) {
	ctx := context.Background()
	refused := func(t *testing.T, g *rig, hr *store.PatchpilotHostRun, h *store.PatchpilotHost, want string) {
		t.Helper()
		err := g.r.StartRollback(ctx, hr, h, uuid.New(), nil)
		if !errors.As(err, &ErrRollbackRefused{}) || !strings.Contains(err.Error(), want) {
			t.Fatalf("want a refusal with %q, got %v", want, err)
		}
	}

	t.Run("no snapshot", func(t *testing.T) {
		g := newRig(t)
		h := g.host("pi", "", 0)
		g.fakes["pi"].unitsPatched = []string{"nginx.service"}
		refused(t, g, g.hostRun(g.run(h), h), h, "no failed run")
	})
	t.Run("snapshot off", func(t *testing.T) {
		g := newRig(t)
		h := g.host("nosnap", "qemu", 101)
		g.fakes["nosnap"].unitsPatched = []string{"nginx.service"}
		refused(t, g, g.hostRun(g.run(h), h), h, "no failed run")
	})
	t.Run("successful run", func(t *testing.T) {
		g := newRig(t)
		h := g.host("web", "qemu", 101)
		refused(t, g, g.hostRun(g.run(h), h), h, "no failed run")
	})
	t.Run("snapshot removed by hand", func(t *testing.T) {
		g := newRig(t)
		h, _, hr := g.failed("web", 101)
		ref, err := g.r.locateGuest(ctx, h)
		if err != nil {
			t.Fatal(err)
		}
		upid, err := g.client.DeleteSnapshot(ctx, ref.node, ref.kind, ref.vmid, snapshotName)
		if err != nil {
			t.Fatal(err)
		}
		if err := g.r.waitTask(ctx, ref, upid); err != nil {
			t.Fatal(err)
		}
		refused(t, g, hr, h, "no longer exists")
	})
	t.Run("snapshot is not this run's", func(t *testing.T) {
		g := newRig(t)
		h, _, hr := g.failed("web", 101)
		earlier := hr.SnapshotAt.Add(-time.Hour)
		hr.SnapshotAt = &earlier
		refused(t, g, hr, h, "not the one")
	})
	t.Run("replaced by a later run", func(t *testing.T) {
		g := newRig(t)
		h, _, hr := g.failed("web", 101)
		if _, err := g.st.ResolvePatchpilotHostRun(ctx, hr.ID, g.user()); err != nil {
			t.Fatal(err)
		}
		g.fakes["web"].set(func(f *fakeHost) { f.units, f.unitsPatched = nil, nil })
		time.Sleep(1100 * time.Millisecond) // snapshot times have one-second steps
		g.run(h)
		stale := *hr // what a page left open still believes
		refused(t, g, &stale, h, "later run")
	})
	t.Run("two clicks", func(t *testing.T) {
		g := newRig(t)
		h, _, hr := g.failed("web", 101)
		if _, err := g.st.ClaimPatchpilotRollback(ctx, hr.ID); err != nil {
			t.Fatal(err)
		}
		refused(t, g, hr, h, "already rolling back")
	})
}

func TestKeepCurrentStateResolvesAndReleasesTheHost(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	h, run, hr := g.failed("web", 101)

	got, err := g.st.ResolvePatchpilotHostRun(ctx, hr.ID, g.user())
	if err != nil {
		t.Fatal(err)
	}
	if got.ResolvedAt == nil || got.ResolvedBy == nil || got.Decidable() {
		t.Fatalf("%+v", got)
	}
	if _, err := g.st.ResolvePatchpilotHostRun(ctx, hr.ID, g.user()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a resolved failure cannot be resolved twice: %v", err)
	}
	if got := g.sim.GuestPower(101); got != "running" {
		t.Fatalf("keep must leave the guest alone: %s", got)
	}
	if err := g.r.StartRollback(ctx, g.hostRun(run, h), h, uuid.New(), nil); !errors.As(err, &ErrRollbackRefused{}) {
		t.Fatalf("a kept host cannot roll back: %v", err)
	}
	g.fakes["web"].set(func(f *fakeHost) { f.units, f.unitsPatched = nil, nil })
	if run := g.run(h); run.Status != "success" {
		t.Fatalf("%s %q", run.Status, run.Summary)
	}
}

func TestRestartLeavesCutOffWorkDecidable(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	h := g.host("web", "qemu", 101)
	run, err := g.st.CreatePatchpilotRun(ctx, store.PatchpilotRun{IntegrationID: g.fleet, Trigger: "manual", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	hr, err := g.st.CreatePatchpilotHostRun(ctx, store.PatchpilotHostRun{RunID: run.ID, HostID: &h.ID, HostName: h.Name})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := g.st.StartPatchpilotHostRun(ctx, hr.ID); err != nil {
		t.Fatal(err)
	}
	if err := g.st.SetPatchpilotHostRunSnapshot(ctx, hr.ID, snapshotName, snapshotCreated, &now); err != nil {
		t.Fatal(err)
	}
	if err := g.st.RecoverPatchpilotRuns(ctx); err != nil {
		t.Fatal(err)
	}
	got := g.hostRun(run, h)
	if got.Status != "failed" || !got.Decidable() || !strings.Contains(got.HealthDetail, "restart") {
		t.Fatalf("%+v", got)
	}
}
