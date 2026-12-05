package httpserver

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TheOriUHD/homehub/internal/api"
	"github.com/TheOriUHD/homehub/internal/audit"
	"github.com/TheOriUHD/homehub/internal/auth"
	"github.com/TheOriUHD/homehub/internal/db"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/vault"
)

// End to end through the real router, middleware, handlers, store and
// go-oidc, against an in-process provider. Database-backed: with
// HOMEHUB_DATABASE_URL set, the test creates its own database on that server,
// so it can count every user row and drop the email index to stage a state the
// schema otherwise forbids, without touching what the other packages share.

const (
	oidcClientID     = "homehub-client"
	oidcClientSecret = "s3cret-value"
)

// ---- fake provider ---------------------------------------------------------

type fakeOP struct {
	t   *testing.T
	srv *httptest.Server
	key *rsa.PrivateKey

	mu       sync.Mutex
	subject  string
	claims   map[string]any // merged over the defaults; a nil value deletes
	signWith *rsa.PrivateKey
	flows    map[string]opFlow
	// Records from the last authorize and token requests.
	authorize url.Values
	verifier  string
	secret    string
	redeemed  int
}

type opFlow struct {
	nonce, challenge, redirect string
}

func newFakeOP(t *testing.T) *fakeOP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	op := &fakeOP{t: t, key: key, flows: map[string]opFlow{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", op.discovery)
	mux.HandleFunc("GET /jwks", op.jwks)
	mux.HandleFunc("GET /authorize", op.authorizeHandler)
	mux.HandleFunc("POST /token", op.token)
	op.srv = httptest.NewServer(mux)
	t.Cleanup(op.srv.Close)
	return op
}

func (op *fakeOP) issuer() string { return op.srv.URL }

func (op *fakeOP) discovery(w http.ResponseWriter, _ *http.Request) {
	writeTestJSON(w, map[string]any{
		"issuer":                                op.issuer(),
		"authorization_endpoint":                op.issuer() + "/authorize",
		"token_endpoint":                        op.issuer() + "/token",
		"jwks_uri":                              op.issuer() + "/jwks",
		"id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported":      []string{"S256"},
	})
}

func (op *fakeOP) jwks(w http.ResponseWriter, _ *http.Request) {
	enc := base64.RawURLEncoding
	writeTestJSON(w, map[string]any{"keys": []map[string]any{{
		"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
		"n": enc.EncodeToString(op.key.N.Bytes()),
		"e": enc.EncodeToString(big.NewInt(int64(op.key.E)).Bytes()),
	}}})
}

func (op *fakeOP) authorizeHandler(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	code := uuid.NewString()
	op.mu.Lock()
	op.authorize = q
	op.flows[code] = opFlow{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), redirect: q.Get("redirect_uri")}
	op.mu.Unlock()
	back := url.Values{"code": {code}, "state": {q.Get("state")}}
	http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusFound)
}

func (op *fakeOP) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	op.mu.Lock()
	defer op.mu.Unlock()
	code := r.PostForm.Get("code")
	flow, ok := op.flows[code]
	delete(op.flows, code)
	verifier := r.PostForm.Get("code_verifier")
	sum := sha256.Sum256([]byte(verifier))
	if !ok || r.PostForm.Get("redirect_uri") != flow.redirect ||
		base64.RawURLEncoding.EncodeToString(sum[:]) != flow.challenge {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":"invalid_grant"}`)
		return
	}
	_, secret, basic := r.BasicAuth()
	if !basic {
		secret = r.PostForm.Get("client_secret")
	}
	op.verifier, op.secret = verifier, secret
	op.redeemed++
	now := time.Now()
	claims := map[string]any{
		"iss": op.issuer(), "sub": op.subject, "aud": oidcClientID,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(), "nonce": flow.nonce,
	}
	for k, v := range op.claims {
		if v == nil {
			delete(claims, k)
		} else {
			claims[k] = v
		}
	}
	signer := op.key
	if op.signWith != nil {
		signer = op.signWith
	}
	writeTestJSON(w, map[string]any{
		"access_token": "at", "token_type": "Bearer", "expires_in": 3600,
		"id_token": signRS256(op.t, signer, claims),
	})
}

