package landing

import "slices"

// Icons is the curated set a tile may use, by lucide name. It is a closed list
// so the whole of lucide stays out of the bundle: web/src/lib/landing-icons.ts
// holds the same names mapped to components, and TestIconsMatchFrontend keeps
// the two equal. Keep it sorted.
var Icons = []string{
	"activity", "archive", "bell", "book-open", "bookmark", "bot", "boxes", "brain", "briefcase", "bug",
	"calendar", "camera", "car", "cctv", "chart-line", "circuit-board", "cloud", "code", "coffee", "compass",
	"container", "cpu", "database", "disc", "download", "droplet", "file-text", "film", "flame", "folder",
	"gamepad-2", "gauge", "git-branch", "globe", "hard-drive", "headphones", "heart", "house", "image", "inbox",
	"key-round", "layers", "layout-dashboard", "leaf", "library", "lightbulb", "link", "list-checks", "lock", "mail",
	"map", "message-circle", "mic", "monitor", "moon", "music", "network", "newspaper", "notebook", "package",
	"palette", "phone", "pickaxe", "piggy-bank", "plug", "power", "printer", "radio", "receipt", "rocket",
	"router", "rss", "satellite-dish", "search", "server", "server-cog", "settings", "shield", "shield-check", "shopping-cart",
	"smartphone", "speaker", "sprout", "square-terminal", "star", "sun", "tablet", "thermometer", "tv", "upload",
	"users", "video", "wallet", "waypoints", "wifi", "wind", "wrench", "zap",
}

// KnownIcon reports whether name is in the curated set.
func KnownIcon(name string) bool {
	_, ok := slices.BinarySearch(Icons, name)
	return ok
}

// DefaultIcon is what a Caddy tile without an icon of its own shows.
const DefaultIcon = "globe"

var typeIcons = map[string]string{
	"proxmox":       "server",
	"docker":        "container",
	"pihole":        "shield-check",
	"adguard":       "shield-check",
	"homeassistant": "house",
	"minecraft":     "pickaxe",
	"amp":           "gamepad-2",
	"tailscale":     "network",
	"caddy":         "waypoints",
	"aperture":      "cctv",
	"moonraker":     "printer",
	"mysql":         "database",
	"mongodb":       "database",
	"truenas":       "hard-drive",
	"patchpilot":    "server-cog",
	"pbs":           "archive",
	"postgresql":    "database",
	"unraid":        "hard-drive",
	"forgejo":       "git-branch",
	"prometheus":    "flame",
	"grafana":       "chart-line",
	"uptimekuma":    "activity",
	"ntfy":          "bell",
	"pocketid":      "key-round",
	"cloudflared":   "cloud",
}

// SystemIcon is the icon of a system type.
func SystemIcon(typ string) string {
	if icon, ok := typeIcons[typ]; ok {
		return icon
	}
	return "boxes"
}
