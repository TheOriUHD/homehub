package prometheus

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream/upstreamtest"
)

const (
	targetsUp = `{"status":"success","data":{"activeTargets":[
		{"labels":{"job":"node","instance":"a:9100"},"scrapePool":"node","health":"up","lastScrape":"2026-11-01T10:00:00Z","lastError":""},
		{"labels":{"job":"caddy","instance":"b:2019"},"scrapePool":"caddy","health":"up","lastScrape":"2026-11-01T10:00:00Z","lastError":""}]}}`
	targetDown = `{"status":"success","data":{"activeTargets":[
		{"labels":{"job":"node","instance":"a:9100"},"scrapePool":"node","health":"down","lastScrape":"2026-11-01T10:00:00Z","lastError":"connection refused"}]}}`
	rules = `{"status":"success","data":{"groups":[{"name":"meta","file":"meta.yml","rules":[
		{"type":"alerting","state":"firing","health":"ok","alerts":[{"labels":{"alertname":"Watchdog","severity":"none"},"annotations":{"summary":"alive"},"state":"firing","activeAt":"2026-10-01T00:00:00Z"}]},
		{"type":"recording","health":"err"}]}]}}`
	rulesFiring = `{"status":"success","data":{"groups":[{"name":"disk","file":"d.yml","rules":[
		{"type":"alerting","state":"firing","health":"ok","alerts":[{"labels":{"alertname":"DiskFull","severity":"warning","job":"node"},"annotations":{"summary":"disk nearly full"},"state":"firing","activeAt":"2026-11-01T00:00:00Z"}]}]}]}}`
	alerts = `[
		{"labels":{"alertname":"Watchdog","severity":"none"},"annotations":{},"startsAt":"2026-10-01T00:00:00Z","status":{"state":"active"}},
		{"labels":{"alertname":"Low","severity":"info"},"annotations":{"summary":"fyi"},"startsAt":"2026-11-01T00:00:00Z","status":{"state":"active"}},
		{"labels":{"alertname":"HostDown","severity":"critical","job":"node"},"annotations":{"summary":"host is gone"},"startsAt":"2026-11-01T01:00:00Z","status":{"state":"active"}}]`
)

func serve(t *testing.T, targets, ruleSet string) *upstreamtest.Server {
	t.Helper()
	return upstreamtest.Serve(t, map[string]upstreamtest.Reply{
		"/-/healthy":                   {Body: "Prometheus Server is Healthy.\n"},
		"/api/v1/targets?state=active": {Body: targets},
		"/api/v1/rules":                {Body: ruleSet},
		"/api/v2/alerts?active=true&inhibited=false&silenced=false": {Body: alerts},
	})
}

func conn(t *testing.T, cfg map[string]any) *Conn {
	t.Helper()
	d, err := Driver{}.Open(context.Background(), integration.Instance{ID: uuid.New(), Type: TypeID, Config: cfg}, integration.Deps{})
	if err != nil {
		t.Fatal(err)
	}
	return d.(*Conn)
}

func TestHealthyAndWatchdogIgnored(t *testing.T) {
	srv := serve(t, targetsUp, rules)
	c := conn(t, map[string]any{"address": srv.URL})
	o, err := c.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Alerts) != 0 {
		t.Fatalf("Watchdog must not count: %+v", o.Alerts)
	}
	if o.RuleGroups[0].Rules != 2 || o.RuleGroups[0].Firing != 0 || o.RuleGroups[0].Bad != 1 {
		t.Fatalf("groups = %+v", o.RuleGroups)
	}
	if o.Targets[0].Job != "caddy" {
		t.Fatalf("targets not grouped by job: %+v", o.Targets)
	}
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
	samples, err := c.Collect(context.Background())
	if err != nil || samples[0].Value != 2 || samples[1].Value != 2 || samples[2].Value != 0 {
		t.Fatalf("samples = %+v %v", samples, err)
	}
}

func TestDegradedTargetDown(t *testing.T) {
	srv := serve(t, targetDown, rules)
	h := conn(t, map[string]any{"address": srv.URL}).Health(context.Background())
	if h.Status != integration.StatusDegraded || !strings.Contains(h.Message, "node") {
		t.Fatalf("health = %+v", h)
	}
}

func TestDegradedFiringWithoutAlertmanager(t *testing.T) {
	srv := serve(t, targetsUp, rulesFiring)
	h := conn(t, map[string]any{"address": srv.URL}).Health(context.Background())
	if h.Status != integration.StatusDegraded || !strings.Contains(h.Message, "DiskFull") {
		t.Fatalf("health = %+v", h)
	}
}

func TestAlertmanagerIsTheAuthority(t *testing.T) {
	srv := serve(t, targetsUp, rulesFiring)
	c := conn(t, map[string]any{"address": srv.URL, "alertmanagerAddress": srv.URL})
	o, err := c.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Alerts) != 2 || o.Alerts[0].Name != "HostDown" || o.Alerts[1].Name != "Low" {
		t.Fatalf("alerts = %+v", o.Alerts)
	}
	h := c.Health(context.Background())
	if h.Status != integration.StatusDegraded || !strings.Contains(h.Message, "HostDown") || strings.Contains(h.Message, "Low") {
		t.Fatalf("an info alert does not degrade: %+v", h)
	}
}

func TestInfoAlertAloneStaysConnected(t *testing.T) {
	o := &Overview{Alerts: []Alert{{Name: "Low", Severity: "info"}}}
	if got := problems(o); len(got) != 0 {
		t.Fatalf("problems = %v", got)
	}
}

func TestAlertmanagerDownIsNamed(t *testing.T) {
	srv := serve(t, targetsUp, rules)
	dead := upstreamtest.Serve(t, nil)
	addr := dead.URL
	dead.Close()
	c := conn(t, map[string]any{"address": srv.URL, "alertmanagerAddress": addr})
	h := c.Health(context.Background())
	if h.Status != integration.StatusDegraded || !strings.Contains(h.Message, "Alertmanager") {
		t.Fatalf("health = %+v", h)
	}
	r := Driver{}.Test(context.Background(), map[string]any{"address": srv.URL, "alertmanagerAddress": addr}, nil)
	if r.OK || !strings.Contains(r.Message, "Alertmanager") {
		t.Fatalf("test = %+v", r)
	}
}

func TestUnhealthy(t *testing.T) {
	srv := serve(t, targetsUp, rules)
	srv.Set("/-/healthy", upstreamtest.Reply{Code: 503})
	h := conn(t, map[string]any{"address": srv.URL}).Health(context.Background())
	if h.Status != integration.StatusUnreachable {
		t.Fatalf("health = %+v", h)
	}
}
