package sftpbrowser

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pkg/sftp"
)

const (
	// maxEntries bounds one listing: a page cannot show a million rows anyway.
	maxEntries = 20000
	// MaxText is the largest file the editor opens.
	MaxText = 2 << 20
)

var (
	// ErrExists refuses to replace a file the caller did not agree to replace.
	ErrExists = errors.New("a file with that name already exists")
	// ErrChanged refuses to save over a file edited since it was opened.
	ErrChanged = errors.New("the file changed on the server since you opened it")
	// ErrNotText refuses to open a binary or oversized file in the editor.
	ErrNotText = errors.New("this file is binary or too large to edit here")
	// ErrRoot refuses an operation on the filesystem root.
	ErrRoot = errors.New("that would touch the whole filesystem")
)

// Friendly words an SFTP failure for the page.
func Friendly(err error) string {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return "no such file or folder"
	case errors.Is(err, os.ErrPermission):
		return "permission denied on the server"
	case errors.Is(err, sftp.ErrSSHFxFailure):
		return "the server refused, the folder may not be empty or the target may exist"
	}
	var status *sftp.StatusError
	if errors.As(err, &status) && status.Error() != "" {
		return status.Error()
	}
	return err.Error()
}

// Clean makes a request path absolute and normal. An empty path is the home
// folder. A relative one is refused rather than guessed at.
func (s *Session) Clean(raw string) (string, error) {
	if raw == "" {
		return s.Home, nil
	}
	if !strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("%q is not an absolute path", raw)
	}
	return path.Clean(raw), nil
}

// Entry is one row of a listing.
type Entry struct {
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	Kind       string    `json:"kind"` // file, dir, link, other
	Size       int64     `json:"size"`
	Mode       string    `json:"mode"` // "0644"
	Perms      string    `json:"perms"`
	Modified   time.Time `json:"modified"`
	UID        int       `json:"uid"`
	GID        int       `json:"gid"`
	LinkTarget string    `json:"linkTarget,omitempty"`
	// LinkKind is what a link points at: file, dir, or broken.
	LinkKind string `json:"linkKind,omitempty"`
}

// Listing is one folder.
type Listing struct {
	Path      string  `json:"path"`
	Entries   []Entry `json:"entries"`
	Truncated bool    `json:"truncated"`
	FreeBytes *int64  `json:"freeBytes,omitempty"`
	SizeBytes *int64  `json:"sizeBytes,omitempty"`
}

func kindOf(mode fs.FileMode) string {
	switch {
	case mode&fs.ModeSymlink != 0:
		return "link"
	case mode.IsDir():
		return "dir"
	case mode.IsRegular():
		return "file"
	}
	return "other"
}

func modeBits(mode fs.FileMode) uint32 {
	bits := uint32(mode.Perm())
	if mode&fs.ModeSetuid != 0 {
		bits |= 0o4000
	}
	if mode&fs.ModeSetgid != 0 {
		bits |= 0o2000
	}
	if mode&fs.ModeSticky != 0 {
		bits |= 0o1000
	}
	return bits
}

func toEntry(dir string, info fs.FileInfo) Entry {
	e := Entry{
		Name: info.Name(), Path: path.Join(dir, info.Name()), Kind: kindOf(info.Mode()), Size: info.Size(),
		Mode: fmt.Sprintf("%04o", modeBits(info.Mode())), Perms: info.Mode().String(), Modified: info.ModTime().UTC(),
	}
	if st, ok := info.Sys().(*sftp.FileStat); ok {
		e.UID, e.GID = int(st.UID), int(st.GID)
	}
	return e
}

// List reads one folder, folders first. Links are resolved one by one, because
// whether a link opens as a folder is what the page needs to know about it.
func (s *Session) List(dir string) (*Listing, error) {
	infos, err := s.client.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := &Listing{Path: dir, Entries: make([]Entry, 0, len(infos))}
	if len(infos) > maxEntries {
		infos, out.Truncated = infos[:maxEntries], true
	}
	for _, info := range infos {
		e := toEntry(dir, info)
		if e.Kind == "link" {
			e.LinkTarget, _ = s.client.ReadLink(e.Path)
			e.LinkKind = "broken"
			if target, err := s.client.Stat(e.Path); err == nil {
				e.LinkKind = "file"
				if target.IsDir() {
					e.LinkKind = "dir"
				}
			}
		}
		out.Entries = append(out.Entries, e)
	}
	sort.SliceStable(out.Entries, func(i, j int) bool {
		a, b := out.Entries[i], out.Entries[j]
		if ad, bd := a.isDir(), b.isDir(); ad != bd {
			return ad
		}
		return strings.ToLower(a.Name) < strings.ToLower(b.Name)
	})
	// Not every server has the statvfs extension; the footer just stays empty.
	if vfs, err := s.client.StatVFS(dir); err == nil {
		free, size := int64(vfs.FreeSpace()), int64(vfs.TotalSpace())
		out.FreeBytes, out.SizeBytes = &free, &size
	}
	return out, nil
}

