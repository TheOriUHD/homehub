package api

import "testing"

func TestAttachmentNameCannotBreakTheHeader(t *testing.T) {
	cases := map[string]string{
		"report.pdf":         `attachment; filename="report.pdf"; filename*=UTF-8''report.pdf`,
		"bäm \"x\".txt":      `attachment; filename="b_m _x_.txt"; filename*=UTF-8''b%C3%A4m%20%22x%22.txt`,
		"a\r\nSet-Cookie: x": `attachment; filename="a__Set-Cookie: x"; filename*=UTF-8''a%0D%0ASet-Cookie%3A%20x`,
	}
	for name, want := range cases {
		if got := attachmentName(name); got != want {
			t.Errorf("attachmentName(%q) = %s", name, got)
		}
	}
}
