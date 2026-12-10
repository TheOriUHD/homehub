//go:build !linux

package discovery

const soReusePort = 0x200 // SO_REUSEPORT on the BSDs and macOS
