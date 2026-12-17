package demo

import "strings"

// displayAddress is what each demo system shows as its address. The
// simulators really listen on loopback ports and unix sockets, which look
// odd in screenshots; the API shows these plausible home addresses instead.
var displayAddress = map[string]string{
	"3D printer":     "http://voron.home.arpa",
	"AdGuard Home":   "https://adguard.home.arpa",
	"Backups":        "https://pbs.home.arpa:8007",
	"Caddy":          "https://proxy.home.arpa:9443",
	"Cameras":        "https://nvr.home.arpa",
	"Core switch":    "https://switch.home.arpa",
	"Docker apps":    "tcp://docker-apps.home.arpa:2376",
	"Docker ops":     "tcp://docker-ops.home.arpa:2376",
	"Game servers":   "https://amp.home.arpa:8080",
	"Home Assistant": "https://ha.home.arpa:8123",
	"Proxmox":        "https://pve1.home.arpa:8006",
	"Tailscale":      "https://api.tailscale.com",
	"TrueNAS":        "https://nas.home.arpa",
	"Uptime Kuma":    "https://status.home.arpa",
}

// DisplayConfig returns the config a demo system shows through the API: every
// loopback address or socket path is replaced by the system's display
// address, and a socket-connected Docker host reads as a TCP one. The stored
// config, which the drivers use, is unchanged.
func DisplayConfig(name string, cfg map[string]any) map[string]any {
	addr, ok := displayAddress[name]
	if !ok {
		return cfg
	}
	out := make(map[string]any, len(cfg))
	for k, v := range cfg {
		out[k] = v
	}
	if out["transport"] == "socket" {
		delete(out, "socketPath")
		out["transport"] = "tcp"
		out["host"] = addr
		return out
	}
	for k, v := range out {
		if s, ok := v.(string); ok && (strings.Contains(s, "127.0.0.1") || strings.HasPrefix(s, "/tmp/")) {
			out[k] = addr
		}
	}
	return out
}
