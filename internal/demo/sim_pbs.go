package demo

import (
	"context"

	"github.com/TheOriUHD/homehub/internal/integrations/pbs"
	"github.com/TheOriUHD/homehub/internal/pbssim"
)

// The backup server, holding the Proxmox demo's guests.
func init() {
	extraSims = append(extraSims, func(ctx context.Context, serve serveFunc) ([]system, error) {
		u, err := serve(pbssim.New().Handler())
		if err != nil {
			return nil, err
		}
		return []system{{pbs.TypeID, "Backups", map[string]any{"address": u, "tokenId": pbssim.TokenID}, map[string]string{"token_secret": pbssim.TokenSecret}}}, nil
	})
}
