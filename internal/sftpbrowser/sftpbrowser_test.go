package sftpbrowser

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// serve runs a real SSH server with the SFTP subsystem on loopback. Paths are
// real paths on the test's temp dir, so nothing outside it is reachable by the
// tests below as long as they stay under root.
func serve(t *testing.T) (*ssh.Client, string) {
	t.Helper()
	return serveWith(t, func(channel ssh.Channel) {
		server, err := sftp.NewServer(channel)
		if err == nil {
			_ = server.Serve()
			server.Close()
		}
	})
}

func serveWith(t *testing.T, subsystem func(ssh.Channel)) (*ssh.Client, string) {
	t.Helper()
	root := t.TempDir()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go handle(conn, cfg, subsystem)
		}
	}()
	client, err := ssh.Dial("tcp", ln.Addr().String(), &ssh.ClientConfig{
		User: "t", HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return client, root
}

func handle(conn net.Conn, cfg *ssh.ServerConfig, subsystem func(ssh.Channel)) {
	_, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for ch := range chans {
		channel, requests, err := ch.Accept()
		if err != nil {
			return
		}
		go func() {
			for req := range requests {
				_ = req.Reply(req.Type == "subsystem", nil)
				if req.Type == "subsystem" {
					subsystem(channel)
					return
				}
			}
		}()
	}
}

func open(t *testing.T, m *Manager, owner uuid.UUID) (*Session, string) {
	t.Helper()
	client, root := serve(t)
	s, err := m.Open(owner, Target{Label: "lab", Host: "lab", Port: 22, Username: "t"}, client, "SHA256:x")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.drop(s) })
	return s, root
}

