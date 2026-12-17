package demo

import (
	"context"

	"github.com/TheOriUHD/homehub/internal/caddysim"
)

// caddyfile is the demo proxy's file: the apps on the two Docker hosts,
// Home Assistant, and a static landing page.
const caddyfile = `{
	email admin@example.net
}

# --- apps on docker-apps ---
jellyfin.example.net {
	reverse_proxy 192.168.50.21:8096
}

cloud.example.net {
	reverse_proxy 192.168.50.21:8081
}

vault.example.net {
	reverse_proxy 192.168.50.21:8082
}

photos.example.net {
	reverse_proxy 192.168.50.21:2283
}

docs.example.net {
	reverse_proxy 192.168.50.21:8010
}

# --- apps on docker-ops ---
git.example.net {
	reverse_proxy 192.168.50.22:3001
}

grafana.example.net {
	reverse_proxy 192.168.50.22:3000
}

home.example.net {
	reverse_proxy 192.168.50.10:8123
}

# static landing page
www.example.net {
	root * /srv/www
	file_server
}
`

// The helper is already paired and read-only, like a production helper
// started without --writable.
func init() {
	extraSims = append(extraSims, func(_ context.Context, serve serveFunc) ([]system, error) {
		const token = "homehub-demo-caddy-reader-token"
		sim := caddysim.New()
		sim.SetCaddyfile(caddyfile)
		sim.SetWritable(false)
		sim.SetToken(token)
		u, err := serve(sim)
		if err != nil {
			return nil, err
		}
		return []system{{"caddy", "Caddy", map[string]any{"baseUrl": u}, map[string]string{"token": token}}}, nil
	})
}
