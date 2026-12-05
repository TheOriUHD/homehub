package switchui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The switch's rules for a server client (DESIGN.md §4.0, §5):
//
//   - one API-key sign-in, its session reused for every call until the switch
//     answers -32002; then one sign-in again, and a method still refused after
//     that is not allowed for the key and is never called again;
//   - a 401 means the key was revoked or the switch reset: stop, never retry
//     that key (ten wrong keys lock the address out for everyone);
//   - a 429 means that lock-out: wait ten minutes;
//   - one call at a time, never in parallel, since rpcd serves everyone in
//     one process.
//
// A session is shared by everything that holds the same switch address and
// key (the editor's Test and the running connection), and it outlives a
// reconnect, so neither costs a new sign-in.

// readMethods is every call this driver can make. Anything else is refused
// before it leaves HomeHub; readonly_test.go keeps this list honest.
var readMethods = map[string]bool{
	"switchui.status":            true,
	"switchui.ports":             true,
	"switchui.vlans":             true,
	"switchui.lldp":              true,
	"switchui.optics":            true,
	"switchui-stats.history":     true,
	"switchui-stats.events":      true,
	"switchui-stats.log":         true,
	"switchui-stats.devices":     true,
	"switchui.ctl.stp_status":    true,
	"switchui.ctl.fan_status":    true,
	"switchui.ctl.health":        true,
	"switchui.ctl.history_list":  true,
	"switchui.ctl.vendor_lookup": true,
	"switchui.ctl.state":         true,
	"switchui.ctl.runtime_state": true,
}

// writeMethods is every switchui.ctl call that changes something, and the
// only ones HomeHub has: device names, the locate light, the fan, Wake-on-LAN
// and the 60 s staged port rules with their confirm and discard (§4.5.2).
// Nothing else (no uci, no firmware, keys, integrations or jobs) can leave
// HomeHub; readonly_test.go keeps this list honest.
var writeMethods = map[string]bool{
	"switchui.ctl.alias":            true,
	"switchui.ctl.locate":           true,
	"switchui.ctl.fan_save":         true,
	"switchui.ctl.wake":             true,
	"switchui.ctl.port_runtime_set": true,
	"switchui.ctl.pin":              true,
	"switchui.ctl.unpin":            true,
	"switchui.ctl.block":            true,
	"switchui.ctl.unblock":          true,
	"switchui.ctl.runtime_confirm":  true,
	"switchui.ctl.runtime_discard":  true,
	"switchui.ctl.history_note":     true,
}

// mcpTools are the MCP write tools HomeHub uses for port settings (§4.5.3):
// each is undone by the switch after 120 s unless confirm_change follows.
var mcpTools = map[string]bool{
	"set_port_enabled":     true,
	"set_port_vlans":       true,
	"set_port_description": true,
	"confirm_change":       true,
}

const (
	authPath = "/cgi-bin/switchui-auth/key"
	ubusPath = "/ubus"
	mcpPath  = "/cgi-bin/switchui-mcp"
	// lockoutWait is how long a 429 keeps HomeHub away (§4.0).
	lockoutWait = 10 * time.Minute
	// freshSession: a session this young that is refused a method was not
	// expired; the key may not call it.
	freshSession = time.Minute
	// signinGap bounds sign-ins even when the switch keeps dropping sessions,
	// so HomeHub can never sign in on every poll (§5.5).
	signinGap = 5 * time.Minute
	// callGap spaces consecutive calls so a round of polls never queues the
	// owner's own UI behind HomeHub.
	callGap   = 200 * time.Millisecond
	maxAnswer = 8 << 20
)

// ErrRevoked is the switch's 401: the key is unknown, so it was revoked or
// the switch was reset.
var ErrRevoked = errors.New("the switch rejected HomeHub's API key: it was revoked or the switch was reset. Create a new read-only key named \"HomeHub\" in the switch's Settings, Management, API keys, and save it here")

// LockedOutError is the switch's 429.
type LockedOutError struct{ Until time.Time }

func (e *LockedOutError) Error() string {
	return fmt.Sprintf("the switch refuses sign-ins from HomeHub's address after too many wrong keys; HomeHub waits until %s", e.Until.Format("15:04"))
}

// DeniedError is a method the key may not call.
type DeniedError struct{ Method string }

