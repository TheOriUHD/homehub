// Package landing holds the rules of the landing page that do not need a
// request: the shape and validation of the stored layout, how it merges with
// the current systems, what a visitor may see of it, and the status probes.
package landing

import (
	"cmp"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/store"
)

// Item types, and the tile key prefixes a layout may hold.
const (
	TypeTile    = "tile"
	TypeDivider = "divider"
	TypeGroup   = "group"

	prefixIntegration = "integration:"
	prefixCustom      = "custom:"
	prefixCaddy       = "caddy:"
)

// Bounds on what a save may store.
const (
	MaxItems    = 500 // tiles, dividers and groups together, nested ones included
	MaxTitleLen = 120
	MaxURLLen   = 2048
)

// Item is one entry of landing_layout.items. Custom and Caddy tiles keep their
// url and icon here because no other table holds them; a system's tile stores
// only its key, hidden flag and optional title, the rest comes from the system.
// Dividers and groups carry an id so an editor can tell them apart.
type Item struct {
	Type   string `json:"type"`
	ID     string `json:"id,omitempty"`
	Key    string `json:"key,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
	Icon   string `json:"icon,omitempty"`
	Tiles  []Item `json:"tiles,omitempty"`
}

var (
	idPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	hostPattern = regexp.MustCompile(`^[A-Za-z0-9._\-\[\]:]{1,255}$`)
)

// IntegrationKey is the tile key of a system.
func IntegrationKey(id uuid.UUID) string { return prefixIntegration + id.String() }

// CaddyHost returns the host of a caddy: key.
func CaddyHost(key string) string { return strings.TrimPrefix(key, prefixCaddy) }

// IntegrationID parses an integration: key.
func IntegrationID(key string) (uuid.UUID, bool) {
	raw, ok := strings.CutPrefix(key, prefixIntegration)
	if !ok {
		return uuid.UUID{}, false
	}
	id, err := uuid.Parse(raw)
	return id, err == nil
}

// ParseServiceURL validates a service URL and returns the text to store: what
// was typed, with only surrounding whitespace removed. Empty means none. The
// parsed form is used to check it and then thrown away, because a person's
// spelling of their own address is kept exactly.
func ParseServiceURL(raw string) (string, error) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", nil
	}
	if len(text) > MaxURLLen {
		return "", fmt.Errorf("a URL can be at most %d characters", MaxURLLen)
	}
	u, err := url.Parse(text)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", fmt.Errorf("enter a full http or https URL, such as https://service.example.com")
	}
	return text, nil
}

// Clean validates items and returns them with titles trimmed. The message of
// the error is safe to show.
func Clean(items []Item) ([]Item, error) {
	c := cleaner{keys: map[string]bool{}, ids: map[string]bool{}}
	out := make([]Item, 0, len(items))
	for _, item := range items {
		clean, err := c.item(item)
		if err != nil {
			return nil, err
		}
		out = append(out, clean)
	}
	if c.count > MaxItems {
		return nil, fmt.Errorf("a page can hold at most %d items", MaxItems)
	}
	return out, nil
}

type cleaner struct {
	keys, ids map[string]bool
	count     int
}

func (c *cleaner) item(item Item) (Item, error) {
	c.count++
	if c.count > MaxItems {
		return Item{}, fmt.Errorf("a page can hold at most %d items", MaxItems)
	}
	item.Title = strings.TrimSpace(item.Title)
	if utf8.RuneCountInString(item.Title) > MaxTitleLen {
		return Item{}, fmt.Errorf("a title can be at most %d characters", MaxTitleLen)
	}
	switch item.Type {
	case TypeTile:
		return c.tile(item)
	case TypeDivider:
		if item.Key != "" || item.URL != "" || item.Icon != "" || item.Hidden || item.Tiles != nil {
			return Item{}, fmt.Errorf("a divider has only a title")
		}
		return item, c.claimID(item.ID)
	case TypeGroup:
		return c.group(item)
	}
	return Item{}, fmt.Errorf("unknown item type %q", item.Type)
}

func (c *cleaner) claimID(id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("dividers and groups need a valid id")
	}
	if c.ids[id] {
		return fmt.Errorf("the id %q appears twice", id)
	}
	c.ids[id] = true
	return nil
}

func (c *cleaner) group(item Item) (Item, error) {
	if item.Key != "" || item.URL != "" || item.Icon != "" || item.Hidden {
		return Item{}, fmt.Errorf("a group has only a title and tiles")
	}
	if item.Title == "" {
		return Item{}, fmt.Errorf("a group needs a title")
	}
	if err := c.claimID(item.ID); err != nil {
		return Item{}, err
	}
	tiles := make([]Item, 0, len(item.Tiles))
	for _, tile := range item.Tiles {
		if tile.Type != TypeTile {
			return Item{}, fmt.Errorf("a group can only hold tiles")
		}
		clean, err := c.item(tile)
		if err != nil {
			return Item{}, err
		}
		tiles = append(tiles, clean)
	}
	item.Tiles = tiles
	return item, nil
}

func (c *cleaner) tile(item Item) (Item, error) {
	if item.ID != "" || item.Tiles != nil {
		return Item{}, fmt.Errorf("a tile has no id or tiles")
	}
	if c.keys[item.Key] {
		return Item{}, fmt.Errorf("the tile %q appears twice", item.Key)
	}
	c.keys[item.Key] = true

	switch {
	case strings.HasPrefix(item.Key, prefixIntegration):
		if _, ok := IntegrationID(item.Key); !ok {
			return Item{}, fmt.Errorf("invalid tile key %q", item.Key)
		}
		if item.URL != "" || item.Icon != "" {
			return Item{}, fmt.Errorf("a system's tile takes its address and icon from the system")
		}
		return item, nil
	case strings.HasPrefix(item.Key, prefixCustom):
		if !idPattern.MatchString(strings.TrimPrefix(item.Key, prefixCustom)) {
			return Item{}, fmt.Errorf("invalid tile key %q", item.Key)
		}
		if item.Title == "" {
			return Item{}, fmt.Errorf("a custom tile needs a title")
		}
		if !KnownIcon(item.Icon) {
			return Item{}, fmt.Errorf("unknown icon %q", item.Icon)
		}
	case strings.HasPrefix(item.Key, prefixCaddy):
		if !hostPattern.MatchString(CaddyHost(item.Key)) {
			return Item{}, fmt.Errorf("invalid tile key %q", item.Key)
		}
		if item.Icon != "" && !KnownIcon(item.Icon) {
			return Item{}, fmt.Errorf("unknown icon %q", item.Icon)
		}
	default:
		return Item{}, fmt.Errorf("invalid tile key %q", item.Key)
	}

	text, err := ParseServiceURL(item.URL)
	if err != nil {
		return Item{}, err
	}
	if text == "" {
		return Item{}, fmt.Errorf("this tile needs a URL")
	}
	item.URL = text
	return item, nil
}

// Merge reconciles a stored layout with the systems that exist now: tiles of
// deleted systems go, and systems without a tile join the end of the page,
// oldest first, so a new system really lands last. A recreated system has a
// new id, so it is a new tile. Groups stay even when this empties them, since
// an editor put them there.
func Merge(items []Item, systems []store.Integration) []Item {
	exists := make(map[string]bool, len(systems))
	for _, row := range systems {
		exists[IntegrationKey(row.ID)] = true
	}
	placed := map[string]bool{}
	keep := func(tile Item) bool {
		if _, isSystem := IntegrationID(tile.Key); isSystem && !exists[tile.Key] {
			return false
		}
		placed[tile.Key] = true
		return true
	}

	out := make([]Item, 0, len(items)+len(systems))
	for _, item := range items {
		switch item.Type {
		case TypeTile:
			if keep(item) {
				out = append(out, item)
			}
		case TypeGroup:
			item.Tiles = slices.DeleteFunc(slices.Clone(item.Tiles), func(t Item) bool { return !keep(t) })
			out = append(out, item)
		default:
			out = append(out, item)
		}
	}

	missing := slices.Clone(systems)
	slices.SortStableFunc(missing, func(a, b store.Integration) int { return cmp.Compare(a.CreatedAt.UnixNano(), b.CreatedAt.UnixNano()) })
	for _, row := range missing {
		if key := IntegrationKey(row.ID); !placed[key] {
			out = append(out, Item{Type: TypeTile, Key: key})
		}
	}
	return out
}

// Visible is what a visitor may see of a merged layout: no hidden tile, and no
// group left without a tile to show, so a group's title cannot give away what
// is hidden inside it.
func Visible(items []Item) []Item {
	out := make([]Item, 0, len(items))
	for _, item := range items {
		switch item.Type {
		case TypeTile:
			if !item.Hidden {
				out = append(out, item)
			}
		case TypeGroup:
			item.Tiles = slices.DeleteFunc(slices.Clone(item.Tiles), func(t Item) bool { return t.Hidden })
			if len(item.Tiles) > 0 {
				out = append(out, item)
			}
		default:
			out = append(out, item)
		}
	}
	return out
}

// ProbeTargets lists the distinct URLs the server probes: the ones an admin
// saved on visible custom and Caddy tiles. Nothing else ever reaches a probe.
func ProbeTargets(items []Item) []string {
	seen := map[string]bool{}
	var out []string
	add := func(tile Item) {
		if tile.URL != "" && !tile.Hidden && !seen[tile.URL] {
			seen[tile.URL] = true
			out = append(out, tile.URL)
		}
	}
	for _, item := range items {
		if item.Type == TypeTile {
			add(item)
		}
		for _, tile := range item.Tiles {
			add(tile)
		}
	}
	return out
}

// Suggestion is a Caddy site offered as a tile.
type Suggestion struct {
	Host string
	URL  string
}

// SuggestSite turns a Caddyfile address into a tile, when it names one place a
// person can open. Wildcards, bare ports and catch-alls do not.
func SuggestSite(address string) (Suggestion, bool) {
	text := strings.TrimSpace(address)
	if text == "" || strings.ContainsAny(text, "*{}") || strings.HasPrefix(text, ":") {
		return Suggestion{}, false
	}
	if !strings.Contains(text, "://") {
		text = "https://" + text
	}
	text = strings.TrimSuffix(text, "/")
	u, err := url.Parse(text)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || !hostPattern.MatchString(u.Host) {
		return Suggestion{}, false
	}
	return Suggestion{Host: u.Host, URL: text}, true
}

// modulePrefix is where each system type lives in the app. An empty id part
// means the type shares one page across instances.
var modulePrefix = map[string]string{
	"proxmox":       "/pve/",
	"docker":        "/docker/",
	"homeassistant": "/ha/",
	"minecraft":     "/mc/",
	"amp":           "/amp/",
	"tailscale":     "/ts/",
	"caddy":         "/caddy/",
	"aperture":      "/nvr/",
	"moonraker":     "/moonraker/",
	"mysql":         "/db/",
	"mongodb":       "/db/",
	"truenas":       "/truenas/",
	"patchpilot":    "/patchpilot/",
	"pbs":           "/pbs/",
	"postgresql":    "/postgresql/",
	"unraid":        "/unraid/",
	"forgejo":       "/forgejo/",
	"prometheus":    "/prometheus/",
	"grafana":       "/grafana/",
	"uptimekuma":    "/uptimekuma/",
	"ntfy":          "/ntfy/",
	"pocketid":      "/pocketid/",
	"cloudflared":   "/cloudflared/",
}

// ModulePath is a system's page in the app.
func ModulePath(typ string, id uuid.UUID) string {
	if typ == "pihole" || typ == "adguard" {
		return "/dns"
	}
	if prefix, ok := modulePrefix[typ]; ok {
		return prefix + id.String()
	}
	return "/systems"
}