func (e Entry) isDir() bool { return e.Kind == "dir" || e.LinkKind == "dir" }

// Stat is one entry, following links.
func (s *Session) Stat(p string) (fs.FileInfo, error) { return s.client.Stat(p) }

// Mkdir creates a folder and any missing parents.
func (s *Session) Mkdir(p string) error { return s.client.MkdirAll(p) }

// Exists reports whether anything sits at p, including a broken link.
func (s *Session) Exists(p string) bool {
	_, err := s.client.Lstat(p)
	return err == nil
}

// Rename moves within this connection. It never replaces unless told to.
func (s *Session) Rename(from, to string, overwrite bool) error {
	if from == "/" {
		return ErrRoot
	}
	if !overwrite && s.Exists(to) {
		return ErrExists
	}
	return s.replace(from, to)
}

// replace moves over an existing target. POSIX rename does it in one step; a
// server without the extension gets a plain rename once the target is gone.
func (s *Session) replace(from, to string) error {
	err := s.client.PosixRename(from, to)
	if err == nil {
		return nil
	}
	if !s.Exists(from) {
		return err
	}
	if !s.Exists(to) {
		return s.client.Rename(from, to)
	}
	info, statErr := s.client.Lstat(to)
	if statErr != nil || info.IsDir() {
		return err
	}
	if rmErr := s.client.Remove(to); rmErr != nil {
		return rmErr
	}
	return s.client.Rename(from, to)
}

// Chmod sets a mode, on a whole tree when recursive. In a tree, folders always
// keep what the mode's read bits imply, or the walk would lock itself out.
func (s *Session) Chmod(ctx context.Context, p string, mode uint32, recursive bool) error {
	if !recursive {
		return s.client.Chmod(p, fs.FileMode(toGoMode(mode)))
	}
	if p == "/" {
		return ErrRoot
	}
	info, err := s.client.Lstat(p)
	if err != nil {
		return err
	}
	return s.chmodTree(ctx, p, info, mode)
}

func (s *Session) chmodTree(ctx context.Context, p string, info fs.FileInfo, mode uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// A link's mode is meaningless, and chmod would follow it out of the tree.
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	if !info.IsDir() {
		return s.client.Chmod(p, fs.FileMode(toGoMode(mode)))
	}
	dirMode := mode
	for _, read := range []uint32{0o400, 0o040, 0o004} {
		if mode&read != 0 {
			dirMode |= read >> 2
		}
	}
	// Open it up before descending, in case it was not readable yet.
	if err := s.client.Chmod(p, fs.FileMode(toGoMode(dirMode))); err != nil {
		return err
	}
	children, err := s.client.ReadDir(p)
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := s.chmodTree(ctx, path.Join(p, child.Name()), child, mode); err != nil {
			return err
		}
	}
	return nil
}

// toGoMode turns unix mode bits into what pkg/sftp's Chmod sends: it maps Go's
// setuid, setgid and sticky flags, and passes the permission bits through.
func toGoMode(bits uint32) fs.FileMode {
	mode := fs.FileMode(bits & 0o777)
	if bits&0o4000 != 0 {
		mode |= fs.ModeSetuid
	}
	if bits&0o2000 != 0 {
		mode |= fs.ModeSetgid
	}
	if bits&0o1000 != 0 {
		mode |= fs.ModeSticky
	}
	return mode
}

// Open opens a file for reading, for downloads.
func (s *Session) Open(p string) (*sftp.File, error) { return s.client.Open(p) }

// Text is a file opened in the editor.
type Text struct {
	Path     string    `json:"path"`
	Content  string    `json:"content"`
	Modified time.Time `json:"modified"`
	Size     int64     `json:"size"`
}

