package caddy

import "testing"

func TestCFNormalizeName(t *testing.T) {
	zone := "homehub.example.com"
	cases := []struct{ in, want string }{
		{"@", "homehub.example.com"},
		{"", "homehub.example.com"},
		{"homehub.example.com", "homehub.example.com"},
		{"amp", "amp.homehub.example.com"},
		{"AMP", "amp.homehub.example.com"},
		{"amp.homehub.example.com", "amp.homehub.example.com"},
		{"amp.homehub.example.com.", "amp.homehub.example.com"},
		{"deep.sub", "deep.sub.homehub.example.com"},
		{"*", "*.homehub.example.com"},
	}
	for _, c := range cases {
		if got := CFNormalizeName(c.in, zone); got != c.want {
			t.Errorf("CFNormalizeName(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestCFAutoType(t *testing.T) {
	cases := []struct{ in, want string }{
		{"192.168.1.67", "A"},
		{"2001:db8::1", "AAAA"},
		{"myhost.ddns.net", "CNAME"},
		{"caddy.local", "CNAME"},
	}
	for _, c := range cases {
		if got := CFAutoType(c.in); got != c.want {
			t.Errorf("CFAutoType(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
