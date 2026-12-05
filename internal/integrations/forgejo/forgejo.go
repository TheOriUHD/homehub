// Package forgejo reads a Forgejo server's repositories and mirrors. It never
// changes anything on the server.
package forgejo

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
	TypeID = "forgejo"
	// A repository list is pages of calls and changes slowly; health asks every
	// 15 seconds.
	readingsTTL = 2 * time.Minute
	pageSize    = 50
	maxPages    = 200
	// staleFactor is how many mirror intervals may pass before a mirror counts
	// as stuck.
	staleFactor = 3
)

type Driver struct{}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "Forgejo" }
func (Driver) Description() string {
	return "Repositories, sources and pull mirrors with their last sync. Read-only."
}
func (Driver) SecretNames() []string { return []string{"token"} }

func newClient(config map[string]any, secrets map[string]string) (*upstream.Client, error) {
	if secrets["token"] == "" {
		return nil, errors.New("an API token is required — this server only answers signed-in calls. read:repository is enough")
	}
	c, err := upstream.New(upstream.Options{
		Product: "Forgejo", Address: upstream.Str(config, "address"),
		Example: "https://git.example.com", DefaultScheme: "https",
		InsecureTLS: upstream.Flag(config, "insecureTls"),
		AuthHint:    "check the token, and that it has the read:repository scope",
	})
	if err != nil {
		return nil, err
	}
	c.Header.Set("Authorization", "token "+secrets["token"])
	return c, nil
}

func (Driver) Test(ctx context.Context, config map[string]any, secrets map[string]string) integration.TestResult {
	c, err := newClient(config, secrets)
	if err != nil {
		return integration.TestResult{OK: false, Message: err.Error()}
	}
	defer c.Close()
	ctx, cancel := upstream.TestContext(ctx)
	defer cancel()
	var version struct {
		Version string `json:"version"`
	}
	if err := c.GetJSON(ctx, "/api/v1/version", &version); err != nil {
		return upstream.Failed(err)
	}
	if _, err := fetchPage(ctx, c, 1, 1); err != nil {
		return upstream.Failed(err)
	}
	return integration.TestResult{
		OK: true, Message: "Connected to Forgejo " + version.Version,
		Detail: map[string]any{"version": version.Version},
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

// Overview is one reading of the server.
type Overview struct {
	Version      string `json:"version"`
	Repositories []Repo `json:"repositories"`
	Mirrors      int    `json:"mirrors"`
}

// Repo is one repository.
type Repo struct {
	Owner         string     `json:"owner"`
	Name          string     `json:"name"`
	Mirror        bool       `json:"mirror"`
	DefaultBranch string     `json:"defaultBranch"`
	SizeBytes     int64      `json:"sizeBytes"`
	UpdatedAt     *time.Time `json:"updatedAt,omitempty"`
	MirroredAt    *time.Time `json:"mirroredAt,omitempty"`
	MirrorStale   bool       `json:"mirrorStale"`
	Private       bool       `json:"private"`
	Archived      bool       `json:"archived"`
	Path          string     `json:"path"`
}

type repoRow struct {
	Name  string `json:"name"`
	Owner struct {
		Login string `json:"login"`
	} `json:"owner"`
	Mirror         bool       `json:"mirror"`
	DefaultBranch  string     `json:"default_branch"`
	Size           int64      `json:"size"`
	UpdatedAt      *time.Time `json:"updated_at"`
	MirrorUpdated  *time.Time `json:"mirror_updated"`
	MirrorInterval string     `json:"mirror_interval"`
	Private        bool       `json:"private"`
	Archived       bool       `json:"archived"`
	FullName       string     `json:"full_name"`
}

func fetchPage(ctx context.Context, c *upstream.Client, page, limit int) ([]repoRow, error) {
	var out struct {
		Data []repoRow `json:"data"`
	}
	path := fmt.Sprintf("/api/v1/repos/search?limit=%d&page=%d&sort=updated&order=desc", limit, page)
	if err := c.GetJSON(ctx, path, &out); err != nil {
		return nil, err
	}
	return out.Data, nil
}

func known(t *time.Time) *time.Time {
	if t == nil || t.IsZero() || t.Year() <= 1 {
		return nil
	}
	return t
}

// mirrorStale applies the rule. An interval of zero means "only on demand", and
// a mirror that has not synced once has no age to judge.
func mirrorStale(r repoRow, now time.Time) bool {
	if !r.Mirror || known(r.MirrorUpdated) == nil {
		return false
	}
	interval, err := time.ParseDuration(r.MirrorInterval)
	if err != nil || interval <= 0 {
		return false
	}
	return now.Sub(*r.MirrorUpdated) > staleFactor*interval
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
	var version struct {
		Version string `json:"version"`
	}
	if err := c.client.GetJSON(ctx, "/api/v1/version", &version); err != nil {
		return nil, err
	}
	out := &Overview{Version: version.Version, Repositories: []Repo{}}
	now := time.Now()
	for page := 1; page <= maxPages; page++ {
		rows, err := fetchPage(ctx, c.client, page, pageSize)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if r.Mirror {
				out.Mirrors++
			}
			out.Repositories = append(out.Repositories, Repo{
				Owner: r.Owner.Login, Name: r.Name, Mirror: r.Mirror, DefaultBranch: r.DefaultBranch,
				SizeBytes: r.Size * 1024, UpdatedAt: known(r.UpdatedAt), MirroredAt: known(r.MirrorUpdated),
				MirrorStale: mirrorStale(r, now), Private: r.Private, Archived: r.Archived, Path: r.FullName,
			})
		}
		// The server caps a page below what was asked for when configured to,
		// so only an empty page means the end.
		if len(rows) == 0 {
			break
		}
	}
	sort.Slice(out.Repositories, func(i, j int) bool { return out.Repositories[i].Path < out.Repositories[j].Path })
	return out, nil
}

func problems(o *Overview) []string {
	var stale []string
	for _, r := range o.Repositories {
		if r.MirrorStale {
			stale = append(stale, r.Path)
		}
	}
	switch len(stale) {
	case 0:
		return nil
	case 1:
		return []string{"mirror " + stale[0] + " has stopped syncing"}
	}
	return []string{fmt.Sprintf("%d mirrors have stopped syncing", len(stale))}
}

func (c *Conn) Health(ctx context.Context) integration.Health {
	// Sign-in-required servers answer 403 on the version; this one needs no token.
	if err := c.client.GetJSON(ctx, "/api/healthz", nil); err != nil {
		return upstream.Unreachable(err)
	}
	o, err := c.Overview(ctx)
	if err != nil {
		return upstream.Verdict([]string{upstream.Friendly(err)})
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
	for _, r := range o.Repositories {
		out = append(out, integration.Resource{Path: root + "/repo/" + r.Owner + "/" + r.Name, Kind: "repo", Name: r.Owner + "/" + r.Name})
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
	return []metrics.Sample{
		{Resource: res, Metric: "repositories", Unit: "count", TS: now, Value: float64(len(o.Repositories))},
		{Resource: res, Metric: "mirrors", Unit: "count", TS: now, Value: float64(o.Mirrors)},
	}, nil
}
