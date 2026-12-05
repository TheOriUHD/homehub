// Package ntfy watches an ntfy server's health and message count. It is a
// monitored system; HomeHub's alert channel of the same name is separate, and
// this package never publishes.
package ntfy

import (
	"context"
	"fmt"
	"time"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream"
	"github.com/TheOriUHD/homehub/internal/metrics"
)

const TypeID = "ntfy"

type Driver struct{}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "ntfy" }
func (Driver) Description() string {
	return "Health and message figures of an ntfy server. Read-only, separate from the ntfy alert channel."
}
func (Driver) SecretNames() []string { return nil }

func newClient(config map[string]any) (*upstream.Client, error) {
	return upstream.New(upstream.Options{
		Product: "ntfy", Address: upstream.Str(config, "address"),
		Example: "https://ntfy.example.com", DefaultScheme: "https",
		AuthHint: "these endpoints are normally public, so check the server's access settings",
	})
}

// Overview is one reading.
type Overview struct {
	Healthy     bool    `json:"healthy"`
	Messages    int64   `json:"messages"`
	MessageRate float64 `json:"messageRate"`
}

func read(ctx context.Context, c *upstream.Client) (*Overview, error) {
	var health struct {
		Healthy bool `json:"healthy"`
	}
	if err := c.GetJSON(ctx, "/v1/health", &health); err != nil {
		return nil, err
	}
	var stats struct {
		Messages int64   `json:"messages"`
		Rate     float64 `json:"messages_rate"`
	}
	if err := c.GetJSON(ctx, "/v1/stats", &stats); err != nil {
		return nil, err
	}
	return &Overview{Healthy: health.Healthy, Messages: stats.Messages, MessageRate: stats.Rate}, nil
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
	if !o.Healthy {
		return integration.TestResult{OK: false, Message: "ntfy answers but reports itself unhealthy"}
	}
	return integration.TestResult{OK: true, Message: fmt.Sprintf("Connected to ntfy, %d messages so far", o.Messages)}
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
}

func (c *Conn) Close() { c.client.Close() }

// Overview returns the latest reading.
func (c *Conn) Overview(ctx context.Context) (*Overview, error) {
	return c.cache.Get(ctx, 10*time.Second, func(ctx context.Context) (*Overview, error) { return read(ctx, c.client) })
}

func (c *Conn) Health(ctx context.Context) integration.Health {
	o, err := c.Overview(ctx)
	if err != nil {
		return upstream.Unreachable(err)
	}
	if !o.Healthy {
		return upstream.Verdict([]string{"ntfy reports itself unhealthy"})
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
	return []metrics.Sample{
		{Resource: res, Metric: "messages", Unit: "count", TS: now, Value: float64(o.Messages)},
		{Resource: res, Metric: "message_rate", Unit: "per_min", TS: now, Value: o.MessageRate * 60},
	}, nil
}
