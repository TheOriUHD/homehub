package pvesim

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
)

// replicationJob is one storage replication job, reported by its source node.
type replicationJob struct {
	id        string
	guest     int
	source    string
	target    string
	failCount int
	lastError string
}

func (s *Server) getNodeReplication(w http.ResponseWriter, r *http.Request) {
	nodeName := chi.URLParam(r, "node")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nodeByName(nodeName) == nil {
		writeErr(w, http.StatusInternalServerError, "no such node '%s'", nodeName)
		return
	}
	items := []j{}
	for _, job := range s.repl {
		if job.source != nodeName {
			continue
		}
		item := j{
			"id": job.id, "guest": job.guest, "source": job.source, "target": job.target,
			"type": "local", "schedule": "*/15", "fail_count": job.failCount,
		}
		if job.lastError != "" {
			item["error"] = job.lastError
		}
		items = append(items, item)
	}
	writeData(w, items)
}

// The methods below stage cluster conditions for tests of whatever talks to
// the simulator; nothing on the HTTP surface reaches them.

// SetQuorate sets the quorum flag /cluster/status reports.
func (s *Server) SetQuorate(q bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.quorate = q
}

// SetNodeOffline makes /cluster/status report a node offline (or back).
func (s *Server) SetNodeOffline(node string, off bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.offline == nil {
		s.offline = map[string]bool{}
	}
	s.offline[node] = off
}

// SetReplicationJob adds a replication job or updates the one with this id.
func (s *Server) SetReplicationJob(id string, guest int, source, target string, failCount int, lastError string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, job := range s.repl {
		if job.id == id {
			job.failCount, job.lastError = failCount, lastError
			return
		}
	}
	s.repl = append(s.repl, &replicationJob{
		id: id, guest: guest, source: source, target: target, failCount: failCount, lastError: lastError,
	})
}

// HoldBackup starts a vzdump task that runs until the returned func is called,
// the way a real backup outlives any task delay.
func (s *Server) HoldBackup(nodeName string, vmid int) (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pstart++
	t := &task{
		node: nodeName, ttype: "vzdump", id: strconv.Itoa(vmid), pid: 4242, pstart: s.pstart,
		start: time.Now().Unix(), status: "running",
	}
	t.upid = "UPID:" + nodeName + ":00001092:" + strconv.Itoa(s.pstart) + ":vzdump:" + t.id + ":root@pam:"
	s.tasks = append([]*task{t}, s.tasks...)
	s.byUPID[t.upid] = t
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		t.status, t.exit, t.end = "stopped", "OK", time.Now().Unix()
	}
}

// FailNextTask makes the next task of this type end with the given exit
// status and leaves the state it would have changed alone.
func (s *Server) FailNextTask(ttype, exit string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failTasks[ttype] = exit
}

// SetHAManaged marks a guest as HA-managed, so it restarts by itself after a
// rollback leaves it stopped.
func (s *Server) SetHAManaged(vmid int, managed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.guests[vmid]; g != nil {
		g.ha = managed
	}
}

// MoveGuest puts a guest on another node without a task, as HA does after a
// node failure.
func (s *Server) MoveGuest(vmid int, nodeName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.guests[vmid]; g != nil {
		g.node = nodeName
	}
}

// GuestPower returns a guest's power state.
func (s *Server) GuestPower(vmid int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.guests[vmid]; g != nil {
		return g.status
	}
	return ""
}

// SnapshotNames returns a guest's snapshots, oldest first.
func (s *Server) SnapshotNames(vmid int) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	g := s.guests[vmid]
	if g == nil {
		return nil
	}
	names := make([]string, 0, len(g.snaps))
	for _, sn := range g.snaps {
		names = append(names, sn.name)
	}
	return names
}
