package api

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/integrations/patchpilot"
	"github.com/TheOriUHD/homehub/internal/integrations/proxmox"
	"github.com/TheOriUHD/homehub/internal/nettools"
	"github.com/TheOriUHD/homehub/internal/pve"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/store"
)

// validHealthURL accepts empty (no check) or a full http(s) address. Anything
// else would only surface as a failed health check on the night it runs.
func validHealthURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// ---- guest picker -----------------------------------------------------------

type ppGuestRow struct {
	out    PatchpilotPveGuest
	client *pve.Client
	addrs  []string
}

func (s *Server) PatchpilotPveGuests(ctx context.Context, req PatchpilotPveGuestsRequestObject) (PatchpilotPveGuestsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	host, _, err := s.ppHost(ctx, id, req.Id, uuid.UUID(req.HostId))
	if err != nil {
		return PatchpilotPveGuests404JSONResponse{notFoundErr("host")}, nil
	}
	insts, err := s.store.ListIntegrations(ctx)
	if err != nil {
		return nil, err
	}
	// A cluster that is down drops out of the list; the rest are still useful.
	rows := []*ppGuestRow{}
	for _, inst := range insts {
		if inst.Type != proxmox.TypeID || !inst.Enabled {
			continue
		}
		conn, _, resource, cerr := s.pveConn(ctx, id, inst.ID)
		if cerr != nil {
			continue
		}
		resources, rerr := conn.Client.ClusterResources(ctx)
		if rerr != nil {
			continue
		}
		for _, r := range resources {
			if (r.Type != pve.KindQEMU && r.Type != pve.KindLXC) || bool(r.Template) {
				continue
			}
			if !s.visibleUnder(ctx, id, guestResource(resource, int(r.VMID))) {
				continue
			}
			rows = append(rows, &ppGuestRow{client: conn.Client, out: PatchpilotPveGuest{
				IntegrationId:   inst.ID,
				IntegrationName: inst.Name,
				Kind:            PatchpilotPveGuestKind(r.Type),
				Vmid:            int(r.VMID),
				Name:            r.Name,
				Node:            r.Node,
				Status:          r.Status,
			}})
		}
	}
	gatherGuestAddrs(ctx, rows)
	suggestGuests(rows, host.Name, host.Hostname, hostAddresses(ctx, host.Hostname))

	out := make([]PatchpilotPveGuest, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.out)
	}
	slices.SortStableFunc(out, func(a, b PatchpilotPveGuest) int {
		if a.Suggested != b.Suggested {
			if a.Suggested {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return PatchpilotPveGuests200JSONResponse(out), nil
}

// hostAddresses is what a host's dial address stands for: itself when it is an
// IP, else whatever it resolves to.
func hostAddresses(ctx context.Context, hostname string) []string {
	if ip := net.ParseIP(hostname); ip != nil {
		return []string{ip.String()}
	}
	lctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if ip := nettools.ResolveHost(lctx, hostname); ip != "" {
		return []string{ip}
	}
	return nil
}

// gatherGuestAddrs fetches running guests' addresses for the IP match. One
// call per guest, so it is capped, and a guest that does not answer in time
// just cannot match by address.
func gatherGuestAddrs(ctx context.Context, rows []*ppGuestRow) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, row := range rows {
		if row.out.Status != "running" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			row.addrs = guestAddrs(ctx, row.client, row.out.Node, string(row.out.Kind), row.out.Vmid)
		}()
	}
	wg.Wait()
}

func guestAddrs(ctx context.Context, c *pve.Client, node, kind string, vmid int) []string {
	var addrs []string
	if kind == pve.KindQEMU {
		ifaces, err := c.AgentNetworkInterfaces(ctx, node, vmid)
		if err != nil {
			return nil
		}
		for _, iface := range ifaces {
			for _, a := range iface.IPAddresses {
				addrs = append(addrs, a.Address)
			}
		}
		return addrs
	}
	ifaces, err := c.ContainerInterfaces(ctx, node, vmid)
	if err == nil {
		for _, iface := range ifaces {
			addrs = append(addrs, bareIP(iface.Inet), bareIP(iface.Inet6))
		}
	}
	if cfg, err := c.GuestConfig(ctx, node, kind, vmid); err == nil {
		addrs = append(addrs, configAddrs(cfg)...)
	}
	return addrs
}

// configAddrs reads the static addresses out of a container's netN entries,
// like "name=eth0,bridge=vmbr0,ip=192.168.1.5/24".
func configAddrs(cfg map[string]any) []string {
	var addrs []string
	for key, v := range cfg {
		line, ok := v.(string)
		if !ok || !strings.HasPrefix(key, "net") {
			continue
		}
		for _, part := range strings.Split(line, ",") {
			if k, val, ok := strings.Cut(part, "="); ok && (k == "ip" || k == "ip6") {
				addrs = append(addrs, bareIP(val))
			}
		}
	}
	return addrs
}

func bareIP(s string) string {
	ip, _, _ := strings.Cut(s, "/")
	return ip
}

// suggestGuests marks the likely guest. An address match is proof and wins; a
// name match is only a guess, used when no address matched at all.
func suggestGuests(rows []*ppGuestRow, hostName, hostname string, hostAddrs []string) {
	found := false
	for _, r := range rows {
		for _, a := range r.addrs {
			if a != "" && slices.Contains(hostAddrs, a) {
				r.out.Suggested, found = true, true
			}
		}
	}
	if found {
		return
	}
	short := func(s string) string {
		first, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(s)), ".")
		return first
	}
	for _, r := range rows {
		n := short(r.out.Name)
		// An IP's first label is a number, which no guest name should meet.
		if n != "" && (n == short(hostName) || (net.ParseIP(hostname) == nil && n == short(hostname))) {
			r.out.Suggested = true
		}
	}
}

