package patchpilot

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/netguard"
	"github.com/TheOriUHD/homehub/internal/pve"
	"github.com/TheOriUHD/homehub/internal/store"
)

// snapshotName is the only snapshot PatchPilot ever creates, deletes or rolls
// back to. Everything an operator took by hand stays out of its reach.
const snapshotName = "pre_patch"

const proxmoxType = "proxmox"

// Host-run states, as stored and as the UI reads them.
const (
	snapshotCreating = "creating"
	snapshotCreated  = "created"
	snapshotFailed   = "failed"

	healthPassed = "passed"
	healthFailed = "failed"

	rollbackRunning = "running"
	rollbackDone    = "done"
	rollbackFailed  = "failed"
)

// safetyTiming holds the waits of the run flow, as fields so tests need not
// sit through them.
type safetyTiming struct {
	healthAttempts int
	healthGap      time.Duration // between health attempts
	healthProbe    time.Duration // one SSH, HTTP or port probe
	rebootWait     time.Duration // reboot until SSH answers with a new boot ID
	rebootPoll     time.Duration
	taskWait       time.Duration // one Proxmox task
	guestWait      time.Duration // rollback until the guest runs again
	guestPoll      time.Duration
	startRetry     time.Duration // between start requests while a guest stays down
	dbRetryFor     time.Duration // how long a write keeps trying
	dbRetryFirst   time.Duration
	dbRetryMax     time.Duration
}

var defaultTiming = safetyTiming{
	healthAttempts: 3,
	healthGap:      30 * time.Second,
	healthProbe:    15 * time.Second,
	rebootWait:     20 * time.Minute, // a node may first drain HA guests (up to 7 min), then POST
	rebootPoll:     5 * time.Second,
	taskWait:       10 * time.Minute,
	guestWait:      5 * time.Minute,
	guestPoll:      3 * time.Second,
	startRetry:     30 * time.Second,
	dbRetryFor:     15 * time.Minute,
	dbRetryFirst:   time.Second,
	dbRetryMax:     15 * time.Second,
}

// ErrPreflight is a run that was not started because a check before it said no.
type ErrPreflight struct{ Reason string }

func (e ErrPreflight) Error() string { return e.Reason }

// ErrRollbackRefused is a rollback that cannot go ahead, for a reason the
// operator can read.
type ErrRollbackRefused struct{ Reason string }

func (e ErrRollbackRefused) Error() string { return e.Reason }

// hostConn is what the run flow needs of an SSH session.
type hostConn interface {
	Run(ctx context.Context, command string) (string, int, error)
	RunScript(ctx context.Context, script string) (string, int, error)
	Stream(ctx context.Context, command string, onChunk func(string)) (int, error)
	Close()
}

// ---- durable writes ---------------------------------------------------------

// save runs a bookkeeping write until it lands. Patching the host HomeHub runs
// on can restart local PostgreSQL mid-run, and the run must still end up on
// record, so a failed write waits and tries again rather than vanishing.
func (r *Registry) save(what string, write func(ctx context.Context) error) {
	deadline := time.Now().Add(r.timing.dbRetryFor)
	delay := r.timing.dbRetryFirst
	for attempt := 1; ; attempt++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := write(ctx)
		cancel()
		if err == nil {
			if attempt > 1 {
				r.logger.Info("patchpilot write recovered", "write", what, "attempts", attempt)
			}
			return
		}
		if time.Now().After(deadline) {
			r.logger.Error("patchpilot write abandoned", "write", what, "error", err)
			return
		}
		if attempt == 1 {
			r.logger.Warn("patchpilot write failed, retrying", "write", what, "error", err)
		}
		time.Sleep(delay)
		delay = min(delay*2, r.timing.dbRetryMax)
	}
}

// writeLog appends a log chunk. A chunk the database will not take now stays
// in memory and goes out in front of the next one.
func (r *Registry) writeLog(hostRunID uuid.UUID, chunk string) {
	r.logMu.Lock()
	defer r.logMu.Unlock()
	text := r.unsavedLog[hostRunID] + chunk
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.store.AppendPatchpilotHostRunLog(ctx, hostRunID, text); err != nil {
		r.unsavedLog[hostRunID] = text
		return
	}
	delete(r.unsavedLog, hostRunID)
}

