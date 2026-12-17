package demo

import (
	"context"
	"log/slog"
	"net"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integrations/minecraft"
	"github.com/TheOriUHD/homehub/internal/mcsim"
	"github.com/TheOriUHD/homehub/internal/store"
)

// A Minecraft network (proxy, lobby, survival). Minecraft is the one
// integration whose upstream dials in: the companion plugin connects to
// HomeHub's agent socket. So the demo stores an empty network and, once
// seeded, runs simulated companions that pair with codes issued straight
// from the store and connect to this process's own listener over loopback,
// exactly as the plugin would.
func init() {
	extraSims = append(extraSims, func(ctx context.Context, serve serveFunc) ([]system, error) {
		return []system{{minecraft.TypeID, "Minecraft", map[string]any{}, nil}}, nil
	})
	afterSeed = append(afterSeed, startCompanions)
}

func startCompanions(ctx context.Context, st *store.Store, logger *slog.Logger) error {
	rows, err := st.ListIntegrations(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Type != minecraft.TypeID {
			continue
		}
		go pairCompanions(ctx, st, row.ID, agentURL(), logger)
	}
	return nil
}

// pairCompanions starts the companions one at a time: issuing a code
// withdraws the network's previous one, so the next server is only given a
// code once the last has redeemed its own. The listener comes up after the
// seed; the companions keep dialling until it does.
func pairCompanions(ctx context.Context, st *store.Store, netID uuid.UUID, url string, logger *slog.Logger) {
	for _, srv := range mcsim.DemoNetwork() {
		c := mcsim.NewCompanion(srv, logger)
		label := srv.Label
		go c.Run(ctx, url, func(ctx context.Context) (string, error) {
			code, _, err := st.CreateMinecraftPairing(ctx, netID, label, 30*time.Minute)
			return code, err
		})
		select {
		case <-c.Paired():
		case <-ctx.Done():
			return
		}
	}
	logger.Info("demo: minecraft companions paired", "url", url)
}

// agentURL is this process's own companion endpoint, reached over loopback
// whatever address it listens on (the same rule as config.Load).
func agentURL() string {
	addr := os.Getenv("HOMEHUB_ADDR")
	if addr == "" {
		addr = ":" + os.Getenv("HOMEHUB_PORT")
		if addr == ":" {
			addr = ":8080"
		}
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = "", "8080"
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "ws://" + net.JoinHostPort(host, port) + "/api/mc/agent"
}
