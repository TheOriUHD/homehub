package demo

import (
	"context"
	"os"
	"path/filepath"

	"github.com/TheOriUHD/homehub/internal/dockersim"
)

// Two Docker hosts, each a fake Engine API on a unix socket of its own, the
// way a socket-mounted host is configured.
func init() {
	extraSims = append(extraSims, func(ctx context.Context, _ serveFunc) ([]system, error) {
		dir, err := os.MkdirTemp("", "homehub-demo-docker-")
		if err != nil {
			return nil, err
		}
		go func() {
			<-ctx.Done()
			_ = os.RemoveAll(dir)
		}()
		var out []system
		for _, host := range []struct {
			name string
			spec dockersim.Host
		}{{"Docker apps", dockersim.Apps()}, {"Docker ops", dockersim.Ops()}} {
			sock := filepath.Join(dir, host.spec.Name+".sock")
			if err := dockersim.New(host.spec).Serve(ctx, sock); err != nil {
				return nil, err
			}
			out = append(out, system{"docker", host.name, map[string]any{"transport": "socket", "socketPath": sock}, nil})
		}
		return out, nil
	})
}