func signRS256(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	t.Helper()
	enc := base64.RawURLEncoding
	header, _ := json.Marshal(map[string]any{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	payload, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	signing := enc.EncodeToString(header) + "." + enc.EncodeToString(payload)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + enc.EncodeToString(sig)
}

func writeTestJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// ---- harness ---------------------------------------------------------------

// oidcEnv is one HomeHub in front of one provider, on the test's own database.
type oidcEnv struct {
	t    *testing.T
	pool *pgxpool.Pool
	st   *store.Store
	set  *settings.Service
	vlt  *vault.Vault
	auth *auth.Service
	op   *fakeOP
	srv  *httptest.Server
}

func oidcDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()
	base := os.Getenv("HOMEHUB_DATABASE_URL")
	if base == "" {
		t.Skip("HOMEHUB_DATABASE_URL not set")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() { _ = admin.Close(ctx) })
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	name := "hh_oidc_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "create database "+name); err != nil {
		t.Skipf("cannot create a scratch database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "drop database "+name+" with (force)"); err != nil {
			t.Errorf("drop scratch database: %v", err)
		}
	})
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	if err := db.Migrate(ctx, u.String(), slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func newOIDCEnv(t *testing.T, pool *pgxpool.Pool) *oidcEnv {
	t.Helper()
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := store.New(pool)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	vlt, err := vault.Open(pool, t.TempDir(), base64.StdEncoding.EncodeToString(key), logger)
	if err != nil {
		t.Fatal(err)
	}
	if err := vlt.Seal(ctx, auth.OIDCVaultScope, auth.OIDCSecretName, []byte(oidcClientSecret)); err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	aud := audit.New(st, logger)
	authSvc := auth.New(st, vlt, aud, set, logger)
	engine := rbac.NewEngine(st)
	apiSrv := api.NewServer(st, authSvc, engine, aud, set, nil, nil, vlt, nil, nil, nil, nil, nil, nil, nil, nil, t.TempDir(), logger)
	srv := httptest.NewServer(Handler(Deps{Logger: logger, Auth: authSvc, API: apiSrv, Settings: set}))
	t.Cleanup(srv.Close)
	op := newFakeOP(t)
	env := &oidcEnv{t: t, pool: pool, st: st, set: set, vlt: vlt, auth: authSvc, op: op, srv: srv}
	if err := set.SetAppURL(ctx, srv.URL); err != nil {
		t.Fatal(err)
	}
	env.configure(true)
	return env
}

func (e *oidcEnv) configure(enabled bool) {
	e.t.Helper()
	err := e.set.SetOIDC(context.Background(), settings.OIDCConfig{
		Enabled: enabled, IssuerURL: e.op.issuer(), ClientID: oidcClientID, ButtonLabel: "Pocket ID",
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e *oidcEnv) user(email string) *store.User {
	e.t.Helper()
	hash := "not-a-real-hash"
	var addr *string
	if email != "" {
		addr = &email
	}
	u, err := e.st.CreateUser(context.Background(), "u-"+uuid.NewString()[:8], "Test", addr, &hash, false)
	if err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e *oidcEnv) passwordlessUser() *store.User {
	e.t.Helper()
	u := e.user("")
	if _, err := e.pool.Exec(context.Background(), `update users set password_hash = null where id = $1`, u.ID); err != nil {
		e.t.Fatal(err)
	}
	return u
}

func (e *oidcEnv) link(u *store.User, subject string) *store.UserIdentity {
	e.t.Helper()
	row, err := e.st.LinkUserIdentity(context.Background(), u.ID, e.op.issuer(), subject)
	if err != nil {
		e.t.Fatal(err)
	}
	return row
}

func (e *oidcEnv) identities(u *store.User) int {
	e.t.Helper()
	rows, err := e.st.ListUserIdentities(context.Background(), u.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return len(rows)
}

func (e *oidcEnv) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// browser is a cookie jar that stops at every redirect, so each hop of the
// flow can be inspected or tampered with.
type browser struct {
	t      *testing.T
	client *http.Client
}

func (e *oidcEnv) browser() *browser {
	jar, err := cookiejar.New(nil)
	if err != nil {
		e.t.Fatal(err)
	}
	return &browser{t: e.t, client: &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// signedIn returns a browser holding a real session for u.
func (e *oidcEnv) signedIn(u *store.User) *browser {
	e.t.Helper()
	token, _, err := e.auth.IssueSession(context.Background(), u.ID, "127.0.0.1", "test")
	if err != nil {
		e.t.Fatal(err)
	}
	b := e.browser()
	base, _ := url.Parse(e.srv.URL)
	b.client.Jar.SetCookies(base, []*http.Cookie{{Name: api.SessionCookie, Value: token, Path: "/"}})
	return b
}

func (b *browser) get(target string, headers ...string) *http.Response {
	b.t.Helper()
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		b.t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	_ = res.Body.Close()
	return res
}

func (b *browser) send(method, target, body string, headers ...string) (*http.Response, string) {
	b.t.Helper()
	req, err := http.NewRequest(method, target, strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := b.client.Do(req)
	if err != nil {
		b.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res, string(raw)
}

func location(t *testing.T, res *http.Response) string {
	t.Helper()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("status %d, want a redirect", res.StatusCode)
	}
	return res.Header.Get("Location")
}

// start runs the start endpoint and returns the provider authorize URL.
func (e *oidcEnv) start(b *browser, next string) string {
	e.t.Helper()
	target := e.srv.URL + "/api/auth/oidc/start"
	if next != "" {
		target += "?next=" + url.QueryEscape(next)
	}
	to := location(e.t, b.get(target))
	if !strings.HasPrefix(to, e.op.issuer()+"/authorize") {
		e.t.Fatalf("start went to %q, not the provider", to)
	}
	return to
}

// visitProvider returns the callback URL the provider sends the browser to.
func (e *oidcEnv) visitProvider(b *browser, authorize string) string {
	e.t.Helper()
	return location(e.t, b.get(authorize))
}

// login runs a whole flow and returns where the callback sent the browser.
func (e *oidcEnv) login(b *browser, subject string, claims map[string]any, next string) string {
	e.t.Helper()
	e.op.mu.Lock()
	e.op.subject, e.op.claims = subject, claims
	e.op.mu.Unlock()
	return location(e.t, b.get(e.visitProvider(b, e.start(b, next))))
}

func (b *browser) signedInAs(base string) string {
	b.t.Helper()
	res, body := b.send(http.MethodGet, base+"/api/auth/me", "")
	if res.StatusCode != http.StatusOK {
		return ""
	}
	var me struct {
		User struct {
			Username string `json:"username"`
		} `json:"user"`
	}
	if err := json.Unmarshal([]byte(body), &me); err != nil {
		b.t.Fatal(err)
	}
	return me.User.Username
}

func wantRefusal(t *testing.T, got, page, code string) {
	t.Helper()
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	if u.Host != "" || u.Path != page || u.Query().Get("oidcError") != code {
		t.Fatalf("went to %q, want %s with oidcError=%s", got, page, code)
	}
}

// ---- the tests -------------------------------------------------------------

func TestOIDC(t *testing.T) {
	pool := oidcDatabase(t)
	ctx := context.Background()
	ownedUsers := func() int {
		var n int
		if err := pool.QueryRow(ctx, `select count(*) from users`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Whatever the flow does, the only users are the ones the tests made.
	var created int
	var countMu sync.Mutex
	track := func(n int) {
		countMu.Lock()
		created += n
		countMu.Unlock()
	}
	t.Cleanup(func() {
		if got := ownedUsers(); got != created {
			t.Errorf("%d user rows exist, the tests created %d: OIDC created an account", got, created)
		}
	})

	run := func(name string, users int, fn func(t *testing.T, e *oidcEnv)) {
		t.Run(name, func(t *testing.T) {
			track(users)
			fn(t, newOIDCEnv(t, pool))
		})
	}

	run("known identity signs in, audited as oidc, skipping the second factor", 1, func(t *testing.T, e *oidcEnv) {
		u := e.user("known@example.test")
		e.link(u, "sub-known")
		if err := e.st.UpsertTOTP(ctx, u.ID, []byte("sealed")); err != nil {
			t.Fatal(err)
		}
		if err := e.st.ConfirmTOTP(ctx, u.ID); err != nil {
			t.Fatal(err)
		}
		b := e.browser()
		if got := e.login(b, "sub-known", nil, "/calendar?view=week"); got != "/calendar?view=week" {
			t.Fatalf("landed on %q", got)
		}
		if got := b.signedInAs(e.srv.URL); got != u.Username {
			t.Fatalf("signed in as %q, want %q", got, u.Username)
		}
		if n := e.count(`select count(*) from audit_log where action = 'auth.login' and outcome = 'success'
			and actor_id = $1 and detail->>'method' = 'oidc'`, u.ID); n != 1 {
			t.Fatalf("%d audit rows with method oidc", n)
		}
		// The second sign-in email claim is irrelevant once the identity is known.
		if got := e.login(e.browser(), "sub-known", map[string]any{"email": "someone-else@example.test"}, ""); got != auth.DefaultNext {
			t.Fatalf("default landing was %q", got)
		}
	})

	run("cookies survive the provider's redirect", 1, func(t *testing.T, e *oidcEnv) {
		u := e.user("")
		e.link(u, "sub-cookie")
		b := e.browser()
		startRes := b.get(e.srv.URL + "/api/auth/oidc/start")
		var flow *http.Cookie
		for _, c := range startRes.Cookies() {
			if c.Name == "homehub_oidc" {
				flow = c
			}
		}
		if flow == nil || !flow.HttpOnly || flow.SameSite != http.SameSiteLaxMode || flow.MaxAge <= 0 || flow.MaxAge > 600 {
			t.Fatalf("flow cookie = %+v", flow)
		}
		e.op.subject = "sub-cookie"
		res := b.get(e.visitProvider(b, location(t, startRes)))
		var session *http.Cookie
		for _, c := range res.Cookies() {
			if c.Name == api.SessionCookie {
				session = c
			}
			if c.Name == "homehub_oidc" && c.MaxAge >= 0 {
				t.Fatalf("flow cookie not cleared: %+v", c)
			}
		}
		if session == nil || !session.HttpOnly || session.SameSite != http.SameSiteLaxMode {
			t.Fatalf("session cookie = %+v", session)
		}
		if res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("callback is cacheable: %q", res.Header.Get("Cache-Control"))
		}
	})

	run("verified email links once, case-insensitively, then sign-ins use the identity", 1, func(t *testing.T, e *oidcEnv) {
		u := e.user("Mixed.Case@Example.test")
		got := e.login(e.browser(), "sub-link", map[string]any{"email": "mixed.case@example.TEST", "email_verified": true}, "")
		if got != auth.DefaultNext {
			t.Fatalf("landed on %q", got)
		}
		if n := e.identities(u); n != 1 {
			t.Fatalf("%d identities", n)
		}
		b := e.browser()
		if got := e.login(b, "sub-link", map[string]any{"email": "changed@example.test"}, ""); got != auth.DefaultNext {
			t.Fatalf("second sign-in went to %q", got)
		}
		if b.signedInAs(e.srv.URL) != u.Username || e.identities(u) != 1 {
			t.Fatal("second sign-in did not use the existing link")
		}
	})

	run("a user already linked here is not linked to a second subject by email", 1, func(t *testing.T, e *oidcEnv) {
		u := e.user("reassigned@example.test")
		e.link(u, "sub-original")
		b := e.browser()
		got := e.login(b, "sub-new-owner-of-the-address", map[string]any{"email": "reassigned@example.test", "email_verified": true}, "")
		wantRefusal(t, got, "/login", auth.OIDCNoAccount)
		if e.identities(u) != 1 || b.signedInAs(e.srv.URL) != "" {
			t.Fatal("an email match added a second subject or signed in")
		}
	})

	for name, verified := range map[string]any{
		"missing":     nil,
		"false":       false,
		"string true": "true",
		"number one":  1,
		"string TRUE": "TRUE",
		"object":      map[string]any{"value": true},
	} {
		run("email_verified "+name+" does not link", 1, func(t *testing.T, e *oidcEnv) {
			email := "unverified-" + uuid.NewString()[:8] + "@example.test"
			u := e.user(email)
			b := e.browser()
			got := e.login(b, "sub-"+email, map[string]any{"email": email, "email_verified": verified}, "")
			wantRefusal(t, got, "/login", auth.OIDCNoAccount)
			if e.identities(u) != 0 || b.signedInAs(e.srv.URL) != "" {
				t.Fatal("an unverified email linked or signed in")
			}
		})
	}

	run("two users with one email", 2, func(t *testing.T, e *oidcEnv) {
		if _, err := pool.Exec(ctx, `drop index users_email_key`); err != nil {
			t.Fatal(err)
		}
		a := e.user("twins@example.test")
		b := e.user("TWINS@example.test")
		t.Cleanup(func() {
			if _, err := pool.Exec(ctx, `delete from users where id = any($1)`, []uuid.UUID{a.ID, b.ID}); err != nil {
				t.Fatal(err)
			}
			track(-2)
			if _, err := pool.Exec(ctx, `create unique index users_email_key on users (lower(email)) where email is not null`); err != nil {
				t.Fatal(err)
			}
		})
		got := e.login(e.browser(), "sub-twins", map[string]any{"email": "twins@example.test", "email_verified": true}, "")
		wantRefusal(t, got, "/login", auth.OIDCNoAccount)
		if e.identities(a)+e.identities(b) != 0 {
			t.Fatal("linked one of two users sharing an email")
		}
	})

	run("no matching user is refused and nothing is created", 0, func(t *testing.T, e *oidcEnv) {
		before := ownedUsers()
		email := "nobody-" + uuid.NewString()[:8] + "@example.test"
		got := e.login(e.browser(), "sub-nobody", map[string]any{
			"email": email, "email_verified": true, "name": "Nobody", "preferred_username": "nobody",
		}, "/calendar")
		wantRefusal(t, got, "/login", auth.OIDCNoAccount)
		if !strings.Contains(got, "next=%2Fcalendar") {
			t.Fatalf("the refusal lost next: %q", got)
		}
		if ownedUsers() != before || e.count(`select count(*) from user_identities where subject = 'sub-nobody'`) != 0 {
			t.Fatal("a refused sign-in left a row behind")
		}
	})

	run("no email at all is refused", 0, func(t *testing.T, e *oidcEnv) {
		wantRefusal(t, e.login(e.browser(), "sub-noemail", map[string]any{"email_verified": true}, ""), "/login", auth.OIDCNoAccount)
	})

	run("disabled user is refused, by identity and by email", 2, func(t *testing.T, e *oidcEnv) {
		linked := e.user("")
		e.link(linked, "sub-disabled")
		byEmail := e.user("disabled@example.test")
		for _, u := range []*store.User{linked, byEmail} {
			if err := e.st.SetUserStatus(ctx, u.ID, "disabled"); err != nil {
				t.Fatal(err)
			}
		}
		b := e.browser()
		wantRefusal(t, e.login(b, "sub-disabled", nil, ""), "/login", auth.OIDCAccountUnavailable)
		wantRefusal(t, e.login(b, "sub-disabled-2", map[string]any{"email": "disabled@example.test", "email_verified": true}, ""),
			"/login", auth.OIDCAccountUnavailable)
		if e.identities(byEmail) != 0 {
			t.Fatal("linked a disabled user")
		}
		if b.signedInAs(e.srv.URL) != "" {
			t.Fatal("disabled user holds a session")
		}
	})

	run("locked user is refused", 1, func(t *testing.T, e *oidcEnv) {
		u := e.user("")
		e.link(u, "sub-locked")
		if _, err := pool.Exec(ctx, `update users set locked_until = now() + interval '10 minutes' where id = $1`, u.ID); err != nil {
			t.Fatal(err)
		}
		wantRefusal(t, e.login(e.browser(), "sub-locked", nil, ""), "/login", auth.OIDCAccountUnavailable)
	})

	run("bad state is refused and a state works once", 1, func(t *testing.T, e *oidcEnv) {
		u := e.user("")
		e.link(u, "sub-state")
		e.op.subject = "sub-state"
		b := e.browser()
		back := e.visitProvider(b, e.start(b, ""))
		parsed, _ := url.Parse(back)
		q := parsed.Query()
		good := q.Get("state")

		q.Set("state", "forged")
		parsed.RawQuery = q.Encode()
		wantRefusal(t, location(t, b.get(parsed.String())), "/login", auth.OIDCFailed)

		q.Del("state")
		parsed.RawQuery = q.Encode()
		wantRefusal(t, location(t, b.get(parsed.String())), "/login", auth.OIDCFailed)
		if good == "" || e.op.redeemed != 0 {
			t.Fatalf("code redeemed before state was checked (%d)", e.op.redeemed)
		}

		// A finished flow cannot be replayed, even from a browser with no cookie.
		first := e.login(b, "sub-state", nil, "")
		if first != auth.DefaultNext {
			t.Fatalf("clean flow went to %q", first)
		}
		replay := e.browser()
		authorize := e.start(replay, "")
		callback := e.visitProvider(replay, authorize)
		if got := location(t, replay.get(callback)); got != auth.DefaultNext {
			t.Fatalf("flow went to %q", got)
		}
		fresh := e.browser()
		wantRefusal(t, location(t, fresh.get(callback)), "/login", auth.OIDCFailed)
	})

	run("a callback in another browser is refused", 1, func(t *testing.T, e *oidcEnv) {
		u := e.user("")
		e.link(u, "sub-binding")
		e.op.subject = "sub-binding"
		victim, attacker := e.browser(), e.browser()
		callback := e.visitProvider(attacker, e.start(attacker, ""))
		wantRefusal(t, location(t, victim.get(callback)), "/login", auth.OIDCFailed)
		if victim.signedInAs(e.srv.URL) != "" || e.op.redeemed != 0 {
			t.Fatal("a flow finished without the browser that started it")
		}
		// That attempt spent the state, so the flow cannot be finished later.
		wantRefusal(t, location(t, attacker.get(callback)), "/login", auth.OIDCFailed)
	})

	run("provider refusal", 0, func(t *testing.T, e *oidcEnv) {
		b := e.browser()
		authorize, _ := url.Parse(e.start(b, ""))
		state := authorize.Query().Get("state")
		got := location(t, b.get(e.srv.URL+"/api/auth/oidc/callback?error=access_denied&state="+url.QueryEscape(state)))
		wantRefusal(t, got, "/login", auth.OIDCCancelled)
	})

	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		claims map[string]any
		key    *rsa.PrivateKey
	}{
		"bad nonce":       {claims: map[string]any{"nonce": "not-the-nonce"}},
		"missing nonce":   {claims: map[string]any{"nonce": nil}},
		"wrong issuer":    {claims: map[string]any{"iss": "https://evil.example.test"}},
		"wrong audience":  {claims: map[string]any{"aud": "someone-else"}},
		"foreign azp":     {claims: map[string]any{"aud": []string{oidcClientID, "other"}, "azp": "other"}},
		"expired":         {claims: map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}},
		"unknown signing": {key: otherKey},
		"no subject":      {claims: map[string]any{"sub": ""}},
	} {
		run("ID token: "+name, 1, func(t *testing.T, e *oidcEnv) {
			u := e.user("")
			e.link(u, "sub-token")
			e.op.signWith = tc.key
			b := e.browser()
			wantRefusal(t, e.login(b, "sub-token", tc.claims, ""), "/login", auth.OIDCFailed)
			if b.signedInAs(e.srv.URL) != "" {
				t.Fatal("a bad ID token signed in")
			}
		})
	}

	run("start sends PKCE S256, state, nonce, the scopes and the app_url callback", 1, func(t *testing.T, e *oidcEnv) {
		u := e.user("")
		e.link(u, "sub-pkce")
		if got := e.login(e.browser(), "sub-pkce", nil, ""); got != auth.DefaultNext {
			t.Fatalf("landed on %q", got)
		}
		q := e.op.authorize
		if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" ||
			q.Get("state") == "" || q.Get("nonce") == "" || q.Get("response_type") != "code" {
			t.Fatalf("authorize parameters: %v", q)
		}
		if q.Get("scope") != "openid email profile" || q.Get("client_id") != oidcClientID {
			t.Fatalf("authorize parameters: %v", q)
		}
		if q.Get("redirect_uri") != e.srv.URL+auth.OIDCCallbackPath {
			t.Fatalf("redirect_uri %q", q.Get("redirect_uri"))
		}
		// The fake token endpoint recomputes the challenge, so reaching it with a
		// session at the end proves the verifier went over the wire.
		sum := sha256.Sum256([]byte(e.op.verifier))
		if e.op.verifier == "" || base64.RawURLEncoding.EncodeToString(sum[:]) != q.Get("code_challenge") {
			t.Fatalf("verifier %q does not answer challenge %q", e.op.verifier, q.Get("code_challenge"))
		}
		if e.op.secret != oidcClientSecret {
			t.Fatalf("client secret from the vault not sent, got %q", e.op.secret)
		}
	})

	run("next is honoured only when safe", 1, func(t *testing.T, e *oidcEnv) {
		u := e.user("")
		e.link(u, "sub-next")
		for next, want := range map[string]string{
			"/account":              "/account",
			"/calendar?view=week#x": "/calendar?view=week#x",
			"//evil.example":        auth.DefaultNext,
			"/\\evil.example":       auth.DefaultNext,
			"https://evil.example":  auth.DefaultNext,
			"javascript:alert(1)":   auth.DefaultNext,
			"/a\r\nSet-Cookie: x=1": auth.DefaultNext,
		} {
			got := e.login(e.browser(), "sub-next", nil, next)
			if got != want {
				t.Errorf("next %q landed on %q, want %q", next, got, want)
			}
		}
	})

	run("connect links the signed-in user without any email", 1, func(t *testing.T, e *oidcEnv) {
		u := e.user("")
		b := e.signedIn(u)
		res, body := b.send(http.MethodPost, e.srv.URL+"/api/auth/oidc/connect", "", "Sec-Fetch-Site", "same-origin")
		if res.StatusCode != http.StatusOK {
			t.Fatalf("connect: %d %s", res.StatusCode, body)
		}
		var started struct {
			AuthURL string `json:"authUrl"`
		}
		if err := json.Unmarshal([]byte(body), &started); err != nil {
			t.Fatal(err)
		}
		e.op.subject = "sub-connect"
		got := location(t, b.get(e.visitProvider(b, started.AuthURL)))
		if got != "/account?oidcConnected=1" {
			t.Fatalf("landed on %q", got)
		}
		if e.identities(u) != 1 {
			t.Fatal("no identity linked")
		}
		if n := e.count(`select count(*) from audit_log where action = 'auth.oidc_linked' and outcome = 'success' and actor_id = $1`, u.ID); n != 1 {
			t.Fatalf("%d link audit rows", n)
		}
		// The same flow again is a harmless no-op, not a refusal.
		if e.connect(b, "sub-connect") != "/account?oidcConnected=1" || e.identities(u) != 1 {
			t.Fatal("reconnecting the same identity changed something")
		}
		if got := e.login(e.browser(), "sub-connect", nil, ""); got != auth.DefaultNext {
			t.Fatalf("sign-in through the linked identity went to %q", got)
		}
	})

	run("connect cannot take an identity from another user", 2, func(t *testing.T, e *oidcEnv) {
		owner, thief := e.user(""), e.user("")
		e.link(owner, "sub-owned")
		wantRefusal(t, e.connect(e.signedIn(thief), "sub-owned"), "/account", auth.OIDCIdentityInUse)
		if e.identities(thief) != 0 || e.identities(owner) != 1 {
			t.Fatal("the identity moved")
		}
		if n := e.count(`select count(*) from audit_log where action = 'auth.oidc_linked' and outcome = 'failure'
			and actor_id = $1 and detail->>'reason' = 'identity_in_use'`, thief.ID); n != 1 {
			t.Fatalf("%d refusal audit rows", n)
		}
	})

	run("connect stays with the session that started it", 2, func(t *testing.T, e *oidcEnv) {
		u, other := e.user(""), e.user("")
		b := e.signedIn(u)
		authorize := e.connectStart(b)
		e.op.subject = "sub-swapped"
		callback := e.visitProvider(b, authorize)
		// Sign in as someone else in the same browser before the provider returns.
		swap := e.signedIn(other)
		base, _ := url.Parse(e.srv.URL)
		for _, c := range swap.client.Jar.Cookies(base) {
			b.client.Jar.SetCookies(base, []*http.Cookie{{Name: c.Name, Value: c.Value, Path: "/"}})
		}
		wantRefusal(t, location(t, b.get(callback)), "/account", auth.OIDCFailed)
		if e.identities(u)+e.identities(other) != 0 {
			t.Fatal("linked under a different session")
		}
	})

	run("connect needs a session and a same-site request", 1, func(t *testing.T, e *oidcEnv) {
		if res, _ := e.browser().send(http.MethodPost, e.srv.URL+"/api/auth/oidc/connect", ""); res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anonymous connect: %d", res.StatusCode)
		}
		b := e.signedIn(e.user(""))
		res, _ := b.send(http.MethodPost, e.srv.URL+"/api/auth/oidc/connect", "", "Sec-Fetch-Site", "cross-site")
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("cross-site connect: %d", res.StatusCode)
		}
		res, _ = b.send(http.MethodPost, e.srv.URL+"/api/auth/oidc/connect", "", "Origin", "http://evil.example")
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("foreign origin connect: %d", res.StatusCode)
		}
		// A link can never begin from a GET another site could trigger.
		if got := location(t, b.get(e.srv.URL+"/api/auth/oidc/start?next=/account")); got != "/account" {
			t.Fatalf("signed-in start went to %q", got)
		}
	})

	run("connect from another address than the app URL says so", 1, func(t *testing.T, e *oidcEnv) {
		b := e.signedIn(e.user(""))
		if err := e.set.SetAppURL(ctx, "https://hub.example.test"); err != nil {
			t.Fatal(err)
		}
		res, _ := b.send(http.MethodPost, e.srv.URL+"/api/auth/oidc/connect", "", "Origin", e.srv.URL)
		if res.StatusCode != http.StatusConflict {
			t.Fatalf("got %d", res.StatusCode)
		}
	})

	run("disconnect refused when it would strand the user", 1, func(t *testing.T, e *oidcEnv) {
		u := e.passwordlessUser()
		id := e.link(u, "sub-last")
		b := e.signedIn(u)
		target := e.srv.URL + "/api/auth/identities/" + id.ID.String()
		res, _ := b.send(http.MethodDelete, target, "")
		if res.StatusCode != http.StatusConflict || e.identities(u) != 1 {
			t.Fatalf("status %d with %d identities", res.StatusCode, e.identities(u))
		}

		// An identity at a provider no longer configured is no way in.
		stale, err := e.st.LinkUserIdentity(ctx, u.ID, "https://old-provider.example.test", "sub-old")
		if err != nil {
			t.Fatal(err)
		}
		if res, _ := b.send(http.MethodDelete, target, ""); res.StatusCode != http.StatusConflict {
			t.Fatalf("a stale identity counted as a way in: %d", res.StatusCode)
		}
		// Provider off: nothing counts, so even the stale row cannot be the last.
		e.configure(false)
		res, _ = b.send(http.MethodDelete, e.srv.URL+"/api/auth/identities/"+stale.ID.String(), "")
		if res.StatusCode != http.StatusConflict {
			t.Fatalf("with the provider off: %d", res.StatusCode)
		}
	})

	run("disconnect allowed with a password, a passkey or a second identity", 3, func(t *testing.T, e *oidcEnv) {
		disconnect := func(u *store.User, id *store.UserIdentity) int {
			res, _ := e.signedIn(u).send(http.MethodDelete, e.srv.URL+"/api/auth/identities/"+id.ID.String(), "")
			return res.StatusCode
		}
		withPassword := e.user("")
		if got := disconnect(withPassword, e.link(withPassword, "sub-pw")); got != http.StatusNoContent {
			t.Fatalf("with a password: %d", got)
		}
		withPasskey := e.passwordlessUser()
		if _, err := pool.Exec(ctx, `insert into webauthn_credentials (user_id, credential_id, public_key, name)
			values ($1, $2, $3, 'key')`, withPasskey.ID, []byte("cred"), []byte("pub")); err != nil {
			t.Fatal(err)
		}
		if got := disconnect(withPasskey, e.link(withPasskey, "sub-pk")); got != http.StatusNoContent {
			t.Fatalf("with a passkey: %d", got)
		}
		twoIDs := e.passwordlessUser()
		first := e.link(twoIDs, "sub-1")
		e.link(twoIDs, "sub-2")
		if got := disconnect(twoIDs, first); got != http.StatusNoContent {
			t.Fatalf("with a second identity: %d", got)
		}
	})

	run("disconnect cannot reach another user's identity", 2, func(t *testing.T, e *oidcEnv) {
		owner, other := e.user(""), e.user("")
		id := e.link(owner, "sub-mine")
		res, _ := e.signedIn(other).send(http.MethodDelete, e.srv.URL+"/api/auth/identities/"+id.ID.String(), "")
		if res.StatusCode != http.StatusNotFound || e.identities(owner) != 1 {
			t.Fatalf("status %d", res.StatusCode)
		}
	})

	run("start refuses without an app URL", 0, func(t *testing.T, e *oidcEnv) {
		if err := e.st.SetSetting(ctx, "app_url", ""); err != nil {
			t.Fatal(err)
		}
		e.configure(true) // also drops the settings cache
		wantRefusal(t, location(t, e.browser().get(e.srv.URL+"/api/auth/oidc/start")), "/login", auth.OIDCNotConfigured)
		_, body := e.browser().send(http.MethodGet, e.srv.URL+"/api/auth/oidc/config", "")
		if !strings.Contains(body, `"enabled":false`) {
			t.Fatalf("login page still offers sign-in: %s", body)
		}
	})

	run("start refuses when switched off or the provider is down", 0, func(t *testing.T, e *oidcEnv) {
		e.configure(false)
		wantRefusal(t, location(t, e.browser().get(e.srv.URL+"/api/auth/oidc/start")), "/login", auth.OIDCNotConfigured)
		e.configure(true)
		e.op.srv.Close()
		wantRefusal(t, location(t, e.browser().get(e.srv.URL+"/api/auth/oidc/start")), "/login", auth.OIDCProviderDown)
	})

	run("the login page learns the label and start address", 0, func(t *testing.T, e *oidcEnv) {
		res, body := e.browser().send(http.MethodGet, e.srv.URL+"/api/auth/oidc/config", "")
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d", res.StatusCode)
		}
		for _, want := range []string{`"enabled":true`, `"label":"Pocket ID"`, `"startUrl":"` + e.srv.URL + `/api/auth/oidc/start"`} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s missing from %s", want, body)
			}
		}
	})

	run("settings need configure and never return the secret", 2, func(t *testing.T, e *oidcEnv) {
		viewer := e.signedIn(e.user(""))
		role, err := e.st.CreateRole(ctx, "cfg-"+uuid.NewString()[:8], "", false, []store.GrantSpec{
			{Selector: api.ResSettings, Levels: []string{string(rbac.LevelConfigure), string(rbac.LevelView)}, Effect: "allow"},
		})
		if err != nil {
			t.Fatal(err)
		}
		admin := e.user("")
		if err := e.st.SetUserRoles(ctx, admin.ID, []uuid.UUID{role.ID}); err != nil {
			t.Fatal(err)
		}
		adminB := e.signedIn(admin)
		base := e.srv.URL + "/api/settings/oidc"
		put := `{"enabled":true,"issuerUrl":"` + e.op.issuer() + `","clientId":"new-client","buttonLabel":"Our ID","clientSecret":"rotated-secret"}`

		if res, _ := viewer.send(http.MethodGet, base, ""); res.StatusCode != http.StatusForbidden {
			t.Fatalf("GET without configure: %d", res.StatusCode)
		}
		if res, _ := viewer.send(http.MethodPut, base, put); res.StatusCode != http.StatusForbidden {
			t.Fatalf("PUT without configure: %d", res.StatusCode)
		}
		if res, _ := viewer.send(http.MethodPost, base+"/test", `{"issuerUrl":"`+e.op.issuer()+`"}`); res.StatusCode != http.StatusForbidden {
			t.Fatalf("test without configure: %d", res.StatusCode)
		}

		res, body := adminB.send(http.MethodPut, base, put)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("PUT: %d %s", res.StatusCode, body)
		}
		if strings.Contains(body, "rotated-secret") {
			t.Fatal("the secret came back")
		}
		for _, want := range []string{`"hasClientSecret":true`, `"callbackUrl":"` + e.srv.URL + auth.OIDCCallbackPath + `"`} {
			if !strings.Contains(body, want) {
				t.Fatalf("%s missing from %s", want, body)
			}
		}
		sealed, err := e.vlt.Open(ctx, auth.OIDCVaultScope, auth.OIDCSecretName)
		if err != nil || string(sealed) != "rotated-secret" {
			t.Fatalf("vault holds %q (%v)", sealed, err)
		}
		if n := e.count(`select count(*) from settings where value::text like '%rotated-secret%'`); n != 0 {
			t.Fatal("the secret reached the settings table")
		}
		// An empty secret keeps the stored one.
		keep := `{"enabled":true,"issuerUrl":"` + e.op.issuer() + `","clientId":"new-client","buttonLabel":"Our ID","clientSecret":""}`
		if res, _ := adminB.send(http.MethodPut, base, keep); res.StatusCode != http.StatusOK {
			t.Fatalf("PUT: %d", res.StatusCode)
		}
		if sealed, _ := e.vlt.Open(ctx, auth.OIDCVaultScope, auth.OIDCSecretName); string(sealed) != "rotated-secret" {
			t.Fatal("an empty secret cleared the stored one")
		}

		res, body = adminB.send(http.MethodPost, base+"/test", `{"issuerUrl":"`+e.op.issuer()+`"}`)
		if res.StatusCode != http.StatusOK || !strings.Contains(body, `"ok":true`) {
			t.Fatalf("test: %d %s", res.StatusCode, body)
		}
		_, body = adminB.send(http.MethodPost, base+"/test", `{"issuerUrl":"not a url"}`)
		if !strings.Contains(body, `"ok":false`) {
			t.Fatalf("test of a bad URL: %s", body)
		}
		res, _ = adminB.send(http.MethodPut, base, `{"enabled":true,"issuerUrl":"","clientId":"","buttonLabel":""}`)
		if res.StatusCode != http.StatusBadRequest {
			t.Fatalf("enabling with nothing set: %d", res.StatusCode)
		}
	})

	run("start and callback are rate limited like login", 0, func(t *testing.T, e *oidcEnv) {
		b := e.browser()
		var limited bool
		for range 40 {
			got := location(t, b.get(e.srv.URL+"/api/auth/oidc/callback?state=x"))
			if strings.Contains(got, auth.OIDCRateLimited) {
				limited = true
				break
			}
		}
		if !limited {
			t.Fatal("callback was never limited")
		}
		wantRefusal(t, location(t, b.get(e.srv.URL+"/api/auth/oidc/start")), "/login", auth.OIDCRateLimited)
	})

	run("rate limits use the trusted-proxy client address", 0, func(t *testing.T, e *oidcEnv) {
		_, loopback, _ := net.ParseCIDR("127.0.0.0/8")
		spend := func(forwarded string) bool {
			for range 40 {
				got := location(t, e.browser().get(e.srv.URL+"/api/auth/oidc/callback?state=x", "X-Forwarded-For", forwarded))
				if strings.Contains(got, auth.OIDCRateLimited) {
					return true
				}
			}
			return false
		}
		// Untrusted: the forged header changes nothing, one bucket for all.
		if !spend("198.51.100.1") {
			t.Fatal("not limited")
		}
		if got := location(t, e.browser().get(e.srv.URL+"/api/auth/oidc/callback?state=x", "X-Forwarded-For", "198.51.100.2")); !strings.Contains(got, auth.OIDCRateLimited) {
			t.Fatalf("a forged address escaped the limit: %q", got)
		}
		// Trusted: each client has its own bucket.
		api.SetTrustedProxies([]*net.IPNet{loopback})
		defer api.SetTrustedProxies(nil)
		if got := location(t, e.browser().get(e.srv.URL+"/api/auth/oidc/callback?state=x", "X-Forwarded-For", "198.51.100.3")); strings.Contains(got, auth.OIDCRateLimited) {
			t.Fatalf("a client behind the proxy shared the limit: %q", got)
		}
	})

	run("a forced-password session is not stranded on the endpoints", 1, func(t *testing.T, e *oidcEnv) {
		u := e.user("")
		if _, err := pool.Exec(ctx, `update users set must_change_password = true where id = $1`, u.ID); err != nil {
			t.Fatal(err)
		}
		b := e.signedIn(u)
		if got := location(t, b.get(e.srv.URL+"/api/auth/oidc/start")); got != auth.DefaultNext {
			t.Fatalf("start went to %q", got)
		}
		if res, _ := b.send(http.MethodPost, e.srv.URL+"/api/auth/oidc/connect", ""); res.StatusCode != http.StatusForbidden {
			t.Fatalf("connect is behind the password gate: %d", res.StatusCode)
		}
	})

	run("a user's identities list holds only their own", 2, func(t *testing.T, e *oidcEnv) {
		u, other := e.user(""), e.user("")
		id := e.link(u, "sub-list")
		e.link(other, "sub-list-other")
		res, body := e.signedIn(u).send(http.MethodGet, e.srv.URL+"/api/auth/identities", "")
		if res.StatusCode != http.StatusOK {
			t.Fatalf("status %d", res.StatusCode)
		}
		var rows []map[string]any
		if err := json.Unmarshal([]byte(body), &rows); err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0]["id"] != id.ID.String() {
			t.Fatalf("got %s", body)
		}
		if res, _ := e.browser().send(http.MethodGet, e.srv.URL+"/api/auth/identities", ""); res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anonymous list: %d", res.StatusCode)
		}
	})
}

// connectStart begins Connect sign-in and returns the provider address.
func (e *oidcEnv) connectStart(b *browser) string {
	e.t.Helper()
	res, body := b.send(http.MethodPost, e.srv.URL+"/api/auth/oidc/connect", "", "Sec-Fetch-Site", "same-origin")
	if res.StatusCode != http.StatusOK {
		e.t.Fatalf("connect: %d %s", res.StatusCode, body)
	}
	var started struct {
		AuthURL string `json:"authUrl"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil {
		e.t.Fatal(err)
	}
	return started.AuthURL
}

// connect runs Connect sign-in to the end and returns where it landed.
func (e *oidcEnv) connect(b *browser, subject string) string {
	e.t.Helper()
	authorize := e.connectStart(b)
	e.op.mu.Lock()
	e.op.subject, e.op.claims = subject, nil
	e.op.mu.Unlock()
	return location(e.t, b.get(e.visitProvider(b, authorize)))
}
