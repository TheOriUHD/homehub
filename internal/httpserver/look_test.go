package httpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestSPAStampsTheLookOnEveryPageLoad(t *testing.T) {
	ui := fstest.MapFS{
		"index.html":    {Data: []byte(`<!doctype html><html lang="en"><head><script>x</script></head></html>`)},
		"assets/app.js": {Data: []byte(`js`)},
	}
	look := "classic"
	h := spaHandler(ui, func(context.Context) string { return look })
	get := func(path string) string {
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Body.String()
	}
	for _, path := range []string{"/", "/index.html", "/overview", "/systems/abc"} {
		if got := get(path); !strings.Contains(got, `<html data-look="classic" lang="en">`) {
			t.Fatalf("%s: %q lacks the look", path, got)
		}
	}
	look = "glass"
	if got := get("/"); !strings.Contains(got, `<html data-look="glass" lang="en">`) {
		t.Fatalf("switched look not served: %q", got)
	}
	// The inline script is byte for byte the same, so its CSP hash still holds.
	if got := get("/"); !strings.Contains(got, `<script>x</script>`) {
		t.Fatalf("script changed: %q", got)
	}
	// Anything else is never stamped.
	look = "console"
	if got := get("/overview"); !strings.Contains(got, `<html data-look="console" lang="en">`) {
		t.Fatalf("console look not served: %q", got)
	}
	look = `"><script>`
	if got := get("/"); strings.Contains(got, "data-look") {
		t.Fatalf("unknown look stamped: %q", got)
	}
	if got := get("/assets/app.js"); got != "js" {
		t.Fatalf("asset: %q", got)
	}
}