// PatchpilotLinkPveGuest sets or clears the link. It asks for control on the
// guest because the link is a standing permission: from here on PatchPilot
// snapshots that guest, and anyone with configure on the host can roll it back.
// Without this, configure on any host would reach any guest in the cluster.
func (s *Server) PatchpilotLinkPveGuest(ctx context.Context, req PatchpilotLinkPveGuestRequestObject) (PatchpilotLinkPveGuestResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	host, resource, err := s.ppHost(ctx, id, req.Id, uuid.UUID(req.HostId))
	if err != nil {
		return PatchpilotLinkPveGuest404JSONResponse{notFoundErr("host")}, nil
	}
	if !s.can(ctx, id, resource, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "patchpilot.host.link", resource)
		return PatchpilotLinkPveGuest403JSONResponse{forbidden()}, nil
	}
	b := req.Body
	if b.IntegrationId == nil && b.Kind == nil && b.Vmid == nil {
		updated, err := s.store.SetPatchpilotHostGuest(ctx, host.ID, nil, nil, nil)
		if err != nil {
			return nil, err
		}
		s.audit.Log(ctx, actorFor(id), "patchpilot.host.link", resource, "success", map[string]any{"host": host.Name, "guest": nil})
		return PatchpilotLinkPveGuest200JSONResponse(s.apiHost(ctx, updated)), nil
	}
	if b.IntegrationId == nil || b.Kind == nil || b.Vmid == nil {
		return PatchpilotLinkPveGuest400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "pick a Proxmox guest, or clear the link"))}, nil
	}
	integrationID := uuid.UUID(*b.IntegrationId)
	conn, _, pveRes, err := s.pveConn(ctx, id, integrationID)
	if errors.Is(err, store.ErrNotFound) {
		return PatchpilotLinkPveGuest400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "that Proxmox system does not exist"))}, nil
	}
	guestRes := guestResource(pveRes, *b.Vmid)
	if !s.can(ctx, id, guestRes, rbac.LevelControl) {
		s.deniedAudit(ctx, id, "patchpilot.host.link", guestRes)
		return PatchpilotLinkPveGuest403JSONResponse{forbidden()}, nil
	}
	if err != nil {
		return PatchpilotLinkPveGuest400JSONResponse{BadRequestJSONResponse(errBody("unreachable", err.Error()))}, nil
	}
	rows, err := conn.Client.ClusterResources(ctx)
	if err != nil {
		return PatchpilotLinkPveGuest400JSONResponse{BadRequestJSONResponse(upstreamErr(err))}, nil
	}
	kind := string(*b.Kind)
	exists := slices.ContainsFunc(rows, func(r pve.Resource) bool {
		return r.Type == kind && int(r.VMID) == *b.Vmid && !bool(r.Template)
	})
	if !exists {
		return PatchpilotLinkPveGuest400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "that guest is not in this Proxmox cluster"))}, nil
	}
	updated, err := s.store.SetPatchpilotHostGuest(ctx, host.ID, &integrationID, &kind, b.Vmid)
	if err != nil {
		return nil, err
	}
	s.audit.Log(ctx, actorFor(id), "patchpilot.host.link", resource, "success", map[string]any{"host": host.Name, "guest": guestRes})
	return PatchpilotLinkPveGuest200JSONResponse(s.apiHost(ctx, updated)), nil
}

