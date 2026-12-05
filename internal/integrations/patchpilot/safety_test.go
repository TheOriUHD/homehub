package patchpilot

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/pve"
	"github.com/TheOriUHD/homehub/internal/pvesim"
	"github.com/TheOriUHD/homehub/internal/store"
)

var fastTiming = safetyTiming{
	healthAttempts: 3,
	healthGap:      2 * time.Millisecond,
	healthProbe:    2 * time.Second,
	rebootWait:     300 * time.Millisecond,
	rebootPoll:     2 * time.Millisecond,
	taskWait:       5 * time.Second,
	guestWait:      3 * time.Second,
	guestPoll:      2 * time.Millisecond,
	startRetry:     10 * time.Millisecond,
	dbRetryFor:     20 * time.Second,
	dbRetryFirst:   5 * time.Millisecond,
	dbRetryMax:     50 * time.Millisecond,
}

// fakeHost plays the machine at the far end of SSH.
type fakeHost struct {
	mu             sync.Mutex
	name           string
	bootID         string
	units          []string // failed units right now
	unitsPatched   []string // failed units once patching has run
	patchExit      int
	rebootRequired bool
	rebootChanges  bool // whether a reboot produces a new boot ID
	rebootExit     int
	sshDown        bool
	baselineErr    error
	patched        int
	rebooted       int
	onStream       func()
	journal        *[]string
}

func newFakeHost(name string, journal *[]string) *fakeHost {
	return &fakeHost{name: name, bootID: "boot-1", rebootChanges: true, journal: journal}
}

func (f *fakeHost) set(fn func(*fakeHost)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeHost) count() (patched, rebooted int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.patched, f.rebooted
}

type fakeConn struct{ h *fakeHost }

func (c fakeConn) Close() {}

func (c fakeConn) Run(_ context.Context, command string) (string, int, error) {
	h := c.h
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case strings.Contains(command, "reboot-required"):
		if h.rebootRequired {
			return "", 0, nil
		}
		return "", 1, nil
	case strings.HasSuffix(command, " reboot"):
		if h.rebootExit != 0 {
			return "not allowed", h.rebootExit, nil
		}
		h.rebooted++
		if h.rebootChanges {
			h.bootID = "boot-" + strconv.Itoa(h.rebooted+1)
		}
		return "", -1, errors.New("EOF")
	}
	return "", 0, nil
}

func (c fakeConn) RunScript(ctx context.Context, script string) (string, int, error) {
	if strings.Contains(script, "reboot-required") {
		return c.Run(ctx, script)
	}
	h := c.h
	h.mu.Lock()
	defer h.mu.Unlock()
	switch script {
	case bootIDScript:
		if h.baselineErr != nil {
			return "", -1, h.baselineErr
		}
		return h.bootID + "\n", 0, nil
	case failedUnitsScript:
		return strings.Join(h.units, " loaded failed failed x\n") + " loaded failed failed x\n", 0, nil
	}
	return "", 0, nil
}

func (c fakeConn) Stream(_ context.Context, _ string, onChunk func(string)) (int, error) {
	h := c.h
	h.mu.Lock()
	h.patched++
	if h.unitsPatched != nil {
		h.units = h.unitsPatched
	}
	if h.journal != nil {
		*h.journal = append(*h.journal, "patch:"+h.name)
	}
	hook, exit := h.onStream, h.patchExit
	h.mu.Unlock()
	if hook != nil {
		hook()
	}
	onChunk("Reading package lists...\n")
	return exit, nil
}

