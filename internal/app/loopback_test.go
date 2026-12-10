package app

import "testing"

func TestLoopbackURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://127.0.0.1:8080":       true,
		"http://localhost:8080":       true,
		"http://[::1]:8080":           true,
		"https://homehub.example.com": false,
		"http://192.168.1.5:8080":     false,
	} {
		if got := loopbackURL(raw); got != want {
			t.Errorf("%s: %v", raw, got)
		}
	}
}