func (e *DeniedError) Error() string {
	return "the switch does not allow this key to read " + e.Method
}

// RPCError is a ubus status or an application error inside a result.
type RPCError struct {
	Method  string
	Status  int
	Message string
}

func (e *RPCError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Method, e.Message)
	}
	return fmt.Sprintf("%s: ubus status %d", e.Method, e.Status)
}

// session is one key's sign-in on one switch.
type session struct {
	mu       sync.Mutex // held for every call: calls never overlap
	sid      string
	signedAt time.Time
	revoked  bool
	role     string
	denied   map[string]bool
	signins  int
	lastCall time.Time
}

// lockouts is per switch address: a 429 bars every key from that address.
type lockout struct {
	mu    sync.Mutex
	until time.Time
}

var (
	registryMu sync.Mutex
	sessions   = map[string]*session{}
	lockouts   = map[string]*lockout{}
)

func fingerprint(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

func sessionFor(base, key string) *session {
	registryMu.Lock()
	defer registryMu.Unlock()
	id := base + "|" + fingerprint(key)
	s, ok := sessions[id]
	if !ok {
		s = &session{denied: map[string]bool{}}
		sessions[id] = s
	}
	return s
}

func lockoutFor(base string) *lockout {
	registryMu.Lock()
	defer registryMu.Unlock()
	l, ok := lockouts[base]
	if !ok {
		l = &lockout{}
		lockouts[base] = l
	}
	return l
}

// client is one switch address with one key.
type client struct {
	base string
	key  string
	http *http.Client
	sess *session
	lock *lockout
	// now and gap are replaceable by tests.
	now func() time.Time
	gap time.Duration
	// local is HomeHub's own address on its last connection to the switch:
	// the switch knows that address's MAC and port, which writes must spare.
	localMu sync.Mutex
	local   string
}

// LocalIP is the address HomeHub reaches the switch from, empty before the
// first connection.
func (c *client) LocalIP() string {
	c.localMu.Lock()
	defer c.localMu.Unlock()
	return c.local
}

func newClient(base, key string) *client {
	c := &client{base: base, key: key}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	c.http = &http.Client{
		Timeout: 20 * time.Second,
		// Never follow a redirect: the key and the session travel in the
		// request, and must not go anywhere but this address.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			MaxConnsPerHost:     1,
			MaxIdleConnsPerHost: 1,
			IdleConnTimeout:     15 * time.Second,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				conn, err := dialer.DialContext(ctx, network, addr)
				if err == nil {
					if a, ok := conn.LocalAddr().(*net.TCPAddr); ok {
						c.localMu.Lock()
						c.local = a.IP.String()
						c.localMu.Unlock()
					}
				}
				return conn, err
			},
		},
	}
	c.sess, c.lock, c.now, c.gap = sessionFor(base, key), lockoutFor(base), time.Now, callGap
	return c
}

func (c *client) close() { c.http.CloseIdleConnections() }

// Revoked reports whether this key has been refused.
func (c *client) Revoked() bool {
	c.sess.mu.Lock()
	defer c.sess.mu.Unlock()
	return c.sess.revoked
}

// LockedUntil is the end of a 429 wait, zero when none.
func (c *client) LockedUntil() time.Time {
	c.lock.mu.Lock()
	defer c.lock.mu.Unlock()
	if c.now().After(c.lock.until) {
		return time.Time{}
	}
	return c.lock.until
}

// Denied lists the methods the key may not call.
func (c *client) Denied() []string {
	c.sess.mu.Lock()
	defer c.sess.mu.Unlock()
	out := make([]string, 0, len(c.sess.denied))
	for m := range c.sess.denied {
		out = append(out, m)
	}
	return out
}

// Role is the key's role from the last sign-in.
func (c *client) Role() string {
	c.sess.mu.Lock()
	defer c.sess.mu.Unlock()
	return c.sess.role
}

// Call runs one read method and decodes result[1] into out. It holds the
// session for the whole exchange, sign-ins included, so no two calls to the
// switch ever overlap.
func (c *client) Call(ctx context.Context, object, method string, args map[string]any, out any) error {
	name := object + "." + method
	if !readMethods[name] {
		return fmt.Errorf("%s is not a read method HomeHub may call", name)
	}
	return c.rpc(ctx, object, method, args, out, false)
}