func dialFake(hosts map[string]*fakeHost) func(context.Context, *store.PatchpilotHost) (hostConn, error) {
	return func(_ context.Context, h *store.PatchpilotHost) (hostConn, error) {
		f := hosts[h.Name]
		if f == nil {
			return nil, errors.New("no such fake host " + h.Name)
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.sshDown {
			return nil, errors.New("connection refused")
		}
		return fakeConn{f}, nil
	}
}

func newSim(t *testing.T) (*pvesim.Server, *pve.Client) {
	t.Helper()
	sim := pvesim.New(pvesim.Options{TaskDelay: 5 * time.Millisecond, Seed: 7})
	srv := httptest.NewServer(sim.Handler())
	t.Cleanup(srv.Close)
	tokenID, secret, _ := strings.Cut(sim.Token(), "=")
	client, err := pve.New(pve.Config{BaseURL: srv.URL, TokenID: tokenID, Secret: secret, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("pve client: %v", err)
	}
	return sim, client
}

func linkedHost(name, kind string, vmid int) store.PatchpilotHost {
	id := uuid.New()
	return store.PatchpilotHost{
		ID: uuid.New(), Name: name, Hostname: "127.0.0.1", SSHPort: 22, PackageManager: MgrApt,
		PVEIntegrationID: &id, PVEKind: &kind, PVEVMID: &vmid, SnapshotEnabled: true, Enabled: true,
	}
}

func bareRegistry(t *testing.T, client *pve.Client) *Registry {
	t.Helper()
	r := NewRegistry(nil, nil, slog.New(slog.DiscardHandler))
	r.timing = fastTiming
	r.healthClient = http.DefaultClient
	r.PVE = func(uuid.UUID) (*pve.Client, error) { return client, nil }
	return r
}

func TestParseFailedUnits(t *testing.T) {
	out := "nginx.service loaded failed failed A web server\n" +
		"● php-fpm.service loaded failed failed PHP\n\n  nginx.service loaded failed failed dup\nnot-a-unit\n"
	got := parseFailedUnits(out)
	if !slices.Equal(got, []string{"nginx.service", "php-fpm.service"}) {
		t.Fatalf("units: %v", got)
	}
	if got := parseFailedUnits(""); len(got) != 0 {
		t.Fatalf("no output means no units: %v", got)
	}
}

func TestNewFailedUnitsIgnoresTheBaseline(t *testing.T) {
	got := newFailedUnits([]string{"old.service"}, []string{"old.service", "new.service"})
	if !slices.Equal(got, []string{"new.service"}) {
		t.Fatalf("got %v", got)
	}
	if got := newFailedUnits([]string{"a.service"}, nil); got != nil {
		t.Fatalf("a recovered unit is not a failure: %v", got)
	}
}

func TestHealthURLAnswersBelow500Pass(t *testing.T) {
	var status atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if int(status.Load()) == http.StatusFound {
			w.Header().Set("Location", "http://127.0.0.1:1/never-followed")
		}
		w.WriteHeader(int(status.Load()))
	}))
	defer srv.Close()
	client := newHealthClient(2 * time.Second)
	// The guarded dialer refuses loopback, which is all httptest offers.
	client.Transport = http.DefaultTransport
	for code, pass := range map[int]bool{
		200: true, 204: true, 302: true, 401: true, 403: true, 404: true,
		500: false, 502: false, 503: false,
	} {
		status.Store(int32(code))
		problem := checkHealthURL(context.Background(), client, srv.URL)
		if pass != (problem == "") {
			t.Errorf("status %d: pass=%v, problem %q", code, pass, problem)
		}
	}
	srv.Close()
	if problem := checkHealthURL(context.Background(), client, srv.URL); problem == "" {
		t.Error("a server that is gone must fail")
	}
}

func TestHealthPortMustAcceptAConnection(t *testing.T) {
	r := bareRegistry(t, nil)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if problem := r.checkHealthPort(context.Background(), "127.0.0.1", port); problem != "" {
		t.Fatalf("listening port: %q", problem)
	}
	_ = ln.Close()
	if problem := r.checkHealthPort(context.Background(), "127.0.0.1", port); problem == "" {
		t.Fatal("a closed port must fail")
	}
}

func TestHealthCheckRetriesThenGivesItsVerdict(t *testing.T) {
	r := bareRegistry(t, nil)
	f := newFakeHost("web", nil)
	f.units = []string{"known.service", "broken.service"}
	r.dial = dialFake(map[string]*fakeHost{"web": f})
	h := store.PatchpilotHost{Name: "web", Hostname: "127.0.0.1"}

	var attempts int
	log := func(line string) {
		if strings.Contains(line, "attempt") {
			attempts++
		}
	}
	problems := r.runHealthCheck(context.Background(), &h, []string{"known.service"}, log)
	if !strings.Contains(problems, "broken.service") || strings.Contains(problems, "known.service") {
		t.Fatalf("problems: %q", problems)
	}
	if attempts != 3 {
		t.Fatalf("expected 3 attempts, got %d", attempts)
	}

	// A service that takes a moment to come back gets its moment.
	r.timing.healthGap = 40 * time.Millisecond
	time.AfterFunc(20*time.Millisecond, func() { f.set(func(f *fakeHost) { f.units = nil }) })
	if problems := r.runHealthCheck(context.Background(), &h, nil, func(string) {}); problems != "" {
		t.Fatalf("should pass on a later attempt: %q", problems)
	}

	f.set(func(f *fakeHost) { f.sshDown = true })
	r.timing.healthGap = time.Millisecond
	if problems := r.runHealthCheck(context.Background(), &h, nil, func(string) {}); !strings.Contains(problems, "SSH login failed") {
		t.Fatalf("SSH down: %q", problems)
	}
}

func TestWaitForRebootNeedsANewBootID(t *testing.T) {
	r := bareRegistry(t, nil)
	f := newFakeHost("web", nil)
	r.dial = dialFake(map[string]*fakeHost{"web": f})
	h := store.PatchpilotHost{Name: "web"}

	if err := r.waitForReboot(context.Background(), &h, "boot-1"); err == nil {
		t.Fatal("a host still on the old boot ID has not rebooted")
	}
	f.set(func(f *fakeHost) { f.sshDown = true })
	time.AfterFunc(20*time.Millisecond, func() {
		f.set(func(f *fakeHost) { f.sshDown, f.bootID = false, "boot-2" })
	})
	if err := r.waitForReboot(context.Background(), &h, "boot-1"); err != nil {
		t.Fatalf("host came back: %v", err)
	}
}

