package unraid

import "testing"

func TestFlashIsBoot(t *testing.T) {
	name, cache := "flash", "cache"
	if r := toDisk(arrayDisk{Name: &name, Type: "CACHE"}).Role; r != "BOOT" {
		t.Fatalf("flash role %q", r)
	}
	if r := toDisk(arrayDisk{Name: &cache, Type: "CACHE"}).Role; r != "CACHE" {
		t.Fatalf("cache role %q", r)
	}
}