func write(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func wait(t *testing.T, m *Manager, owner uuid.UUID, id string) Progress {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		for _, p := range m.Tasks(owner) {
			if p.ID == id && p.FinishedAt != nil {
				return p
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("task did not finish")
	return Progress{}
}

func TestListShowsFoldersFirstAndResolvesLinks(t *testing.T) {
	m := NewManager()
	s, root := open(t, m, uuid.New())
	write(t, root+"/zeta.txt", "z")
	write(t, root+"/alpha/inner.txt", "a")
	_ = os.Symlink(root+"/alpha", root+"/dirlink")
	_ = os.Symlink(root+"/missing", root+"/broken")
	l, err := s.List(root)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Entry{}
	var names []string
	for _, e := range l.Entries {
		got[e.Name] = e
		names = append(names, e.Name)
	}
	if strings.Join(names, " ") != "alpha dirlink broken zeta.txt" {
		t.Fatalf("order = %v", names)
	}
	if got["dirlink"].Kind != "link" || got["dirlink"].LinkKind != "dir" || got["broken"].LinkKind != "broken" {
		t.Fatalf("links = %+v %+v", got["dirlink"], got["broken"])
	}
	if got["zeta.txt"].Mode != "0644" || got["zeta.txt"].Size != 1 {
		t.Fatalf("file = %+v", got["zeta.txt"])
	}
}

func TestUploadIsAtomicAndAsksBeforeReplacing(t *testing.T) {
	m := NewManager()
	s, root := open(t, m, uuid.New())
	ctx := context.Background()
	p := root + "/sub/dir/f.txt"
	if _, err := s.Upload(ctx, p, strings.NewReader("one"), 3, false, nil); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(p, 0o600)
	if _, err := s.Upload(ctx, p, strings.NewReader("two"), 3, false, nil); !errors.Is(err, ErrExists) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Upload(ctx, p, strings.NewReader("three"), 5, true, nil); err != nil {
		t.Fatal(err)
	}
	if read(t, p) != "three" {
		t.Fatalf("content = %q", read(t, p))
	}
	if info, _ := os.Stat(p); info.Mode().Perm() != 0o600 {
		t.Fatalf("replaced file lost its mode: %v", info.Mode())
	}
	// A body that ends early leaves the old file alone and no temp behind.
	if _, err := s.Upload(ctx, p, strings.NewReader("sho"), 9, true, nil); err == nil {
		t.Fatal("short upload accepted")
	}
	if read(t, p) != "three" {
		t.Fatalf("short upload damaged the file: %q", read(t, p))
	}
	left, _ := os.ReadDir(filepath.Dir(p))
	if len(left) != 1 {
		t.Fatalf("temp file left behind: %v", left)
	}
}

func TestUploadLargeBodyArrivesWhole(t *testing.T) {
	m := NewManager()
	s, root := open(t, m, uuid.New())
	body := strings.Repeat("0123456789abcdef", 1<<17) // 2 MiB, past the packet size
	var seen int
	if _, err := s.Upload(context.Background(), root+"/big", strings.NewReader(body), int64(len(body)), false, func(n int) { seen += n }); err != nil {
		t.Fatal(err)
	}
	if read(t, root+"/big") != body || seen != len(body) {
		t.Fatalf("seen %d of %d", seen, len(body))
	}
}

func TestRemoveTreeNeverFollowsALink(t *testing.T) {
	m := NewManager()
	owner := uuid.New()
	s, root := open(t, m, owner)
	write(t, root+"/keep/precious.txt", "x")
	write(t, root+"/gone/a/b.txt", "x")
	_ = os.Symlink(root+"/keep", root+"/gone/link")
	p, err := m.Start(Spec{Kind: KindDelete, Source: s, Paths: []string{root + "/gone"}})
	if err != nil {
		t.Fatal(err)
	}
	if done := wait(t, m, owner, p.ID); done.Status != "done" {
		t.Fatalf("task = %+v", done)
	}
	if _, err := os.Stat(root + "/gone"); !os.IsNotExist(err) {
		t.Fatal("not deleted")
	}
	if read(t, root+"/keep/precious.txt") != "x" {
		t.Fatal("deleted through a link")
	}
}

func TestRootIsRefused(t *testing.T) {
	m := NewManager()
	s, _ := open(t, m, uuid.New())
	if _, err := m.Start(Spec{Kind: KindDelete, Source: s, Paths: []string{"/"}}); !errors.Is(err, ErrRoot) {
		t.Fatalf("err = %v", err)
	}
	if err := s.RemoveTree(context.Background(), "/", nil); !errors.Is(err, ErrRoot) {
		t.Fatalf("err = %v", err)
	}
}

func TestCopyBetweenConnections(t *testing.T) {
	m := NewManager()
	owner := uuid.New()
	a, ra := open(t, m, owner)
	b, rb := open(t, m, owner)
	write(t, ra+"/tree/one.txt", "one")
	write(t, ra+"/tree/deep/two.txt", "two")
	_ = os.Chmod(ra+"/tree/one.txt", 0o640)
	_ = os.Symlink("one.txt", ra+"/tree/ln")
	p, err := m.Start(Spec{Kind: KindCopy, Source: a, Paths: []string{ra + "/tree"}, Target: b, Dir: rb, Conflict: ConflictSkip})
	if err != nil {
		t.Fatal(err)
	}
	done := wait(t, m, owner, p.ID)
	if done.Status != "done" || done.BytesDone != 6 || done.Bytes != 6 {
		t.Fatalf("task = %+v", done)
	}
	if read(t, rb+"/tree/deep/two.txt") != "two" {
		t.Fatal("content")
	}
	if info, _ := os.Stat(rb + "/tree/one.txt"); info.Mode().Perm() != 0o640 {
		t.Fatalf("mode = %v", info.Mode())
	}
	if link, err := os.Readlink(rb + "/tree/ln"); err != nil || link != "one.txt" {
		t.Fatalf("link = %q, %v", link, err)
	}
	if read(t, ra+"/tree/one.txt") != "one" {
		t.Fatal("copy touched the source")
	}
}

func TestMoveAcrossKeepsSkippedSource(t *testing.T) {
	m := NewManager()
	owner := uuid.New()
	a, ra := open(t, m, owner)
	b, rb := open(t, m, owner)
	write(t, ra+"/d/same.txt", "new")
	write(t, ra+"/d/other.txt", "o")
	write(t, rb+"/d/same.txt", "old")
	p, err := m.Start(Spec{Kind: KindMove, Source: a, Paths: []string{ra + "/d"}, Target: b, Dir: rb, Conflict: ConflictSkip})
	if err != nil {
		t.Fatal(err)
	}
	done := wait(t, m, owner, p.ID)
	if done.Status != "done" || done.Skipped != 1 {
		t.Fatalf("task = %+v", done)
	}
	if read(t, rb+"/d/same.txt") != "old" {
		t.Fatal("skip replaced a file")
	}
	if read(t, ra+"/d/same.txt") != "new" {
		t.Fatal("a skipped file was deleted from the source")
	}
	if read(t, rb+"/d/other.txt") != "o" {
		t.Fatal("other file did not arrive")
	}
}

func TestMoveAcrossRemovesCompleteSource(t *testing.T) {
	m := NewManager()
	owner := uuid.New()
	a, ra := open(t, m, owner)
	b, rb := open(t, m, owner)
	write(t, ra+"/f.txt", "x")
	p, _ := m.Start(Spec{Kind: KindMove, Source: a, Paths: []string{ra + "/f.txt"}, Target: b, Dir: rb})
	if done := wait(t, m, owner, p.ID); done.Status != "done" {
		t.Fatalf("task = %+v", done)
	}
	if _, err := os.Stat(ra + "/f.txt"); !os.IsNotExist(err) {
		t.Fatal("source remains")
	}
}

func TestMoveHereRenamesAndSkips(t *testing.T) {
	m := NewManager()
	owner := uuid.New()
	s, root := open(t, m, owner)
	write(t, root+"/a.txt", "a")
	write(t, root+"/into/a.txt", "old")
	write(t, root+"/b.txt", "b")
	p, _ := m.Start(Spec{Kind: KindMove, Source: s, Target: s, Dir: root + "/into", Paths: []string{root + "/a.txt", root + "/b.txt"}, Conflict: ConflictSkip})
	done := wait(t, m, owner, p.ID)
	if done.Status != "done" || done.Skipped != 1 {
		t.Fatalf("task = %+v", done)
	}
	if read(t, root+"/into/a.txt") != "old" || read(t, root+"/a.txt") != "a" || read(t, root+"/into/b.txt") != "b" {
		t.Fatal("wrong files moved")
	}
}

func TestCannotPutAFolderInsideItself(t *testing.T) {
	m := NewManager()
	s, root := open(t, m, uuid.New())
	write(t, root+"/d/f", "x")
	if _, err := m.Start(Spec{Kind: KindCopy, Source: s, Target: s, Dir: root + "/d/sub", Paths: []string{root + "/d"}}); err == nil {
		t.Fatal("recursion accepted")
	}
}

func TestCancelStopsATask(t *testing.T) {
	m := NewManager()
	owner := uuid.New()
	a, ra := open(t, m, owner)
	for i := range 200 {
		write(t, ra+"/d/"+strings.Repeat("x", i%7+1)+string(rune('a'+i%26))+".bin", strings.Repeat("y", 1<<16))
	}
	p, err := m.Start(Spec{Kind: KindCopy, Source: a, Target: a, Dir: ra + "/e", Paths: []string{ra + "/d"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.CancelTask(owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if done := wait(t, m, owner, p.ID); done.Status != "cancelled" {
		t.Fatalf("task = %+v", done)
	}
}

func TestSessionsBelongToTheirOwner(t *testing.T) {
	m := NewManager()
	owner, other := uuid.New(), uuid.New()
	s, _ := open(t, m, owner)
	if _, err := m.Get(other, s.ID); !errors.Is(err, ErrGone) {
		t.Fatalf("err = %v", err)
	}
	if err := m.Close(other, s.ID); !errors.Is(err, ErrGone) {
		t.Fatalf("err = %v", err)
	}
	if len(m.List(other)) != 0 || len(m.List(owner)) != 1 {
		t.Fatal("list crossed users")
	}
	if err := m.CancelTask(other, "x"); !errors.Is(err, ErrGone) {
		t.Fatalf("err = %v", err)
	}
}

func TestPerUserLimit(t *testing.T) {
	m := NewManager()
	owner := uuid.New()
	for range maxPerUser {
		open(t, m, owner)
	}
	client, _ := serve(t)
	if _, err := m.Open(owner, Target{}, client, ""); !errors.Is(err, ErrTooMany) {
		t.Fatalf("err = %v", err)
	}
}

func TestIdleSessionsCloseUnlessBusy(t *testing.T) {
	m := NewManager()
	owner := uuid.New()
	s, _ := open(t, m, owner)
	release := s.Hold()
	m.reap(time.Now().Add(2 * idleTTL))
	if _, err := m.Get(owner, s.ID); err != nil {
		t.Fatal("a busy session was reaped")
	}
	release()
	m.reap(time.Now().Add(2 * idleTTL))
	if _, err := m.Get(owner, s.ID); !errors.Is(err, ErrGone) {
		t.Fatal("an idle session survived")
	}
}

func TestChmodRecursiveKeepsFoldersWalkable(t *testing.T) {
	m := NewManager()
	s, root := open(t, m, uuid.New())
	write(t, root+"/t/sub/f.txt", "x")
	if err := s.Chmod(context.Background(), root+"/t", 0o640, true); err != nil {
		t.Fatal(err)
	}
	f, _ := os.Stat(root + "/t/sub/f.txt")
	d, _ := os.Stat(root + "/t/sub")
	if f.Mode().Perm() != 0o640 || d.Mode().Perm() != 0o750 {
		t.Fatalf("file %v dir %v", f.Mode(), d.Mode())
	}
}

func TestTextEditRefusesAStaleSave(t *testing.T) {
	m := NewManager()
	s, root := open(t, m, uuid.New())
	write(t, root+"/c.conf", "a=1\n")
	text, err := s.ReadText(root + "/c.conf")
	if err != nil {
		t.Fatal(err)
	}
	stale := text.Modified.Add(-time.Hour)
	if _, err := s.WriteText(root+"/c.conf", "b", &stale); !errors.Is(err, ErrChanged) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.WriteText(root+"/c.conf", "a=2\n", &text.Modified); err != nil {
		t.Fatal(err)
	}
	if read(t, root+"/c.conf") != "a=2\n" {
		t.Fatal("not saved")
	}
	if _, err := s.WriteText(root+"/c.conf", "x", nil); !errors.Is(err, ErrExists) {
		t.Fatalf("new file over an old one: %v", err)
	}
	write(t, root+"/bin", "a\x00b")
	if _, err := s.ReadText(root + "/bin"); !errors.Is(err, ErrNotText) {
		t.Fatalf("err = %v", err)
	}
}

func TestCleanRefusesRelativePaths(t *testing.T) {
	s := &Session{Home: "/home/x"}
	if p, err := s.Clean(""); err != nil || p != "/home/x" {
		t.Fatalf("%q %v", p, err)
	}
	if p, err := s.Clean("/a/../b/"); err != nil || p != "/b" {
		t.Fatalf("%q %v", p, err)
	}
	if _, err := s.Clean("etc/passwd"); err == nil {
		t.Fatal("relative path accepted")
	}
}

func TestZipHoldsTheTreeAndNoLinks(t *testing.T) {
	m := NewManager()
	s, root := open(t, m, uuid.New())
	write(t, root+"/site/index.html", "hello")
	write(t, root+"/site/css/a.css", "x")
	write(t, root+"/secret.txt", "no")
	_ = os.Symlink(root+"/secret.txt", root+"/site/ln")
	var buf bytes.Buffer
	if err := s.Zip(context.Background(), &buf, []string{root + "/site"}); err != nil {
		t.Fatal(err)
	}
	r, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range r.File {
		names[f.Name] = true
	}
	if !names["site/index.html"] || !names["site/css/a.css"] || !names["site/css/"] {
		t.Fatalf("names = %v", names)
	}
	if names["site/ln"] {
		t.Fatal("a link went into the archive")
	}
}

// Against OpenSSH's own sftp-server, which is what answers on a real machine.
// Its extensions (posix-rename, statvfs) are what this exercises; the Go server
// above has its own implementation of each.
func TestAgainstOpenSSH(t *testing.T) {
	const binary = "/usr/lib/openssh/sftp-server"
	if _, err := os.Stat(binary); err != nil {
		t.Skip("no OpenSSH sftp-server here")
	}
	client, root := serveWith(t, func(channel ssh.Channel) {
		cmd := exec.Command(binary)
		cmd.Stdin, cmd.Stdout = channel, channel
		_ = cmd.Run()
		channel.Close()
	})
	m := NewManager()
	owner := uuid.New()
	s, err := m.Open(owner, Target{Label: "openssh"}, client, "")
	if err != nil {
		t.Fatal(err)
	}
	defer m.drop(s)
	ctx := context.Background()
	body := strings.Repeat("0123456789abcdef", 1<<20) // 16 MiB
	if _, err := s.Upload(ctx, root+"/a/big", strings.NewReader(body), int64(len(body)), false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Upload(ctx, root+"/a/big", strings.NewReader("new"), 3, true, nil); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if err := s.Rename(root+"/a/big", root+"/a/moved", false); err != nil {
		t.Fatal(err)
	}
	if err := s.Chmod(ctx, root+"/a/moved", 0o600, false); err != nil {
		t.Fatal(err)
	}
	l, err := s.List(root + "/a")
	if err != nil || len(l.Entries) != 1 || l.Entries[0].Mode != "0600" || l.FreeBytes == nil {
		t.Fatalf("listing = %+v, %v", l, err)
	}
	p, err := m.Start(Spec{Kind: KindCopy, Source: s, Target: s, Dir: root + "/b", Paths: []string{root + "/a"}})
	if err != nil {
		t.Fatal(err)
	}
	if done := wait(t, m, owner, p.ID); done.Status != "done" {
		t.Fatalf("copy = %+v", done)
	}
	if err := s.RemoveTree(ctx, root+"/a", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(root + "/b/a"); err != nil {
		t.Fatal(err)
	}
}
