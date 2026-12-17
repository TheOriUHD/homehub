package pbssim

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/pbs"
)

func TestDriverReadsSim(t *testing.T) {
	srv := httptest.NewServer(New().Handler())
	defer srv.Close()
	cfg := map[string]any{"address": srv.URL, "tokenId": TokenID}
	if r := (pbs.Driver{}).Test(context.Background(), cfg, map[string]string{"token_secret": TokenSecret}); !r.OK {
		t.Fatalf("test = %+v", r)
	}
	if r := (pbs.Driver{}).Test(context.Background(), cfg, map[string]string{"token_secret": "wrong"}); r.OK {
		t.Fatal("a wrong secret was accepted")
	}
	c, err := pbs.Driver{}.Open(context.Background(), integration.Instance{ID: uuid.New(), Type: pbs.TypeID, Name: "Backups", Config: cfg},
		integration.Deps{Secret: func(context.Context, string) (string, error) { return TokenSecret, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if h := c.Health(context.Background()); h.Status != integration.StatusConnected {
		t.Fatalf("health = %+v", h)
	}
	o, err := c.(*pbs.Conn).Overview(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Datastores) != 2 || len(o.Groups) != 11 || len(o.Tasks) != 50 || o.FailedTasks != 0 {
		t.Fatalf("overview: %d stores, %d groups, %d tasks, %d failed", len(o.Datastores), len(o.Groups), len(o.Tasks), o.FailedTasks)
	}
	for _, ds := range o.Datastores {
		if ds.LastGC == nil || ds.EstimatedFull == nil || ds.GroupCount == 0 {
			t.Errorf("datastore %+v", ds)
		}
	}
	for _, g := range o.Groups {
		if g.Snapshots == 0 || g.LastBackup == nil || time.Since(*g.LastBackup) > 8*24*time.Hour {
			t.Errorf("group %+v", g)
		}
		if g.Type == "vm" && g.ID == "101" && g.Snapshots != keep {
			t.Errorf("vm/101 has %d snapshots", g.Snapshots)
		}
	}
	for i := 1; i < len(o.Tasks); i++ {
		if o.Tasks[i].StartedAt.After(o.Tasks[i-1].StartedAt) {
			t.Fatal("tasks are not newest first")
		}
	}
}

func TestOneWarningAtMost(t *testing.T) {
	warnings := 0
	for _, task := range New().tasks(time.Now()) {
		if task.status != "OK" {
			warnings++
		}
	}
	if warnings > 1 {
		t.Fatalf("%d tasks are not OK", warnings)
	}
}
