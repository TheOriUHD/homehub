package homeassistant

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"sync"
	"time"
)

// The entities a person actually looks at: the ones referenced by Home
// Assistant's own dashboards. A typical install has thousands of entities,
// most of them per-device diagnostics nobody ever opens; the dashboards are
// where the owner already chose the ones that matter.

type dashboardRow struct {
	URLPath *string `json:"url_path"`
	Title   string  `json:"title"`
	Mode    string  `json:"mode"`
}

var entityIDPattern = regexp.MustCompile(`^[a-z_]+\.[a-z0-9_]+$`)

type dashboardCache struct {
	mu   sync.Mutex
	at   time.Time
	used map[string][]string
}

const dashboardTTL = 5 * time.Minute

// DashboardEntities maps each entity referenced on a Home Assistant dashboard
// to the titles of the dashboards it appears on. Dashboards in auto-generated
// mode have no stored config and contribute nothing. Cached for five minutes.
func (c *Conn) DashboardEntities(ctx context.Context) (map[string][]string, error) {
	c.dash.mu.Lock()
	defer c.dash.mu.Unlock()
	if c.dash.used != nil && time.Since(c.dash.at) < dashboardTTL {
		return c.dash.used, nil
	}

	var boards []dashboardRow
	if err := c.sock.callInto(ctx, map[string]any{"type": "lovelace/dashboards/list"}, &boards); err != nil {
		return nil, err
	}
	// The default dashboard is not in the list; it has no url_path.
	all := append([]dashboardRow{{Title: "Overview"}}, boards...)

	c.mu.RLock()
	known := make(map[string]bool, len(c.states))
	for id := range c.states {
		known[id] = true
	}
	c.mu.RUnlock()

	used := map[string][]string{}
	for _, b := range all {
		msg := map[string]any{"type": "lovelace/config"}
		if b.URLPath != nil {
			msg["url_path"] = *b.URLPath
		}
		raw, err := c.sock.call(ctx, msg)
		if err != nil {
			// config_not_found: an auto-generated dashboard. Skip it.
			continue
		}
		var cfg any
		if json.Unmarshal(raw, &cfg) != nil {
			continue
		}
		seen := map[string]bool{}
		walkEntityIDs(cfg, func(id string) {
			if known[id] && !seen[id] {
				seen[id] = true
				used[id] = append(used[id], b.Title)
			}
		})
	}
	for id, titles := range used {
		sort.Strings(titles)
		out := titles[:0]
		for i, t := range titles {
			if i == 0 || t != titles[i-1] {
				out = append(out, t)
			}
		}
		used[id] = out
	}
	c.dash.used = used
	c.dash.at = time.Now()
	return used, nil
}

// walkEntityIDs calls fn for every string in a dashboard config that looks like
// an entity id. Cards name entities under many keys (entity, entities,
// camera_image, tap_action targets, templates' variables…), so matching the
// value is sturdier than knowing every card's schema; ids that do not exist
// are dropped by the caller.
func walkEntityIDs(v any, fn func(string)) {
	switch x := v.(type) {
	case string:
		if entityIDPattern.MatchString(x) {
			fn(x)
		}
	case []any:
		for _, e := range x {
			walkEntityIDs(e, fn)
		}
	case map[string]any:
		for _, e := range x {
			walkEntityIDs(e, fn)
		}
	}
}
