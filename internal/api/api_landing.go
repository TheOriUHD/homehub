package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/integrations/caddy"
	"github.com/TheOriUHD/homehub/internal/landing"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/store"
)

const (
	// appName is the product's name; nothing in settings changes it.
	appName = "HomeHub"
	// publicLandingTTL bounds how often anonymous traffic can reach the database.
	publicLandingTTL = 10 * time.Second
	// A household behind one address and a page refreshing every 30 seconds
	// come nowhere near this; a script hammering the endpoint does.
	publicLandingPerMinute = 120
	publicLandingBurst     = 40
	// landingStatsFresh is how old a figure may be before a tile drops it.
	landingStatsFresh = 5 * time.Minute
)

func toFloat32(v *float64) *float32 {
	if v == nil {
		return nil
	}
	f := float32(*v)
	return &f
}

// GetPublicLanding answers the landing page for anyone. It never looks at the
// caller's identity, so the answer cannot depend on a session, and it is built
// from an allow-list of fields rather than by filtering a richer value. The
// browser decides what a click does from /auth/me.
func (s *Server) GetPublicLanding(ctx context.Context, _ GetPublicLandingRequestObject) (GetPublicLandingResponseObject, error) {
	if !s.landingLimiter.Allow(ClientIP(httpctx.Request(ctx))) {
		return GetPublicLanding429JSONResponse{TooManyRequestsJSONResponse(errBody("rate_limited", "too many requests, slow down"))}, nil
	}
	out, err := s.publicLanding(ctx)
	if err != nil {
		return nil, err
	}
	httpctx.Writer(ctx).Header().Set("Cache-Control", "private, max-age=10")
	return GetPublicLanding200JSONResponse(*out), nil
}

// publicLanding serves the shared answer, rebuilding it at most once per TTL.
// The lock is held across the rebuild, so a burst costs one query, not many.
func (s *Server) publicLanding(ctx context.Context) (*PublicLanding, error) {
	s.landingMu.Lock()
	defer s.landingMu.Unlock()
	if s.landingCached != nil && time.Since(s.landingCachedAt) < publicLandingTTL {
		return s.landingCached, nil
	}
	items, systems, _, err := s.landingItems(ctx)
	if err != nil {
		return nil, err
	}
	// History is decoration: a failed read must not take the page down.
	uptime := map[string]landing.Uptime{}
	now := time.Now()
	if rows, err := s.store.LandingUptimeSince(ctx, now.Add(-landing.UptimeDays*24*time.Hour)); err != nil {
		s.logger.Warn("landing uptime", "error", err)
	} else {
		uptime = landing.SummarizeUptime(rows, now)
	}
	stats := map[string][]landing.Stat{}
	if rows, err := s.store.LatestSamplesSince(ctx, now.Add(-landingStatsFresh)); err != nil {
		s.logger.Warn("landing stats", "error", err)
	} else {
		stats = landing.SystemStats(rows)
	}
	out := &PublicLanding{AppName: appName, Items: []PublicLandingItem{}, GeneratedAt: now}
	withUptime := func(tile PublicLandingTile) PublicLandingTile {
		if u, ok := uptime[tile.Key]; ok {
			tile.History = &u.Bars
			tile.Uptime24h, tile.Uptime7d = u.Day, u.Week
		}
		if figures := stats[tile.Key]; len(figures) > 0 {
			list := make([]PublicLandingStat, 0, len(figures))
			for _, f := range figures {
				list = append(list, PublicLandingStat{Key: f.Key, Unit: PublicLandingStatUnit(f.Unit), Value: float32(f.Value), Total: toFloat32(f.Total)})
			}
			tile.Stats = &list
		}
		return tile
	}
	for _, item := range landing.Visible(items) {
		entry := PublicLandingItem{Type: PublicLandingItemType(item.Type)}
		if item.Type != landing.TypeTile && item.Title != "" {
			entry.Title = &item.Title
		}
		switch item.Type {
		case landing.TypeTile:
			tile := withUptime(s.resolveTile(item, systems))
			entry.Tile = &tile
		case landing.TypeGroup:
			tiles := make([]PublicLandingTile, 0, len(item.Tiles))
			for _, t := range item.Tiles {
				tiles = append(tiles, withUptime(s.resolveTile(t, systems)))
			}
			entry.Tiles = &tiles
		}
		out.Items = append(out.Items, entry)
	}
	s.landingCached, s.landingCachedAt = out, time.Now()
	return out, nil
}

func (s *Server) dropPublicLanding() {
	s.landingMu.Lock()
	s.landingCached = nil
	s.landingMu.Unlock()
}