// flushLog saves what writeLog is still holding for a host run.
func (r *Registry) flushLog(hostRunID uuid.UUID) {
	r.save("host run log", func(ctx context.Context) error {
		r.logMu.Lock()
		defer r.logMu.Unlock()
		text := r.unsavedLog[hostRunID]
		if text == "" {
			return nil
		}
		if err := r.store.AppendPatchpilotHostRunLog(ctx, hostRunID, text); err != nil {
			return err
		}
		delete(r.unsavedLog, hostRunID)
		return nil
	})
}

// ---- pre-flight -------------------------------------------------------------

// preflight returns why a run must not start, or "" when it may. Anything that
// cannot be checked counts as a no: this guards an unattended upgrade, and the
// next cron time is a cheap second chance.
func (r *Registry) preflight(ctx context.Context, hosts []store.PatchpilotHost) string {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()

	ids := make([]uuid.UUID, 0, len(hosts))
	for _, h := range hosts {
		ids = append(ids, h.ID)
	}
	waiting, err := r.store.UnresolvedPatchpilotHostRuns(ctx, ids)
	if err != nil {
		return "Could not check for unresolved health checks: " + err.Error()
	}
	if len(waiting) > 0 {
		return waiting[0].HostName + " has a failed health check waiting for a decision"
	}
	titles, err := r.openCritical(ctx, TypeID)
	if err != nil {
		return "Could not check open signals: " + err.Error()
	}
	if len(titles) > 0 {
		return "A critical signal is open: " + titles[0]
	}
	return r.clusterBlock(ctx, hosts)
}

// clusterBlock runs the Proxmox checks for these hosts, the part of pre-flight
// that repeats before each host because a backup can start mid-run.
func (r *Registry) clusterBlock(ctx context.Context, hosts []store.PatchpilotHost) string {
	ids, err := r.clustersOf(ctx, hosts)
	if err != nil {
		return "Could not check Proxmox: " + err.Error()
	}
	for _, id := range ids {
		client, err := r.pveClient(id)
		if err != nil {
			return "Could not check Proxmox: " + err.Error()
		}
		reason, err := clusterProblem(ctx, client)
		if err != nil {
			return "Could not check Proxmox: " + err.Error()
		}
		if reason != "" {
			return reason
		}
	}
	return ""
}

// clustersOf picks the clusters whose state matters to these hosts: the ones
// they are linked into, and every Proxmox integration if one of them is a
// Proxmox node, which is linked to nothing. A Pi is not held back by a backup
// on a cluster it has nothing to do with.
func (r *Registry) clustersOf(ctx context.Context, hosts []store.PatchpilotHost) ([]uuid.UUID, error) {
	var ids []uuid.UUID
	nodes := false
	for _, h := range hosts {
		if h.PVELinked() {
			if !slices.Contains(ids, *h.PVEIntegrationID) {
				ids = append(ids, *h.PVEIntegrationID)
			}
		} else if h.IsProxmox {
			nodes = true
		}
	}
	if !nodes {
		return ids, nil
	}
	all, err := r.store.ListIntegrations(ctx)
	if err != nil {
		return nil, err
	}
	for _, in := range all {
		if in.Type == proxmoxType && in.Enabled && !slices.Contains(ids, in.ID) {
			ids = append(ids, in.ID)
		}
	}
	return ids, nil
}

func (r *Registry) pveClient(integrationID uuid.UUID) (*pve.Client, error) {
	if r.PVE == nil {
		return nil, errors.New("Proxmox is not available")
	}
	return r.PVE(integrationID)
}

// clusterProblem returns why this cluster should not be patched now, or "".
func clusterProblem(ctx context.Context, c *pve.Client) (string, error) {
	status, err := c.ClusterStatus(ctx)
	if err != nil {
		return "", err
	}
	// A standalone node has no cluster row, and so no quorum to lose.
	var nodes []string
	for _, e := range status {
		switch {
		case e.Type == "cluster" && !bool(e.Quorate):
			return "The Proxmox cluster is not quorate", nil
		case e.Type == "node" && bool(e.Online):
			nodes = append(nodes, e.Name)
		case e.Type == "node":
			// Two nodes and a QDevice stay quorate with one node down, and
			// then the next reboot loses quorum. Patch a whole cluster only.
			return fmt.Sprintf("Proxmox node %s is offline", e.Name), nil
		}
	}
	tasks, err := c.ClusterTasks(ctx)
	if err != nil {
		return "", err
	}
	for _, t := range tasks {
		if t.Type == "vzdump" && t.Running() {
			return "A backup is running in the Proxmox cluster", nil
		}
	}
	for _, node := range nodes {
		jobs, err := c.NodeReplication(ctx, node)
		if err != nil {
			return "", err
		}
		for _, j := range jobs {
			if j.FailCount > 0 {
				return fmt.Sprintf("Replication job %s on %s has failed %d times", j.ID, node, j.FailCount), nil
			}
		}
	}
	return "", nil
}

