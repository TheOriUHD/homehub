// Package unraid reads an Unraid server through its GraphQL API. Every field
// name comes from api/generated-schema.graphql at unraid/api tag v4.37.5. The
// key has the viewer role and this package sends only queries.
package unraid

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream"
	"github.com/TheOriUHD/homehub/internal/metrics"
)

const (
	TypeID      = "unraid"
	readingsTTL = 20 * time.Second
)

type Driver struct{}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "Unraid" }
func (Driver) Description() string {
	return "Array state, disks with temperature and errors, the last parity check and shares. Read-only."
}
func (Driver) SecretNames() []string { return []string{"api_key"} }

func newClient(config map[string]any, secrets map[string]string) (*upstream.Client, error) {
	if secrets["api_key"] == "" {
		return nil, errors.New("an API key is required — one with the viewer role is enough")
	}
	c, err := upstream.New(upstream.Options{
		Product: "Unraid", Address: upstream.Str(config, "address"),
		Example: "http://192.168.1.5", DefaultScheme: "http",
		InsecureTLS: upstream.Flag(config, "insecureTls"),
		AuthHint:    "check the API key, and that it has the viewer role",
	})
	if err != nil {
		return nil, err
	}
	c.Header.Set("x-api-key", secrets["api_key"])
	return c, nil
}

// arrayQuery and sharesQuery travel separately: GraphQL nulls a whole answer
// over one non-null field it cannot read, and these two have different owners.
const (
	diskFields = `name idx device status type temp size numErrors fsSize fsUsed fsFree isSpinning`
	arrayQuery = `query HomeHubArray {
  array {
    state
    capacity { kilobytes { free used total } disks { free used total } }
    parityCheckStatus { date duration status errors progress running }
    parities { ` + diskFields + ` }
    disks { ` + diskFields + ` }
    caches { ` + diskFields + ` }
  }
}`
	sharesQuery = `query HomeHubShares { shares { name comment free used size } }`
)

type gqlError struct {
	Message    string `json:"message"`
	Extensions struct {
		Code string `json:"code"`
	} `json:"extensions"`
}

// bigInt reads a GraphQL BigInt, which the API sends as a number or a string.
type bigInt int64

func (b *bigInt) UnmarshalJSON(raw []byte) error {
	text := strings.Trim(string(raw), `"`)
	if text == "" || text == "null" {
		return nil
	}
	v, err := strconv.ParseFloat(text, 64)
	if err != nil {
		return err
	}
	*b = bigInt(v)
	return nil
}

func query[T any](ctx context.Context, c *upstream.Client, text string) (*T, error) {
	var answer struct {
		Data   *T         `json:"data"`
		Errors []gqlError `json:"errors"`
	}
	err := c.QueryJSON(ctx, "/graphql", map[string]any{"query": text}, &answer)
	if err != nil {
		return nil, err
	}
	if len(answer.Errors) > 0 {
		first := answer.Errors[0]
		if first.Extensions.Code == "UNAUTHENTICATED" || first.Extensions.Code == "FORBIDDEN" {
			return nil, fmt.Errorf("Unraid refused the query — %s. Check that the API key has the viewer role", first.Message)
		}
		return nil, errors.New("Unraid answered: " + first.Message)
	}
	if answer.Data == nil {
		return nil, errors.New("Unraid answered without data")
	}
	return answer.Data, nil
}

type arrayDisk struct {
	Name       *string `json:"name"`
	Index      int     `json:"idx"`
	Device     *string `json:"device"`
	Status     *string `json:"status"`
	Type       string  `json:"type"`
	Temp       *int    `json:"temp"`
	Size       bigInt  `json:"size"`
	NumErrors  bigInt  `json:"numErrors"`
	FsSize     bigInt  `json:"fsSize"`
	FsUsed     bigInt  `json:"fsUsed"`
	IsSpinning *bool   `json:"isSpinning"`
}

type capacity struct {
	Free  string `json:"free"`
	Used  string `json:"used"`
	Total string `json:"total"`
}

