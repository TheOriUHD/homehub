// Package upstream is the read-only HTTP client shared by the monitoring
// drivers (pbs, unraid, forgejo, prometheus, grafana, uptimekuma, ntfy,
// pocketid, cloudflared). It has no method that changes upstream state: GET,
// plus one POST that exists because GraphQL queries travel that way.
package upstream

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/TheOriUHD/homehub/internal/integration"
)

// maxBody bounds one answer. The largest honest one is a page of repositories
// or a Prometheus target list; a misdirected address must not fill memory.
const maxBody = 32 << 20

// Client talks to one upstream.
type Client struct {
	Product string
	// AuthHint finishes the sentence after a 401 or 403.
	AuthHint string
	// Header is sent with every request.
	Header http.Header

	base string
	http *http.Client
}

// Options describe a client. Example shows up in the error for a bad address.
type Options struct {
	Product       string
	Address       string
	Example       string
	DefaultScheme string
	InsecureTLS   bool
	AuthHint      string
}

// New validates the address and builds a client. Redirects are not followed:
// Go only strips Authorization when one crosses hosts, so a custom key header
// would travel to wherever the redirect points.
func New(o Options) (*Client, error) {
	base, err := Base(o)
	if err != nil {
		return nil, err
	}
	return &Client{
		Product:  o.Product,
		AuthHint: o.AuthHint,
		Header:   http.Header{},
		base:     base,
		http: &http.Client{
			Timeout: integration.UpstreamCallTime,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: o.InsecureTLS},
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// Base normalizes an address to scheme://host[/path] with no trailing slash.
func Base(o Options) (string, error) {
	raw := strings.TrimSpace(o.Address)
	if raw == "" {
		return "", fmt.Errorf("an address is required, e.g. %s", o.Example)
	}
	if !strings.Contains(raw, "://") {
		raw = o.DefaultScheme + "://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%q is not a valid address, expected something like %s", o.Address, o.Example)
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/"), nil
}

// Str reads a trimmed string from an instance config.
func Str(config map[string]any, key string) string {
	v, _ := config[key].(string)
	return strings.TrimSpace(v)
}

// Flag reads a boolean from an instance config.
func Flag(config map[string]any, key string) bool {
	v, _ := config[key].(bool)
	return v
}

// Base is the normalized address.
func (c *Client) Base() string { return c.base }

// Close drops idle connections.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// StatusError is an answer that was not a 2xx.
type StatusError struct {
	Product  string
	Hint     string
	Code     int
	Location string
	Body     string
}

func (e *StatusError) Error() string {
	switch {
	case e.Code == 401 || e.Code == 403:
		return fmt.Sprintf("%s refused the request (%d) — %s", e.Product, e.Code, e.Hint)
	case e.Code >= 300 && e.Code < 400:
		return fmt.Sprintf("%s redirected to %s — use that address", e.Product, e.Location)
	case e.Body != "":
		return fmt.Sprintf("%s answered %d: %s", e.Product, e.Code, e.Body)
	}
	return fmt.Sprintf("%s answered %d", e.Product, e.Code)
}

// IsStatus reports whether err is an answer with one of these codes.
func IsStatus(err error, codes ...int) bool {
	var se *StatusError
	if !errors.As(err, &se) {
		return false
	}
	for _, code := range codes {
		if se.Code == code {
			return true
		}
	}
	return false
}

// Response is a raw answer, for endpoints whose status code is the message.
type Response struct {
	Code int
	Body []byte
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader) (*http.Response, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, nil, err
	}
	for name, values := range c.Header {
		req.Header[name] = values
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, nil, err
	}
	return resp, raw, nil
}

// Get returns the answer whatever its status.
func (c *Client) Get(ctx context.Context, path string) (Response, error) {
	resp, raw, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return Response{}, err
	}
	return Response{Code: resp.StatusCode, Body: raw}, nil
}

func (c *Client) decode(resp *http.Response, raw []byte, out any) error {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body := string(raw)
		if len(body) > 200 {
			body = body[:200]
		}
		return &StatusError{
			Product: c.Product, Hint: c.AuthHint, Code: resp.StatusCode,
			Location: resp.Header.Get("Location"), Body: strings.TrimSpace(body),
		}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s sent an answer HomeHub cannot read — is this the right address? (%w)", c.Product, err)
	}
	return nil
}

// GetJSON decodes a 2xx answer into out; anything else is a *StatusError.
func (c *Client) GetJSON(ctx context.Context, path string, out any) error {
	resp, raw, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	return c.decode(resp, raw, out)
}

// QueryJSON posts a read query. It is the one POST in this package and is only
// for GraphQL, where queries travel by POST.
func (c *Client) QueryJSON(ctx context.Context, path string, query any, out any) error {
	payload, err := json.Marshal(query)
	if err != nil {
		return err
	}
	resp, raw, err := c.do(ctx, http.MethodPost, path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	return c.decode(resp, raw, out)
}

// Friendly turns a transport failure into something that says what to fix.
func Friendly(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "connection refused"):
		return "connection refused — check the address and port"
	case strings.Contains(msg, "no such host"):
		return "hostname not found — check the address"
	case strings.Contains(msg, "x509") || strings.Contains(msg, "certificate"):
		return "TLS certificate not trusted — enable \"Skip TLS verification\" for a self-signed certificate (" + msg + ")"
	case strings.Contains(msg, "no route to host") || strings.Contains(msg, "network is unreachable"):
		return "no route to that address — check the address and any firewalls"
	case strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "Client.Timeout"):
		return "connection timed out — check the address and any firewalls"
	case strings.Contains(msg, "server gave HTTP response to HTTPS client"):
		return "the address speaks plain HTTP — use http:// in the address"
	}
	return msg
}

// Failed is a Test result for err.
func Failed(err error) integration.TestResult {
	return integration.TestResult{OK: false, Message: Friendly(err)}
}

// Unreachable is the health verdict when the health call failed.
func Unreachable(err error) integration.Health {
	return integration.Health{Status: integration.StatusUnreachable, Message: Friendly(err)}
}

// Verdict is the health of a system that answered: connected, or degraded with
// every problem named. The message reaches signals, so it stays free of live
// figures: a percentage in it would rewrite the status on every small change.
func Verdict(problems []string) integration.Health {
	if len(problems) == 0 {
		return integration.Health{Status: integration.StatusConnected}
	}
	return integration.Health{Status: integration.StatusDegraded, Message: strings.Join(problems, "; ")}
}

// TestContext bounds a Test, which arrives with no deadline of its own.
func TestContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, integration.UpstreamCallTime)
}

// Cache holds the last round of readings. Health runs every 15 seconds, the
// collector every 30 and every open page polls, and all of them want the same
// numbers; only the first caller in a window reaches the upstream.
//
// A failure is kept too. Callers queue on the lock, and without this each would
// wait out its own timeout behind the one before it.
type Cache[T any] struct {
	mu  sync.Mutex
	at  time.Time
	val T
	err error
}

// Get returns the cached round, or runs fetch when it is older than ttl. The
// fetch outlives the caller's request, because its result is shared.
func (c *Cache[T]) Get(ctx context.Context, ttl time.Duration, fetch func(context.Context) (T, error)) (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.at.IsZero() && time.Since(c.at) < ttl {
		return c.val, c.err
	}
	round, cancel := context.WithTimeout(context.WithoutCancel(ctx), integration.UpstreamCallTime)
	defer cancel()
	c.val, c.err = fetch(round)
	c.at = time.Now()
	return c.val, c.err
}
