package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/integration"
	"github.com/TheOriUHD/homehub/internal/integrations/cloudflared"
	"github.com/TheOriUHD/homehub/internal/integrations/forgejo"
	"github.com/TheOriUHD/homehub/internal/integrations/grafana"
	"github.com/TheOriUHD/homehub/internal/integrations/ntfy"
	"github.com/TheOriUHD/homehub/internal/integrations/pbs"
	"github.com/TheOriUHD/homehub/internal/integrations/pocketid"
	"github.com/TheOriUHD/homehub/internal/integrations/postgresql"
	"github.com/TheOriUHD/homehub/internal/integrations/prometheus"
	"github.com/TheOriUHD/homehub/internal/integrations/unraid"
	"github.com/TheOriUHD/homehub/internal/integrations/uptimekuma"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/store"
)

// The read-only monitoring types share one shape: resolve a live connection,
// take its cached reading, drop what the caller may not see, answer.

// monitorConn resolves an integration id to a live connection of one type,
// enforcing instance visibility.
func monitorConn[C integration.Connection](ctx context.Context, s *Server, id *httpctx.Identity, typeID string, instID uuid.UUID) (C, string, error) {
	var zero C
	row, err := s.store.GetIntegration(ctx, instID)
	if err != nil || row.Type != typeID {
		return zero, "", store.ErrNotFound
	}
	resource := row.Type + "/" + instID.String()
	if !s.visibleUnder(ctx, id, resource) {
		return zero, "", store.ErrNotFound
	}
	conn, err := s.integrations.Connection(instID)
	if err != nil {
		return zero, resource, err
	}
	typed, ok := conn.(C)
	if !ok {
		return zero, resource, store.ErrNotFound
	}
	return typed, resource, nil
}

// monitorReading is the caller's identity, the instance's resource path and
// the connection's latest reading. The reading is shared with every other
// caller, so a filter builds a copy and never edits it in place.
func monitorReading[C integration.Connection, T any](ctx context.Context, s *Server, typeID string, instID uuid.UUID, read func(C, context.Context) (*T, error)) (*httpctx.Identity, string, *T, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, "", nil, ErrUnauthenticated
	}
	conn, resource, err := monitorConn[C](ctx, s, id, typeID, instID)
	if err != nil {
		return id, resource, nil, err
	}
	reading, err := read(conn, ctx)
	return id, resource, reading, err
}

