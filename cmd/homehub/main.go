package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/TheOriUHD/homehub/internal/api"
	"github.com/TheOriUHD/homehub/internal/app"
	"github.com/TheOriUHD/homehub/internal/config"
	"github.com/TheOriUHD/homehub/internal/db"
	"github.com/TheOriUHD/homehub/internal/demo"
	"github.com/TheOriUHD/homehub/internal/version"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		if err := migrate(ctx); err != nil {
			fmt.Fprintln(os.Stderr, "homehub:", err)
			os.Exit(1)
		}
		return
	}

	if len(os.Args) > 1 && os.Args[1] == "demo-snapshot" {
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "usage: homehub demo-snapshot <output dir>  (HOMEHUB_DATABASE_URL: an empty database)")
			os.Exit(2)
		}
		if err := demoSnapshot(ctx, os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "homehub:", err)
			os.Exit(1)
		}
		return
	}

	// `homehub demo` runs the read-only public demo against its own database
	// (see internal/demo); it wipes that database on every start.
	if len(os.Args) > 1 && os.Args[1] == "demo" {
		_ = os.Setenv("HOMEHUB_DEMO", "1")
	}

	if err := app.Run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "homehub:", err)
		os.Exit(1)
	}
}

// migrate brings the schema up to date without starting the server: for CI,
// and for running migrations as a separate step before a rollout.
func migrate(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
	pool, err := db.Connect(ctx, cfg.DatabaseURL, logger)
	if err != nil {
		return err
	}
	pool.Close()
	return db.Migrate(ctx, cfg.DatabaseURL, logger)
}

// demoSnapshot runs the demo on a loopback port, saves every read it answers
// as JSON (see demo.Snapshot), and stops it again. For apps that ship the
// demo built in.
func demoSnapshot(ctx context.Context, out string) error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	addr := ln.Addr().String()
	ln.Close()
	_ = os.Setenv("HOMEHUB_DEMO", "1")
	_ = os.Setenv("HOMEHUB_MDNS", "off")
	_ = os.Setenv("HOMEHUB_ADDR", addr)
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	runErr := make(chan error, 1)
	go func() { runErr <- app.Run(runCtx) }()

	base := "http://" + addr
	c := &http.Client{Timeout: 5 * time.Second}
	// Ready once it answers and the simulated systems have connected.
	deadline := time.Now().Add(60 * time.Second)
	for {
		select {
		case err := <-runErr:
			if err == nil {
				err = errors.New("the demo stopped")
			}
			return err
		default:
		}
		if time.Now().After(deadline) {
			return errors.New("the demo did not come up within a minute")
		}
		if resp, err := c.Get(base + "/api/setup/status"); err == nil {
			var st struct {
				Demo bool `json:"demo"`
			}
			_ = json.NewDecoder(resp.Body).Decode(&st)
			resp.Body.Close()
			if st.Demo {
				break
			}
		}
		time.Sleep(300 * time.Millisecond)
	}
	time.Sleep(8 * time.Second) // let the integrations connect and take first readings
	spec, err := api.GetSwagger()
	if err != nil {
		return err
	}
	idx, err := demo.Snapshot(ctx, base, spec, version.Version, out)
	if err != nil {
		return err
	}
	fmt.Printf("saved %d replies to %s\n", len(idx.Entries), out)
	stop()
	<-runErr
	return nil
}
