package grab

import (
	"strings"
	"testing"
)

func TestNormalizeXCookies(t *testing.T) {
	if _, err := NormalizeXCookies("auth_token=abc"); err == nil {
		t.Fatal("ct0 missing should fail")
	}
	got, err := NormalizeXCookies("guest_id=1; auth_token=abc; ct0=def")
	if err != nil || !strings.Contains(got, ".x.com\tTRUE\t/\tTRUE\t0\tauth_token\tabc") {
		t.Fatalf("header form: %q %v", got, err)
	}
	txt := "# Netscape\n.x.com\tTRUE\t/\tTRUE\t0\tauth_token\tabc\n.x.com\tTRUE\t/\tTRUE\t0\tct0\tdef\n.reddit.com\tTRUE\t/\tTRUE\t0\treddit_session\tz\n"
	got, err = NormalizeXCookies(txt)
	if err != nil || strings.Contains(got, "reddit") || !strings.Contains(got, "ct0\tdef") {
		t.Fatalf("cookies.txt: %q %v", got, err)
	}
	if len(cookieLines(txt)) != 1 {
		t.Fatal("reddit lines must stay Reddit-only")
	}
}
