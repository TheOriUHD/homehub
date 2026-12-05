// Package grafana reads a Grafana server's health, dashboards and data sources.
// It never changes anything, and HomeHub does not embed dashboards.
package grafana

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream"
	"github.com/TheOriUHD/homehub/internal/metrics"
)

const (
	TypeID      = "grafana"
	readingsTTL = 60 * time.Second
	searchLimit = 5000
)

type Driver struct{}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "Grafana" }
func (Driver) Description() string {
	return "Version, database state and dashboards by folder, linked back to Grafana. Read-only."
}
func (Driver) SecretNames() []string { return []string{"token"} }

func newClient(config map[string]any, secrets map[string]string) (*upstream.Client, error) {
	if secrets["token"] == "" {
		return nil, errors.New("a service account token is required — the Viewer role is enough")
	}
	c, err := upstream.New(upstream.Options{
		Product: "Grafana", Address: upstream.Str(config, "address"),
		Example: "https://grafana.example.com", DefaultScheme: "https",
		InsecureTLS: upstream.Flag(config, "insecureTls"),
		AuthHint:    "check the service account token",
	})
	if err != nil {
		return nil, err
	}
	c.Header.Set("Authorization", "Bearer "+secrets["token"])
	return c, nil
}

type healthAnswer struct {
	Database string `json:"database"`
	Version  string `json:"version"`
}

func (Driver) Test(ctx context.Context, config map[string]any, secrets map[string]string) integration.TestResult {
	c, err := newClient(config, secrets)
	if err != nil {
		return integration.TestResult{OK: false, Message: err.Error()}
	}
	defer c.Close()
	ctx, cancel := upstream.TestContext(ctx)
	defer cancel()
	var health healthAnswer
	if err := c.GetJSON(ctx, "/api/health", &health); err != nil {
		return upstream.Failed(err)
	}
	// /api/health answers anyone, so only this proves the token.
	dashboards, err := readDashboards(ctx, c)
	if err != nil {
		return upstream.Failed(err)
	}
	return integration.TestResult{
		OK:      true,
		Message: fmt.Sprintf("Connected to Grafana %s, %d dashboards visible", health.Version, len(dashboards)),
		Detail:  map[string]any{"version": health.Version},
	}
}

func (d Driver) Open(ctx context.Context, inst integration.Instance, deps integration.Deps) (integration.Connection, error) {
	token, err := deps.Secret(ctx, "token")
	if err != nil {
		return nil, err
	}
	c, err := newClient(inst.Config, map[string]string{"token": token})
	if err != nil {
		return nil, err
	}
	return &Conn{client: c, inst: inst}, nil
}

// Overview is one reading. DataSources is absent when the token may not read
// them, which a Viewer token usually may not.
type Overview struct {
	Version     string       `json:"version"`
	Database    string       `json:"database"`
	Dashboards  []Dashboard  `json:"dashboards"`
	DataSources []DataSource `json:"dataSources,omitempty"`
}

// Dashboard is one dashboard. Path is relative to the Grafana address.
type Dashboard struct {
	UID    string `json:"uid"`
	Title  string `json:"title"`
	Folder string `json:"folder"`
	Path   string `json:"path"`
}

// DataSource is one configured source. URLs and credentials stay out of it.
type DataSource struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Default bool   `json:"default"`
}

func readDashboards(ctx context.Context, c *upstream.Client) ([]Dashboard, error) {
	var rows []struct {
		UID         string `json:"uid"`
		Title       string `json:"title"`
		URL         string `json:"url"`
		FolderTitle string `json:"folderTitle"`
	}
	if err := c.GetJSON(ctx, fmt.Sprintf("/api/search?type=dash-db&limit=%d", searchLimit), &rows); err != nil {
		return nil, err
	}
	out := make([]Dashboard, 0, len(rows))
	for _, r := range rows {
		out = append(out, Dashboard{UID: r.UID, Title: r.Title, Folder: r.FolderTitle, Path: r.URL})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Folder != out[j].Folder {
			return out[i].Folder < out[j].Folder
		}
		return out[i].Title < out[j].Title
	})
	return out, nil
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
	return c.cache.Get(ctx, readingsTTL, c.read)
}

func (c *Conn) read(ctx context.Context) (*Overview, error) {
	var health healthAnswer
	if err := c.client.GetJSON(ctx, "/api/health", &health); err != nil {
		return nil, err
	}
	dashboards, err := readDashboards(ctx, c.client)
	if err != nil {
		return nil, err
	}
	out := &Overview{Version: health.Version, Database: health.Database, Dashboards: dashboards}
	var sources []struct {
		Name      string `json:"name"`
		Type      string `json:"type"`
		IsDefault bool   `json:"isDefault"`
	}
	err = c.client.GetJSON(ctx, "/api/datasources", &sources)
	switch {
	case err == nil:
		out.DataSources = make([]DataSource, 0, len(sources))
		for _, s := range sources {
			out.DataSources = append(out.DataSources, DataSource{Name: s.Name, Type: s.Type, Default: s.IsDefault})
		}
	case upstream.IsStatus(err, 401, 403):
		// A Viewer token cannot read these. That is a section to leave out.
	default:
		return nil, err
	}
	return out, nil
}

func (c *Conn) Health(ctx context.Context) integration.Health {
	var health healthAnswer
	if err := c.client.GetJSON(ctx, "/api/health", &health); err != nil {
		// Grafana answers 503 with a body when its database is down, which is
		// the degraded case and not an unreachable server.
		if upstream.IsStatus(err, 503) {
			return upstream.Verdict([]string{"the Grafana database is not ok"})
		}
		return upstream.Unreachable(err)
	}
	if health.Database != "ok" {
		return upstream.Verdict([]string{"the Grafana database is not ok"})
	}
	if _, err := c.Overview(ctx); err != nil {
		return upstream.Verdict([]string{upstream.Friendly(err)})
	}
	return upstream.Verdict(nil)
}

func (c *Conn) Resources(ctx context.Context) ([]integration.Resource, error) {
	root := c.inst.ResourcePath()
	out := []integration.Resource{{Path: root, Kind: "instance", Name: c.inst.Name}}
	o, err := c.Overview(ctx)
	if err != nil {
		return out, err
	}
	for _, d := range o.Dashboards {
		out = append(out, integration.Resource{Path: root + "/dashboard/" + d.UID, Kind: "dashboard", Name: d.Title})
	}
	return out, nil
}

func (c *Conn) Collect(ctx context.Context) ([]metrics.Sample, error) {
	o, err := c.Overview(ctx)
	if err != nil {
		return nil, err
	}
	return []metrics.Sample{{Resource: c.inst.ResourcePath(), Metric: "dashboards", Unit: "count", TS: time.Now(), Value: float64(len(o.Dashboards))}}, nil
}