// reshape moves a driver's reading into its generated API type. The drivers
// carry the same JSON names as the schema, and TestReshapeKeepsEveryField holds
// the two together, so a field cannot go missing on the way.
func reshape[T any](from any) (T, error) {
	var out T
	raw, err := json.Marshal(from)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

func keep[T any](rows []T, visible func(T) bool) []T {
	out := make([]T, 0, len(rows))
	for _, row := range rows {
		if visible(row) {
			out = append(out, row)
		}
	}
	return out
}

// viewer answers "may this caller view that resource". Grants are cached, so
// asking per row costs a map lookup and a walk of the caller's grants.
func (s *Server) viewer(ctx context.Context, id *httpctx.Identity) func(string) bool {
	return func(resource string) bool { return s.can(ctx, id, resource, rbac.LevelView) }
}

// The views below cut one reading down to what a caller may see. Someone granted
// a single child sees that child and no neighbours: anything that spans children
// (a task list, rule groups, data sources) needs view on the whole instance.

func pbsView(o *pbs.Overview, resource string, can func(string) bool) pbs.Overview {
	view := *o
	allowed := map[string]bool{}
	view.Datastores = keep(o.Datastores, func(d pbs.Datastore) bool {
		allowed[d.Name] = can(resource + "/datastore/" + d.Name)
		return allowed[d.Name]
	})
	view.Groups = keep(o.Groups, func(g pbs.Group) bool { return allowed[g.Datastore] })
	if !can(resource) {
		view.Tasks, view.FailedTasks = []pbs.Task{}, 0
	}
	return view
}

func postgresqlView(o *postgresql.Overview, resource string, can func(string) bool) postgresql.Overview {
	view := *o
	view.Databases = keep(o.Databases, func(d postgresql.Database) bool { return can(resource + "/database/" + d.Name) })
	return view
}

func unraidView(o *unraid.Overview, resource string, can func(string) bool) unraid.Overview {
	view := *o
	view.Disks = keep(o.Disks, func(d unraid.Disk) bool { return can(resource + "/disk/" + d.Name) })
	view.Shares = keep(o.Shares, func(sh unraid.Share) bool { return can(resource + "/share/" + sh.Name) })
	return view
}

func forgejoView(o *forgejo.Overview, resource string, can func(string) bool) forgejo.Overview {
	view := *o
	view.Mirrors = 0
	view.Repositories = keep(o.Repositories, func(r forgejo.Repo) bool {
		ok := can(resource + "/repo/" + r.Owner + "/" + r.Name)
		if ok && r.Mirror {
			view.Mirrors++
		}
		return ok
	})
	return view
}

func prometheusView(o *prometheus.Overview, resource string, can func(string) bool) prometheus.Overview {
	whole := can(resource)
	view := *o
	view.Targets = keep(o.Targets, func(t prometheus.Target) bool { return can(resource + "/job/" + t.Job) })
	view.Alerts = keep(o.Alerts, func(a prometheus.Alert) bool {
		if a.Job == "" {
			return whole
		}
		return can(resource + "/job/" + a.Job)
	})
	if !whole {
		view.RuleGroups = []prometheus.RuleGroup{}
	}
	return view
}

func grafanaView(o *grafana.Overview, resource string, can func(string) bool) grafana.Overview {
	view := *o
	view.Dashboards = keep(o.Dashboards, func(d grafana.Dashboard) bool { return can(resource + "/dashboard/" + d.UID) })
	if !can(resource) {
		view.DataSources = nil
	}
	return view
}

func uptimekumaView(o *uptimekuma.Overview, resource string, can func(string) bool) uptimekuma.Overview {
	view := *o
	view.Groups = []uptimekuma.Group{}
	for _, g := range o.Groups {
		group := uptimekuma.Group{Name: g.Name, Monitors: keep(g.Monitors, func(m uptimekuma.Monitor) bool {
			return can(fmt.Sprintf("%s/monitor/%d", resource, m.ID))
		})}
		if len(group.Monitors) > 0 {
			view.Groups = append(view.Groups, group)
		}
	}
	return view
}

func monitorMissing(err error) bool {
	return errors.Is(err, store.ErrNotFound)
}

func monitorErr(err error) UpstreamErrorJSONResponse {
	return UpstreamErrorJSONResponse(errBody("upstream", err.Error()))
}

func (s *Server) PbsOverview(ctx context.Context, req PbsOverviewRequestObject) (PbsOverviewResponseObject, error) {
	id, resource, o, err := monitorReading(ctx, s, pbs.TypeID, req.Id, (*pbs.Conn).Overview)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return PbsOverview404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return PbsOverview502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[PbsOverview](pbsView(o, resource, s.viewer(ctx, id)))
	if err != nil {
		return nil, err
	}
	return PbsOverview200JSONResponse(out), nil
}

func (s *Server) PostgresqlOverview(ctx context.Context, req PostgresqlOverviewRequestObject) (PostgresqlOverviewResponseObject, error) {
	id, resource, o, err := monitorReading(ctx, s, postgresql.TypeID, req.Id, (*postgresql.Conn).Overview)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return PostgresqlOverview404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return PostgresqlOverview502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[PostgresqlOverview](postgresqlView(o, resource, s.viewer(ctx, id)))
	if err != nil {
		return nil, err
	}
	return PostgresqlOverview200JSONResponse(out), nil
}

func (s *Server) PostgresqlTables(ctx context.Context, req PostgresqlTablesRequestObject) (PostgresqlTablesResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	conn, resource, err := monitorConn[*postgresql.Conn](ctx, s, id, postgresql.TypeID, req.Id)
	if err != nil {
		if monitorMissing(err) {
			return PostgresqlTables404JSONResponse{notFoundErr("instance")}, nil
		}
		return PostgresqlTables502JSONResponse{monitorErr(err)}, nil
	}
	if !s.can(ctx, id, resource+"/database/"+req.Database, rbac.LevelView) {
		return PostgresqlTables404JSONResponse{notFoundErr("database")}, nil
	}
	// The name goes into a connection string, so it has to be one the server
	// listed, not just one the caller typed.
	o, err := conn.Overview(ctx)
	if err != nil {
		return PostgresqlTables502JSONResponse{monitorErr(err)}, nil
	}
	known := false
	for _, db := range o.Databases {
		known = known || db.Name == req.Database
	}
	if !known {
		return PostgresqlTables404JSONResponse{notFoundErr("database")}, nil
	}
	tables, err := conn.Tables(ctx, req.Database)
	if err != nil {
		return PostgresqlTables502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[[]PostgresqlTable](tables)
	if err != nil {
		return nil, err
	}
	return PostgresqlTables200JSONResponse(out), nil
}

func (s *Server) UnraidOverview(ctx context.Context, req UnraidOverviewRequestObject) (UnraidOverviewResponseObject, error) {
	id, resource, o, err := monitorReading(ctx, s, unraid.TypeID, req.Id, (*unraid.Conn).Overview)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return UnraidOverview404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return UnraidOverview502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[UnraidOverview](unraidView(o, resource, s.viewer(ctx, id)))
	if err != nil {
		return nil, err
	}
	return UnraidOverview200JSONResponse(out), nil
}

func (s *Server) ForgejoOverview(ctx context.Context, req ForgejoOverviewRequestObject) (ForgejoOverviewResponseObject, error) {
	id, resource, o, err := monitorReading(ctx, s, forgejo.TypeID, req.Id, (*forgejo.Conn).Overview)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return ForgejoOverview404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return ForgejoOverview502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[ForgejoOverview](forgejoView(o, resource, s.viewer(ctx, id)))
	if err != nil {
		return nil, err
	}
	return ForgejoOverview200JSONResponse(out), nil
}

func (s *Server) PrometheusOverview(ctx context.Context, req PrometheusOverviewRequestObject) (PrometheusOverviewResponseObject, error) {
	id, resource, o, err := monitorReading(ctx, s, prometheus.TypeID, req.Id, (*prometheus.Conn).Overview)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return PrometheusOverview404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return PrometheusOverview502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[PrometheusOverview](prometheusView(o, resource, s.viewer(ctx, id)))
	if err != nil {
		return nil, err
	}
	return PrometheusOverview200JSONResponse(out), nil
}

func (s *Server) GrafanaOverview(ctx context.Context, req GrafanaOverviewRequestObject) (GrafanaOverviewResponseObject, error) {
	id, resource, o, err := monitorReading(ctx, s, grafana.TypeID, req.Id, (*grafana.Conn).Overview)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return GrafanaOverview404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return GrafanaOverview502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[GrafanaOverview](grafanaView(o, resource, s.viewer(ctx, id)))
	if err != nil {
		return nil, err
	}
	return GrafanaOverview200JSONResponse(out), nil
}

func (s *Server) UptimekumaOverview(ctx context.Context, req UptimekumaOverviewRequestObject) (UptimekumaOverviewResponseObject, error) {
	id, resource, o, err := monitorReading(ctx, s, uptimekuma.TypeID, req.Id, (*uptimekuma.Conn).Overview)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return UptimekumaOverview404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return UptimekumaOverview502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[UptimekumaOverview](uptimekumaView(o, resource, s.viewer(ctx, id)))
	if err != nil {
		return nil, err
	}
	return UptimekumaOverview200JSONResponse(out), nil
}

func (s *Server) NtfyOverview(ctx context.Context, req NtfyOverviewRequestObject) (NtfyOverviewResponseObject, error) {
	_, _, o, err := monitorReading(ctx, s, ntfy.TypeID, req.Id, (*ntfy.Conn).Overview)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return NtfyOverview404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return NtfyOverview502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[NtfyOverview](o)
	if err != nil {
		return nil, err
	}
	return NtfyOverview200JSONResponse(out), nil
}

func (s *Server) PocketidOverview(ctx context.Context, req PocketidOverviewRequestObject) (PocketidOverviewResponseObject, error) {
	_, _, o, err := monitorReading(ctx, s, pocketid.TypeID, req.Id, (*pocketid.Conn).Overview)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return PocketidOverview404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return PocketidOverview502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[PocketidOverview](o)
	if err != nil {
		return nil, err
	}
	return PocketidOverview200JSONResponse(out), nil
}

func (s *Server) CloudflaredOverview(ctx context.Context, req CloudflaredOverviewRequestObject) (CloudflaredOverviewResponseObject, error) {
	_, _, o, err := monitorReading(ctx, s, cloudflared.TypeID, req.Id, (*cloudflared.Conn).Overview)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return CloudflaredOverview404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return CloudflaredOverview502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[CloudflaredOverview](o)
	if err != nil {
		return nil, err
	}
	return CloudflaredOverview200JSONResponse(out), nil
}