func TestClusterProblems(t *testing.T) {
	sim, client := newSim(t)
	ctx := context.Background()
	check := func(want string) {
		t.Helper()
		got, err := clusterProblem(ctx, client)
		if err != nil {
			t.Fatalf("clusterProblem: %v", err)
		}
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Fatalf("want %q, got %q", want, got)
		}
	}
	check("")

	release := sim.HoldBackup("pve2", 103)
	check("backup is running")
	release()
	check("") // a finished backup stays in the task list and must not count

	sim.SetQuorate(false)
	check("not quorate")
	sim.SetQuorate(true)

	sim.SetReplicationJob("101-0", 101, "pve1", "pve2", 0, "")
	check("")
	sim.SetReplicationJob("101-0", 101, "pve1", "pve2", 2, "no space left")
	check("Replication job 101-0 on pve1 has failed 2 times")
	sim.SetReplicationJob("101-0", 101, "pve1", "pve2", 0, "")

	// The other node's job counts as well.
	sim.SetReplicationJob("103-0", 103, "pve2", "pve1", 1, "timeout")
	check("on pve2")
}

func TestSnapshotTouchesOnlyPrePatch(t *testing.T) {
	sim, client := newSim(t)
	r := bareRegistry(t, client)
	h := linkedHost("web", "qemu", 101)
	ctx := context.Background()

	first, err := r.takeSnapshot(ctx, &h, uuid.New())
	if err != nil {
		t.Fatalf("first snapshot: %v", err)
	}
	if first.IsZero() {
		t.Fatal("expected Proxmox's snapshot time")
	}
	if _, err := r.takeSnapshot(ctx, &h, uuid.New()); err != nil {
		t.Fatalf("second snapshot replaces the first: %v", err)
	}
	if got := sim.SnapshotNames(101); !slices.Equal(got, []string{"pre-upgrade", snapshotName}) {
		t.Fatalf("snapshots: %v", got)
	}
}

// The node comes from the cluster on every use, so a guest HA has moved is
// still found where it is now.
func TestSnapshotFollowsAGuestHAMoved(t *testing.T) {
	sim, client := newSim(t)
	r := bareRegistry(t, client)
	h := linkedHost("web", "lxc", 200)
	sim.MoveGuest(200, "pve2")
	if _, err := r.takeSnapshot(context.Background(), &h, uuid.New()); err != nil {
		t.Fatalf("snapshot after a move: %v", err)
	}
	if got := sim.SnapshotNames(200); !slices.Equal(got, []string{snapshotName}) {
		t.Fatalf("snapshots: %v", got)
	}
}

func TestSnapshotFailuresSurface(t *testing.T) {
	sim, client := newSim(t)
	r := bareRegistry(t, client)
	h := linkedHost("web", "qemu", 101)
	ctx := context.Background()

	sim.FailNextTask("qmsnapshot", "VM is locked (backup)")
	if _, err := r.takeSnapshot(ctx, &h, uuid.New()); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("create task failure: %v", err)
	}
	if _, err := r.takeSnapshot(ctx, &h, uuid.New()); err != nil {
		t.Fatalf("retry: %v", err)
	}
	sim.FailNextTask("qmdelsnapshot", "disk busy")
	if _, err := r.takeSnapshot(ctx, &h, uuid.New()); err == nil || !strings.Contains(err.Error(), "old snapshot") {
		t.Fatalf("delete task failure: %v", err)
	}

	missing := linkedHost("gone", "qemu", 999)
	if _, err := r.takeSnapshot(ctx, &missing, uuid.New()); err == nil {
		t.Fatal("a guest outside the cluster must fail")
	}
}

func TestEnsureGuestRunningStartsAStoppedGuest(t *testing.T) {
	sim, client := newSim(t)
	r := bareRegistry(t, client)
	h := linkedHost("tools", "lxc", 202) // seeded stopped
	if err := r.ensureGuestRunning(context.Background(), &h, func(string) {}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if got := sim.GuestPower(202); got != "running" {
		t.Fatalf("power: %s", got)
	}
}

func TestSaveRetriesUntilTheWriteLands(t *testing.T) {
	r := bareRegistry(t, nil)
	calls := 0
	r.save("test", func(context.Context) error {
		calls++
		if calls < 4 {
			return errors.New("connection refused")
		}
		return nil
	})
	if calls != 4 {
		t.Fatalf("calls: %d", calls)
	}

	r.timing.dbRetryFor = 20 * time.Millisecond
	calls = 0
	r.save("test", func(context.Context) error {
		calls++
		return errors.New("still down")
	})
	if calls < 2 {
		t.Fatalf("should have retried before giving up: %d", calls)
	}
}

func TestExecGroupPutsThisHostLast(t *testing.T) {
	if !(execGroup(store.PatchpilotHost{}) < execGroup(store.PatchpilotHost{IsProxmox: true}) &&
		execGroup(store.PatchpilotHost{IsProxmox: true}) < execGroup(store.PatchpilotHost{IsSelf: true})) {
		t.Fatal("order must be ordinary hosts, Proxmox nodes, then HomeHub's own host")
	}
	if execGroup(store.PatchpilotHost{IsSelf: true}) != execGroup(store.PatchpilotHost{IsSelf: true, IsProxmox: true}) {
		t.Fatal("HomeHub on a Proxmox node still goes last")
	}
}