type arrayAnswer struct {
	Array struct {
		State    string `json:"state"`
		Capacity struct {
			Kilobytes capacity `json:"kilobytes"`
			Disks     capacity `json:"disks"`
		} `json:"capacity"`
		Parity struct {
			Date     *time.Time `json:"date"`
			Duration *int       `json:"duration"`
			Status   string     `json:"status"`
			Errors   *int       `json:"errors"`
			Progress *int       `json:"progress"`
			Running  *bool      `json:"running"`
		} `json:"parityCheckStatus"`
		Parities []arrayDisk `json:"parities"`
		Disks    []arrayDisk `json:"disks"`
		Caches   []arrayDisk `json:"caches"`
	} `json:"array"`
}

type sharesAnswer struct {
	Shares []struct {
		Name    *string `json:"name"`
		Comment *string `json:"comment"`
		Free    bigInt  `json:"free"`
		Used    bigInt  `json:"used"`
		Size    bigInt  `json:"size"`
	} `json:"shares"`
}

func (Driver) Test(ctx context.Context, config map[string]any, secrets map[string]string) integration.TestResult {
	c, err := newClient(config, secrets)
	if err != nil {
		return integration.TestResult{OK: false, Message: err.Error()}
	}
	defer c.Close()
	ctx, cancel := upstream.TestContext(ctx)
	defer cancel()
	a, err := query[arrayAnswer](ctx, c, arrayQuery)
	if err != nil {
		return upstream.Failed(err)
	}
	if _, err := query[sharesAnswer](ctx, c, sharesQuery); err != nil {
		return upstream.Failed(err)
	}
	return integration.TestResult{
		OK:      true,
		Message: fmt.Sprintf("Connected to Unraid: array %s, %d disks", strings.ToLower(a.Array.State), len(a.Array.Parities)+len(a.Array.Disks)+len(a.Array.Caches)),
	}
}

func (d Driver) Open(ctx context.Context, inst integration.Instance, deps integration.Deps) (integration.Connection, error) {
	key, err := deps.Secret(ctx, "api_key")
	if err != nil {
		return nil, err
	}
	c, err := newClient(inst.Config, map[string]string{"api_key": key})
	if err != nil {
		return nil, err
	}
	return &Conn{client: c, inst: inst}, nil
}

// Overview is one reading of the server.
type Overview struct {
	State      string  `json:"state"`
	UsedBytes  int64   `json:"usedBytes"`
	TotalBytes int64   `json:"totalBytes"`
	Disks      []Disk  `json:"disks"`
	Parity     Parity  `json:"parity"`
	Shares     []Share `json:"shares"`
}

// Disk is one array, parity or cache disk. Temperature is absent while the disk
// sleeps or the array is stopped.
type Disk struct {
	Name         string `json:"name"`
	Device       string `json:"device,omitempty"`
	Role         string `json:"role"`
	Status       string `json:"status"`
	TemperatureC *int   `json:"temperatureC,omitempty"`
	UsedBytes    int64  `json:"usedBytes"`
	TotalBytes   int64  `json:"totalBytes"`
	Errors       int64  `json:"errors"`
	Spinning     *bool  `json:"spinning,omitempty"`
}

// Parity is the current or last parity check.
type Parity struct {
	Status          string     `json:"status"`
	Date            *time.Time `json:"date,omitempty"`
	DurationSeconds *int       `json:"durationSeconds,omitempty"`
	Errors          int        `json:"errors"`
	Progress        *int       `json:"progress,omitempty"`
	Running         bool       `json:"running"`
}

// Share is one user share.
type Share struct {
	Name       string `json:"name"`
	Comment    string `json:"comment,omitempty"`
	UsedBytes  int64  `json:"usedBytes"`
	FreeBytes  int64  `json:"freeBytes"`
	TotalBytes int64  `json:"totalBytes"`
}

