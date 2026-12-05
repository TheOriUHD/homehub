package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// An app signs in through the normal flow, asks for a device token, and from
// then on uses only "Authorization: Bearer". The token is a session: it lists
// with its device fields, survives the 90-day cap, cannot mint another, and a
// revoke or a disabled user ends it at the next request.
func TestDeviceTokenLifecycle(t *testing.T) {
	env := newOIDCEnv(t, oidcDatabase(t))
	ctx := context.Background()
	u := env.user("")
	web := env.signedIn(u)

	res, body := web.send(http.MethodPost, env.srv.URL+"/api/auth/devices",
		`{"name":"Test iPhone","platform":"ios","model":"iPhone17,1"}`)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("issue: %d %s", res.StatusCode, body)
	}
	var dt struct{ Id, Token, Name string }
	if err := json.Unmarshal([]byte(body), &dt); err != nil || dt.Token == "" {
		t.Fatalf("token: %v %s", err, body)
	}
	app := env.browser() // no cookie: the bearer token is all it has
	bearer := []string{"Authorization", "Bearer " + dt.Token}

	if res := app.get(env.srv.URL+"/api/auth/me", bearer...); res.StatusCode != http.StatusOK {
		t.Fatalf("me with bearer: %d", res.StatusCode)
	}
	if res := app.get(env.srv.URL + "/api/auth/me"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("me without anything: %d", res.StatusCode)
	}
	if res := app.get(env.srv.URL+"/api/auth/me", "Authorization", "Bearer nope"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("me with a bad token: %d", res.StatusCode)
	}

	// Listed with its device fields, for the person to see and revoke.
	_, list := web.send(http.MethodGet, env.srv.URL+"/api/auth/sessions", "")
	if !strings.Contains(list, `"name":"Test iPhone"`) || !strings.Contains(list, `"model":"iPhone17,1"`) {
		t.Fatalf("sessions: %s", list)
	}

	// A device token cannot issue another.
	if res, body := app.send(http.MethodPost, env.srv.URL+"/api/auth/devices", `{"name":"x","platform":"ios"}`, bearer...); res.StatusCode != http.StatusForbidden {
		t.Fatalf("device minting a device: %d %s", res.StatusCode, body)
	}
	if res, _ := web.send(http.MethodPost, env.srv.URL+"/api/auth/devices", `{"name":"","platform":"ios"}`); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty name: %d", res.StatusCode)
	}

	// Older than the browser cap and still good; the use pushes expiry out.
	if _, err := env.pool.Exec(ctx, `update sessions set created_at = now() - interval '200 days', last_seen_at = now() - interval '2 minutes' where id = $1`, dt.Id); err != nil {
		t.Fatal(err)
	}
	if res := app.get(env.srv.URL+"/api/auth/me", bearer...); res.StatusCode != http.StatusOK {
		t.Fatalf("old device session: %d", res.StatusCode)
	}
	var exp time.Time
	_ = env.pool.QueryRow(ctx, `select expires_at from sessions where id = $1`, dt.Id).Scan(&exp)
	if time.Until(exp) < 170*24*time.Hour {
		t.Fatalf("device expiry not rolled: %v", exp)
	}

	// Revoked from the browser: the app is signed out at its next request.
	if res, _ := web.send(http.MethodDelete, env.srv.URL+"/api/auth/sessions/"+dt.Id, ""); res.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke: %d", res.StatusCode)
	}
	if res := app.get(env.srv.URL+"/api/auth/me", bearer...); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d", res.StatusCode)
	}

	// A disabled user's token stops working too.
	_, body = web.send(http.MethodPost, env.srv.URL+"/api/auth/devices", `{"name":"Second","platform":"ipados"}`)
	_ = json.Unmarshal([]byte(body), &dt)
	if _, err := env.pool.Exec(ctx, `update users set status = 'disabled' where id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	if res := app.get(env.srv.URL+"/api/auth/me", "Authorization", "Bearer "+dt.Token); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("disabled user's token: %d", res.StatusCode)
	}
}
