package patchpilot

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestAptKernelPending runs the real sh snippet against a fake /boot, a fake
// pin file and a fake uname.
func TestAptKernelPending(t *testing.T) {
	cases := []struct {
		name    string
		running string
		boot    []string
		pin     string
		want    bool
	}{
		{"proxmox new kernel", "6.14.8-2-pve", []string{"6.14.8-2-pve", "7.0.14-30-pve"}, "", true},
		{"proxmox up to date", "7.0.14-30-pve", []string{"6.14.8-2-pve", "7.0.14-30-pve"}, "", false},
		{"proxmox same major, newer abi", "6.8.12-4-pve", []string{"6.8.12-4-pve", "6.8.12-11-pve"}, "", true},
		{"pinned to running", "6.14.8-2-pve", []string{"6.14.8-2-pve", "7.0.14-30-pve"}, "6.14.8-2-pve", false},
		{"pinned to other", "7.0.14-30-pve", []string{"6.14.8-2-pve", "7.0.14-30-pve"}, "6.14.8-2-pve", true},
		{"debian new kernel", "6.12.48+deb13-amd64", []string{"6.12.48+deb13-amd64", "6.12.57+deb13-amd64"}, "", true},
		{"debian current", "6.12.57+deb13-amd64", []string{"6.12.48+deb13-amd64", "6.12.57+deb13-amd64"}, "", false},
		{"other flavour ignored", "6.12.57+deb13-cloud-amd64", []string{"6.12.57+deb13-cloud-amd64", "6.12.99+deb13-amd64"}, "", false},
		{"running removed, only older left", "6.12.57+deb13-amd64", []string{"6.12.48+deb13-amd64"}, "", false},
		{"container, empty boot", "6.8.12-4-pve", nil, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			boot := filepath.Join(dir, "boot")
			bin := filepath.Join(dir, "bin")
			_ = os.MkdirAll(boot, 0o755)
			_ = os.MkdirAll(bin, 0o755)
			for _, k := range c.boot {
				_ = os.WriteFile(filepath.Join(boot, "vmlinuz-"+k), nil, 0o644)
				_ = os.WriteFile(filepath.Join(boot, "initrd.img-"+k), nil, 0o644)
			}
			_ = os.WriteFile(filepath.Join(bin, "uname"), []byte("#!/bin/sh\necho "+c.running+"\n"), 0o755)
			pin := filepath.Join(dir, "pin")
			if c.pin != "" {
				_ = os.WriteFile(pin, []byte(c.pin+"\n"), 0o644)
			}
			script := strings.NewReplacer("/boot", boot, "/etc/kernel/proxmox-boot-pin", pin).Replace(aptKernelPending)
			cmd := exec.Command("/bin/sh", "-c", script)
			cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
			err := cmd.Run()
			if got := err == nil; got != c.want {
				t.Fatalf("pending=%v want %v (%v)", got, c.want, err)
			}
		})
	}
}
