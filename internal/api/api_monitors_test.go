package api

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/TheOriUHD/homehub/internal/integrations/cloudflared"
	"github.com/TheOriUHD/homehub/internal/integrations/forgejo"
	"github.com/TheOriUHD/homehub/internal/integrations/grafana"
	"github.com/TheOriUHD/homehub/internal/integrations/ntfy"
	"github.com/TheOriUHD/homehub/internal/integrations/pbs"
	"github.com/TheOriUHD/homehub/internal/integrations/pocketid"
	"github.com/TheOriUHD/homehub/internal/integrations/postgresql"
	"github.com/TheOriUHD/homehub/internal/integrations/prometheus"
	"github.com/TheOriUHD/homehub/internal/integrations/unraid"
	"github.com/TheOriUHD/homehub/internal/integrations/uptimekuma"
)

var filled = time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

// fill sets every field, so a field the schema lacks shows up as missing.
func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem())
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0))
	case reflect.Struct:
		if v.Type() == reflect.TypeOf(filled) {
			v.Set(reflect.ValueOf(filled))
			return
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				fill(v.Field(i))
			}
		}
	case reflect.String:
		v.SetString("text")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(1234567890123)
	case reflect.Float64:
		v.SetFloat(0.125)
	}
}

func checkReshape[Driver, API any](t *testing.T) {
	t.Helper()
	var from Driver
	fill(reflect.ValueOf(&from).Elem())
	to, err := reshape[API](from)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(from)
	b, _ := json.Marshal(to)
	var left, right any
	_ = json.Unmarshal(a, &left)
	_ = json.Unmarshal(b, &right)
	if !reflect.DeepEqual(left, right) {
		t.Errorf("%T:\n driver %s\n api    %s", to, a, b)
	}
}

func TestReshapeKeepsEveryField(t *testing.T) {
	checkReshape[pbs.Overview, PbsOverview](t)
	checkReshape[postgresql.Overview, PostgresqlOverview](t)
	checkReshape[postgresql.Table, PostgresqlTable](t)
	checkReshape[unraid.Overview, UnraidOverview](t)
	checkReshape[forgejo.Overview, ForgejoOverview](t)
	checkReshape[prometheus.Overview, PrometheusOverview](t)
	checkReshape[grafana.Overview, GrafanaOverview](t)
	checkReshape[uptimekuma.Overview, UptimekumaOverview](t)
	checkReshape[ntfy.Overview, NtfyOverview](t)
	checkReshape[pocketid.Overview, PocketidOverview](t)
	checkReshape[cloudflared.Overview, CloudflaredOverview](t)
}

// A grant on one child sees that child, its parts, and nothing that spans its
// neighbours, and the shared reading stays whole for the next caller.
func TestViewsCutToTheGrant(t *testing.T) {
	only := func(child string) func(string) bool {
		return func(res string) bool { return res == child }
	}
	all := func(string) bool { return true }

	p := &pbs.Overview{
		Datastores:  []pbs.Datastore{{Name: "a"}, {Name: "b"}},
		Groups:      []pbs.Group{{Datastore: "a", ID: "1"}, {Datastore: "b", ID: "2"}},
		Tasks:       []pbs.Task{{ID: "t"}},
		FailedTasks: 1,
	}
	got := pbsView(p, "pbs/x", only("pbs/x/datastore/b"))
	if len(got.Datastores) != 1 || got.Datastores[0].Name != "b" || len(got.Groups) != 1 || got.Groups[0].ID != "2" {
		t.Errorf("pbs = %+v", got)
	}
	if len(got.Tasks) != 0 || got.FailedTasks != 0 {
		t.Errorf("a task spans datastores: %+v", got)
	}
	if len(p.Datastores) != 2 || len(p.Tasks) != 1 || p.FailedTasks != 1 {
		t.Fatal("the shared reading was edited")
	}
	if full := pbsView(p, "pbs/x", all); len(full.Tasks) != 1 || len(full.Groups) != 2 {
		t.Errorf("full grant = %+v", full)
	}

	pg := postgresqlView(&postgresql.Overview{Databases: []postgresql.Database{{Name: "a"}, {Name: "b"}}}, "postgresql/x", only("postgresql/x/database/a"))
	if len(pg.Databases) != 1 || pg.Databases[0].Name != "a" {
		t.Errorf("postgresql = %+v", pg)
	}

	u := unraidView(&unraid.Overview{Disks: []unraid.Disk{{Name: "d1"}}, Shares: []unraid.Share{{Name: "s1"}}}, "unraid/x", only("unraid/x/share/s1"))
	if len(u.Disks) != 0 || len(u.Shares) != 1 {
		t.Errorf("unraid = %+v", u)
	}

	f := forgejoView(&forgejo.Overview{Mirrors: 2, Repositories: []forgejo.Repo{
		{Owner: "o", Name: "a", Mirror: true}, {Owner: "o", Name: "b", Mirror: true},
	}}, "forgejo/x", only("forgejo/x/repo/o/a"))
	if len(f.Repositories) != 1 || f.Mirrors != 1 {
		t.Errorf("forgejo = %+v", f)
	}

	pr := prometheusView(&prometheus.Overview{
		Targets:    []prometheus.Target{{Job: "a"}, {Job: "b"}},
		Alerts:     []prometheus.Alert{{Name: "1", Job: "a"}, {Name: "2", Job: "b"}, {Name: "3"}},
		RuleGroups: []prometheus.RuleGroup{{Name: "r"}},
	}, "prometheus/x", only("prometheus/x/job/a"))
	if len(pr.Targets) != 1 || len(pr.Alerts) != 1 || pr.Alerts[0].Name != "1" || len(pr.RuleGroups) != 0 {
		t.Errorf("prometheus = %+v", pr)
	}

	g := grafanaView(&grafana.Overview{
		Dashboards:  []grafana.Dashboard{{UID: "a"}, {UID: "b"}},
		DataSources: []grafana.DataSource{{Name: "s"}},
	}, "grafana/x", only("grafana/x/dashboard/b"))
	if len(g.Dashboards) != 1 || g.Dashboards[0].UID != "b" || g.DataSources != nil {
		t.Errorf("grafana = %+v", g)
	}

	k := uptimekumaView(&uptimekuma.Overview{Groups: []uptimekuma.Group{
		{Name: "one", Monitors: []uptimekuma.Monitor{{ID: 1}}},
		{Name: "two", Monitors: []uptimekuma.Monitor{{ID: 2}, {ID: 3}}},
	}}, "uptimekuma/x", only("uptimekuma/x/monitor/3"))
	if len(k.Groups) != 1 || k.Groups[0].Name != "two" || len(k.Groups[0].Monitors) != 1 {
		t.Errorf("uptimekuma = %+v", k)
	}
}
