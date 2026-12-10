package httpserver

import "net/http"

// demoWritable are the only state-changing calls a demo allows: signing in
// to the demo account and signing out again.
var demoWritable = map[string]bool{
	"POST /api/auth/demo":   true,
	"POST /api/auth/logout": true,
}

// demoReadOnly answers every change in a demo with 403 demo_read_only, before
// any handler runs. Reads (GET, HEAD, OPTIONS) pass, the WebSocket upgrade
// included.
func demoReadOnly(enabled bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if !enabled {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}
			if demoWritable[r.Method+" "+r.URL.Path] {
				next.ServeHTTP(w, r)
				return
			}
			writeJSONError(w, http.StatusForbidden, "demo_read_only", "this is a read-only demo; changes are turned off")
		})
	}
}
