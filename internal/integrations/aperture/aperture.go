// Package aperture integrates the Aperture NVR (references/aperture/
// aperture.md). Aperture has NO CORS, so every JSON read goes through this
// backend; only the live-video WebSocket runs browser→Aperture directly,
// authenticated by short-lived stream tokens this backend mints.
//
// Two rules from the doc shape everything here:
//
//  1. The rate budget is burst 40, refill 20/s per token owner — so responses
//     are cached server-side (status ~10s, storage/bitrate ~60s, cameras
//     ~5min) and many HomeHub clients share one cached copy. Browsers are
//     never fanned out to Aperture.
//  2. GET /cameras leaks each camera's RTSP credentials in plaintext. The
//     wire structs below simply do not have those fields, so the secrets
//     are dropped at decode and can never reach a handler or the frontend.
package aperture

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TheOriUHD/homehub/internal/integration"
)

const TypeID = "aperture"

type Driver struct{}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "Aperture" }
func (Driver) Description() string {
	return "The Aperture NVR: every camera live in a grid with health pills, recording coverage, storage and retention, throughput, recorded playback and detections. Live video streams directly from Aperture, never proxied."
}
func (Driver) SecretNames() []string { return []string{"apiKey"} }

// TokenScopes is every scope HomeHub's Aperture token needs: live view,
// the overview, and recorded playback plus detections.
const TokenScopes = "media:live, media:read, coverage:read, segments:read, events:read, system:read, storage:read, cameras:read"

type client struct {
	base string // scheme://host, no trailing slash
	key  string
	http *http.Client
	// media has no overall timeout: segment bodies stream for as long as
	// the browser reads them; each request is bounded by its context.
	media *http.Client

	// backoff honours Aperture's 429 + Retry-After: until it passes, calls
	// fail fast instead of spending the shared token bucket.
	backoffMu sync.Mutex
	backoff   time.Time
}

func newClient(config map[string]any, secrets map[string]string) (*client, error) {
	baseURL, _ := config["baseUrl"].(string)
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return nil, errors.New("the Aperture address is required, e.g. https://aperture.example.com")
	}
	if !strings.Contains(base, "://") {
		base = "https://" + base
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%q is not a valid address", baseURL)
	}
	if secrets["apiKey"] == "" {
		return nil, errors.New("an API token is required — create one under Settings → Integrations → API tokens in Aperture (scopes: " + TokenScopes + ")")
	}
	return &client{
		base:  u.Scheme + "://" + u.Host,
		key:   secrets["apiKey"],
		http:  &http.Client{Timeout: 15 * time.Second},
		media: &http.Client{},
	}, nil
}

// wsBase converts the HTTP base to its WebSocket scheme — HTTPS must pair
// with WSS or the browser silently blocks the stream as mixed content.
func (c *client) wsBase() string {
	if strings.HasPrefix(c.base, "https://") {
		return "wss://" + strings.TrimPrefix(c.base, "https://")
	}
	return "ws://" + strings.TrimPrefix(c.base, "http://")
}

func (c *client) get(ctx context.Context, path string, out any) error {
	_, err := c.getScoped(ctx, path, "", out)
	return err
}

// getScoped is get for a route that needs one particular scope, so a
// forbidden.scope answer can name it. It returns the response headers
// (pagination cursors live there).
func (c *client) getScoped(ctx context.Context, path, scope string, out any) (http.Header, error) {
	resp, err := c.do(ctx, c.http, path, scope, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return nil, fmt.Errorf("%s: decode response: %w", strings.SplitN(path, "?", 2)[0], err)
		}
	}
	return resp.Header, nil
}

