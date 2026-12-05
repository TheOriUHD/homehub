package api

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/TheOriUHD/homehub/internal/audit"
	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/patchpilot"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/store"
)

func TestValidHealthURL(t *testing.T) {
	for raw, want := range map[string]bool{
		"":                     true,
		"http://10.0.0.5:8080": true,
		"https://a.example/x":  true,
		"a.example":            false,
		"ftp://a.example":      false,
		"http://":              false,
	} {
		if got := validHealthURL(raw); got != want {
			t.Errorf("%q: got %v", raw, got)
		}
	}
}

func TestConfigAddrsReadsStaticAddresses(t *testing.T) {
	got := configAddrs(map[string]any{
		"net0":     "name=eth0,bridge=vmbr0,ip=192.168.1.5/24,gw=192.168.1.1",
		"net1":     "name=eth1,bridge=vmbr1,ip=dhcp",
		"hostname": "ip=10.0.0.1", // not a NIC
		"memory":   512,
	})
	if !slices.Contains(got, "192.168.1.5") || slices.Contains(got, "10.0.0.1") {
		t.Fatalf("addresses: %v", got)
	}
}

func guestRow(name string, addrs ...string) *ppGuestRow {
	return &ppGuestRow{out: PatchpilotPveGuest{Name: name}, addrs: addrs}
}

func TestSuggestGuestsPrefersAnAddressOverAName(t *testing.T) {
	byName, byAddr := guestRow("web"), guestRow("something-else", "10.0.0.7")
	suggestGuests([]*ppGuestRow{byName, byAddr}, "web", "10.0.0.7", []string{"10.0.0.7"})
	if byName.out.Suggested || !byAddr.out.Suggested {
		t.Fatalf("name %v, address %v", byName.out.Suggested, byAddr.out.Suggested)
	}

	byName, other := guestRow("Web.lan"), guestRow("db")
	suggestGuests([]*ppGuestRow{byName, other}, "Web LXC", "web.lan", nil)
	if !byName.out.Suggested || other.out.Suggested {
		t.Fatalf("hostname match: %v, %v", byName.out.Suggested, other.out.Suggested)
	}

	stopped := guestRow("10")
	suggestGuests([]*ppGuestRow{stopped}, "Pi", "10.0.0.7", []string{"10.0.0.8"})
	if stopped.out.Suggested {
		t.Fatal("an IP address is not a hostname to match names against")
	}
}

// The permission rules of the safety endpoints, against a real grant table.
type ppFixture struct {
	s      *Server
	st     *store.Store
	fleet  uuid.UUID
	host   *store.PatchpilotHost
	run    *store.PatchpilotRun
	failed *store.PatchpilotHostRun
}

