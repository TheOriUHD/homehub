package unraid

import (
	"context"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/upstream/upstreamtest"
)

const (
	parity = `{"name":"parity","idx":0,"device":"sdb","status":"DISK_OK","type":"PARITY","temp":31,"size":"4000000","numErrors":0,"isSpinning":true}`
	disk1  = `{"name":"disk1","idx":1,"device":"sdc","status":"DISK_OK","type":"DATA","temp":null,"size":4000000,"numErrors":"0","fsSize":3900000,"fsUsed":1000000,"fsFree":2900000,"isSpinning":false}`
	empty  = `{"name":"disk2","idx":2,"status":"DISK_NP","type":"DATA"}`
	shares = `{"data":{"shares":[{"name":"media","comment":"films","free":2900000,"used":1000000,"size":3900000}]}}`
)

func arrayFixture(state, disk, parityErrors string) string {
	return `{"data":{"array":{"state":"` + state + `","capacity":{"kilobytes":{"free":"3000000","used":"1000000","total":"4000000"},"disks":{"free":"1","used":"2","total":"3"}},` +
		`"parityCheckStatus":{"date":"2026-10-01T02:00:00Z","duration":43200,"status":"COMPLETED","errors":` + parityErrors + `,"progress":100,"running":false},` +
		`"parities":[` + parity + `],"disks":[` + disk + `,` + empty + `],"caches":[]}}}`
}

// routed answers by the operation name in the POST body.
func serve(t *testing.T, array string) *upstreamtest.Server {
	t.Helper()
	srv := upstreamtest.Serve(t, nil)
	srv.AllowQuery = "/graphql"
	srv.Router = func(body string) upstreamtest.Reply {
		if strings.Contains(body, "HomeHubShares") {
			return upstreamtest.Reply{Body: shares}
		}
		return upstreamtest.Reply{Body: array}
	}
	return srv
}

func conn(t *testing.T, srv *upstreamtest.Server) *Conn {
	t.Helper()
	d, err := Driver{}.Open(context.Background(),
		integration.Instance{ID: uuid.New(), Type: TypeID, Config: map[string]any{"address": srv.URL}},
		integration.Deps{Secret: func(context.Context, string) (string, error) { return "key", nil }})
	if err != nil {
		t.Fatal(err)
	}
	return d.(*Conn)
}

func TestOverview(t *testing.T) {
	srv := serve(t, arrayFixture("STARTED", disk1, "0"))
	c := conn(t, srv)
	o, err := c.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if srv.Seen.Get("x-api-key") != "key" {
		t.Error("key header missing")
	}
	if len(o.Disks) != 2 {
		t.Fatalf("an empty slot is not a disk: %+v", o.Disks)
	}
	if o.Disks[0].TotalBytes != 4000000*1024 || o.Disks[1].UsedBytes != 1000000*1024 || o.Disks[1].TemperatureC != nil {
		t.Fatalf("disks = %+v", o.Disks)
	}
	if o.Parity.Status != "COMPLETED" || len(o.Shares) != 1 || o.Shares[0].TotalBytes != 3900000*1024 {
		t.Fatalf("overview = %+v", o)
	}
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
	if samples, err := c.Collect(context.Background()); err != nil || len(samples) != 3 {
		t.Fatalf("samples = %+v, %v", samples, err)
	}
}

func TestDegraded(t *testing.T) {
	cases := []struct{ name, state, disk, parityErrors, want string }{
		{"stopped", "STOPPED", disk1, "0", "not started"},
		{"disk errors", "STARTED", strings.Replace(disk1, `"numErrors":"0"`, `"numErrors":"3"`, 1), "0", "disk1 has errors"},
		{"disabled", "STARTED", strings.Replace(disk1, "DISK_OK", "DISK_DSBL", 1), "0", "disk1 is disabled"},
		{"parity", "STARTED", disk1, "12", "parity check found errors"},
	}
	for _, tc := range cases {
		h := conn(t, serve(t, arrayFixture(tc.state, tc.disk, tc.parityErrors))).Health(context.Background())
		if h.Status != integration.StatusDegraded || !strings.Contains(h.Message, tc.want) {
			t.Errorf("%s: health = %+v", tc.name, h)
		}
	}
}

func TestBadKeyIsSpecific(t *testing.T) {
	srv := serve(t, `{"errors":[{"message":"No user session found","extensions":{"code":"UNAUTHENTICATED"}}]}`)
	r := Driver{}.Test(context.Background(), map[string]any{"address": srv.URL}, map[string]string{"api_key": "x"})
	if r.OK || !strings.Contains(r.Message, "viewer role") {
		t.Fatalf("test = %+v", r)
	}
}

// Every field asked for has to exist in the schema the spec pins. The schema
// file is vendored next to this test, so a typo fails here and not on the NAS.
func TestQueriesMatchSchema(t *testing.T) {
	raw, err := os.ReadFile("testdata/schema-v4.37.5.graphql")
	if err != nil {
		t.Fatal(err)
	}
	fields := func(typeName string) map[string]bool {
		block := regexp.MustCompile(`(?s)type ` + typeName + `\b[^{]*\{(.*?)\n\}`).FindSubmatch(raw)
		if block == nil {
			t.Fatalf("no type %s", typeName)
		}
		out := map[string]bool{}
		for _, m := range regexp.MustCompile(`(?m)^  (\w+)`).FindAllSubmatch(block[1], -1) {
			out[string(m[1])] = true
		}
		return out
	}
	want := map[string]string{
		"ArrayDisk":     diskFields,
		"UnraidArray":   "state capacity parityCheckStatus parities disks caches",
		"ArrayCapacity": "kilobytes disks",
		"Capacity":      "free used total",
		"ParityCheck":   "date duration status errors progress running",
		"Share":         "name comment free used size",
		"Query":         "array shares",
	}
	for typeName, names := range want {
		have := fields(typeName)
		for _, name := range strings.Fields(names) {
			if !have[name] {
				t.Errorf("%s has no field %s", typeName, name)
			}
		}
	}
	for _, q := range []string{arrayQuery, sharesQuery} {
		if !strings.HasPrefix(q, "query ") {
			t.Errorf("not a query: %s", q)
		}
	}
}