// ErrReadOnlyKey is a write asked of a read-only key.
var ErrReadOnlyKey = errors.New("this switch's key is read-only. To change settings from HomeHub, create an admin API key named \"HomeHub\" in the switch's Settings, Management, API keys, and save it here")

// Write runs one of the few switchui.ctl writes HomeHub has. It needs an
// admin key; the caller has checked HomeHub's own guard first.
func (c *client) Write(ctx context.Context, method string, args map[string]any, out any) error {
	name := "switchui.ctl." + method
	if !writeMethods[name] {
		return fmt.Errorf("%s is not a write HomeHub may make", name)
	}
	return c.rpc(ctx, "switchui.ctl", method, args, out, true)
}

func (c *client) rpc(ctx context.Context, object, method string, args map[string]any, out any, write bool) error {
	name := object + "." + method
	s := c.sess
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revoked {
		return ErrRevoked
	}
	if s.denied[name] {
		return &DeniedError{Method: name}
	}
	if gap := c.gap - c.now().Sub(s.lastCall); gap > 0 && c.gap > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(gap):
		}
	}
	defer func() { s.lastCall = c.now() }()

	if s.sid == "" {
		if err := c.signIn(ctx); err != nil {
			return err
		}
	}
	if write && s.role != "admin" {
		return ErrReadOnlyKey
	}
	raw, err := c.ubus(ctx, s.sid, object, method, args)
	if errors.Is(err, errAccessDenied) {
		if c.now().Sub(s.signedAt) < freshSession {
			s.denied[name] = true
			return &DeniedError{Method: name}
		}
		// Expired or ended (an rpcd restart): one sign-in, one retry.
		s.sid = ""
		if err := c.signIn(ctx); err != nil {
			return err
		}
		raw, err = c.ubus(ctx, s.sid, object, method, args)
		if errors.Is(err, errAccessDenied) {
			s.denied[name] = true
			return &DeniedError{Method: name}
		}
	}
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s: unexpected answer: %w", name, err)
	}
	return nil
}

var errAccessDenied = errors.New("access denied")

// signIn exchanges the key for a session. Called with s.mu held.
func (c *client) signIn(ctx context.Context) error {
	s := c.sess
	if until := c.LockedUntil(); !until.IsZero() {
		return &LockedOutError{Until: until}
	}
	if !s.signedAt.IsZero() && c.now().Sub(s.signedAt) < signinGap {
		return fmt.Errorf("the switch keeps ending HomeHub's session; HomeHub signs in again after %s", s.signedAt.Add(signinGap).Format("15:04:05"))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+authPath, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	// Counted before the answer: an attempt is an attempt to the switch.
	s.signedAt = c.now()
	s.signins++
	resp, err := c.http.Do(req)
	if err != nil {
		return friendlyNetErr(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		s.revoked = true
		return ErrRevoked
	case http.StatusTooManyRequests:
		c.lock.mu.Lock()
		c.lock.until = c.now().Add(lockoutWait)
		until := c.lock.until
		c.lock.mu.Unlock()
		return &LockedOutError{Until: until}
	default:
		return fmt.Errorf("the switch could not start a session (HTTP %d)", resp.StatusCode)
	}
	var body struct {
		Session string `json:"ubus_rpc_session"`
		Role    string `json:"role"`
	}
	if err := json.Unmarshal(raw, &body); err != nil || body.Session == "" {
		return errors.New("the switch answered the sign-in without a session")
	}
	s.sid = body.Session
	s.role = body.Role
	return nil
}

// ubus posts one JSON-RPC call and returns result[1].
func (c *client) ubus(ctx context.Context, sid, object, method string, args map[string]any) (json.RawMessage, error) {
	if args == nil {
		args = map[string]any{}
	}
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "call",
		"params": []any{sid, object, method, args},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+ubusPath, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, friendlyNetErr(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, friendlyNetErr(err)
	}
	name := object + "." + method
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: the switch answered HTTP %d", name, resp.StatusCode)
	}
	var env struct {
		Result []json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("%s: unexpected answer: %w", name, err)
	}
	if env.Error != nil {
		if env.Error.Code == -32002 {
			return nil, errAccessDenied
		}
		return nil, &RPCError{Method: name, Status: env.Error.Code, Message: env.Error.Message}
	}
	if len(env.Result) == 0 {
		return nil, &RPCError{Method: name, Message: "empty result"}
	}
	var status int
	if err := json.Unmarshal(env.Result[0], &status); err != nil {
		return nil, &RPCError{Method: name, Message: "unexpected status"}
	}
	if status != 0 {
		return nil, &RPCError{Method: name, Status: status}
	}
	if len(env.Result) < 2 {
		return json.RawMessage("{}"), nil
	}
	// Application errors come with status 0, as {"error": "..."}.
	var appErr struct {
		Error any `json:"error"`
	}
	if json.Unmarshal(env.Result[1], &appErr) == nil && appErr.Error != nil {
		return nil, &RPCError{Method: name, Message: fmt.Sprint(appErr.Error)}
	}
	return env.Result[1], nil
}

func friendlyNetErr(err error) error {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "connection refused"):
		return &netError{"the switch refused the connection; check the address"}
	case strings.Contains(msg, "no such host"):
		return &netError{"the switch's hostname was not found; check the address"}
	case strings.Contains(msg, "context deadline exceeded") || strings.Contains(msg, "Client.Timeout") || strings.Contains(msg, "i/o timeout"):
		return &netError{"the switch did not answer in time"}
	case strings.Contains(msg, "no route to host") || strings.Contains(msg, "network is unreachable") || strings.Contains(msg, "host is down"):
		return &netError{"the switch cannot be reached on the network"}
	}
	return &netError{"the switch could not be reached"}
}

