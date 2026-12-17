package demo

import (
	"context"

	"github.com/TheOriUHD/homehub/internal/adguardsim"
)

func init() {
	extraSims = append(extraSims, func(_ context.Context, serve serveFunc) ([]system, error) {
		u, err := serve(adguardsim.New())
		if err != nil {
			return nil, err
		}
		return []system{{"adguard", "AdGuard Home", map[string]any{"host": u},
			map[string]string{"username": adguardsim.Username, "password": adguardsim.Password}}}, nil
	})
}