// landingItems reads the stored layout and merges it with the current systems.
func (s *Server) landingItems(ctx context.Context) ([]landing.Item, map[string]store.Integration, time.Time, error) {
	row, err := s.store.GetLandingLayout(ctx)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	var stored []landing.Item
	if err := json.Unmarshal(row.Items, &stored); err != nil {
		return nil, nil, time.Time{}, err
	}
	rows, err := s.store.ListIntegrations(ctx)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	systems := make(map[string]store.Integration, len(rows))
	for _, sys := range rows {
		systems[landing.IntegrationKey(sys.ID)] = sys
	}
	return landing.Merge(stored, rows), systems, row.UpdatedAt, nil
}

// resolveTile is the whole of what leaves the server about a tile. A system's
// service URL is only its web_url: an address derived from config is config.
func (s *Server) resolveTile(item landing.Item, systems map[string]store.Integration) PublicLandingTile {
	tile := PublicLandingTile{Key: item.Key, Title: item.Title, Status: LandingStatusUnknown, Detail: PublicLandingTileDetailPending}
	if sys, ok := systems[item.Key]; ok {
		if tile.Title == "" {
			tile.Title = sys.Name
		}
		tile.Icon = landing.SystemIcon(sys.Type)
		if sys.WebURL != nil {
			tile.ServiceUrl = sys.WebURL
		}
		path := landing.ModulePath(sys.Type, sys.ID)
		tile.ModulePath = &path
		tile.Status = LandingStatus(landing.SystemStatus(sys.Enabled, sys.Status))
		tile.Detail = PublicLandingTileDetail(landing.SystemDetail(sys.Enabled, sys.Status))
		if driver, ok := s.integrations.Driver(sys.Type); ok {
			kind := driver.DisplayName()
			tile.Kind = &kind
		}
		return tile
	}
	if tile.Title == "" {
		tile.Title = landing.CaddyHost(item.Key)
	}
	tile.Icon = item.Icon
	if tile.Icon == "" {
		tile.Icon = landing.DefaultIcon
	}
	url := item.URL
	tile.ServiceUrl = &url
	probed := s.landingProbes.Status(url)
	tile.Status = LandingStatus(probed)
	tile.Detail = PublicLandingTileDetail(landing.ProbeDetail(probed))
	return tile
}

func (s *Server) landingForEdit(ctx context.Context) (*LandingLayout, error) {
	items, systems, updatedAt, err := s.landingItems(ctx)
	if err != nil {
		return nil, err
	}
	out := &LandingLayout{Items: make([]LandingItem, 0, len(items)), UpdatedAt: updatedAt}
	for _, item := range items {
		out.Items = append(out.Items, s.toAPILandingItem(item, systems))
	}
	return out, nil
}

func (s *Server) toAPILandingItem(item landing.Item, systems map[string]store.Integration) LandingItem {
	out := LandingItem{Type: LandingItemType(item.Type)}
	text := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	out.Id, out.Key, out.Title, out.Url, out.Icon = text(item.ID), text(item.Key), text(item.Title), text(item.URL), text(item.Icon)
	switch item.Type {
	case landing.TypeTile:
		hidden := item.Hidden
		out.Hidden = &hidden
		// Without the page's own title, so an editor can show what the tile
		// falls back to once a rename is cleared.
		plain := item
		plain.Title = ""
		tile := s.resolveTile(plain, systems)
		out.Display = &tile
	case landing.TypeGroup:
		tiles := make([]LandingItem, 0, len(item.Tiles))
		for _, t := range item.Tiles {
			tiles = append(tiles, s.toAPILandingItem(t, systems))
		}
		out.Tiles = &tiles
	}
	return out
}

func fromAPILandingItem(item LandingItem) landing.Item {
	out := landing.Item{Type: string(item.Type)}
	assign := func(to *string, from *string) {
		if from != nil {
			*to = *from
		}
	}
	assign(&out.ID, item.Id)
	assign(&out.Key, item.Key)
	assign(&out.Title, item.Title)
	assign(&out.URL, item.Url)
	assign(&out.Icon, item.Icon)
	if item.Hidden != nil {
		out.Hidden = *item.Hidden
	}
	if item.Tiles != nil {
		out.Tiles = make([]landing.Item, 0, len(*item.Tiles))
		for _, t := range *item.Tiles {
			out.Tiles = append(out.Tiles, fromAPILandingItem(t))
		}
	}
	return out
}

func (s *Server) GetLandingLayout(ctx context.Context, _ GetLandingLayoutRequestObject) (GetLandingLayoutResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		return GetLandingLayout403JSONResponse{forbidden()}, nil
	}
	out, err := s.landingForEdit(ctx)
	if err != nil {
		return nil, err
	}
	return GetLandingLayout200JSONResponse(*out), nil
}