// netError marks a transport failure, as opposed to an answer.
type netError struct{ msg string }

func (e *netError) Error() string { return e.msg }

func isNetErr(err error) bool {
	var ne *netError
	return errors.As(err, &ne)
}

// MCPError is a tool's own refusal (isError), in the switch's words.
type MCPError struct{ Tool, Message string }

func (e *MCPError) Error() string { return "the switch refused: " + e.Message }

// MCP calls one of the MCP write tools with the key, which MCP takes on
// every request (it has no sessions). It holds the same lock as every other
// call, so it never overlaps one, and it sends no Origin header (server
// clients have none; §4.1.7).
func (c *client) MCP(ctx context.Context, tool string, args map[string]any) (map[string]any, error) {
	if !mcpTools[tool] {
		return nil, fmt.Errorf("%s is not a tool HomeHub may use", tool)
	}
	s := c.sess
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revoked {
		return nil, ErrRevoked
	}
	if s.sid == "" {
		// The sign-in tells the key's role.
		if err := c.signIn(ctx); err != nil {
			return nil, err
		}
	}
	if s.role != "admin" {
		return nil, ErrReadOnlyKey
	}
	if until := c.LockedUntil(); !until.IsZero() {
		return nil, &LockedOutError{Until: until}
	}
	if gap := c.gap - c.now().Sub(s.lastCall); gap > 0 && c.gap > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(gap):
		}
	}
	defer func() { s.lastCall = c.now() }()
	if args == nil {
		args = map[string]any{}
	}
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+mcpPath, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.key)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, friendlyNetErr(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswer))
	if err != nil {
		return nil, friendlyNetErr(err)
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		s.revoked = true
		return nil, ErrRevoked
	case http.StatusTooManyRequests:
		c.lock.mu.Lock()
		c.lock.until = c.now().Add(lockoutWait)
		until := c.lock.until
		c.lock.mu.Unlock()
		return nil, &LockedOutError{Until: until}
	default:
		return nil, fmt.Errorf("%s: the switch answered HTTP %d", tool, resp.StatusCode)
	}
	var env struct {
		Result *struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("%s: unexpected answer: %w", tool, err)
	}
	if env.Error != nil {
		return nil, &MCPError{Tool: tool, Message: env.Error.Message}
	}
	if env.Result == nil || len(env.Result.Content) == 0 {
		return nil, fmt.Errorf("%s: the switch gave no result", tool)
	}
	text := env.Result.Content[0].Text
	if env.Result.IsError {
		return nil, &MCPError{Tool: tool, Message: text}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil, fmt.Errorf("%s: unexpected result: %w", tool, err)
	}
	return out, nil
}
