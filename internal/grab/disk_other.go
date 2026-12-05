//go:build !linux

package grab

// freeBytes is unknown off Linux; the guard is skipped.
func freeBytes(string) (uint64, bool) { return 0, false }