// ---- rollback and keep ------------------------------------------------------

// ppHostRun resolves a host's slice of a run within a fleet.
func (s *Server) ppHostRun(ctx context.Context, fleetID, runID, hostID uuid.UUID) (*store.PatchpilotHostRun, error) {
	run, err := s.store.GetPatchpilotRun(ctx, runID)
	if err != nil || run.IntegrationID != fleetID {
		return nil, store.ErrNotFound
	}
	return s.store.GetPatchpilotHostRun(ctx, runID, hostID)
}

func (s *Server) PatchpilotRollbackHost(ctx context.Context, req PatchpilotRollbackHostRequestObject) (PatchpilotRollbackHostResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	host, resource, err := s.ppHost(ctx, id, req.Id, uuid.UUID(req.HostId))
	if err != nil {
		return PatchpilotRollbackHost404JSONResponse{notFoundErr("host")}, nil
	}
	if !s.can(ctx, id, resource, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "patchpilot.host.rollback", resource)
		return PatchpilotRollbackHost403JSONResponse{forbidden()}, nil
	}
	hr, err := s.ppHostRun(ctx, host.IntegrationID, uuid.UUID(req.RunId), host.ID)
	if err != nil {
		return PatchpilotRollbackHost404JSONResponse{notFoundErr("run")}, nil
	}
	actor := actorFor(id)
	err = s.patchpilot.StartRollback(ctx, hr, host, id.User.ID, func(res patchpilot.RollbackResult) {
		outcome := "error"
		if res.OK {
			outcome = "success"
		}
		// The request's context is long gone by the time this lands.
		s.audit.Log(context.Background(), actor, "patchpilot.host.rollback", resource, outcome, map[string]any{
			"host": host.Name, "run": hr.RunID, "snapshotAt": hr.SnapshotAt, "detail": res.Detail,
		})
	})
	if err != nil {
		if errors.As(err, &patchpilot.ErrRollbackRefused{}) {
			return PatchpilotRollbackHost409JSONResponse{ConflictJSONResponse(errBody("rollback_refused", err.Error()))}, nil
		}
		return nil, err
	}
	s.audit.Log(ctx, actor, "patchpilot.host.rollback.start", resource, "success", map[string]any{
		"host": host.Name, "run": hr.RunID, "snapshotAt": hr.SnapshotAt,
	})
	return PatchpilotRollbackHost202Response{}, nil
}

func (s *Server) PatchpilotKeepHost(ctx context.Context, req PatchpilotKeepHostRequestObject) (PatchpilotKeepHostResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	host, resource, err := s.ppHost(ctx, id, req.Id, uuid.UUID(req.HostId))
	if err != nil {
		return PatchpilotKeepHost404JSONResponse{notFoundErr("host")}, nil
	}
	if !s.can(ctx, id, resource, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "patchpilot.host.keep", resource)
		return PatchpilotKeepHost403JSONResponse{forbidden()}, nil
	}
	hr, err := s.ppHostRun(ctx, host.IntegrationID, uuid.UUID(req.RunId), host.ID)
	if err != nil {
		return PatchpilotKeepHost404JSONResponse{notFoundErr("run")}, nil
	}
	resolved, err := s.store.ResolvePatchpilotHostRun(ctx, hr.ID, id.User.ID)
	if errors.Is(err, store.ErrNotFound) {
		return PatchpilotKeepHost409JSONResponse{ConflictJSONResponse(errBody("not_decidable", "this host has no failure to resolve, or is rolling back"))}, nil
	}
	if err != nil {
		return nil, err
	}
	s.audit.Log(ctx, actorFor(id), "patchpilot.host.keep", resource, "success", map[string]any{"host": host.Name, "run": hr.RunID})
	return PatchpilotKeepHost200JSONResponse(toAPIPatchpilotHostRun(resolved)), nil
}
