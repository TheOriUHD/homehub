package demo

import (
	"context"

	"github.com/TheOriUHD/homehub/internal/moonrakersim"
)

// A Klipper printer part-way through a long print, with a drawn webcam.
func init() {
	extraSims = append(extraSims, func(ctx context.Context, serve serveFunc) ([]system, error) {
		sim := moonrakersim.New()
		u, err := serve(sim.Handler())
		if err != nil {
			return nil, err
		}
		sim.SetBase(u)
		return []system{{"moonraker", "3D printer", map[string]any{"baseUrl": u}, nil}}, nil
	})
}