// ---- snapshots --------------------------------------------------------------

// guestRef is a linked guest with its node as of now.
type guestRef struct {
	client *pve.Client
	node   string
	kind   string
	vmid   int
}

// locateGuest finds the node a linked guest is on right now. It asks the
// cluster every time rather than using proxmox.Conn's cache: HA moves guests,
// a stale node sends a snapshot to the wrong place.
func (r *Registry) locateGuest(ctx context.Context, h *store.PatchpilotHost) (*guestRef, error) {
	client, err := r.pveClient(*h.PVEIntegrationID)
	if err != nil {
		return nil, err
	}
	rows, err := client.ClusterResources(ctx)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row.Type == *h.PVEKind && int(row.VMID) == *h.PVEVMID {
			return &guestRef{client: client, node: row.Node, kind: *h.PVEKind, vmid: *h.PVEVMID}, nil
		}
	}
	return nil, fmt.Errorf("guest %d is not in the Proxmox cluster", *h.PVEVMID)
}

func (g *guestRef) findSnapshot(ctx context.Context) (*pve.Snapshot, error) {
	snaps, err := g.client.ListSnapshots(ctx, g.node, g.kind, g.vmid)
	if err != nil {
		return nil, err
	}
	for i := range snaps {
		if snaps[i].Name == snapshotName {
			return &snaps[i], nil
		}
	}
	return nil, nil
}

// waitTask waits for a Proxmox task and turns a failed one into an error. A
// task can end "WARNINGS: n", which still did its job.
func (r *Registry) waitTask(ctx context.Context, g *guestRef, upid string) error {
	st, err := g.client.WaitTask(ctx, g.node, upid, r.timing.taskWait)
	if err != nil {
		return err
	}
	if !st.OK() && !strings.HasPrefix(st.ExitStatus, "WARNINGS") {
		return errors.New(st.ExitStatus)
	}
	return nil
}

// takeSnapshot replaces the guest's pre_patch snapshot and returns the time
// Proxmox gives the new one. RAM state stays out: it costs minutes and disk,
// and a rollback that boots clean is what is wanted anyway.
func (r *Registry) takeSnapshot(ctx context.Context, h *store.PatchpilotHost, runID uuid.UUID) (time.Time, error) {
	g, err := r.locateGuest(ctx, h)
	if err != nil {
		return time.Time{}, err
	}
	old, err := g.findSnapshot(ctx)
	if err != nil {
		return time.Time{}, err
	}
	if old != nil {
		upid, err := g.client.DeleteSnapshot(ctx, g.node, g.kind, g.vmid, snapshotName)
		if err != nil {
			return time.Time{}, err
		}
		if err := r.waitTask(ctx, g, upid); err != nil {
			return time.Time{}, fmt.Errorf("deleting the old snapshot: %w", err)
		}
	}
	upid, err := g.client.CreateSnapshot(ctx, g.node, g.kind, g.vmid, snapshotName, "HomeHub PatchPilot, run "+runID.String(), false)
	if err != nil {
		return time.Time{}, err
	}
	if err := r.waitTask(ctx, g, upid); err != nil {
		return time.Time{}, err
	}
	snap, err := g.findSnapshot(ctx)
	if err != nil {
		return time.Time{}, err
	}
	if snap == nil {
		return time.Time{}, errors.New("the snapshot is missing after the task finished")
	}
	return time.Unix(int64(snap.SnapTime), 0), nil
}

// ---- baseline and reboot ----------------------------------------------------

// Run under /bin/sh by RunScript, because hosts have turned up with non-POSIX
// login shells and with PATHs that leave out /usr/bin. A host without systemd
// has no units to fail, which is a clean answer and not an error.
const (
	bootIDScript      = `cat /proc/sys/kernel/random/boot_id`
	failedUnitsScript = `PATH=/usr/sbin:/usr/bin:/sbin:/bin; export PATH
command -v systemctl >/dev/null 2>&1 || exit 0
systemctl list-units --state=failed --all --plain --no-legend --no-pager 2>/dev/null
exit 0`
)