func text(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

const kilobyte = 1024

func toDisk(d arrayDisk) Disk {
	out := Disk{
		Name: text(d.Name), Device: text(d.Device), Role: d.Type, Status: text(d.Status), TemperatureC: d.Temp,
		UsedBytes: int64(d.FsUsed) * kilobyte, TotalBytes: int64(d.FsSize) * kilobyte, Errors: int64(d.NumErrors), Spinning: d.IsSpinning,
	}
	// Unraid lists its USB boot device among the caches, typed CACHE, under
	// the slot name "flash". It is the boot drive, not a pool member.
	if strings.EqualFold(out.Name, "flash") && (out.Role == "CACHE" || out.Role == "") {
		out.Role = "BOOT"
	}
	// Parity disks have no filesystem; their size is all there is to show.
	if out.TotalBytes == 0 {
		out.TotalBytes = int64(d.Size) * kilobyte
	}
	return out
}

func kb(v string) int64 {
	n, _ := strconv.ParseFloat(v, 64)
	return int64(n) * kilobyte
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
	a, err := query[arrayAnswer](ctx, c.client, arrayQuery)
	if err != nil {
		return nil, err
	}
	s, err := query[sharesAnswer](ctx, c.client, sharesQuery)
	if err != nil {
		return nil, err
	}
	arr := a.Array
	out := &Overview{
		State: arr.State, UsedBytes: kb(arr.Capacity.Kilobytes.Used), TotalBytes: kb(arr.Capacity.Kilobytes.Total),
		Disks: []Disk{}, Shares: []Share{},
		Parity: Parity{Status: arr.Parity.Status, Date: arr.Parity.Date, DurationSeconds: arr.Parity.Duration, Progress: arr.Parity.Progress},
	}
	if arr.Parity.Errors != nil {
		out.Parity.Errors = *arr.Parity.Errors
	}
	if arr.Parity.Running != nil {
		out.Parity.Running = *arr.Parity.Running
	}
	for _, group := range [][]arrayDisk{arr.Parities, arr.Disks, arr.Caches} {
		for _, d := range group {
			// An empty slot is DISK_NP: there is no disk to report on.
			if d.Status != nil && *d.Status == "DISK_NP" {
				continue
			}
			out.Disks = append(out.Disks, toDisk(d))
		}
	}
	for _, share := range s.Shares {
		out.Shares = append(out.Shares, Share{
			Name: text(share.Name), Comment: text(share.Comment), UsedBytes: int64(share.Used) * kilobyte,
			FreeBytes: int64(share.Free) * kilobyte, TotalBytes: int64(share.Size) * kilobyte,
		})
	}
	return out, nil
}

// disabled are the statuses where Unraid no longer trusts a disk.
var disabled = map[string]bool{
	"DISK_DSBL": true, "DISK_NP_DSBL": true, "DISK_DSBL_NEW": true,
	"DISK_NP_MISSING": true, "DISK_INVALID": true, "DISK_WRONG": true,
}

func problems(o *Overview) []string {
	var out []string
	if o.State != "STARTED" {
		out = append(out, "the array is not started")
	}
	for _, d := range o.Disks {
		switch {
		case disabled[d.Status]:
			out = append(out, "disk "+d.Name+" is disabled")
		case d.Errors > 0:
			out = append(out, "disk "+d.Name+" has errors")
		}
	}
	if o.Parity.Errors > 0 {
		out = append(out, "the parity check found errors")
	}
	return out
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
	for _, d := range o.Disks {
		out = append(out, integration.Resource{Path: root + "/disk/" + d.Name, Kind: "disk", Name: d.Name})
	}
	for _, s := range o.Shares {
		out = append(out, integration.Resource{Path: root + "/share/" + s.Name, Kind: "share", Name: s.Name})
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
	out := []metrics.Sample{{Resource: res, Metric: "disks", Unit: "count", TS: now, Value: float64(len(o.Disks))}}
	if o.TotalBytes > 0 {
		out = append(out, metrics.Sample{Resource: res, Metric: "used_pct", Unit: "%", TS: now, Value: float64(o.UsedBytes) / float64(o.TotalBytes) * 100})
	}
	for _, d := range o.Disks {
		if d.TemperatureC != nil {
			out = append(out, metrics.Sample{Resource: res + "/disk/" + d.Name, Metric: "temperature", Unit: "°C", TS: now, Value: float64(*d.TemperatureC)})
		}
	}
	return out, nil
}
