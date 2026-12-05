// Package upstreamtest serves recorded upstream answers to the driver tests.
package upstreamtest

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Reply is one recorded answer. Code defaults to 200.
type Reply struct {
	Code int
	Body string
}

// Server replays fixtures keyed by path, query included when the fixture cares.
// Any method that could change state fails the test, so every driver test also
// proves the driver is read-only. AllowQuery admits the POST that GraphQL
// needs, and fails on a mutation.
type Server struct {
	*httptest.Server
	mu         sync.Mutex
	routes     map[string]Reply
	AllowQuery string
	// Router, when set, answers an allowed query by its body.
	Router func(body string) Reply
	// Seen records the headers of the last request.
	Seen http.Header
}

// Serve starts a server for routes.
func Serve(t *testing.T, routes map[string]Reply) *Server {
	t.Helper()
	s := &Server{routes: routes}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.Seen = r.Header.Clone()
		if r.Method != http.MethodGet {
			body, _ := io.ReadAll(r.Body)
			if r.Method != http.MethodPost || r.URL.Path != s.AllowQuery || strings.Contains(string(body), "mutation") {
				t.Errorf("write to upstream: %s %s %s", r.Method, r.URL, body)
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			if s.Router != nil {
				_, _ = w.Write([]byte(s.Router(string(body)).Body))
				return
			}
		}
		reply, ok := s.routes[r.URL.RequestURI()]
		if !ok {
			reply, ok = s.routes[r.URL.Path]
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if reply.Code != 0 {
			w.WriteHeader(reply.Code)
		}
		_, _ = w.Write([]byte(reply.Body))
	}))
	t.Cleanup(s.Close)
	return s
}

// Set replaces one route.
func (s *Server) Set(path string, reply Reply) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes[path] = reply
}
