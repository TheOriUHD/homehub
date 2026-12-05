package pbs

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream/upstreamtest"
)

const (
	version = `{"data":{"version":"4.0","release":"14","repoid":"abc"}}`
	groups  = `{"data":[{"backup-type":"vm","backup-id":"101","backup-count":7,"last-backup":1793000000,"owner":"root@pam"},{"backup-type":"ct","backup-id":"203","backup-count":3,"last-backup":1793000500,"owner":"root@pam"}]}`
	gc      = `{"data":{"upid":"UPID:backupph:0000A1B2:00C0FFEE:00000001:69070000:garbage_collection:main:root@pam:","removed-bytes":123}}`
)

func fixture(t *testing.T, used int64, tasks string) *upstreamtest.Server {
	t.Helper()
	if tasks == "" {
		tasks = `{"data":[]}`
	}
	usage := `{"data":[{"store":"main","total":1000,"used":` + strconv.FormatInt(used, 10) + `,"avail":100,"estimated-full-date":1830000000,"history":[0.1,0.2]},{"store":"cold","total":1000,"used":10,"estimated-full-date":-1}]}`
	return upstreamtest.Serve(t, map[string]upstreamtest.Reply{
		"/api2/json/version":                     {Body: version},
		"/api2/json/status/datastore-usage":      {Body: usage},
		"/api2/json/admin/datastore/main/groups": {Body: groups},
		"/api2/json/admin/datastore/main/gc":     {Body: gc},
		"/api2/json/admin/datastore/cold/groups": {Body: `{"data":[]}`},
		"/api2/json/admin/datastore/cold/gc":     {Body: `{"data":{}}`},
		"/api2/json/nodes/localhost/tasks":       {Body: tasks},
	})
}

func conn(t *testing.T, srv *upstreamtest.Server) *Conn {
	t.Helper()
	d, err := Driver{}.Open(context.Background(),
		integration.Instance{ID: uuid.New(), Type: TypeID, Config: map[string]any{"address": srv.URL, "tokenId": "homehub@pbs!read"}},
		integration.Deps{Secret: func(context.Context, string) (string, error) { return "s3cret", nil }})
	if err != nil {
		t.Fatal(err)
	}
	return d.(*Conn)
}

func TestOverview(t *testing.T) {
	srv := fixture(t, 300, "")
	c := conn(t, srv)
	o, err := c.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := srv.Seen.Get("Authorization"); got != "PBSAPIToken=homehub@pbs!read:s3cret" {
		t.Errorf("header = %q", got)
	}
	if o.Version != "4.0.14" || len(o.Datastores) != 2 || len(o.Groups) != 2 {
		t.Fatalf("overview = %+v", o)
	}
	main := o.Datastores[0]
	if main.GroupCount != 2 || main.EstimatedFull == nil || main.LastGC == nil {
		t.Fatalf("main = %+v", main)
	}
	if want := time.Unix(0x69070000, 0).UTC(); !main.LastGC.Equal(want) {
		t.Errorf("last gc = %v, want %v", main.LastGC, want)
	}
	if o.Datastores[1].EstimatedFull != nil {
		t.Error("-1 means no forecast")
	}
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
	samples, err := c.Collect(context.Background())
	if err != nil || len(samples) != 5 {
		t.Fatalf("samples = %v, %v", samples, err)
	}
}

func TestDegradedFull(t *testing.T) {
	h := conn(t, fixture(t, 900, "")).Health(context.Background())
	if h.Status != integration.StatusDegraded || !strings.Contains(h.Message, "main") {
		t.Fatalf("health = %+v", h)
	}
}

func TestDegradedFailedTask(t *testing.T) {
	now := time.Now().Unix()
	recent := `{"data":[{"upid":"U1","worker_type":"backup","worker_id":"main:vm/101","starttime":` + strconv.FormatInt(now-3600, 10) + `,"endtime":` + strconv.FormatInt(now-3500, 10) + `,"status":"connection error"}]}`
	h := conn(t, fixture(t, 300, recent)).Health(context.Background())
	if h.Status != integration.StatusDegraded || !strings.Contains(h.Message, "task") {
		t.Fatalf("health = %+v", h)
	}
}

func TestOldFailureDoesNotCount(t *testing.T) {
	old := time.Now().Add(-48 * time.Hour).Unix()
	tasks := `{"data":[{"upid":"U1","starttime":` + strconv.FormatInt(old, 10) + `,"status":"failed"}]}`
	if h := conn(t, fixture(t, 300, tasks)).Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
}

func TestTaskStates(t *testing.T) {
	cases := map[string]bool{"OK": false, "": false, "WARNINGS: 2": false, "unknown": false, "job failed": true}
	for status, want := range cases {
		if got := taskFailed(status); got != want {
			t.Errorf("taskFailed(%q) = %v", status, got)
		}
	}
}

func TestUnreachable(t *testing.T) {
	srv := fixture(t, 300, "")
	c := conn(t, srv)
	srv.Close()
	if h := c.Health(context.Background()); h.Status != integration.StatusUnreachable {
		t.Fatalf("health = %+v", h)
	}
}

func TestTestReports(t *testing.T) {
	srv := fixture(t, 300, "")
	cfg := map[string]any{"address": srv.URL, "tokenId": "homehub@pbs!read"}
	if r := (Driver{}).Test(context.Background(), cfg, map[string]string{"token_secret": "x"}); !r.OK || !strings.Contains(r.Message, "4.0.14") {
		t.Fatalf("test = %+v", r)
	}
	srv.Set("/api2/json/version", upstreamtest.Reply{Code: 401, Body: "authentication failed"})
	if r := (Driver{}).Test(context.Background(), cfg, map[string]string{"token_secret": "x"}); r.OK || !strings.Contains(r.Message, "token") {
		t.Fatalf("test = %+v", r)
	}
	bad := map[string]any{"address": srv.URL, "tokenId": "homehub@pbs"}
	if r := (Driver{}).Test(context.Background(), bad, map[string]string{"token_secret": "x"}); r.OK || !strings.Contains(r.Message, "exclamation") {
		t.Fatalf("test = %+v", r)
	}
}