func (s *Server) UpdateLandingLayout(ctx context.Context, req UpdateLandingLayoutRequestObject) (UpdateLandingLayoutResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "landing.save", ResSettings)
		return UpdateLandingLayout403JSONResponse{forbidden()}, nil
	}
	items := make([]landing.Item, 0, len(req.Body.Items))
	for _, item := range req.Body.Items {
		items = append(items, fromAPILandingItem(item))
	}
	clean, err := landing.Clean(items)
	if err != nil {
		return UpdateLandingLayout400JSONResponse{BadRequestJSONResponse(errBody("invalid_layout", err.Error()))}, nil
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.SaveLandingLayout(ctx, raw, req.Body.UpdatedAt, id.User.ID); err != nil {
		if errors.Is(err, store.ErrLandingConflict) {
			return UpdateLandingLayout409JSONResponse{ConflictJSONResponse(errBody("layout_changed",
				"someone else saved the page while you were editing it"))}, nil
		}
		return nil, err
	}
	s.audit.Log(ctx, actorFor(id), "landing.save", ResSettings, "success", map[string]any{"items": len(clean)})
	s.dropPublicLanding()
	s.landingProbes.Wake()
	out, err := s.landingForEdit(ctx)
	if err != nil {
		return nil, err
	}
	return UpdateLandingLayout200JSONResponse(*out), nil
}

// ListLandingCaddySuggestions offers the sites of connected Caddy systems.
// A Caddy that cannot be read adds nothing: suggestions are a convenience, and
// one unreachable helper must not stop the page from being edited.
func (s *Server) ListLandingCaddySuggestions(ctx context.Context, _ ListLandingCaddySuggestionsRequestObject) (ListLandingCaddySuggestionsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		return ListLandingCaddySuggestions403JSONResponse{forbidden()}, nil
	}
	rows, err := s.store.ListIntegrations(ctx)
	if err != nil {
		return nil, err
	}
	out := []LandingCaddySuggestion{}
	seen := map[string]bool{}
	for _, row := range rows {
		if row.Type != caddy.TypeID || !row.Enabled {
			continue
		}
		conn, _, err := s.caddyConn(ctx, id, row.ID)
		if err != nil {
			continue
		}
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		state, err := conn.Sites(rctx)
		cancel()
		if err != nil {
			s.logger.Warn("landing suggestions: read caddy sites", "integration", row.ID, "error", err)
			continue
		}
		var addresses []string
		for _, entry := range state.Entries {
			addresses = append(append(addresses, entry.Domain), entry.ExtraDomains...)
		}
		for _, raw := range state.RawSites {
			addresses = append(addresses, raw.Addresses...)
		}
		for _, address := range addresses {
			if site, ok := landing.SuggestSite(address); ok && !seen[site.Host] {
				seen[site.Host] = true
				out = append(out, LandingCaddySuggestion{Host: site.Host, Url: site.URL, System: row.Name})
			}
		}
	}
	return ListLandingCaddySuggestions200JSONResponse(out), nil
}

// RunLandingUptime samples every visible tile once a minute, so the page has a
// past to show. Unknown is neither up nor down, and it stops on shutdown.
func (s *Server) RunLandingUptime(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	var pruned time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if err := s.sampleLandingUptime(ctx); err != nil {
			s.logger.Warn("landing uptime sample", "error", err)
		}
		if time.Since(pruned) > time.Hour {
			pruned = time.Now()
			if err := s.store.PruneLandingUptime(ctx, pruned.Add(-(landing.UptimeDays+1)*24*time.Hour)); err != nil {
				s.logger.Warn("landing uptime prune", "error", err)
			}
		}
	}
}

func (s *Server) sampleLandingUptime(ctx context.Context) error {
	items, systems, _, err := s.landingItems(ctx)
	if err != nil {
		return err
	}
	up, down := []string{}, []string{}
	note := func(item landing.Item) {
		switch s.resolveTile(item, systems).Status {
		case LandingStatusUp:
			up = append(up, item.Key)
		case LandingStatusDown:
			down = append(down, item.Key)
		}
	}
	for _, item := range landing.Visible(items) {
		switch item.Type {
		case landing.TypeTile:
			note(item)
		case landing.TypeGroup:
			for _, t := range item.Tiles {
				note(t)
			}
		}
	}
	return s.store.RecordLandingUptime(ctx, up, down)
}

// RunLandingProbes keeps the status of custom and Caddy tiles current until
// ctx ends. Targets come only from the saved layout.
func (s *Server) RunLandingProbes(ctx context.Context) {
	s.landingProbes.Run(ctx, func(ctx context.Context) ([]string, error) {
		row, err := s.store.GetLandingLayout(ctx)
		if err != nil {
			return nil, err
		}
		var items []landing.Item
		if err := json.Unmarshal(row.Items, &items); err != nil {
			return nil, err
		}
		return landing.ProbeTargets(items), nil
	})
}
