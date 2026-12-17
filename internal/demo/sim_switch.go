package demo

import (
	"context"

	"github.com/TheOriUHD/homehub/internal/integrations/switchui"
	"github.com/TheOriUHD/homehub/internal/switchsim"
)

// The core switch. Its driver back-fills a day of traffic graphs from the
// switch's own 1-minute history on its first read, so no rows are seeded.
func init() {
	extraSims = append(extraSims, func(ctx context.Context, serve serveFunc) ([]system, error) {
		u, err := serve(switchsim.New().Handler())
		if err != nil {
			return nil, err
		}
		return []system{{switchui.TypeID, "Core switch", map[string]any{"baseUrl": u}, map[string]string{"apiKey": switchsim.Key}}}, nil
	})
}
