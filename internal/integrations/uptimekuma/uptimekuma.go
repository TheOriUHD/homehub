// Package uptimekuma reads one Uptime Kuma status page. Those endpoints are
// public, so it takes no credentials, and it sends nothing but GETs.
package uptimekuma

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"time"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream"
	"github.com/TheOriUHD/homehub/internal/metrics"
)

const (
	TypeID      = "uptimekuma"
	readingsTTL = 30 * time.Second
	// recentBeats is how much of each monitor's history reaches the page.
	recentBeats = 40

	StatusDown        = 0
	StatusUp          = 1
	StatusPending     = 2
	StatusMaintenance = 3
	// StatusUnknown stands in for a monitor with no heartbeat yet.
	StatusUnknown = -1
)

type Driver struct{}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "Uptime Kuma" }
func (Driver) Description() string {
	return "Monitors of one status page with state, ping, 24-hour uptime and recent heartbeats. Read-only."
}
func (Driver) SecretNames() []string { return nil }

type reader struct {
	client *upstream.Client
	slug   string
}

func newReader(config map[string]any) (*reader, error) {
	slug := upstream.Str(config, "slug")
	if slug == "" {
		return nil, errors.New("the status page slug is required, the last part of the page's address")
	}
	c, err := upstream.New(upstream.Options{
		Product: "Uptime Kuma", Address: upstream.Str(config, "address"),
		Example: "http://192.168.1.70:3001", DefaultScheme: "http",
		AuthHint: "status pages are public, so check that this one is published",
	})
	if err != nil {
		return nil, err
	}
	return &reader{client: c, slug: slug}, nil
}

func (r *reader) read(ctx context.Context) (*Overview, error) {
	slug := url.PathEscape(r.slug)
	var page struct {
		Config struct {
			Title string `json:"title"`
		} `json:"config"`
		Groups []struct {
			Name     string `json:"name"`
			Monitors []struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
				Type string `json:"type"`
			} `json:"monitorList"`
		} `json:"publicGroupList"`
	}
	if err := r.client.GetJSON(ctx, "/api/status-page/"+slug, &page); err != nil {
		if upstream.IsStatus(err, 404) {
			return nil, fmt.Errorf("Uptime Kuma has no status page with the slug %q", r.slug)
		}
		return nil, err
	}
	var beats struct {
		Heartbeats map[string][]struct {
			Status int      `json:"status"`
			Ping   *float64 `json:"ping"`
		} `json:"heartbeatList"`
		Uptime map[string]float64 `json:"uptimeList"`
	}
	if err := r.client.GetJSON(ctx, "/api/status-page/heartbeat/"+slug, &beats); err != nil {
		return nil, err
	}
	out := &Overview{Title: page.Config.Title, Groups: []Group{}}
	for _, g := range page.Groups {
		group := Group{Name: g.Name, Monitors: []Monitor{}}
		for _, m := range g.Monitors {
			key := strconv.Itoa(m.ID)
			mon := Monitor{ID: m.ID, Name: m.Name, Type: m.Type, Status: StatusUnknown, Beats: []int{}}
			list := beats.Heartbeats[key]
			for _, b := range list {
				mon.Beats = append(mon.Beats, b.Status)
			}
			if len(mon.Beats) > recentBeats {
				mon.Beats = mon.Beats[len(mon.Beats)-recentBeats:]
			}
			if n := len(list); n > 0 {
				mon.Status = list[n-1].Status
				mon.PingMs = list[n-1].Ping
			}
			if v, ok := beats.Uptime[key+"_24"]; ok {
				mon.Uptime24h = &v
			}
			group.Monitors = append(group.Monitors, mon)
		}
		out.Groups = append(out.Groups, group)
	}
	return out, nil
}

func (Driver) Test(ctx context.Context, config map[string]any, _ map[string]string) integration.TestResult {
	r, err := newReader(config)
	if err != nil {
		return integration.TestResult{OK: false, Message: err.Error()}
	}
	defer r.client.Close()
	ctx, cancel := upstream.TestContext(ctx)
	defer cancel()
	o, err := r.read(ctx)
	if err != nil {
		return upstream.Failed(err)
	}
	up, total := o.Counts()
	return integration.TestResult{OK: true, Message: fmt.Sprintf("Connected to the status page %q, %d of %d monitors up", o.Title, up, total)}
}

func (d Driver) Open(_ context.Context, inst integration.Instance, _ integration.Deps) (integration.Connection, error) {
	r, err := newReader(inst.Config)
	if err != nil {
		return nil, err
	}
	return &Conn{reader: r, inst: inst}, nil
}

// Overview is one reading of the status page.
type Overview struct {
	Title  string  `json:"title"`
	Groups []Group `json:"groups"`
}

// Group is one group of monitors on the page.
type Group struct {
	Name     string    `json:"name"`
	Monitors []Monitor `json:"monitors"`
}

// Monitor is one monitor. Beats holds its recent statuses, oldest first.
type Monitor struct {
	ID        int      `json:"id"`
	Name      string   `json:"name"`
	Type      string   `json:"type"`
	Status    int      `json:"status"`
	PingMs    *float64 `json:"pingMs,omitempty"`
	Uptime24h *float64 `json:"uptime24h,omitempty"`
	Beats     []int    `json:"beats"`
}

// Counts returns the monitors up and the monitors there are.
func (o *Overview) Counts() (up, total int) {
	for _, g := range o.Groups {
		for _, m := range g.Monitors {
			total++
			if m.Status == StatusUp {
				up++
			}
		}
	}
	return up, total
}

func problems(o *Overview) []string {
	var down []string
	for _, g := range o.Groups {
		for _, m := range g.Monitors {
			if m.Status == StatusDown {
				down = append(down, m.Name)
			}
		}
	}
	switch len(down) {
	case 0:
		return nil
	case 1:
		return []string{"monitor " + down[0] + " is down"}
	}
	return []string{fmt.Sprintf("%d monitors are down", len(down))}
}

// Conn implements integration.Connection.
type Conn struct {
	*reader
	inst  integration.Instance
	cache upstream.Cache[*Overview]
}

func (c *Conn) Close() { c.client.Close() }

// Overview returns the latest reading.
func (c *Conn) Overview(ctx context.Context) (*Overview, error) {
	return c.cache.Get(ctx, readingsTTL, c.read)
}

func (c *Conn) Health(ctx context.Context) integration.Health {
	o, err := c.Overview(ctx)
	if err != nil {
		return upstream.Unreachable(err)
	}
	return upstream.Verdict(problems(o))
}

func (c *Conn) Resources(ctx context.Context) ([]integration.Resource, error) {
	root := c.inst.ResourcePath()
	out := []integration.Resource{{Path: root, Kind: "instance", Name: c.inst.Name}}
	o, err := c.Overview(ctx)
	if err != nil {
		return out, err
	}
	for _, g := range o.Groups {
		for _, m := range g.Monitors {
			out = append(out, integration.Resource{Path: fmt.Sprintf("%s/monitor/%d", root, m.ID), Kind: "monitor", Name: m.Name})
		}
	}
	return out, nil
}

func (c *Conn) Collect(ctx context.Context) ([]metrics.Sample, error) {
	o, err := c.Overview(ctx)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	res := c.inst.ResourcePath()
	up, total := o.Counts()
	return []metrics.Sample{
		{Resource: res, Metric: "monitors_up", Unit: "count", TS: now, Value: float64(up)},
		{Resource: res, Metric: "monitors_total", Unit: "count", TS: now, Value: float64(total)},
	}, nil
}
