// Package demo runs HomeHub as a public, read-only demo: its own throwaway
// database (wiped on every start), simulated systems on loopback only, and
// one demo account that the apps sign in to without a password. It is a
// separate process (`homehub demo`), never a switch on a real instance.
package demo

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/TheOriUHD/homehub/internal/ampsim"
	"github.com/TheOriUHD/homehub/internal/aperturesim"
	"github.com/TheOriUHD/homehub/internal/pvesim"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/tailscalesim"
	"github.com/TheOriUHD/homehub/internal/truenassim"
)

// Username is the demo account.
const Username = "demo"

// marker is the table that says "this database belongs to a demo". Only a
// database that has it, or has no tables at all, is ever wiped.
const marker = "homehub_demo_instance"

// ErrNotDemoDatabase refuses to wipe a database that holds anything else.
var ErrNotDemoDatabase = errors.New("refusing to start the demo: the database has tables but is not a demo database. " +
	"Give the demo an empty database of its own")

// Reset wipes the demo database and marks it as the demo's. It runs before
// the migrations.
func Reset(ctx context.Context, dbURL string, logger *slog.Logger) error {
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	var tables, marked int
	if err := conn.QueryRow(ctx, `
		select count(*), count(*) filter (where table_name = $1)
		from information_schema.tables where table_schema = 'public'`, marker).Scan(&tables, &marked); err != nil {
		return err
	}
	if tables > 0 && marked == 0 {
		return ErrNotDemoDatabase
	}
	if _, err := conn.Exec(ctx, `drop schema public cascade; create schema public;`); err != nil {
		return fmt.Errorf("wipe the demo database: %w", err)
	}
	if _, err := conn.Exec(ctx, `create table `+marker+` (created_at timestamptz not null default now())`); err != nil {
		return err
	}
	_, err = conn.Exec(ctx, `insert into `+marker+` default values`)
	logger.Info("demo: database wiped and marked", "tables_before", tables)
	return err
}

// system is one simulated system the demo shows.
type system struct {
	typ, name string
	config    map[string]any
	secrets   map[string]string
}

// startSims serves every simulator on its own loopback port.
func startSims(ctx context.Context) ([]system, error) {
	serve := func(h http.Handler) (string, error) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
		srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
		go func() { _ = srv.Serve(ln) }()
		go func() {
			<-ctx.Done()
			_ = srv.Close()
		}()
		return "http://" + ln.Addr().String(), nil
	}
	var out []system
	pve := pvesim.New(pvesim.Options{})
	u, err := serve(pve.Handler())
	if err != nil {
		return nil, err
	}
	tokenID, secret := splitPVEToken(pve.Token())
	out = append(out, system{"proxmox", "Proxmox", map[string]any{"host": u, "tokenId": tokenID}, map[string]string{"tokenSecret": secret}})

	// Render the camera stills now, off the startup path; a request that
	// arrives first simply waits for them.
	go aperturesim.Prerender()
	if u, err = serve(aperturesim.New()); err != nil {
		return nil, err
	}
	out = append(out, system{"aperture", "Cameras", map[string]any{"baseUrl": u}, map[string]string{"apiKey": aperturesim.APIKey}})

	const truenasKey = "1-homehub-demo-key"
	if u, err = serve(truenassim.Handler(truenasKey)); err != nil {
		return nil, err
	}
	out = append(out, system{"truenas", "TrueNAS", map[string]any{"host": u, "username": truenassim.WSUsername}, map[string]string{"apiKey": truenasKey}})

	amp := ampsim.New()
	if u, err = serve(amp); err != nil {
		return nil, err
	}
	out = append(out, system{"amp", "Game servers", map[string]any{"host": u, "username": amp.Username}, map[string]string{"password": amp.Password}})

	if u, err = serve(tailscalesim.New()); err != nil {
		return nil, err
	}
	out = append(out, system{"tailscale", "Tailscale", map[string]any{"tailnet": tailscalesim.Tailnet, "baseUrl": u}, map[string]string{"apiKey": tailscalesim.APIKey}})
	for _, start := range extraSims {
		more, err := start(ctx, serve)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

// serveFunc serves a simulator's handler on its own loopback port and returns
// its base URL ("http://127.0.0.1:<port>").
type serveFunc func(h http.Handler) (string, error)

// extraSims are further simulators, each registered by its own sim_*.go file
// in an init function, so adding one never touches this file.
var extraSims []func(ctx context.Context, serve serveFunc) ([]system, error)

// afterSeed runs once every simulated system is stored, for sims that also
// need rows of their own (backfilled history and the like).
var afterSeed []func(ctx context.Context, st *store.Store, logger *slog.Logger) error

func splitPVEToken(full string) (string, string) {
	for i := len(full) - 1; i >= 0; i-- {
		if full[i] == '=' {
			return full[:i], full[i+1:]
		}
	}
	return full, ""
}

// Sealer is the slice of the vault the seed needs.
type Sealer interface {
	Seal(ctx context.Context, scope, name string, plaintext []byte) error
}

// Applier opens an integration's connection.
type Applier interface {
	Apply(ctx context.Context, id uuid.UUID)
}

// Seed creates the demo account (Viewer, no password) and the simulated
// systems. It runs after the migrations on the freshly wiped database.
func Seed(ctx context.Context, st *store.Store, v Sealer, m Applier, logger *slog.Logger) error {
	u, err := st.CreateUser(ctx, Username, "Demo", nil, nil, false)
	if err != nil {
		return fmt.Errorf("demo account: %w", err)
	}
	role, err := st.GetRoleByName(ctx, rbac.RoleViewer)
	if err != nil {
		return fmt.Errorf("viewer role: %w", err)
	}
	if err := st.SetUserRoles(ctx, u.ID, []uuid.UUID{role.ID}); err != nil {
		return err
	}
	systems, err := startSims(ctx)
	if err != nil {
		return fmt.Errorf("start the simulators: %w", err)
	}
	for _, sys := range systems {
		row, err := st.CreateIntegration(ctx, sys.typ, sys.name, sys.config)
		if err != nil {
			return fmt.Errorf("%s: %w", sys.typ, err)
		}
		for name, value := range sys.secrets {
			if err := v.Seal(ctx, "integration:"+row.ID.String(), name, []byte(value)); err != nil {
				return err
			}
		}
		m.Apply(ctx, row.ID)
	}
	for _, after := range afterSeed {
		if err := after(ctx, st, logger); err != nil {
			return err
		}
	}
	logger.Info("demo: seeded", "account", Username, "systems", len(systems))
	return nil
}
