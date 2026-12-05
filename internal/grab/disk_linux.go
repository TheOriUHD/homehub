package grab

import (
	"path/filepath"
	"syscall"
)

// freeBytes is the space available to unprivileged writers at path, or at its
// nearest existing parent when path itself is not created yet.
func freeBytes(path string) (uint64, bool) {
	for {
		var st syscall.Statfs_t
		if err := syscall.Statfs(path, &st); err == nil {
			return st.Bavail * uint64(st.Bsize), true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return 0, false
		}
		path = parent
	}
}
