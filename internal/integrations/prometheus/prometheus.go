// Package prometheus reads targets, rules and firing alerts from Prometheus
// and, when configured, its Alertmanager. It never silences or changes anything.
package prometheus

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream"
	"github.com/TheOriUHD/homehub/internal/metrics"
)

const (
	TypeID      = "prometheus"
	readingsTTL = 20 * time.Second
	// watchdog fires by design: it proves the alert pipeline is alive.
	watchdog = "Watchdog"
)

type Driver struct{}

func (Driver) TypeID() string      { return TypeID }
func (Driver) DisplayName() string { return "Prometheus" }
func (Driver) Description() string {
	return "Firing alerts, scrape targets and rule groups, with Alertmanager when you have one. Read-only."
}
func (Driver) SecretNames() []string { return nil }

type clients struct {
	prom  *upstream.Client
	alert *upstream.Client // nil without Alertmanager
}

func (c clients) close() {
	c.prom.Close()
	if c.alert != nil {
		c.alert.Close()
	}
}

func newClients(config map[string]any) (clients, error) {
	prom, err := upstream.New(upstream.Options{
		Product: "Prometheus", Address: upstream.Str(config, "address"),
		Example: "http://192.168.1.28:9090", DefaultScheme: "http",
		AuthHint: "this type expects Prometheus to answer without a login",
	})
	if err != nil {
		return clients{}, err
	}
	out := clients{prom: prom}
	if addr := upstream.Str(config, "alertmanagerAddress"); addr != "" {
		alert, err := upstream.New(upstream.Options{
			Product: "Alertmanager", Address: addr,
			Example: "http://192.168.1.28:9093", DefaultScheme: "http",
			AuthHint: "this type expects Alertmanager to answer without a login",
		})
		if err != nil {
			return clients{}, err
		}
		out.alert = alert
	}
	return out, nil
}

func healthy(ctx context.Context, c *upstream.Client) error {
	r, err := c.Get(ctx, "/-/healthy")
	if err != nil {
		return err
	}
	if r.Code != 200 {
		return fmt.Errorf("Prometheus reports itself unhealthy (%d)", r.Code)
	}
	return nil
}

func (Driver) Test(ctx context.Context, config map[string]any, _ map[string]string) integration.TestResult {
	c, err := newClients(config)
	if err != nil {
		return integration.TestResult{OK: false, Message: err.Error()}
	}
	defer c.close()
	ctx, cancel := upstream.TestContext(ctx)
	defer cancel()
	if err := healthy(ctx, c.prom); err != nil {
		return upstream.Failed(err)
	}
	targets, err := readTargets(ctx, c.prom)
	if err != nil {
		return upstream.Failed(err)
	}
	msg := fmt.Sprintf("Connected to Prometheus, %d targets", len(targets))
	if c.alert != nil {
		alerts, err := readAlertmanager(ctx, c.alert)
		if err != nil {
			return integration.TestResult{OK: false, Message: "Prometheus answers, Alertmanager does not: " + upstream.Friendly(err)}
		}
		msg += fmt.Sprintf(" and Alertmanager with %d firing alerts", len(alerts))
	}
	return integration.TestResult{OK: true, Message: msg}
}

func (d Driver) Open(_ context.Context, inst integration.Instance, _ integration.Deps) (integration.Connection, error) {
	c, err := newClients(inst.Config)
	if err != nil {
		return nil, err
	}
	return &Conn{clients: c, inst: inst}, nil
}

// Overview is one reading.
type Overview struct {
	Alerts          []Alert     `json:"alerts"`
	Targets         []Target    `json:"targets"`
	RuleGroups      []RuleGroup `json:"ruleGroups"`
	HasAlertmanager bool        `json:"hasAlertmanager"`
	// AlertmanagerError is set when the configured Alertmanager did not answer,
	// which leaves the alert list unknown rather than empty.
	AlertmanagerError string `json:"alertmanagerError,omitempty"`
}