func readBootID(ctx context.Context, conn hostConn) (string, error) {
	out, _, err := conn.RunScript(ctx, bootIDScript)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(out)
	if id == "" {
		return "", errors.New("the host did not report a boot ID")
	}
	return id, nil
}

func readFailedUnits(ctx context.Context, conn hostConn) ([]string, error) {
	out, _, err := conn.RunScript(ctx, failedUnitsScript)
	if err != nil {
		return nil, err
	}
	return parseFailedUnits(out), nil
}

// parseFailedUnits takes the unit name off each line. Some systemd versions
// mark rows with a bullet even under --plain.
func parseFailedUnits(out string) []string {
	units := []string{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(strings.TrimLeft(strings.TrimSpace(line), "●× "))
		if len(fields) > 0 && strings.Contains(fields[0], ".") {
			units = append(units, fields[0])
		}
	}
	slices.Sort(units)
	return slices.Compact(units)
}

// newFailedUnits returns the units in now that the baseline did not have.
func newFailedUnits(baseline, now []string) []string {
	var fresh []string
	for _, u := range now {
		if !slices.Contains(baseline, u) {
			fresh = append(fresh, u)
		}
	}
	return fresh
}

// probeContext bounds one SSH or HTTP probe.
func (r *Registry) probeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, r.timing.healthProbe)
}

// waitForReboot waits until SSH answers with a boot ID other than the old one.
// SSH alone proves nothing: the host stays reachable for a while after the
// reboot command, and a host that never went down would look fine.
func (r *Registry) waitForReboot(ctx context.Context, h *store.PatchpilotHost, oldBootID string) error {
	ctx, cancel := context.WithTimeout(ctx, r.timing.rebootWait)
	defer cancel()
	return r.pollSSH(ctx, h, func(pctx context.Context, conn hostConn) bool {
		id, err := readBootID(pctx, conn)
		return err == nil && id != oldBootID
	})
}

// pollSSH logs in on every poll until ready says yes or ctx ends.
func (r *Registry) pollSSH(ctx context.Context, h *store.PatchpilotHost, ready func(context.Context, hostConn) bool) error {
	for {
		pctx, cancel := r.probeContext(ctx)
		conn, err := r.dial(pctx, h)
		if err == nil {
			ok := ready(pctx, conn)
			conn.Close()
			if ok {
				cancel()
				return nil
			}
		}
		cancel()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.timing.rebootPoll):
		}
	}
}

// ---- health -----------------------------------------------------------------

// checkHealth runs every check once and returns what failed.
func (r *Registry) checkHealth(ctx context.Context, h *store.PatchpilotHost, baseline []string) []string {
	var problems []string
	pctx, cancel := r.probeContext(ctx)
	defer cancel()
	if conn, err := r.dial(pctx, h); err != nil {
		problems = append(problems, "SSH login failed: "+err.Error())
	} else {
		units, err := readFailedUnits(pctx, conn)
		conn.Close()
		switch fresh := newFailedUnits(baseline, units); {
		case err != nil:
			problems = append(problems, "Could not list failed units: "+err.Error())
		case len(fresh) > 0:
			problems = append(problems, "New failed units: "+strings.Join(fresh, ", "))
		}
	}
	if h.HealthURL != "" {
		if problem := checkHealthURL(ctx, r.healthClient, h.HealthURL); problem != "" {
			problems = append(problems, problem)
		}
	}
	if h.HealthPort != 0 {
		host, _ := r.Endpoint(ctx, h)
		if problem := r.checkHealthPort(ctx, host, h.HealthPort); problem != "" {
			problems = append(problems, problem)
		}
	}
	return problems
}