// do sends one authenticated GET and returns the response when it is a
// success; any 4xx/5xx is turned into an *APIError and the body closed.
func (c *client) do(ctx context.Context, hc *http.Client, path, scope string, header http.Header) (*http.Response, error) {
	if wait := c.backoffLeft(); wait > 0 {
		return nil, &APIError{Status: http.StatusTooManyRequests, Code: "rate_limited", RetryAfter: wait}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/v1"+path, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	resp, err := hc.Do(req)
	if err != nil {
		return nil, friendlyNetErr(err)
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		apiErr := apiError(resp.StatusCode, raw)
		apiErr.Scope = scope
		if resp.StatusCode == http.StatusTooManyRequests {
			apiErr.RetryAfter = retryAfter(resp.Header.Get("Retry-After"))
			c.backoffFor(apiErr.RetryAfter)
		}
		return nil, apiErr
	}
	return resp, nil
}

func (c *client) backoffLeft() time.Duration {
	c.backoffMu.Lock()
	defer c.backoffMu.Unlock()
	return time.Until(c.backoff)
}

func (c *client) backoffFor(d time.Duration) {
	c.backoffMu.Lock()
	defer c.backoffMu.Unlock()
	if until := time.Now().Add(d); until.After(c.backoff) {
		c.backoff = until
	}
}

// retryAfter parses Retry-After seconds; Aperture sends 1. Missing or odd
// values back off one second, and nothing waits longer than a minute.
func retryAfter(v string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || secs < 1 {
		return time.Second
	}
	if secs > 60 {
		secs = 60
	}
	return time.Duration(secs) * time.Second
}

// APIError is one failed Aperture call: the HTTP status, Aperture's machine
// code, and (for forbidden.scope) the scope the route needed. Error() is a
// sentence that says what to fix.
type APIError struct {
	Status     int
	Code       string
	Message    string // Aperture's own prose
	Scope      string // the scope the route needs, when known
	RetryAfter time.Duration
}

// ScopeMissing reports whether HomeHub's token lacks a scope.
func (e *APIError) ScopeMissing() bool {
	return e.Status == http.StatusForbidden && e.Code == "forbidden.scope"
}

func (e *APIError) Error() string {
	switch {
	case e.Status == http.StatusUnauthorized:
		return "Aperture rejected the API token — check that it is valid and not revoked"
	case e.ScopeMissing() && e.Scope != "":
		return "Aperture's token needs the " + e.Scope + " scope. Add it to HomeHub's token in Aperture under Settings, Integrations, API tokens"
	case e.ScopeMissing():
		return "the API token is missing a scope — recreate it with " + TokenScopes
	case e.Status == http.StatusForbidden && e.Code == "forbidden.camera":
		return "the API token is restricted to specific cameras — recreate it without camera restrictions"
	case e.Status == http.StatusTooManyRequests:
		return "Aperture rate-limited the token — HomeHub will back off; avoid other heavy users of this token"
	}
	if e.Message != "" {
		return "Aperture: " + e.Message
	}
	return fmt.Sprintf("Aperture answered %d", e.Status)
}

// AsAPIError unwraps an Aperture failure.
func AsAPIError(err error) (*APIError, bool) {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	return nil, false
}

// apiError decodes Aperture's {"code","error"} envelope.
func apiError(status int, raw []byte) *APIError {
	var body struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &body)
	msg := body.Error
	if msg == "" && body.Code == "" {
		msg = strings.TrimSpace(string(bytes.TrimSpace(raw)))
	}
	return &APIError{Status: status, Code: body.Code, Message: msg}
}

func friendlyNetErr(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "connection refused"):
		return errors.New("connection refused — check the address and that Aperture is running")
	case strings.Contains(msg, "no such host"):
		return errors.New("hostname not found — check the address")
	case strings.Contains(msg, "context deadline exceeded") || strings.Contains(msg, "Client.Timeout"):
		return errors.New("Aperture did not answer in time — check the address and any firewalls")
	case strings.Contains(msg, "x509") || strings.Contains(msg, "certificate"):
		return errors.New("TLS certificate not trusted: " + msg)
	}
	return err
}

func (Driver) Test(ctx context.Context, config map[string]any, secrets map[string]string) integration.TestResult {
	c, err := newClient(config, secrets)
	if err != nil {
		return integration.TestResult{OK: false, Message: err.Error()}
	}
	// The health probe proves reachability; status proves the token+scopes.
	if err := c.get(ctx, "/system/health", nil); err != nil {
		return integration.TestResult{OK: false, Message: err.Error()}
	}
	var status systemStatus
	if err := c.get(ctx, "/system/status", &status); err != nil {
		return integration.TestResult{OK: false, Message: err.Error()}
	}
	ok := 0
	for _, cam := range status.Cameras {
		if cam.RecordingOk {
			ok++
		}
	}
	return integration.TestResult{
		OK:      true,
		Message: fmt.Sprintf("Connected — %d camera(s), %d recording", len(status.Cameras), ok),
		Detail:  map[string]any{"cameras": len(status.Cameras)},
	}
}

func (d Driver) Open(ctx context.Context, inst integration.Instance, deps integration.Deps) (integration.Connection, error) {
	key, err := deps.Secret(ctx, "apiKey")
	if err != nil {
		return nil, fmt.Errorf("reading the API token: %w", err)
	}
	c, err := newClient(inst.Config, map[string]string{"apiKey": key})
	if err != nil {
		return nil, err
	}
	conn := newConn(inst, c, deps)
	pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := c.get(pctx, "/system/health", nil); err != nil {
		return nil, err
	}
	return conn, nil
}
