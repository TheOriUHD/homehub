package auth

import (
	"strings"
	"testing"
)

func TestSafeNext(t *testing.T) {
	kept := []string{
		"/overview",
		"/",
		"/account",
		"/calendar?view=week&d=2026-10-31",
		"/docs/a.b/c#section",
		"/search?q=//not-a-host",
		"/search?q=a/../b",
		"/files/%C3%A4",
	}
	for _, next := range kept {
		if got := SafeNext(next); got != next {
			t.Errorf("SafeNext(%q) = %q, want it kept", next, got)
		}
	}
	refused := []string{
		"",
		"overview",
		"//evil.example",
		"///evil.example",
		"/\\evil.example",
		"\\\\evil.example",
		"/foo\\bar",
		"https://evil.example",
		"HTTPS://evil.example/x",
		"javascript:alert(1)",
		"data:text/html,x",
		"mailto:a@b",
		" /overview",
		"\t/overview",
		"/\t/evil.example",
		"/\n/evil.example",
		"/foo\r\nSet-Cookie: a=b",
		"/foo\x00bar",
		"/foo\x7fbar",
		"/%2Fevil.example",
		"/%2f/evil.example",
		"/%5Cevil.example",
		"/%09/evil.example",
		"/%0d%0aSet-Cookie:a",
		"/..//evil.example",
		"/a/../../evil",
		"/./x",
		"/%2e%2e/x",
		"/%zz",
		"/" + strings.Repeat("a", maxNextLength),
	}
	for _, next := range refused {
		if got := SafeNext(next); got != DefaultNext {
			t.Errorf("SafeNext(%q) = %q, want %q", next, got, DefaultNext)
		}
	}
}