// ReadText loads a small text file.
func (s *Session) ReadText(p string) (*Text, error) {
	f, err := s.client.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.IsDir() || info.Size() > MaxText {
		return nil, ErrNotText
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxText+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxText || !utf8.Valid(raw) || strings.IndexByte(string(raw), 0) >= 0 {
		return nil, ErrNotText
	}
	return &Text{Path: p, Content: string(raw), Modified: info.ModTime().UTC(), Size: info.Size()}, nil
}

// WriteText saves the editor's content. Expected is the modified time it was
// opened with; nil means a new file, which must not exist yet.
func (s *Session) WriteText(p, content string, expected *time.Time) (*Text, error) {
	info, err := s.client.Stat(p)
	switch {
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return nil, err
	case err == nil && expected == nil:
		return nil, ErrExists
	case err == nil && info.ModTime().Unix() != expected.Unix():
		return nil, ErrChanged
	case err != nil && expected != nil:
		return nil, ErrChanged
	}
	if _, err := s.Upload(context.Background(), p, strings.NewReader(content), int64(len(content)), true, nil); err != nil {
		return nil, err
	}
	saved, err := s.client.Stat(p)
	if err != nil {
		return nil, err
	}
	return &Text{Path: p, Modified: saved.ModTime().UTC(), Size: saved.Size()}, nil
}

// sized gives pkg/sftp the length it needs to write in parallel, and lets a
// cancelled transfer stop at the next read.
type sized struct {
	ctx     context.Context
	r       io.Reader
	size    int64
	counted func(int)
}

func (c *sized) Size() int64 { return c.size }

func (c *sized) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := c.r.Read(p)
	if n > 0 && c.counted != nil {
		c.counted(n)
	}
	return n, err
}

// Upload streams r to p. The bytes go to a temporary name beside the target and
// move into place only once complete, so a dropped connection never leaves half
// a file where a good one was. A replaced file keeps its mode.
func (s *Session) Upload(ctx context.Context, p string, r io.Reader, size int64, overwrite bool, counted func(int)) (int64, error) {
	if p == "/" {
		return 0, ErrRoot
	}
	var mode *fs.FileMode
	if info, err := s.client.Stat(p); err == nil {
		if info.IsDir() {
			return 0, fmt.Errorf("%s is a folder", p)
		}
		if !overwrite {
			return 0, ErrExists
		}
		m := info.Mode()
		mode = &m
	} else if s.Exists(p) && !overwrite {
		return 0, ErrExists
	}
	dir, name := path.Split(p)
	if err := s.client.MkdirAll(dir); err != nil {
		return 0, err
	}
	temp := path.Join(dir, "."+name+".homehub-part-"+newID()[:8])
	f, err := s.client.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return 0, err
	}
	written, err := f.ReadFrom(&sized{ctx: ctx, r: r, size: size, counted: counted})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && size >= 0 && written != size {
		err = io.ErrUnexpectedEOF
	}
	if err == nil && mode != nil {
		err = s.client.Chmod(temp, *mode)
	}
	if err == nil {
		err = s.replace(temp, p)
	}
	if err != nil {
		_ = s.client.Remove(temp)
		return 0, err
	}
	return written, nil
}

// RemoveTree deletes a file, or a folder with everything under it. Links are
// removed, never followed: a link to / must cost one link, not the machine.
func (s *Session) RemoveTree(ctx context.Context, p string, each func()) error {
	if p == "/" {
		return ErrRoot
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := s.client.Lstat(p)
	if err != nil {
		return err
	}
	if info.IsDir() {
		children, err := s.client.ReadDir(p)
		if err != nil {
			return err
		}
		for _, child := range children {
			if err := s.RemoveTree(ctx, path.Join(p, child.Name()), each); err != nil {
				return err
			}
		}
		if err := s.client.RemoveDirectory(p); err != nil {
			return err
		}
	} else if err := s.client.Remove(p); err != nil {
		return err
	}
	if each != nil {
		each()
	}
	return nil
}

// Walk visits a tree without following links, parents before children.
func (s *Session) Walk(ctx context.Context, root string, visit func(p string, info fs.FileInfo) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := s.client.Lstat(root)
	if err != nil {
		return err
	}
	if err := visit(root, info); err != nil {
		return err
	}
	if !info.IsDir() {
		return nil
	}
	children, err := s.client.ReadDir(root)
	if err != nil {
		return err
	}
	for _, child := range children {
		if err := s.Walk(ctx, path.Join(root, child.Name()), visit); err != nil {
			return err
		}
	}
	return nil
}

// Zip streams trees into w, each under its own name. Links and special files
// stay out: following one could pull the whole disk into the archive.
func (s *Session) Zip(ctx context.Context, w io.Writer, roots []string) error {
	archive := zip.NewWriter(w)
	for _, root := range roots {
		base := path.Dir(root)
		err := s.Walk(ctx, root, func(p string, info fs.FileInfo) error {
			name := strings.TrimPrefix(strings.TrimPrefix(p, base), "/")
			if name == "" || !(info.IsDir() || info.Mode().IsRegular()) {
				return nil
			}
			header, err := zip.FileInfoHeader(info)
			if err != nil {
				return err
			}
			header.Name = name
			header.Method = zip.Deflate
			if info.IsDir() {
				header.Name += "/"
				header.Method = zip.Store
			}
			entry, err := archive.CreateHeader(header)
			if err != nil || info.IsDir() {
				return err
			}
			f, err := s.client.Open(p)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(entry, f)
			return err
		})
		if err != nil {
			return err
		}
	}
	return archive.Close()
}
