package httpserver

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDemoReadOnly(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	cases := []struct {
		method, path string
		want         int
	}{
		{"GET", "/api/integrations", http.StatusTeapot},
		{"HEAD", "/api/integrations", http.StatusTeapot},
		{"POST", "/api/auth/demo", http.StatusTeapot},
		{"POST", "/api/auth/logout", http.StatusTeapot},
		{"POST", "/api/auth/login", http.StatusForbidden},
		{"POST", "/api/integrations", http.StatusForbidden},
		{"DELETE", "/api/grabs", http.StatusForbidden},
		{"PUT", "/api/grab/reddit-login", http.StatusForbidden},
		{"PATCH", "/api/users/x", http.StatusForbidden},
	}
	h := demoReadOnly(true)(ok)
	for _, c := range cases {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.path, rec.Code, c.want)
		}
	}
	rec := httptest.NewRecorder()
	demoReadOnly(false)(ok).ServeHTTP(rec, httptest.NewRequest("POST", "/api/integrations", nil))
	if rec.Code != http.StatusTeapot {
		t.Fatalf("a real server was made read-only: %d", rec.Code)
	}
}
