// Package pbs reads Proxmox Backup Server: datastores, backup groups and
// tasks. It never changes anything on the server.
package pbs

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream"
	"github.com/TheOriUHD/homehub/internal/metrics"
)

const (
	TypeID = "pbs"
	// fullPct is where a datastore starts to count as a problem.
	fullPct = 85
	// failedWindow is how far back a failed task still counts.
	failedWindow = 24 * time.Hour
	taskLimit    = 50
	readingsTTL  = 20 * time.Second
)

type Driver struct{}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "Proxmox Backup Server" }
func (Driver) Description() string {
	return "Datastores with fill level and forecast, backup groups, garbage collection and recent tasks. Read-only."
}
func (Driver) SecretNames() []string { return []string{"token_secret"} }

func newClient(config map[string]any, secrets map[string]string) (*upstream.Client, error) {
	tokenID := upstream.Str(config, "tokenId")
	if !strings.Contains(tokenID, "!") {
		return nil, errors.New("the token ID looks like user@pbs!name, including the part after the exclamation mark")
	}
	if secrets["token_secret"] == "" {
		return nil, errors.New("the token secret is required")
	}
	c, err := upstream.New(upstream.Options{
		Product: "Proxmox Backup Server", Address: upstream.Str(config, "address"),
		Example: "https://192.168.1.10:8007", DefaultScheme: "https",
		InsecureTLS: upstream.Flag(config, "insecureTls"),
		AuthHint:    "check the token ID and secret, and that the token has Datastore.Audit and Sys.Audit",
	})
	if err != nil {
		return nil, err
	}
	c.Header.Set("Authorization", "PBSAPIToken="+tokenID+":"+secrets["token_secret"])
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
		Data struct {
			Version string `json:"version"`
			Release string `json:"release"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, "/api2/json/version", &version); err != nil {
		return upstream.Failed(err)
	}
	// The version answers for any valid token; this proves the token can see.
	var usage struct {
		Data []usageRow `json:"data"`
	}
	if err := c.GetJSON(ctx, "/api2/json/status/datastore-usage", &usage); err != nil {
		return upstream.Failed(err)
	}
	return integration.TestResult{
		OK:      true,
		Message: fmt.Sprintf("Connected to Proxmox Backup Server %s.%s, %d datastores visible", version.Data.Version, version.Data.Release, len(usage.Data)),
		Detail:  map[string]any{"version": version.Data.Version},
	}
}

func (d Driver) Open(ctx context.Context, inst integration.Instance, deps integration.Deps) (integration.Connection, error) {
	secret, err := deps.Secret(ctx, "token_secret")
	if err != nil {
		return nil, err
	}
	c, err := newClient(inst.Config, map[string]string{"token_secret": secret})
	if err != nil {
		return nil, err
	}
	return &Conn{client: c, inst: inst}, nil
}

// Overview is one reading of the server.
type Overview struct {
	Version    string      `json:"version"`
	Datastores []Datastore `json:"datastores"`
	Groups     []Group     `json:"groups"`
	Tasks      []Task      `json:"tasks"`
	// FailedTasks counts failures in the last 24 hours. The list above stops at
	// 50, so on a busy server this is asked for separately.
	FailedTasks int `json:"failedTasks"`
}

// Datastore is one store with its forecast. EstimatedFull is empty when PBS has
// no forecast, which is what it says about a store that is not growing.
type Datastore struct {
	Name          string     `json:"name"`
	UsedBytes     int64      `json:"usedBytes"`
	TotalBytes    int64      `json:"totalBytes"`
	EstimatedFull *time.Time `json:"estimatedFull,omitempty"`
	LastGC        *time.Time `json:"lastGc,omitempty"`
	GroupCount    int        `json:"groupCount"`
	Error         string     `json:"error,omitempty"`
}

// Group is one backup group.
type Group struct {
	Datastore  string     `json:"datastore"`
	Type       string     `json:"type"`
	ID         string     `json:"id"`
	Snapshots  int        `json:"snapshots"`
	LastBackup *time.Time `json:"lastBackup,omitempty"`
}

// Task is one finished or running task. Status is empty while it runs.
type Task struct {
	ID        string     `json:"id"`
	Type      string     `json:"type"`
	Target    string     `json:"target"`
	StartedAt time.Time  `json:"startedAt"`
	EndedAt   *time.Time `json:"endedAt,omitempty"`
	Status    string     `json:"status"`
	Failed    bool       `json:"failed"`
}

type usageRow struct {
	Store         string `json:"store"`
	Total         int64  `json:"total"`
	Used          int64  `json:"used"`
	EstimatedFull *int64 `json:"estimated-full-date"`
	Error         string `json:"error"`
}

type taskRow struct {
	UPID       string `json:"upid"`
	WorkerType string `json:"worker_type"`
	WorkerID   string `json:"worker_id"`
	StartTime  int64  `json:"starttime"`
	EndTime    int64  `json:"endtime"`
	Status     string `json:"status"`
}

func epoch(v int64) *time.Time {
	if v <= 0 {
		return nil
	}
	t := time.Unix(v, 0).UTC()
	return &t
}

// taskFailed reads a task's end state. Warnings are a finished task, and a task
// without a status is still running.
func taskFailed(status string) bool {
	return status != "" && status != "OK" && status != "unknown" && !strings.HasPrefix(status, "WARNINGS")
}

// upidStart reads the start time out of a UPID, the only timestamp the gc
// endpoint gives: UPID:node:pid:pstart:task:starttime:type:id:user:
func upidStart(upid string) *time.Time {
	parts := strings.Split(upid, ":")
	if len(parts) < 6 {
		return nil
	}
	v, err := strconv.ParseInt(parts[5], 16, 64)
	if err != nil {
		return nil
	}
	return epoch(v)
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
		Data struct {
			Version string `json:"version"`
			Release string `json:"release"`
		} `json:"data"`
	}
	if err := c.client.GetJSON(ctx, "/api2/json/version", &version); err != nil {
		return nil, err
	}
	var usage struct {
		Data []usageRow `json:"data"`
	}
	if err := c.client.GetJSON(ctx, "/api2/json/status/datastore-usage", &usage); err != nil {
		return nil, err
	}
	out := &Overview{
		Version: version.Data.Version + "." + version.Data.Release, Datastores: []Datastore{}, Groups: []Group{}, Tasks: []Task{},
	}
	for _, row := range usage.Data {
		store := Datastore{Name: row.Store, UsedBytes: row.Used, TotalBytes: row.Total, Error: row.Error}
		if row.EstimatedFull != nil {
			store.EstimatedFull = epoch(*row.EstimatedFull)
		}
		if row.Error == "" {
			path := "/api2/json/admin/datastore/" + url.PathEscape(row.Store)
			var groups struct {
				Data []struct {
					Type  string `json:"backup-type"`
					ID    string `json:"backup-id"`
					Count int    `json:"backup-count"`
					Last  int64  `json:"last-backup"`
				} `json:"data"`
			}
			if err := c.client.GetJSON(ctx, path+"/groups", &groups); err != nil {
				return nil, err
			}
			store.GroupCount = len(groups.Data)
			for _, g := range groups.Data {
				out.Groups = append(out.Groups, Group{Datastore: row.Store, Type: g.Type, ID: g.ID, Snapshots: g.Count, LastBackup: epoch(g.Last)})
			}
			var gc struct {
				Data struct {
					UPID string `json:"upid"`
				} `json:"data"`
			}
			if err := c.client.GetJSON(ctx, path+"/gc", &gc); err != nil {
				return nil, err
			}
			store.LastGC = upidStart(gc.Data.UPID)
		}
		out.Datastores = append(out.Datastores, store)
	}
	sort.Slice(out.Groups, func(i, j int) bool {
		a, b := out.Groups[i], out.Groups[j]
		if a.Datastore != b.Datastore {
			return a.Datastore < b.Datastore
		}
		return a.Type+"/"+a.ID < b.Type+"/"+b.ID
	})
	tasks, err := c.tasks(ctx, fmt.Sprintf("?limit=%d", taskLimit))
	if err != nil {
		return nil, err
	}
	out.Tasks = tasks
	since := time.Now().Add(-failedWindow)
	failed, err := c.tasks(ctx, fmt.Sprintf("?errors=1&since=%d&limit=500", since.Unix()))
	if err != nil {
		return nil, err
	}
	for _, task := range failed {
		if task.Failed && task.StartedAt.After(since) {
			out.FailedTasks++
		}
	}
	return out, nil
}

func (c *Conn) tasks(ctx context.Context, query string) ([]Task, error) {
	var rows struct {
		Data []taskRow `json:"data"`
	}
	if err := c.client.GetJSON(ctx, "/api2/json/nodes/localhost/tasks"+query, &rows); err != nil {
		return nil, err
	}
	out := make([]Task, 0, len(rows.Data))
	for _, r := range rows.Data {
		out = append(out, Task{
			ID: r.UPID, Type: r.WorkerType, Target: r.WorkerID, StartedAt: time.Unix(r.StartTime, 0).UTC(),
			EndedAt: epoch(r.EndTime), Status: r.Status, Failed: taskFailed(r.Status),
		})
	}
	return out, nil
}

// problems applies the degraded rule.
func problems(o *Overview) []string {
	var out []string
	for _, ds := range o.Datastores {
		switch {
		case ds.Error != "":
			out = append(out, "datastore "+ds.Name+" reports an error")
		case ds.TotalBytes > 0 && float64(ds.UsedBytes)/float64(ds.TotalBytes)*100 > fullPct:
			out = append(out, fmt.Sprintf("datastore %s is above %d %% full", ds.Name, fullPct))
		}
	}
	if o.FailedTasks > 0 {
		out = append(out, "a task failed in the last 24 hours")
	}
	return out
}

func (c *Conn) Health(ctx context.Context) integration.Health {
	var version struct{}
	if err := c.client.GetJSON(ctx, "/api2/json/version", &version); err != nil {
		return upstream.Unreachable(err)
	}
	o, err := c.Overview(ctx)
	if err != nil {
		return upstream.Verdict([]string{upstream.Friendly(err)})
	}
	return upstream.Verdict(problems(o))
}

func (c *Conn) Resources(ctx context.Context) ([]integration.Resource, error) {
	out := []integration.Resource{{Path: c.inst.ResourcePath(), Kind: "instance", Name: c.inst.Name}}
	o, err := c.Overview(ctx)
	if err != nil {
		return out, err
	}
	for _, ds := range o.Datastores {
		out = append(out, integration.Resource{Path: c.inst.ResourcePath() + "/datastore/" + ds.Name, Kind: "datastore", Name: ds.Name})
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
	out := []metrics.Sample{{Resource: res, Metric: "backup_groups", Unit: "count", TS: now, Value: float64(len(o.Groups))}}
	for _, ds := range o.Datastores {
		sub := res + "/datastore/" + ds.Name
		out = append(out,
			metrics.Sample{Resource: sub, Metric: "used_bytes", Unit: "bytes", TS: now, Value: float64(ds.UsedBytes)},
			metrics.Sample{Resource: sub, Metric: "total_bytes", Unit: "bytes", TS: now, Value: float64(ds.TotalBytes)},
		)
	}
	return out, nil
}
