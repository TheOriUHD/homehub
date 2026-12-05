package upstream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBaseNormalizes(t *testing.T) {
	cases := map[string]string{
		"192.168.1.5:9090":           "http://192.168.1.5:9090",
		"https://git.lan/":           "https://git.lan",
		" https://git.lan/forgejo/ ": "https://git.lan/forgejo",
	}
	for in, want := range cases {
		got, err := Base(Options{Address: in, DefaultScheme: "http", Example: "x"})
		if err != nil || got != want {
			t.Errorf("Base(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "ftp://x", "http://"} {
		if _, err := Base(Options{Address: bad, DefaultScheme: "http", Example: "x"}); err == nil {
			t.Errorf("Base(%q) accepted", bad)
		}
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	var hits int
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer other.Close()
	srv := httptest.NewServer(http.RedirectHandler(other.URL+"/stolen", http.StatusFound))
	defer srv.Close()
	c, err := New(Options{Product: "X", Address: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	c.Header.Set("x-api-key", "secret")
	err = c.GetJSON(context.Background(), "/graphql", nil)
	if err == nil || !strings.Contains(err.Error(), "use that address") {
		t.Fatalf("err = %v", err)
	}
	if hits != 0 {
		t.Fatal("the key followed the redirect to another host")
	}
}

func TestSelfSignedNeedsTheOption(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("{}")) }))
	defer srv.Close()
	strict, _ := New(Options{Product: "X", Address: srv.URL})
	err := strict.GetJSON(context.Background(), "/", nil)
	if err == nil || !strings.Contains(Friendly(err), "Skip TLS verification") {
		t.Fatalf("strict client: %v", err)
	}
	relaxed, _ := New(Options{Product: "X", Address: srv.URL, InsecureTLS: true})
	if err := relaxed.GetJSON(context.Background(), "/", nil); err != nil {
		t.Fatalf("relaxed client: %v", err)
	}
}

func TestAuthFailureCarriesTheHint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(401) }))
	defer srv.Close()
	c, _ := New(Options{Product: "X", Address: srv.URL, AuthHint: "check the token"})
	err := c.GetJSON(context.Background(), "/", nil)
	if err == nil || !strings.Contains(err.Error(), "check the token") || !IsStatus(err, 401) {
		t.Fatalf("err = %v", err)
	}
}

func TestCacheKeepsFailuresAndExpires(t *testing.T) {
	var c Cache[int]
	calls := 0
	fail := func(context.Context) (int, error) { calls++; return 0, errors.New("down") }
	ctx, cancel := context.WithCancel(context.Background())
	for range 3 {
		if _, err := c.Get(ctx, time.Minute, fail); err == nil {
			t.Fatal("no error")
		}
	}
	if calls != 1 {
		t.Fatalf("calls = %d, a kept failure must not refetch", calls)
	}
	// A shared fetch outlives the request that happened to start it.
	cancel()
	var seen error
	v, err := c.Get(ctx, 0, func(ctx context.Context) (int, error) { seen = ctx.Err(); return 7, nil })
	if v != 7 || err != nil || seen != nil {
		t.Fatalf("v=%d err=%v seen=%v", v, err, seen)
	}
}
