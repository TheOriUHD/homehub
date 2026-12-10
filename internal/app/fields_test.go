package app

import (
	"os"
	"strings"
	"testing"

	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/adguard"
	"github.com/TheOriUHD/homehub/internal/integrations/amp"
	"github.com/TheOriUHD/homehub/internal/integrations/aperture"
	"github.com/TheOriUHD/homehub/internal/integrations/caddy"
	"github.com/TheOriUHD/homehub/internal/integrations/cloudflared"
	"github.com/TheOriUHD/homehub/internal/integrations/dbsql"
	"github.com/TheOriUHD/homehub/internal/integrations/docker"
	"github.com/TheOriUHD/homehub/internal/integrations/forgejo"
	"github.com/TheOriUHD/homehub/internal/integrations/grafana"
	"github.com/TheOriUHD/homehub/internal/integrations/homeassistant"
	"github.com/TheOriUHD/homehub/internal/integrations/minecraft"
	"github.com/TheOriUHD/homehub/internal/integrations/mongodb"
	"github.com/TheOriUHD/homehub/internal/integrations/moonraker"
	"github.com/TheOriUHD/homehub/internal/integrations/ntfy"
	"github.com/TheOriUHD/homehub/internal/integrations/patchpilot"
	"github.com/TheOriUHD/homehub/internal/integrations/pbs"
	"github.com/TheOriUHD/homehub/internal/integrations/pihole"
	"github.com/TheOriUHD/homehub/internal/integrations/pocketid"
	"github.com/TheOriUHD/homehub/internal/integrations/postgresql"
	"github.com/TheOriUHD/homehub/internal/integrations/prometheus"
	"github.com/TheOriUHD/homehub/internal/integrations/proxmox"
	"github.com/TheOriUHD/homehub/internal/integrations/switchui"
	"github.com/TheOriUHD/homehub/internal/integrations/tailscale"
	"github.com/TheOriUHD/homehub/internal/integrations/truenas"
	"github.com/TheOriUHD/homehub/internal/integrations/unraid"
	"github.com/TheOriUHD/homehub/internal/integrations/uptimekuma"
)

// Every registered integration type describes its form, its secret fields
// are exactly the secrets the driver stores (SSH secrets may come from a
// registry host instead), and a showIf points at a field that exists.
func TestEveryIntegrationTypeDescribesItsForm(t *testing.T) {
	drivers := allDriversForTest()
	_ = []integration.Driver{
		proxmox.Driver{}, docker.Driver{}, pihole.Driver{}, adguard.Driver{}, homeassistant.Driver{},
		dbsql.Driver{}, mongodb.Driver{}, truenas.Driver{}, amp.Driver{}, tailscale.Driver{}, caddy.Driver{},
		aperture.Driver{}, moonraker.Driver{}, pbs.Driver{}, postgresql.Driver{}, unraid.Driver{},
		forgejo.Driver{}, prometheus.Driver{}, grafana.Driver{}, uptimekuma.Driver{}, ntfy.Driver{},
		pocketid.Driver{}, cloudflared.Driver{}, switchui.Driver{}, minecraft.Driver{}, patchpilot.Driver{},
	}
	// The list above has to follow app.go's registrations.
	src, err := os.ReadFile("app.go")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(src), "manager.Register("); n != len(drivers) {
		t.Fatalf("app.go registers %d drivers, this test knows %d", n, len(drivers))
	}
	for _, d := range drivers {
		fields := integration.FieldsFor(d.TypeID())
		if len(fields) == 0 && d.TypeID() != patchpilot.TypeID { // PatchPilot takes only a name
			t.Errorf("%s: no form described", d.TypeID())
			continue
		}
		if len(fields) == 0 {
			continue
		}
		keys := map[string]integration.Field{}
		for _, f := range fields {
			// A key may appear twice only as alternatives, each with its condition.
			if prev, dup := keys[f.Key]; dup && (len(prev.ShowIf) == 0 || len(f.ShowIf) == 0) {
				t.Errorf("%s: field %s twice without conditions", d.TypeID(), f.Key)
			}
			keys[f.Key] = f
			if f.Label == "" || f.LabelDe == "" {
				t.Errorf("%s.%s: label missing in a language", d.TypeID(), f.Key)
			}
			if (f.Hint == "") != (f.HintDe == "") {
				t.Errorf("%s.%s: hint in one language only", d.TypeID(), f.Key)
			}
			if f.Kind == "select" && len(f.Options) == 0 {
				t.Errorf("%s.%s: select without options", d.TypeID(), f.Key)
			}
		}
		for _, f := range fields {
			for _, c := range f.ShowIf {
				if _, ok := keys[c.Key]; !ok {
					t.Errorf("%s.%s: showIf on unknown field %s", d.TypeID(), f.Key, c.Key)
				}
			}
		}
		stored := map[string]bool{}
		for _, name := range d.SecretNames() {
			stored[name] = true
			if f, ok := keys[name]; (!ok || !f.Secret) && !integration.SSHSecretNames[name] && !integration.FormlessSecrets[d.TypeID()][name] {
				t.Errorf("%s: secret %s has no secret field", d.TypeID(), name)
			}
		}
		for _, f := range fields {
			if f.Secret && !stored[f.Key] {
				t.Errorf("%s.%s: secret field the driver does not store", d.TypeID(), f.Key)
			}
		}
	}
}

func allDriversForTest() []integration.Driver {
	return []integration.Driver{
		proxmox.Driver{}, docker.Driver{}, pihole.Driver{}, adguard.Driver{}, homeassistant.Driver{},
		dbsql.Driver{}, mongodb.Driver{}, truenas.Driver{}, amp.Driver{}, tailscale.Driver{}, caddy.Driver{},
		aperture.Driver{}, moonraker.Driver{}, pbs.Driver{}, postgresql.Driver{}, unraid.Driver{},
		forgejo.Driver{}, prometheus.Driver{}, grafana.Driver{}, uptimekuma.Driver{}, ntfy.Driver{},
		pocketid.Driver{}, cloudflared.Driver{}, switchui.Driver{}, minecraft.Driver{}, patchpilot.Driver{},
	}
}
