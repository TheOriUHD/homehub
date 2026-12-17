package demo

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/TheOriUHD/homehub/internal/hasssim"
	"github.com/TheOriUHD/homehub/internal/integrations/homeassistant"
	"github.com/TheOriUHD/homehub/internal/store"
)

// The demo's Home Assistant: an invented home on the native WebSocket API,
// with its sensors backfilled 24 hours into HomeHub's history so the charts
// have a day to show from the first screenshot.

const haName = "Home Assistant"

// haSim is the running simulator, for the backfill after seeding.
var haSim *hasssim.Server

func init() {
	extraSims = append(extraSims, startHomeAssistant)
	afterSeed = append(afterSeed, backfillHomeAssistant)
}

func startHomeAssistant(ctx context.Context, serve serveFunc) ([]system, error) {
	sim := hasssim.New()
	u, err := serve(sim)
	if err != nil {
		return nil, err
	}
	go sim.Run(ctx, 15*time.Second)
	haSim = sim
	return []system{{homeassistant.TypeID, haName, map[string]any{"host": u}, map[string]string{"token": hasssim.Token}}}, nil
}

func backfillHomeAssistant(ctx context.Context, st *store.Store, logger *slog.Logger) error {
	if haSim == nil {
		return nil
	}
	rows, err := st.ListIntegrations(ctx)
	if err != nil {
		return err
	}
	root := ""
	for _, row := range rows {
		if row.Type == homeassistant.TypeID && row.Name == haName {
			root = row.Type + "/" + row.ID.String()
		}
	}
	if root == "" {
		return nil
	}
	now := time.Now()
	samples := haSim.Samples(now.Add(-24*time.Hour), now.Add(-time.Minute), 2*time.Minute)
	ids := map[string]int64{}
	batch := make([][]any, 0, len(samples))
	for _, s := range samples {
		domain, object, _ := strings.Cut(s.EntityID, ".")
		key := root + "/" + domain + "/" + object + "\x00" + s.Metric
		id, ok := ids[key]
		if !ok {
			if id, err = st.EnsureMetricSeries(ctx, root+"/"+domain+"/"+object, s.Metric, s.Unit); err != nil {
				return fmt.Errorf("home assistant history: %w", err)
			}
			ids[key] = id
		}
		batch = append(batch, []any{id, s.TS, s.Value})
	}
	if err := st.InsertMetricSamples(ctx, batch); err != nil {
		return fmt.Errorf("home assistant history: %w", err)
	}
	logger.Info("demo: home assistant history backfilled", "series", len(ids), "samples", len(batch))
	return nil
}
