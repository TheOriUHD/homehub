package sftpbrowser

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	// taskKeep is how long a finished transfer stays in the queue.
	taskKeep = time.Hour
	// Kinds of task.
	KindCopy   = "copy"
	KindMove   = "move"
	KindDelete = "delete"
	// Conflict policies.
	ConflictSkip      = "skip"
	ConflictOverwrite = "overwrite"
)

// Spec is one queued job. Target is nil for a delete.
type Spec struct {
	Kind     string
	Source   *Session
	Paths    []string
	Target   *Session
	Dir      string
	Conflict string
}

// Progress is what the queue shows of a task.
type Progress struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Status     string     `json:"status"` // running, done, failed, cancelled
	From       string     `json:"from"`
	To         string     `json:"to"`
	Current    string     `json:"current"`
	Items      int        `json:"items"`
	ItemsDone  int        `json:"itemsDone"`
	Bytes      int64      `json:"bytes"`
	BytesDone  int64      `json:"bytesDone"`
	Skipped    int        `json:"skipped"`
	Error      string     `json:"error,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// Task is one running or finished job.
type Task struct {
	owner  uuid.UUID
	source string
	target string
	cancel context.CancelFunc

	mu sync.Mutex
	p  Progress
}

func (t *Task) uses(session string) bool {
	return t.source == session || t.target == session
}

func (t *Task) finishedBefore(when time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.p.FinishedAt != nil && t.p.FinishedAt.Before(when)
}

// Cancel asks the task to stop at its next read or item.
func (t *Task) Cancel() { t.cancel() }

func (t *Task) update(fn func(p *Progress)) {
	t.mu.Lock()
	fn(&t.p)
	t.mu.Unlock()
}

func (t *Task) snapshot() Progress {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.p
}

// Tasks lists owner's jobs, newest first.
func (m *Manager) Tasks(owner uuid.UUID) []Progress {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Progress{}
	for _, t := range m.tasks {
		if t.owner == owner {
			out = append(out, t.snapshot())
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.After(out[j].StartedAt) })
	return out
}

// CancelTask stops one of owner's jobs, or clears it from the queue if it has
// already finished.
func (m *Manager) CancelTask(owner uuid.UUID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok || t.owner != owner {
		return ErrGone
	}
	t.Cancel()
	if t.snapshot().FinishedAt != nil {
		delete(m.tasks, id)
	}
	return nil
}

func into(parent, child string) bool {
	return child == parent || strings.HasPrefix(child, strings.TrimSuffix(parent, "/")+"/")
}

// Start validates a job and runs it in the background. Everything that can be
// wrong with the request itself comes back here, not as a failed task.
func (m *Manager) Start(spec Spec) (*Progress, error) {
	if len(spec.Paths) == 0 {
		return nil, errors.New("nothing selected")
	}
	for _, p := range spec.Paths {
		if p == "/" {
			return nil, ErrRoot
		}
		if spec.Kind != KindDelete && spec.Target == spec.Source && into(p, spec.Dir) {
			return nil, fmt.Errorf("cannot put %s inside itself", path.Base(p))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := &Task{owner: spec.Source.Owner, source: spec.Source.ID, cancel: cancel, p: Progress{
		ID: newID(), Kind: spec.Kind, Status: "running", StartedAt: time.Now().UTC(),
		From: spec.Source.Label,
	}}
	release := []func(){spec.Source.Hold()}
	if spec.Target != nil {
		t.target = spec.Target.ID
		t.p.To = spec.Target.Label + ":" + spec.Dir
		if spec.Target != spec.Source {
			release = append(release, spec.Target.Hold())
		}
	}
	m.mu.Lock()
	m.tasks[t.p.ID] = t
	m.mu.Unlock()
	go func() {
		defer cancel()
		defer func() {
			for _, done := range release {
				done()
			}
		}()
		err := run(ctx, t, spec)
		now := time.Now().UTC()
		t.update(func(p *Progress) {
			p.FinishedAt, p.Current = &now, ""
			switch {
			case err == nil:
				p.Status = "done"
			case errors.Is(err, context.Canceled):
				p.Status = "cancelled"
			default:
				p.Status, p.Error = "failed", Friendly(err)
			}
		})
	}()
	out := t.snapshot()
	return &out, nil
}

func run(ctx context.Context, t *Task, spec Spec) error {
	// Knowing the size up front is what makes the progress bar honest.
	for _, root := range spec.Paths {
		err := spec.Source.Walk(ctx, root, func(_ string, info fs.FileInfo) error {
			t.update(func(p *Progress) {
				p.Items++
				if info.Mode().IsRegular() {
					p.Bytes += info.Size()
				}
			})
			return nil
		})
		if err != nil {
			return err
		}
	}
	switch spec.Kind {
	case KindDelete:
		for _, root := range spec.Paths {
			t.update(func(p *Progress) { p.Current = root })
			err := spec.Source.RemoveTree(ctx, root, func() {
				t.update(func(p *Progress) { p.ItemsDone++ })
			})
			if err != nil {
				return err
			}
		}
		return nil
	case KindMove:
		if spec.Source == spec.Target {
			return moveHere(t, spec)
		}
	case KindCopy:
	default:
		return fmt.Errorf("unknown task %q", spec.Kind)
	}
	for _, root := range spec.Paths {
		dst := path.Join(spec.Dir, path.Base(root))
		complete, err := copyTree(ctx, t, spec, root, dst)
		if err != nil {
			return err
		}
		// The source goes only if every part of it arrived: a skipped file
		// exists in one place, and that place must not be emptied.
		if spec.Kind == KindMove && complete {
			if err := spec.Source.RemoveTree(ctx, root, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// moveHere renames, which is instant whatever the size.
func moveHere(t *Task, spec Spec) error {
	for _, root := range spec.Paths {
		t.update(func(p *Progress) { p.Current = root })
		dst := path.Join(spec.Dir, path.Base(root))
		if dst == root {
			continue
		}
		err := spec.Source.Rename(root, dst, spec.Conflict == ConflictOverwrite)
		if errors.Is(err, ErrExists) {
			t.update(func(p *Progress) { p.Skipped++ })
			continue
		}
		if err != nil {
			return err
		}
	}
	t.update(func(p *Progress) { p.ItemsDone, p.BytesDone = p.Items, p.Bytes })
	return nil
}

// copyTree copies one item, and reports whether all of it arrived. Links are
// recreated, not followed. Sockets and devices are left behind as skipped.
func copyTree(ctx context.Context, t *Task, spec Spec, src, dst string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if spec.Source == spec.Target && src == dst {
		t.update(func(p *Progress) { p.Skipped++ })
		return false, nil
	}
	t.update(func(p *Progress) { p.Current = src })
	info, err := spec.Source.client.Lstat(src)
	if err != nil {
		return false, err
	}
	done := func(ok bool) (bool, error) {
		t.update(func(p *Progress) {
			p.ItemsDone++
			if !ok {
				p.Skipped++
			}
		})
		return ok, nil
	}
	mode := info.Mode()
	switch {
	case mode.IsDir():
		if err := spec.Target.client.MkdirAll(dst); err != nil {
			return false, err
		}
		children, err := spec.Source.client.ReadDir(src)
		if err != nil {
			return false, err
		}
		complete := true
		for _, child := range children {
			ok, err := copyTree(ctx, t, spec, path.Join(src, child.Name()), path.Join(dst, child.Name()))
			if err != nil {
				return false, err
			}
			complete = complete && ok
		}
		// Applied last, so a read-only folder can still be filled first.
		_ = spec.Target.client.Chmod(dst, mode.Perm())
		t.update(func(p *Progress) { p.ItemsDone++ })
		return complete, nil
	case mode&fs.ModeSymlink != 0:
		if spec.Target.Exists(dst) {
			if spec.Conflict != ConflictOverwrite {
				return done(false)
			}
			if err := spec.Target.client.Remove(dst); err != nil {
				return false, err
			}
		}
		link, err := spec.Source.client.ReadLink(src)
		if err != nil {
			return false, err
		}
		if err := spec.Target.client.Symlink(link, dst); err != nil {
			return false, err
		}
		return done(true)
	case !mode.IsRegular():
		return done(false)
	}
	if spec.Target.Exists(dst) && spec.Conflict != ConflictOverwrite {
		t.update(func(p *Progress) { p.BytesDone += info.Size() })
		return done(false)
	}
	f, err := spec.Source.Open(src)
	if err != nil {
		return false, err
	}
	defer f.Close()
	_, err = spec.Target.Upload(ctx, dst, f, info.Size(), true, func(n int) {
		t.update(func(p *Progress) { p.BytesDone += int64(n) })
	})
	if err != nil {
		return false, err
	}
	_ = spec.Target.client.Chmod(dst, mode.Perm())
	_ = spec.Target.client.Chtimes(dst, info.ModTime(), info.ModTime())
	return done(true)
}
