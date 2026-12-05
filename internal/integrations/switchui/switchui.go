// Package switchui integrates an OpenWrt switch running the switchui app
// (the owner's ClusterPH Core, a SL510S-4T2XS) as the console's Network app.
//
// Everything here follows the switch's hand-off (switch-ui DESIGN.md §4.0
// and §5): HomeHub holds one read-only API key, exchanges it for one rpcd
// session and reuses it, calls only the read methods of the §4.0 plan, one
// at a time and never faster than the plan, and keeps its own copy of the
// history the switch throws away. Browsers ask HomeHub, never the switch.
package switchui

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/TheOriUHD/homehub/internal/integration"
)

const TypeID = "switchui"

// DefaultBaseURL is the switch's management address.
const DefaultBaseURL = "http://192.168.1.2"

// KeyHint is where the owner gets the key.
const KeyHint = "create an API key named \"HomeHub\" in the switch's Settings, Management, API keys (read-only to watch, admin to change port settings too)"

type Driver struct {
	Store  Store
	Logger *slog.Logger
}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "OpenWrt switch" }
func (Driver) Description() string {
	return "An OpenWrt switch running the switchui app: ports, link speeds, traffic, clients, VLANs, LLDP neighbours, spanning tree, fan and the switch's own event log, read with a read-only API key."
}
func (Driver) SecretNames() []string { return []string{"apiKey"} }

func baseURL(config map[string]any) (string, error) {
	raw, _ := config["baseUrl"].(string)
	raw = strings.TrimSpace(raw)
	if raw == "" {
		raw = DefaultBaseURL
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%q is not a valid switch address, e.g. %s", raw, DefaultBaseURL)
	}
	return u.Scheme + "://" + u.Host, nil
}

func checkKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("an API key is required: " + KeyHint)
	}
	if !strings.HasPrefix(key, "swui_") {
		return errors.New("that is not a switch API key (they start with swui_): " + KeyHint)
	}
	return nil
}

// Test signs in (or reuses the session a running connection already holds)
// and reads the switch's status.
func (Driver) Test(ctx context.Context, config map[string]any, secrets map[string]string) integration.TestResult {
	base, err := baseURL(config)
	if err != nil {
		return integration.TestResult{Message: err.Error()}
	}
	key := strings.TrimSpace(secrets["apiKey"])
	if err := checkKey(key); err != nil {
		return integration.TestResult{Message: err.Error()}
	}
	c := newClient(base, key)
	defer c.close()
	var st statusReading
	if err := c.Call(ctx, "switchui", "status", nil, &st); err != nil {
		return integration.TestResult{Message: err.Error()}
	}
	rights := "a read-only key"
	if c.Role() == "admin" {
		rights = "an admin key (HomeHub may change port settings)"
	}
	name := st.Description
	if name == "" {
		name = st.Hostname
	}
	return integration.TestResult{
		OK:      true,
		Message: fmt.Sprintf("Connected to %s (%s, %s) with %s", name, st.Model, st.Release.Revision, rights),
		Detail:  map[string]any{"model": st.Model, "firmware": st.Release.Description},
	}
}

// Open starts the poller. It makes no call itself: the poller's first round
// does, reusing the session when there is one.
func (d Driver) Open(ctx context.Context, inst integration.Instance, deps integration.Deps) (integration.Connection, error) {
	base, err := baseURL(inst.Config)
	if err != nil {
		return nil, err
	}
	key, err := deps.Secret(ctx, "apiKey")
	if err != nil {
		return nil, fmt.Errorf("reading the API key: %w", err)
	}
	key = strings.TrimSpace(key)
	if err := checkKey(key); err != nil {
		return nil, err
	}
	conn := newConn(inst, newClient(base, key), d.Store, d.Logger)
	conn.start()
	return conn, nil
}

// Health reports what the poller last saw; it never calls the switch. The
// switch's own problems (a port down, a hot module) are signals of their
// own, so they stay out of the status message.
func (c *Conn) Health(ctx context.Context) integration.Health {
	select {
	case <-c.first:
	case <-ctx.Done():
		return integration.Health{Status: integration.StatusConnecting, Message: "waiting for the switch's first answer"}
	}
	if c.c.Revoked() {
		return integration.Health{Status: integration.StatusUnreachable, Message: ErrRevoked.Error()}
	}
	if until := c.c.LockedUntil(); !until.IsZero() {
		return integration.Health{Status: integration.StatusDegraded, Message: (&LockedOutError{Until: until}).Error()}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastErr != nil && c.now().Sub(c.lastOK) > time.Minute {
		return integration.Health{Status: integration.StatusUnreachable, Message: c.lastErr.Error()}
	}
	if _, ok := c.readings["status"]; !ok {
		for _, m := range c.c.Denied() {
			if m == "switchui.status" {
				return integration.Health{Status: integration.StatusDegraded, Message: "the key may not read the switch's status; " + KeyHint}
			}
		}
		if c.lastErr != nil {
			return integration.Health{Status: integration.StatusUnreachable, Message: c.lastErr.Error()}
		}
	}
	return integration.Health{Status: integration.StatusConnected}
}

// Resources are the switch and its ports.
func (c *Conn) Resources(ctx context.Context) ([]integration.Resource, error) {
	out := []integration.Resource{{Path: c.resource(), Kind: "switch", Name: c.inst.Name}}
	c.mu.Lock()
	pr, ok := c.readings["ports"]
	c.mu.Unlock()
	if !ok {
		return out, nil
	}
	var ports portsReading
	if err := jsonUnmarshal(pr.raw, &ports); err != nil {
		return out, nil
	}
	for _, p := range ports.Ports {
		n, ok := PortNumber(p.Name)
		if !ok {
			continue
		}
		name := fmt.Sprintf("Port %d", n)
		if d := strings.TrimSpace(p.Description); d != "" {
			name += " (" + d + ")"
		}
		out = append(out, integration.Resource{Path: PortResource(c.resource(), n), Kind: "port", Name: name})
	}
	return out, nil
}
