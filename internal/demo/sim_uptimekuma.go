package demo

import (
	"context"

	"github.com/TheOriUHD/homehub/internal/uptimekumasim"
)

func init() {
	extraSims = append(extraSims, func(_ context.Context, serve serveFunc) ([]system, error) {
		u, err := serve(uptimekumasim.New())
		if err != nil {
			return nil, err
		}
		return []system{{"uptimekuma", "Uptime Kuma", map[string]any{"address": u, "slug": uptimekumasim.Slug}, nil}}, nil
	})
}