// runHealthCheck gives a host its attempts and returns "" on a pass, else what
// the last attempt found. A service coming back from an upgrade can need a
// moment, so one bad answer is not a verdict.
func (r *Registry) runHealthCheck(ctx context.Context, h *store.PatchpilotHost, baseline []string, log func(string)) string {
	var problems []string
	for attempt := 1; attempt <= r.timing.healthAttempts; attempt++ {
		if attempt > 1 {
			select {
			case <-ctx.Done():
				return strings.Join(problems, "; ")
			case <-time.After(r.timing.healthGap):
			}
		}
		problems = r.checkHealth(ctx, h, baseline)
		if len(problems) == 0 {
			log(fmt.Sprintf("[patchpilot] health check passed on attempt %d\n", attempt))
			return ""
		}
		log(fmt.Sprintf("[patchpilot] health check attempt %d of %d: %s\n", attempt, r.timing.healthAttempts, strings.Join(problems, "; ")))
	}
	return strings.Join(problems, "; ")
}

// newHealthClient builds the client for health URLs. It does not follow
// redirects, since the first answer is what is being judged and a site behind
// sign-in redirects, and it takes any certificate, since an expired one on a
// LAN service says nothing about whether the patch broke it. The dialer stays
// on the same outbound guard as every other user-supplied URL.
func newHealthClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext:     netguard.Dialer(timeout).DialContext,
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // see above
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// checkHealthURL passes on anything below 500. 401 and 403 count, because some
// sites sit behind sign-in, and they still prove the service answers.
func checkHealthURL(ctx context.Context, client *http.Client, url string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "Health URL is not valid: " + err.Error()
	}
	resp, err := client.Do(req)
	if err != nil {
		return url + " did not answer: " + err.Error()
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 500 {
		return fmt.Sprintf("%s answered %d", url, resp.StatusCode)
	}
	return ""
}

func (r *Registry) checkHealthPort(ctx context.Context, host string, port int) string {
	pctx, cancel := r.probeContext(ctx)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(pctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return fmt.Sprintf("Port %d did not accept a connection: %s", port, err.Error())
	}
	_ = conn.Close()
	return ""
}

// ---- rollback ---------------------------------------------------------------

// RollbackResult is how a rollback ended, for the caller's audit record.
type RollbackResult struct {
	OK     bool   // restored, and the health check passed
	Detail string // what happened, in a sentence
}

// StartRollback restores a host to its pre_patch snapshot in the background
// and reports through done. It only ever runs on an operator's request: a
// rollback loses whatever was written since the snapshot, so that call is the
// owner's and nothing here makes it for them.
func (r *Registry) StartRollback(ctx context.Context, hr *store.PatchpilotHostRun, h *store.PatchpilotHost, by uuid.UUID, done func(RollbackResult)) error {
	if !h.PVELinked() || !hr.Decidable() {
		return ErrRollbackRefused{"This host has no failed run with a snapshot to roll back to"}
	}
	// Only the newest snapshot run can be restored: pre_patch is one name, and
	// the time in the confirmation has to be the time the guest ends up at.
	latest, err := r.store.LatestSnapshotHostRun(ctx, h.ID)
	if err != nil {
		return err
	}
	if latest.ID != hr.ID {
		return ErrRollbackRefused{"A later run replaced this snapshot"}
	}
	g, err := r.locateGuest(ctx, h)
	if err != nil {
		return ErrRollbackRefused{"Could not reach the guest: " + err.Error()}
	}
	snap, err := g.findSnapshot(ctx)
	if err != nil {
		return ErrRollbackRefused{"Could not read the guest's snapshots: " + err.Error()}
	}
	if snap == nil {
		return ErrRollbackRefused{"The pre_patch snapshot no longer exists on this guest"}
	}
	if hr.SnapshotAt != nil && int64(snap.SnapTime) != hr.SnapshotAt.Unix() {
		return ErrRollbackRefused{"The pre_patch snapshot on this guest is not the one this run took"}
	}
	claimed, err := r.store.ClaimPatchpilotRollback(ctx, hr.ID)
	if errors.Is(err, store.ErrNotFound) {
		return ErrRollbackRefused{"This host is already rolling back, or the failure was resolved"}
	}
	if err != nil {
		return err
	}
	r.publishRollback(hr, h, rollbackRunning)
	go func() {
		res := r.executeRollback(claimed, h, by)
		if done != nil {
			done(res)
		}
	}()
	return nil
}

func (r *Registry) publishRollback(hr *store.PatchpilotHostRun, h *store.PatchpilotHost, state string) {
	r.publish(h.IntegrationID, "run.event", map[string]any{
		"runId": hr.RunID, "hostRunId": hr.ID, "hostId": h.ID, "hostName": h.Name, "rollbackState": state,
	})
}

