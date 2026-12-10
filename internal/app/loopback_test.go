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

func TestAdvertTXT(t *testing.T) {
	has := func(txt []string, want string) bool {
		for _, v := range txt {
			if v == want {
				return true
			}
		}
		return false
	}
	txt := advertTXT("https://hub.example.com/", "http://127.0.0.1:8080", "")
	if !has(txt, "url=https://hub.example.com") || !has(txt, "scheme=https") {
		t.Fatalf("advertise url: %v", txt)
	}
	txt = advertTXT("", "http://127.0.0.1:8080", "Home")
	if has(txt, "url=http://127.0.0.1:8080") || !has(txt, "scheme=http") || !has(txt, "name=Home") {
		t.Fatalf("loopback app url: %v", txt)
	}
	txt = advertTXT("", "https://app.example.com", "")
	if !has(txt, "url=https://app.example.com") || !has(txt, "scheme=https") {
		t.Fatalf("app url: %v", txt)
	}
}
