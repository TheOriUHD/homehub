package grab

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// dropUID is the unprivileged user (nobody) every engine and ffmpeg run as
// when HomeHub is root, the same user the file converter drops to.
const dropUID = 65534

// Runner starts the engines and ffmpeg. Under root they run as nobody through
// setpriv, with no inherited environment (so no database URL or key reaches
// a process that parses attacker-controlled data), niced, in their own process
// group so a timeout kills the lot.
type Runner struct {
	drop    bool
	setpriv string
	nice    string
	logger  *slog.Logger
}

// NewRunner picks privilege dropping when HomeHub is root and setpriv exists.
func NewRunner(logger *slog.Logger) *Runner {
	r := &Runner{logger: logger}
	r.nice, _ = exec.LookPath("nice")
	if os.Geteuid() == 0 {
		if p, err := exec.LookPath("setpriv"); err == nil {
			r.drop, r.setpriv = true, p
		} else {
			logger.Warn("grab: setpriv not found; engines will run as the HomeHub user")
		}
	}
	return r
}

// Dropped reports whether engines run as the unprivileged user.
func (r *Runner) Dropped() bool { return r.drop }

// Prepare creates a working directory the engines can write, readable and
// traversable by them from the root down, which is why work happens under
// /var/tmp and not under the data directory (whose ancestors may be private).
func (r *Runner) Prepare(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return r.Handover(dir)
}

// Handover gives dir to the unprivileged user (a no-op when not dropping).
func (r *Runner) Handover(dir string) error {
	if !r.drop {
		return nil
	}
	return os.Chown(dir, dropUID, dropUID)
}

// Command builds the process. env is the whole environment, nothing is
// inherited. bin must be an absolute path the dropped user can execute.
func (r *Runner) Command(ctx context.Context, dir string, env []string, bin string, args ...string) *exec.Cmd {
	var argv []string
	if r.nice != "" {
		argv = append(argv, r.nice, "-n", "10")
	}
	if r.drop {
		argv = append(argv, r.setpriv, "--reuid", strconv.Itoa(dropUID), "--regid", strconv.Itoa(dropUID),
			"--clear-groups", "--no-new-privs")
	}
	argv = append(argv, bin)
	argv = append(argv, args...)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// Env is the minimal environment for a tool running in dir.
func Env(dir string, extra ...string) []string {
	env := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + dir,
		"TMPDIR=" + dir,
		"XDG_CACHE_HOME=" + filepath.Join(dir, ".cache"),
		"XDG_CONFIG_HOME=" + filepath.Join(dir, ".config"),
		"LANG=C.UTF-8",
		"PYTHONUNBUFFERED=1",
	}
	return append(env, extra...)
}

// Run executes cmd to completion, calling onLine for every line either output
// stream writes (stdout first by convention, but they interleave), and
// returns the last stderr lines inside the error on failure. ctx expiry kills
// the whole process group.
func (r *Runner) Run(ctx context.Context, cmd *exec.Cmd, onLine func(stream, line string)) error {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", filepath.Base(cmd.Path), err)
	}
	pgid := cmd.Process.Pid
	tail := &tailBuf{max: 8}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
		case <-done:
		}
	}()
	pump := func(name string, rd io.Reader, keep bool, ch chan<- struct{}) {
		sc := bufio.NewScanner(rd)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if keep {
				tail.add(line)
			}
			if onLine != nil {
				onLine(name, line)
			}
		}
		_, _ = io.Copy(io.Discard, rd)
		ch <- struct{}{}
	}
	c1, c2 := make(chan struct{}), make(chan struct{})
	go pump("stdout", stdout, false, c1)
	go pump("stderr", stderr, true, c2)
	<-c1
	<-c2
	werr := cmd.Wait()
	close(done)
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return errors.New("timed out")
		}
		return ctx.Err()
	}
	if werr != nil {
		msg := tail.String()
		if msg == "" {
			msg = werr.Error()
		}
		return errors.New(msg)
	}
	return nil
}

type tailBuf struct {
	max   int
	lines []string
}

func (t *tailBuf) add(s string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return
	}
	t.lines = append(t.lines, s)
	if len(t.lines) > t.max {
		t.lines = t.lines[1:]
	}
}

func (t *tailBuf) String() string {
	var b bytes.Buffer
	for _, l := range t.lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return b.String()
}
