// Package cloudflared reads one Cloudflare Tunnel connector's metrics server.
// One instance is one connector; the metrics port takes no credentials and
// this package sends nothing but GETs.
package cloudflared

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream"
	"github.com/TheOriUHD/homehub/internal/metrics"
)

const (
	TypeID      = "cloudflared"
	readingsTTL = 10 * time.Second
)

type Driver struct{}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "Cloudflare Tunnel" }
func (Driver) Description() string {
	return "One tunnel connector: connections, requests, errors and version. Read-only."
}
func (Driver) SecretNames() []string { return nil }

func newClient(config map[string]any) (*upstream.Client, error) {
	return upstream.New(upstream.Options{
		Product: "cloudflared", Address: upstream.Str(config, "address"),
		Example: "http://192.168.1.27:2000", DefaultScheme: "http",
		AuthHint: "the metrics port takes no login, so check the address",
	})
}

// Overview is one reading of a connector.
type Overview struct {
	Ready       bool   `json:"ready"`
	Connections int    `json:"connections"`
	ConnectorID string `json:"connectorId"`
	Version     string `json:"version"`
	Requests    int64  `json:"requests"`
	Errors      int64  `json:"errors"`
}

var buildVersion = regexp.MustCompile(`[{,]version="([^"]*)"`)

// parseMetrics reads the few lines it needs from Prometheus text. It takes the
// metric name up to the first space or brace, so a labelled line still counts.
func parseMetrics(text string, o *Overview) {
	for _, line := range strings.Split(text, "\n") {
		if line == "" || line[0] == '#' {
			continue
		}
		name, _, _ := strings.Cut(line, " ")
		name, _, _ = strings.Cut(name, "{")
		if name == "build_info" {
			// Labels can hold spaces, so this one reads the whole line.
			if m := buildVersion.FindStringSubmatch(line); m != nil {
				o.Version = m[1]
			}
			continue
		}
		fields := strings.Fields(line)
		value, err := strconv.ParseFloat(fields[len(fields)-1], 64)
		if err != nil {
			continue
		}
		switch name {
		case "cloudflared_tunnel_total_requests":
			o.Requests = int64(value)
		case "cloudflared_tunnel_request_errors":
			o.Errors = int64(value)
		}
	}
}

func read(ctx context.Context, c *upstream.Client) (*Overview, error) {
	// /ready answers 503 with the same JSON once no connection is left. That
	// is the degraded case, so the status code is not the signal here.
	r, err := c.Get(ctx, "/ready")
	if err != nil {
		return nil, err
	}
	var ready struct {
		Status      int    `json:"status"`
		Connections int    `json:"readyConnections"`
		ConnectorID string `json:"connectorId"`
	}
	if err := json.Unmarshal(r.Body, &ready); err != nil {
		return nil, fmt.Errorf("that address did not answer like a cloudflared metrics server (%d) — it needs --metrics on the connector", r.Code)
	}
	out := &Overview{Ready: ready.Status == 200, Connections: ready.Connections, ConnectorID: ready.ConnectorID}
	m, err := c.Get(ctx, "/metrics")
	if err != nil {
		return nil, err
	}
	if m.Code == 200 {
		parseMetrics(string(m.Body), out)
	}
	return out, nil
}

func (Driver) Test(ctx context.Context, config map[string]any, _ map[string]string) integration.TestResult {
	c, err := newClient(config)
	if err != nil {
		return integration.TestResult{OK: false, Message: err.Error()}
	}
	defer c.Close()
	ctx, cancel := upstream.TestContext(ctx)
	defer cancel()
	o, err := read(ctx, c)
	if err != nil {
		return upstream.Failed(err)
	}
	if o.Connections == 0 {
		return integration.TestResult{OK: false, Message: "the connector answers but has no tunnel connection to Cloudflare"}
	}
	return integration.TestResult{OK: true, Message: fmt.Sprintf("Connected to cloudflared %s, %d tunnel connections", o.Version, o.Connections)}
}

func (d Driver) Open(_ context.Context, inst integration.Instance, _ integration.Deps) (integration.Connection, error) {
	c, err := newClient(inst.Config)
	if err != nil {
		return nil, err
	}
	return &Conn{client: c, inst: inst}, nil
}

// Conn implements integration.Connection.
type Conn struct {
	client *upstream.Client
	inst   integration.Instance
	cache  upstream.Cache[*Overview]

	mu       sync.Mutex
	lastReqs int64
	lastAt   time.Time
}

func (c *Conn) Close() { c.client.Close() }

// Overview returns the latest reading.
func (c *Conn) Overview(ctx context.Context) (*Overview, error) {
	return c.cache.Get(ctx, readingsTTL, func(ctx context.Context) (*Overview, error) { return read(ctx, c.client) })
}

func (c *Conn) Health(ctx context.Context) integration.Health {
	o, err := c.Overview(ctx)
	if err != nil {
		return upstream.Unreachable(err)
	}
	if o.Connections == 0 {
		return upstream.Verdict([]string{"the connector has no tunnel connection to Cloudflare"})
	}
	return upstream.Verdict(nil)
}

func (c *Conn) Resources(context.Context) ([]integration.Resource, error) {
	return []integration.Resource{{Path: c.inst.ResourcePath(), Kind: "instance", Name: c.inst.Name}}, nil
}

func (c *Conn) Collect(ctx context.Context) ([]metrics.Sample, error) {
	o, err := c.Overview(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	res := c.inst.ResourcePath()
	out := []metrics.Sample{
		{Resource: res, Metric: "connections", Unit: "count", TS: now, Value: float64(o.Connections)},
		{Resource: res, Metric: "request_errors", Unit: "count", TS: now, Value: float64(o.Errors)},
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// The counter restarts with the process; a drop is a restart, not a rate.
	if !c.lastAt.IsZero() && o.Requests >= c.lastReqs {
		if minutes := now.Sub(c.lastAt).Minutes(); minutes > 0 {
			rate := float64(o.Requests-c.lastReqs) / minutes
			out = append(out, metrics.Sample{Resource: res, Metric: "requests_per_min", Unit: "per_min", TS: now, Value: rate})
		}
	}
	c.lastReqs, c.lastAt = o.Requests, now
	return out, nil
}
