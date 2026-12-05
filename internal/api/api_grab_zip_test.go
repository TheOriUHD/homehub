package api

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The measured length is the length written, and the archive opens with the
// right contents, including a non-ASCII name.
func TestZipLengthIsExact(t *testing.T) {
	dir := t.TempDir()
	var entries []zipEntry
	for i, body := range []string{"hello", "", string(bytes.Repeat([]byte("x"), 70000))} {
		p := filepath.Join(dir, "f"+string(rune('a'+i)))
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		crc, err := fileCRC(p, int64(len(body)))
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, zipEntry{p, []string{"a.mp4", "Größe é.mp4", "c.mp4"}[i], int64(len(body)), time.Now(), crc})
	}
	var cw countWriter
	if err := writeZip(&cw, entries, false); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := writeZip(&buf, entries, true); err != nil {
		t.Fatal(err)
	}
	if int64(buf.Len()) != cw.n {
		t.Fatalf("measured %d, wrote %d", cw.n, buf.Len())
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for i, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		var got bytes.Buffer
		if _, err := got.ReadFrom(rc); err != nil {
			t.Fatalf("%s: %v", f.Name, err)
		}
		if int64(got.Len()) != entries[i].size || f.Name != entries[i].name {
			t.Fatalf("entry %d: %q %d", i, f.Name, got.Len())
		}
	}
}