func newPPFixture(t *testing.T) *ppFixture {
	t.Helper()
	dsn := os.Getenv("HOMEHUB_DATABASE_URL")
	if dsn == "" {
		t.Skip("HOMEHUB_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	st := store.New(pool)
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	fleet, err := st.CreateIntegration(ctx, patchpilot.TypeID, "Fleet "+uuid.NewString(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.DeleteIntegration(context.Background(), fleet.ID) })
	host, err := st.CreatePatchpilotHost(ctx, store.PatchpilotHost{
		IntegrationID: fleet.ID, Name: "web", Hostname: "10.0.0.7", SSHPort: 22, SSHUser: "patchpilot",
		HostType: "standard", PackageManager: "apt", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.CreatePatchpilotRun(ctx, store.PatchpilotRun{IntegrationID: fleet.ID, Trigger: "manual", Status: "failed"})
	if err != nil {
		t.Fatal(err)
	}
	hr, err := st.CreatePatchpilotHostRun(ctx, store.PatchpilotHostRun{RunID: run.ID, HostID: &host.ID, HostName: host.Name})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetPatchpilotHostRunSnapshot(ctx, hr.ID, "pre_patch", "created", &run.StartedAt); err != nil {
		t.Fatal(err)
	}
	if err := st.SetPatchpilotHostRunHealth(ctx, hr.ID, "failed", "New failed units: nginx.service"); err != nil {
		t.Fatal(err)
	}
	return &ppFixture{
		s: &Server{
			store: st, rbac: rbac.NewEngine(st), audit: audit.New(st, logger), logger: logger,
			patchpilot:   patchpilot.NewRegistry(st, nil, logger),
			integrations: integration.NewManager(st, nil, nil, nil, logger),
		},
		st: st, fleet: fleet.ID, host: host, run: run, failed: hr,
	}
}

// actor makes a user holding these grants on these resources.
func (f *ppFixture) actor(t *testing.T, grants ...store.GrantSpec) context.Context {
	t.Helper()
	ctx := context.Background()
	user, err := f.st.CreateUser(ctx, "pp-"+uuid.NewString(), "Probe", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = f.st.Pool().Exec(context.Background(), `delete from users where id = $1`, user.ID) })
	if err := f.st.ReplaceUserGrants(ctx, user.ID, grants); err != nil {
		t.Fatal(err)
	}
	return httpctx.WithIdentity(ctx, &httpctx.Identity{User: user, SessionID: uuid.New()})
}

func (f *ppFixture) hostGrant(levels ...string) store.GrantSpec {
	return store.GrantSpec{
		Selector: patchpilot.TypeID + "/" + f.fleet.String() + "/host/" + f.host.ID.String(),
		Levels:   levels, Effect: "allow",
	}
}

func (f *ppFixture) keep(ctx context.Context) (PatchpilotKeepHostResponseObject, error) {
	return f.s.PatchpilotKeepHost(ctx, PatchpilotKeepHostRequestObject{
		Id: f.fleet, RunId: openapi_types.UUID(f.run.ID), HostId: openapi_types.UUID(f.host.ID),
	})
}

func (f *ppFixture) rollback(ctx context.Context) (PatchpilotRollbackHostResponseObject, error) {
	return f.s.PatchpilotRollbackHost(ctx, PatchpilotRollbackHostRequestObject{
		Id: f.fleet, RunId: openapi_types.UUID(f.run.ID), HostId: openapi_types.UUID(f.host.ID),
	})
}

func TestRollbackAndKeepNeedConfigureOnTheHost(t *testing.T) {
	f := newPPFixture(t)
	ctx := f.actor(t, f.hostGrant("view", "control"))

	if res, err := f.rollback(ctx); err != nil {
		t.Fatal(err)
	} else if _, ok := res.(PatchpilotRollbackHost403JSONResponse); !ok {
		t.Fatalf("rollback with control only: %T", res)
	}
	if res, err := f.keep(ctx); err != nil {
		t.Fatal(err)
	} else if _, ok := res.(PatchpilotKeepHost403JSONResponse); !ok {
		t.Fatalf("keep with control only: %T", res)
	}

	allowed := f.actor(t, f.hostGrant("view", "control", "configure"))
	// The fixture host is unlinked, so a rollback is refused for that reason
	// and not for a missing permission.
	if res, err := f.rollback(allowed); err != nil {
		t.Fatal(err)
	} else if _, ok := res.(PatchpilotRollbackHost409JSONResponse); !ok {
		t.Fatalf("rollback with configure: %T", res)
	}
	res, err := f.keep(allowed)
	if err != nil {
		t.Fatal(err)
	}
	ok, isOK := res.(PatchpilotKeepHost200JSONResponse)
	if !isOK || ok.ResolvedAt == nil || ok.ResolvedBy == nil || ok.Decidable {
		t.Fatalf("keep with configure: %+v", res)
	}
	if res, _ := f.keep(allowed); res == nil {
		t.Fatal("no response")
	} else if _, conflict := res.(PatchpilotKeepHost409JSONResponse); !conflict {
		t.Fatalf("keep twice: %T", res)
	}
}

// Configure on a PatchPilot host must not become a way into a guest the caller
// has no rights on.
func TestLinkingAGuestNeedsControlOnTheGuest(t *testing.T) {
	f := newPPFixture(t)
	ctx := context.Background()
	cluster, err := f.st.CreateIntegration(ctx, "proxmox", "Cluster "+uuid.NewString(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.st.DeleteIntegration(context.Background(), cluster.ID) })
	cid := openapi_types.UUID(cluster.ID)
	kind, vmid := PatchpilotLinkPveGuestJSONBodyKind("qemu"), 101
	link := func(ctx context.Context) PatchpilotLinkPveGuestResponseObject {
		t.Helper()
		res, err := f.s.PatchpilotLinkPveGuest(ctx, PatchpilotLinkPveGuestRequestObject{
			Id: f.fleet, HostId: openapi_types.UUID(f.host.ID),
			Body: &PatchpilotLinkPveGuestJSONRequestBody{IntegrationId: &cid, Kind: &kind, Vmid: &vmid},
		})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	hostOnly := f.hostGrant("view", "control", "configure")
	guest := func(levels ...string) store.GrantSpec {
		return store.GrantSpec{Selector: "proxmox/" + cluster.ID.String() + "/guest/101", Levels: levels, Effect: "allow"}
	}
	// Nothing on Proxmox: the system does not even exist as far as they know.
	if res, ok := link(f.actor(t, hostOnly)).(PatchpilotLinkPveGuest400JSONResponse); !ok || res.Code != "bad_input" {
		t.Fatalf("configure on the host alone: %+v", res)
	}
	if _, ok := link(f.actor(t, hostOnly, guest("view"))).(PatchpilotLinkPveGuest403JSONResponse); !ok {
		t.Fatal("view on the guest must not link it")
	}
	// Permission holds; the integration is not running here, so the handler
	// gets as far as saying it cannot reach Proxmox.
	if res, ok := link(f.actor(t, hostOnly, guest("view", "control"))).(PatchpilotLinkPveGuest400JSONResponse); !ok || res.Code != "unreachable" {
		t.Fatalf("with control on the guest: %+v", res)
	}
	if got, _ := f.st.GetPatchpilotHost(ctx, f.host.ID); got.PVELinked() {
		t.Fatal("nothing here may have linked the host")
	}
}