func (r *Registry) executeRollback(hr *store.PatchpilotHostRun, h *store.PatchpilotHost, by uuid.UUID) RollbackResult {
	ctx, cancel := context.WithTimeout(context.Background(), 2*r.timing.taskWait+r.timing.guestWait+r.timing.rebootWait)
	defer cancel()
	log := func(text string) {
		r.writeLog(hr.ID, text)
		r.publish(h.IntegrationID, "log.line", map[string]any{
			"runId": hr.RunID, "hostRunId": hr.ID, "hostId": h.ID, "line": text,
		})
	}
	finish := func(state, detail, healthState, healthDetail string, resolvedBy *uuid.UUID, ok bool) RollbackResult {
		log("[patchpilot] " + detail + "\n")
		r.flushLog(hr.ID)
		r.save("rollback result", func(ctx context.Context) error {
			return r.store.FinishPatchpilotRollback(ctx, hr.ID, state, detail, healthState, healthDetail, resolvedBy)
		})
		r.publishRollback(hr, h, state)
		return RollbackResult{OK: ok, Detail: detail}
	}
	failed := func(detail string) RollbackResult {
		return finish(rollbackFailed, detail, healthFailed, hr.HealthDetail, nil, false)
	}

	log("\n[patchpilot] rolling back to " + snapshotName + "\n")
	g, err := r.locateGuest(ctx, h)
	if err != nil {
		return failed("Could not reach the guest: " + err.Error())
	}
	upid, err := g.client.RollbackSnapshot(ctx, g.node, g.kind, g.vmid, snapshotName)
	if err != nil {
		return failed("Proxmox refused the rollback: " + err.Error())
	}
	if err := r.waitTask(ctx, g, upid); err != nil {
		return failed("The rollback failed: " + err.Error())
	}

	log("[patchpilot] restored, starting the guest\n")
	if err := r.ensureGuestRunning(ctx, h, log); err != nil {
		return failed("The guest did not start after the rollback: " + err.Error())
	}
	sshCtx, sshCancel := context.WithTimeout(ctx, r.timing.rebootWait)
	defer sshCancel()
	if err := r.pollSSH(sshCtx, h, func(context.Context, hostConn) bool { return true }); err != nil {
		return finish(rollbackDone, "Restored, but SSH did not come back", healthFailed, "SSH did not come back after the rollback", nil, false)
	}
	if problems := r.runHealthCheck(ctx, h, hr.BaselineUnits, log); problems != "" {
		return finish(rollbackDone, "Restored, but the health check still fails", healthFailed, problems, nil, false)
	}
	r.save("host status", func(ctx context.Context) error {
		return r.store.SetPatchpilotHostRunStatus(ctx, h.ID, "rolled_back", time.Now())
	})
	r.save("host reboot flag", func(ctx context.Context) error {
		return r.store.ClearPatchpilotHostReboot(ctx, h.ID)
	})
	return finish(rollbackDone, "Restored, and the health check passed", healthPassed, "Passed after the rollback", &by, true)
}

// ensureGuestRunning waits for the guest to be up after a rollback, which
// leaves it stopped because the snapshot has no RAM state. On an HA-managed
// guest HA starts it too, so a start that fails is not a verdict: the question
// is only whether the guest ends up running, wherever HA put it.
func (r *Registry) ensureGuestRunning(ctx context.Context, h *store.PatchpilotHost, log func(string)) error {
	ctx, cancel := context.WithTimeout(ctx, r.timing.guestWait)
	defer cancel()
	var lastStart time.Time
	var lastErr error
	for {
		g, err := r.locateGuest(ctx, h)
		if err == nil {
			var st pve.GuestStatus
			st, err = g.client.GuestStatus(ctx, g.node, g.kind, g.vmid)
			if err == nil && st.Status == "running" {
				return nil
			}
		}
		lastErr = err
		if err == nil && time.Since(lastStart) >= r.timing.startRetry {
			lastStart = time.Now()
			if _, serr := g.client.GuestAction(ctx, g.node, g.kind, g.vmid, "start"); serr != nil {
				lastErr = serr
				log("[patchpilot] start request: " + serr.Error() + "\n")
			}
		}
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return lastErr
			}
			return errors.New("it stayed stopped")
		case <-time.After(r.timing.guestPoll):
		}
	}
}
