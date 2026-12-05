package postgresql

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
)

func TestDegradedAbove85Percent(t *testing.T) {
	cases := []struct {
		connections int
		degraded    bool
	}{{50, false}, {85, false}, {86, true}, {100, true}}
	for _, tc := range cases {
		got := problems(&Overview{Connections: tc.connections, MaxConnections: 100})
		if (len(got) > 0) != tc.degraded {
			t.Errorf("%d of 100: %v", tc.connections, got)
		}
	}
}

func TestSettingsAreValidated(t *testing.T) {
	secrets := map[string]string{"username": "u", "password": "p"}
	if _, err := newTarget(map[string]any{}, secrets); err == nil || !strings.Contains(err.Error(), "host") {
		t.Errorf("no host: %v", err)
	}
	if _, err := newTarget(map[string]any{"host": "db", "port": "nope"}, secrets); err == nil {
		t.Error("bad port accepted")
	}
	if _, err := newTarget(map[string]any{"host": "db", "tlsMode": "maybe"}, secrets); err == nil {
		t.Error("bad TLS mode accepted")
	}
	if _, err := newTarget(map[string]any{"host": "db"}, map[string]string{}); err == nil {
		t.Error("no username accepted")
	}
	tt, err := newTarget(map[string]any{"host": "db"}, secrets)
	if err != nil || tt.port != "5432" || tt.database != "postgres" || tt.tlsMode != "prefer" {
		t.Fatalf("defaults = %+v, %v", tt, err)
	}
}

func TestRefusedIsSpecific(t *testing.T) {
	r := Driver{}.Test(context.Background(), map[string]any{"host": "127.0.0.1", "port": "1", "tlsMode": "disable"},
		map[string]string{"username": "u", "password": "p"})
	if r.OK || !strings.Contains(r.Message, "refused") {
		t.Fatalf("test = %+v", r)
	}
}

// Against a real server: TEST_POSTGRESQL_URL=postgres://user:pass@host:port/db.
func TestAgainstServer(t *testing.T) {
	raw := os.Getenv("TEST_POSTGRESQL_URL")
	if raw == "" {
		t.Skip("TEST_POSTGRESQL_URL not set")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	pass, _ := u.User.Password()
	cfg := map[string]any{"host": u.Hostname(), "port": u.Port(), "tlsMode": "disable", "database": strings.TrimPrefix(u.Path, "/")}
	secrets := map[string]string{"username": u.User.Username(), "password": pass}
	if r := (Driver{}).Test(context.Background(), cfg, secrets); !r.OK {
		t.Fatalf("test = %+v", r)
	}
	d, err := Driver{}.Open(context.Background(), integration.Instance{ID: uuid.New(), Type: TypeID, Config: cfg},
		integration.Deps{Secret: func(_ context.Context, name string) (string, error) { return secrets[name], nil }})
	if err != nil {
		t.Fatal(err)
	}
	c := d.(*Conn)
	o, err := c.Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Databases) == 0 || o.Connections == 0 || o.MaxConnections == 0 || o.TotalBytes == 0 || o.CacheHitRatio == nil {
		t.Fatalf("overview = %+v", o)
	}
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
	tables, err := c.Tables(context.Background(), strings.TrimPrefix(u.Path, "/"))
	if err != nil || len(tables) == 0 {
		t.Fatalf("tables = %+v, %v", tables, err)
	}
	// The session really is read-only at the server.
	conn, err := c.target.connect(context.Background(), c.target.database)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), "CREATE TABLE homehub_must_not_exist (id int)"); err == nil {
		t.Fatal("a write went through")
	}
}