// Alert is one firing alert. Job is empty for an alert not tied to one.
type Alert struct {
	Name     string     `json:"name"`
	Severity string     `json:"severity"`
	Summary  string     `json:"summary"`
	Job      string     `json:"job,omitempty"`
	Since    *time.Time `json:"since,omitempty"`
}

// Target is one scrape target.
type Target struct {
	Job        string     `json:"job"`
	Instance   string     `json:"instance"`
	Health     string     `json:"health"`
	LastScrape *time.Time `json:"lastScrape,omitempty"`
	LastError  string     `json:"lastError,omitempty"`
}

// RuleGroup is one rule group. State is the worst of its rules.
type RuleGroup struct {
	Name   string `json:"name"`
	File   string `json:"file"`
	Rules  int    `json:"rules"`
	Firing int    `json:"firing"`
	Bad    int    `json:"bad"`
}

func known(t *time.Time) *time.Time {
	if t == nil || t.IsZero() || t.Year() <= 1 {
		return nil
	}
	return t
}

func readTargets(ctx context.Context, c *upstream.Client) ([]Target, error) {
	var answer struct {
		Data struct {
			Active []struct {
				Labels     map[string]string `json:"labels"`
				ScrapePool string            `json:"scrapePool"`
				Health     string            `json:"health"`
				LastScrape *time.Time        `json:"lastScrape"`
				LastError  string            `json:"lastError"`
			} `json:"activeTargets"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, "/api/v1/targets?state=active", &answer); err != nil {
		return nil, err
	}
	out := make([]Target, 0, len(answer.Data.Active))
	for _, a := range answer.Data.Active {
		job := a.Labels["job"]
		if job == "" {
			job = a.ScrapePool
		}
		out = append(out, Target{Job: job, Instance: a.Labels["instance"], Health: a.Health, LastScrape: known(a.LastScrape), LastError: a.LastError})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Job != out[j].Job {
			return out[i].Job < out[j].Job
		}
		return out[i].Instance < out[j].Instance
	})
	return out, nil
}

type promAlert struct {
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	State       string            `json:"state"`
	ActiveAt    *time.Time        `json:"activeAt"`
}

func toAlert(labels, annotations map[string]string, since *time.Time) Alert {
	summary := annotations["summary"]
	if summary == "" {
		summary = annotations["description"]
	}
	return Alert{Name: labels["alertname"], Severity: labels["severity"], Summary: summary, Job: labels["job"], Since: known(since)}
}

// readRules returns the groups, and the firing alerts as Prometheus sees them:
// the list to fall back on when there is no Alertmanager.
func readRules(ctx context.Context, c *upstream.Client) ([]RuleGroup, []Alert, error) {
	var answer struct {
		Data struct {
			Groups []struct {
				Name  string `json:"name"`
				File  string `json:"file"`
				Rules []struct {
					State  string      `json:"state"`
					Health string      `json:"health"`
					Alerts []promAlert `json:"alerts"`
				} `json:"rules"`
			} `json:"groups"`
		} `json:"data"`
	}
	if err := c.GetJSON(ctx, "/api/v1/rules", &answer); err != nil {
		return nil, nil, err
	}
	groups := make([]RuleGroup, 0, len(answer.Data.Groups))
	alerts := []Alert{}
	for _, g := range answer.Data.Groups {
		group := RuleGroup{Name: g.Name, File: g.File, Rules: len(g.Rules)}
		for _, r := range g.Rules {
			if r.Health != "" && r.Health != "ok" && r.Health != "unknown" {
				group.Bad++
			}
			for _, a := range r.Alerts {
				if a.State != "firing" || a.Labels["alertname"] == watchdog {
					continue
				}
				group.Firing++
				alerts = append(alerts, toAlert(a.Labels, a.Annotations, a.ActiveAt))
			}
		}
		groups = append(groups, group)
	}
	return groups, alerts, nil
}

// readAlertmanager skips silenced and inhibited alerts: someone already decided
// about those, and a silence must quiet this page too.
func readAlertmanager(ctx context.Context, c *upstream.Client) ([]Alert, error) {
	var rows []struct {
		Labels      map[string]string `json:"labels"`
		Annotations map[string]string `json:"annotations"`
		StartsAt    *time.Time        `json:"startsAt"`
		Status      struct {
			State string `json:"state"`
		} `json:"status"`
	}
	q := url.Values{"active": {"true"}, "silenced": {"false"}, "inhibited": {"false"}}
	if err := c.GetJSON(ctx, "/api/v2/alerts?"+q.Encode(), &rows); err != nil {
		return nil, err
	}
	out := []Alert{}
	for _, r := range rows {
		if r.Labels["alertname"] == watchdog || (r.Status.State != "" && r.Status.State != "active") {
			continue
		}
		out = append(out, toAlert(r.Labels, r.Annotations, r.StartsAt))
	}
	return out, nil
}

// Conn implements integration.Connection.
type Conn struct {
	clients
	inst  integration.Instance
	cache upstream.Cache[*Overview]
}

func (c *Conn) Close() { c.close() }

// Overview returns the latest reading.
func (c *Conn) Overview(ctx context.Context) (*Overview, error) {
	return c.cache.Get(ctx, readingsTTL, c.read)
}

func (c *Conn) read(ctx context.Context) (*Overview, error) {
	targets, err := readTargets(ctx, c.prom)
	if err != nil {
		return nil, err
	}
	groups, alerts, err := readRules(ctx, c.prom)
	if err != nil {
		return nil, err
	}
	out := &Overview{Targets: targets, RuleGroups: groups, Alerts: alerts, HasAlertmanager: c.alert != nil}
	if c.alert != nil {
		fromManager, err := readAlertmanager(ctx, c.alert)
		if err != nil {
			out.AlertmanagerError = upstream.Friendly(err)
		} else {
			out.Alerts = fromManager
		}
	}
	rank := map[string]int{"critical": 0, "warning": 1}
	level := func(a Alert) int {
		if v, ok := rank[a.Severity]; ok {
			return v
		}
		return 2
	}
	sort.SliceStable(out.Alerts, func(i, j int) bool { return level(out.Alerts[i]) < level(out.Alerts[j]) })
	return out, nil
}

func problems(o *Overview) []string {
	var out []string
	if o.AlertmanagerError != "" {
		out = append(out, "Alertmanager is not answering: "+o.AlertmanagerError)
	}
	names := map[string]bool{}
	for _, a := range o.Alerts {
		if a.Severity == "critical" || a.Severity == "warning" {
			names[a.Name] = true
		}
	}
	if len(names) > 0 {
		sorted := make([]string, 0, len(names))
		for name := range names {
			sorted = append(sorted, name)
		}
		sort.Strings(sorted)
		out = append(out, "firing: "+strings.Join(sorted, ", "))
	}
	down := map[string]bool{}
	for _, t := range o.Targets {
		if t.Health == "down" {
			down[t.Job] = true
		}
	}
	if len(down) > 0 {
		sorted := make([]string, 0, len(down))
		for job := range down {
			sorted = append(sorted, job)
		}
		sort.Strings(sorted)
		out = append(out, "target down in "+strings.Join(sorted, ", "))
	}
	return out
}

func (c *Conn) Health(ctx context.Context) integration.Health {
	if err := healthy(ctx, c.prom); err != nil {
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
	seen := map[string]bool{}
	for _, t := range o.Targets {
		if !seen[t.Job] {
			seen[t.Job] = true
			out = append(out, integration.Resource{Path: root + "/job/" + t.Job, Kind: "job", Name: t.Job})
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
	up := 0
	for _, t := range o.Targets {
		if t.Health == "up" {
			up++
		}
	}
	return []metrics.Sample{
		{Resource: res, Metric: "targets_up", Unit: "count", TS: now, Value: float64(up)},
		{Resource: res, Metric: "targets_total", Unit: "count", TS: now, Value: float64(len(o.Targets))},
		{Resource: res, Metric: "alerts_firing", Unit: "count", TS: now, Value: float64(len(o.Alerts))},
	}, nil
}
