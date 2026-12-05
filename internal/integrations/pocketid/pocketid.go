// Package pocketid watches Pocket ID and its TinyAuth gate through their health
// endpoints. It asks for no API key on purpose: Pocket ID keys are full admin
// keys. HomeHub's own OIDC login does not depend on this system.
package pocketid

import (
	"context"
	"fmt"
	"time"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream"
	"github.com/TheOriUHD/homehub/internal/metrics"
)

const TypeID = "pocketid"

type Driver struct{}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "Pocket ID" }
func (Driver) Description() string {
	return "State and uptime of Pocket ID and its gate. No API key, because Pocket ID keys are full admin keys."
}
func (Driver) SecretNames() []string { return nil }

type clients struct {
	id   *upstream.Client
	gate *upstream.Client // nil without a gate
}

func newClients(config map[string]any) (clients, error) {
	id, err := upstream.New(upstream.Options{
		Product: "Pocket ID", Address: upstream.Str(config, "address"),
		Example: "https://id.example.com", DefaultScheme: "https",
		AuthHint: "the health endpoint is public, so check the address",
	})
	if err != nil {
		return clients{}, err
	}
	out := clients{id: id}
	if addr := upstream.Str(config, "gateAddress"); addr != "" {
		gate, err := upstream.New(upstream.Options{
			Product: "The gate", Address: addr,
			Example: "https://auth.example.com", DefaultScheme: "https",
			AuthHint: "the health endpoint is public, so check the address",
		})
		if err != nil {
			return clients{}, err
		}
		out.gate = gate
	}
	return out, nil
}

func (c clients) close() {
	c.id.Close()
	if c.gate != nil {
		c.gate.Close()
	}
}

func check(ctx context.Context, c *upstream.Client, path string, want int) error {
	r, err := c.Get(ctx, path)
	if err != nil {
		return err
	}
	if r.Code != want {
		return fmt.Errorf("%s answered %d, expected %d", c.Product, r.Code, want)
	}
	return nil
}

func (c clients) checkID(ctx context.Context) error { return check(ctx, c.id, "/healthz", 204) }
func (c clients) checkGate(ctx context.Context) error {
	return check(ctx, c.gate, "/api/healthz", 200)
}

func (Driver) Test(ctx context.Context, config map[string]any, _ map[string]string) integration.TestResult {
	c, err := newClients(config)
	if err != nil {
		return integration.TestResult{OK: false, Message: err.Error()}
	}
	defer c.close()
	ctx, cancel := upstream.TestContext(ctx)
	defer cancel()
	if err := c.checkID(ctx); err != nil {
		return upstream.Failed(err)
	}
	if c.gate == nil {
		return integration.TestResult{OK: true, Message: "Pocket ID is healthy"}
	}
	if err := c.checkGate(ctx); err != nil {
		return integration.TestResult{OK: false, Message: "Pocket ID is healthy, the gate is not: " + upstream.Friendly(err)}
	}
	return integration.TestResult{OK: true, Message: "Pocket ID and the gate are healthy"}
}

func (d Driver) Open(_ context.Context, inst integration.Instance, _ integration.Deps) (integration.Connection, error) {
	c, err := newClients(inst.Config)
	if err != nil {
		return nil, err
	}
	return &Conn{clients: c, inst: inst}, nil
}

// Overview is one reading. Gate is absent when none is configured.
type Overview struct {
	PocketID bool  `json:"pocketId"`
	Gate     *bool `json:"gate,omitempty"`
}

// Conn implements integration.Connection.
type Conn struct {
	clients
	inst  integration.Instance
	cache upstream.Cache[*Overview]
}

func (c *Conn) Close() { c.close() }

// Overview returns the latest reading. Unlike the other types a failed call is
// a reading here, so the page can show which service is down.
func (c *Conn) Overview(ctx context.Context) (*Overview, error) {
	return c.cache.Get(ctx, 10*time.Second, func(ctx context.Context) (*Overview, error) {
		out := &Overview{PocketID: c.checkID(ctx) == nil}
		if c.gate != nil {
			up := c.checkGate(ctx) == nil
			out.Gate = &up
		}
		return out, nil
	})
}

func (c *Conn) Health(ctx context.Context) integration.Health {
	if err := c.checkID(ctx); err != nil {
		return upstream.Unreachable(err)
	}
	if c.gate != nil {
		if err := c.checkGate(ctx); err != nil {
			return upstream.Verdict([]string{"the gate is down: " + upstream.Friendly(err)})
		}
	}
	return upstream.Verdict(nil)
}

func (c *Conn) Resources(context.Context) ([]integration.Resource, error) {
	return []integration.Resource{{Path: c.inst.ResourcePath(), Kind: "instance", Name: c.inst.Name}}, nil
}

func flag(v bool) float64 {
	if v {
		return 1
	}
	return 0
}

// Collect records each service as 0 or 1, which is what the uptime bars read.
func (c *Conn) Collect(ctx context.Context) ([]metrics.Sample, error) {
	o, err := c.Overview(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	res := c.inst.ResourcePath()
	out := []metrics.Sample{{Resource: res, Metric: "pocketid_up", Unit: "bool", TS: now, Value: flag(o.PocketID)}}
	if o.Gate != nil {
		out = append(out, metrics.Sample{Resource: res, Metric: "gate_up", Unit: "bool", TS: now, Value: flag(*o.Gate)})
	}
	return out, nil
}
