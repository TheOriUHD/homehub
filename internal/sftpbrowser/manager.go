// Package sftpbrowser keeps the live SFTP connections behind the Utilities file
// browser: one Session per open connection, owned by the user who opened it,
// with the file operations and background transfers that run over it.
//
// Sessions live in memory only. A manual connection's password or key is used
// to log in and then dropped, so a restart or a timeout means logging in again.
package sftpbrowser

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	// idleTTL closes a connection nobody has used for this long. Each one is a
	// logged-in session on someone's server, so it does not stay by default.
	idleTTL      = 30 * time.Minute
	maxPerUser   = 8
	keepalive    = 30 * time.Second
	keepaliveMax = 15 * time.Second
)

var (
	// ErrGone means the session does not exist, or is not this user's.
	ErrGone = errors.New("this connection has ended, connect again")
	// ErrTooMany refuses another connection for one user.
	ErrTooMany = fmt.Errorf("you have %d connections open, close one first", maxPerUser)
)

// Target says what a session is connected to, for the page and for audit.
type Target struct {
	// HostID is the registry host, nil for a manual connection.
	HostID   *uuid.UUID
	Label    string
	Host     string
	Port     int
	Username string
}

// Session is one live connection.
type Session struct {
	Target
	ID          string
	Owner       uuid.UUID
	Fingerprint string
	Home        string
	OpenedAt    time.Time

	ssh    *ssh.Client
	client *sftp.Client
	done   chan struct{}

	mu     sync.Mutex
	used   time.Time
	busy   int
	closed bool
}

func (s *Session) touch() {
	s.mu.Lock()
	s.used = time.Now()
	s.mu.Unlock()
}

// Hold marks the session busy for the length of a transfer, however quiet that
// transfer looks to the idle timer. Call the returned func when it ends.
func (s *Session) Hold() func() {
	s.mu.Lock()
	s.busy++
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		s.busy--
		s.used = time.Now()
		s.mu.Unlock()
	}
}

func (s *Session) close() {
	s.mu.Lock()
	already := s.closed
	s.closed = true
	s.mu.Unlock()
	if already {
		return
	}
	close(s.done)
	// The SSH side first: the SFTP client's Close waits for the server, and a
	// wedged server must not hang whoever is disconnecting it.
	_ = s.ssh.Close()
	_ = s.client.Close()
}

// Manager owns every open session and transfer.
type Manager struct {
	mu       sync.Mutex
	sessions map[string]*Session
	tasks    map[string]*Task
}

// NewManager returns an empty manager. Run its idle reaper with Run.
func NewManager() *Manager {
	return &Manager{sessions: map[string]*Session{}, tasks: map[string]*Task{}}
}

// Run closes idle sessions until ctx ends, then closes everything.
func (m *Manager) Run(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			m.mu.Lock()
			all := make([]*Session, 0, len(m.sessions))
			for _, s := range m.sessions {
				all = append(all, s)
			}
			m.mu.Unlock()
			for _, s := range all {
				m.drop(s)
			}
			return
		case now := <-tick.C:
			m.reap(now)
		}
	}
}

func (m *Manager) reap(now time.Time) {
	m.mu.Lock()
	var idle []*Session
	for _, s := range m.sessions {
		s.mu.Lock()
		if s.busy == 0 && now.Sub(s.used) > idleTTL {
			idle = append(idle, s)
		}
		s.mu.Unlock()
	}
	for id, t := range m.tasks {
		if t.finishedBefore(now.Add(-taskKeep)) {
			delete(m.tasks, id)
		}
	}
	m.mu.Unlock()
	for _, s := range idle {
		m.drop(s)
	}
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Open wraps an authenticated SSH client in a session. On any failure the
// client is closed, so the caller never has to.
func (m *Manager) Open(owner uuid.UUID, target Target, client *ssh.Client, fingerprint string) (*Session, error) {
	m.mu.Lock()
	count := 0
	for _, s := range m.sessions {
		if s.Owner == owner {
			count++
		}
	}
	m.mu.Unlock()
	if count >= maxPerUser {
		_ = client.Close()
		return nil, ErrTooMany
	}
	sc, err := sftp.NewClient(client, sftp.UseConcurrentWrites(true))
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("this server has no SFTP subsystem: %w", err)
	}
	home, err := sc.Getwd()
	if err != nil || home == "" {
		home = "/"
	}
	now := time.Now()
	s := &Session{
		Target: target, ID: newID(), Owner: owner, Fingerprint: fingerprint, Home: home,
		OpenedAt: now, ssh: client, client: sc, done: make(chan struct{}), used: now,
	}
	m.mu.Lock()
	m.sessions[s.ID] = s
	m.mu.Unlock()
	go m.watch(s)
	return s, nil
}

// watch pings the server, so a dead link ends the session instead of leaving
// every later call to hang. The ping runs aside because it can block on a dead
// socket with no deadline of its own.
func (m *Manager) watch(s *Session) {
	tick := time.NewTicker(keepalive)
	defer tick.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-tick.C:
			answered := make(chan error, 1)
			go func() {
				_, _, err := s.ssh.SendRequest("keepalive@openssh.com", true, nil)
				answered <- err
			}()
			select {
			case <-s.done:
				return
			case err := <-answered:
				if err != nil {
					m.drop(s)
					return
				}
			case <-time.After(keepaliveMax):
				m.drop(s)
				return
			}
		}
	}
}

// drop ends a session and every transfer running over it.
func (m *Manager) drop(s *Session) {
	m.mu.Lock()
	delete(m.sessions, s.ID)
	var running []*Task
	for _, t := range m.tasks {
		if t.uses(s.ID) {
			running = append(running, t)
		}
	}
	m.mu.Unlock()
	for _, t := range running {
		t.Cancel()
	}
	s.close()
}

// Get returns one of owner's sessions. Someone else's reads as gone, so a
// session id can never be probed.
func (m *Manager) Get(owner uuid.UUID, id string) (*Session, error) {
	m.mu.Lock()
	s, ok := m.sessions[id]
	m.mu.Unlock()
	if !ok || s.Owner != owner {
		return nil, ErrGone
	}
	s.touch()
	return s, nil
}

// List returns owner's sessions, oldest first.
func (m *Manager) List(owner uuid.UUID) []*Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []*Session{}
	for _, s := range m.sessions {
		if s.Owner == owner {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OpenedAt.Before(out[j].OpenedAt) })
	return out
}

// Close ends one of owner's sessions.
func (m *Manager) Close(owner uuid.UUID, id string) error {
	s, err := m.Get(owner, id)
	if err != nil {
		return err
	}
	m.drop(s)
	return nil
}
