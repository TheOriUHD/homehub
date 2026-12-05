package api

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/integrations/switchui"
	"github.com/TheOriUHD/homehub/internal/rbac"
)

// Switch writes. Every one needs configure (on the port for port changes),
// a body with confirm: true, passes the driver's own guard, and lands in the
// audit log whatever the outcome. The guard sits in the driver, not here, so
// nothing a browser sends can get round it.

type switchOutKind int

const (
	switchOK switchOutKind = iota
	switchBad
	switchForbidden
	switchMissing
	switchConflict
	switchUpstream
)

type switchOut struct {
	kind    switchOutKind
	pending SwitchPending
	result  SwitchWriteResult
	err     Error
}

// switchWrite runs one write for the handlers below.
func (s *Server) switchWrite(ctx context.Context, instID uuid.UUID, confirm bool, need []string, action string, detail map[string]any,
	run func(conn *switchui.Conn, by string) (any, error)) (switchOut, error) {
	id, sc, err := s.switchScope(ctx, instID)
	if errors.Is(err, ErrUnauthenticated) {
		return switchOut{}, err
	}
	if err != nil {
		return switchOut{kind: switchMissing, err: errBody("not_found", "instance not found")}, nil
	}
	resources := []string{sc.resource}
	if len(need) > 0 {
		resources = need
	}
	for i, r := range resources {
		if r == "" {
			resources[i] = sc.resource
		}
		if !s.can(ctx, id, resources[i], rbac.LevelConfigure) {
			s.audit.Log(ctx, actorFor(id), action, resources[i], "denied", detail)
			return switchOut{kind: switchForbidden, err: errBody("forbidden", "changing this needs the configure permission")}, nil
		}
	}
	if !confirm {
		return switchOut{kind: switchBad, err: errBody("confirm_required", "send confirm: true once the person has seen the exact change")}, nil
	}
	conn, err := s.integrations.Connection(instID)
	if err != nil {
		return switchOut{kind: switchUpstream, err: errBody("upstream", err.Error())}, nil
	}
	sw, ok := conn.(*switchui.Conn)
	if !ok {
		return switchOut{kind: switchMissing, err: errBody("not_found", "instance not found")}, nil
	}
	by := id.User.Username
	res, err := run(sw, by)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	logged := map[string]any{}
	for k, v := range detail {
		logged[k] = v
	}
	if ch, ok := res.(*switchui.Change); ok && ch != nil {
		logged["change"], logged["state"] = ch.What, ch.State
	}
	if err != nil {
		logged["error"] = err.Error()
	}
	s.audit.Log(ctx, actorFor(id), action, resources[0], outcome, logged)

	var guard *switchui.GuardError
	var busy *switchui.BusyError
	var input *switchui.InputError
	var refused *switchui.MCPError
	switch {
	case err == nil:
	case errors.As(err, &input):
		return switchOut{kind: switchBad, err: errBody("bad_input", input.Message)}, nil
	case errors.As(err, &guard):
		return switchOut{kind: switchConflict, err: errBody("switch_guard", guard.Message)}, nil
	case errors.As(err, &busy):
		return switchOut{kind: switchConflict, err: errBody("switch_busy", busy.Message)}, nil
	case errors.Is(err, switchui.ErrReadOnlyKey):
		return switchOut{kind: switchConflict, err: errBody("switch_read_only", err.Error())}, nil
	case errors.As(err, &refused):
		return switchOut{kind: switchConflict, err: errBody("switch_refused", refused.Message)}, nil
	default:
		return switchOut{kind: switchUpstream, err: errBody("upstream", err.Error())}, nil
	}
	out := switchOut{kind: switchOK}
	if _, staged := res.(*switchui.Change); staged {
		p, err := reshape[SwitchPending](sw.Pending())
		if err != nil {
			return switchOut{}, err
		}
		out.pending = p
		return out, nil
	}
	obj, err := reshape[SwitchObject](res)
	if err != nil {
		return switchOut{}, err
	}
	out.result = SwitchWriteResult{Ok: true, Message: "Done.", Result: &obj}
	return out, nil
}

func portResource(instID uuid.UUID, n int) string {
	return switchui.PortResource(switchui.TypeID+"/"+instID.String(), n)
}

// ---- staged ------------------------------------------------------------------

func (s *Server) SwitchSetPortEnabled(ctx context.Context, req SwitchSetPortEnabledRequestObject) (SwitchSetPortEnabledResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchSetPortEnabled400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, []string{portResource(req.Id, req.Port)}, "switch.port.enabled",
		map[string]any{"port": req.Port, "enabled": b.Enabled},
		func(c *switchui.Conn, by string) (any, error) { return c.SetPortEnabled(ctx, by, req.Port, b.Enabled) })
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchSetPortEnabled202JSONResponse(o.pending), nil
	case switchBad:
		return SwitchSetPortEnabled400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchSetPortEnabled403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchSetPortEnabled404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchSetPortEnabled409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchSetPortEnabled502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

func (s *Server) SwitchSetPortVlans(ctx context.Context, req SwitchSetPortVlansRequestObject) (SwitchSetPortVlansResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchSetPortVlans400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	var tagged []int
	if b.Tagged != nil {
		tagged = *b.Tagged
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, []string{portResource(req.Id, req.Port)}, "switch.port.vlans",
		map[string]any{"port": req.Port, "native": b.Native, "tagged": tagged},
		func(c *switchui.Conn, by string) (any, error) {
			return c.SetPortVlans(ctx, by, req.Port, b.Native, tagged)
		})
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchSetPortVlans202JSONResponse(o.pending), nil
	case switchBad:
		return SwitchSetPortVlans400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchSetPortVlans403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchSetPortVlans404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchSetPortVlans409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchSetPortVlans502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

func (s *Server) SwitchSetPortDescription(ctx context.Context, req SwitchSetPortDescriptionRequestObject) (SwitchSetPortDescriptionResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchSetPortDescription400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, []string{portResource(req.Id, req.Port)}, "switch.port.description",
		map[string]any{"port": req.Port, "description": b.Description},
		func(c *switchui.Conn, by string) (any, error) {
			return c.SetPortDescription(ctx, by, req.Port, b.Description)
		})
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchSetPortDescription202JSONResponse(o.pending), nil
	case switchBad:
		return SwitchSetPortDescription400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchSetPortDescription403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchSetPortDescription404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchSetPortDescription409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchSetPortDescription502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

func (s *Server) SwitchSetPortRules(ctx context.Context, req SwitchSetPortRulesRequestObject) (SwitchSetPortRulesResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchSetPortRules400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	need := []string{portResource(req.Id, req.Port)}
	from := 0
	if b.MirrorFrom != nil {
		from = *b.MirrorFrom
		need = append(need, portResource(req.Id, from))
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, need, "switch.port.rules",
		map[string]any{"port": req.Port, "egressKbps": b.EgressKbps, "ingressKbps": b.IngressKbps, "mirrorFrom": b.MirrorFrom},
		func(c *switchui.Conn, by string) (any, error) {
			return c.SetPortRules(ctx, by, req.Port, b.EgressKbps, b.IngressKbps, from)
		})
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchSetPortRules202JSONResponse(o.pending), nil
	case switchBad:
		return SwitchSetPortRules400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchSetPortRules403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchSetPortRules404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchSetPortRules409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchSetPortRules502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

func (s *Server) SwitchPin(ctx context.Context, req SwitchPinRequestObject) (SwitchPinResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchPin400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, []string{portResource(req.Id, b.Port)}, "switch.pin",
		map[string]any{"mac": b.Mac, "port": b.Port, "vlan": b.Vlan},
		func(c *switchui.Conn, by string) (any, error) { return c.Pin(ctx, by, b.Mac, b.Port, b.Vlan) })
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchPin202JSONResponse(o.pending), nil
	case switchBad:
		return SwitchPin400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchPin403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchPin404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchPin409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchPin502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

func (s *Server) SwitchUnpin(ctx context.Context, req SwitchUnpinRequestObject) (SwitchUnpinResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchUnpin400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, nil, "switch.unpin", map[string]any{"mac": b.Mac, "vlan": b.Vlan},
		func(c *switchui.Conn, by string) (any, error) { return c.Unpin(ctx, by, b.Mac, b.Vlan) })
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchUnpin202JSONResponse(o.pending), nil
	case switchBad:
		return SwitchUnpin400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchUnpin403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchUnpin404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchUnpin409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchUnpin502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

func (s *Server) SwitchBlock(ctx context.Context, req SwitchBlockRequestObject) (SwitchBlockResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchBlock400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	note := ""
	if b.Note != nil {
		note = *b.Note
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, nil, "switch.block", map[string]any{"mac": b.Mac, "note": note},
		func(c *switchui.Conn, by string) (any, error) { return c.Block(ctx, by, b.Mac, note) })
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchBlock202JSONResponse(o.pending), nil
	case switchBad:
		return SwitchBlock400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchBlock403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchBlock404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchBlock409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchBlock502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

func (s *Server) SwitchUnblock(ctx context.Context, req SwitchUnblockRequestObject) (SwitchUnblockResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchUnblock400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, nil, "switch.unblock", map[string]any{"mac": b.Mac},
		func(c *switchui.Conn, by string) (any, error) { return c.Unblock(ctx, by, b.Mac) })
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchUnblock202JSONResponse(o.pending), nil
	case switchBad:
		return SwitchUnblock400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchUnblock403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchUnblock404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchUnblock409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchUnblock502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

// ---- immediate -----------------------------------------------------------------

func (s *Server) SwitchSetAlias(ctx context.Context, req SwitchSetAliasRequestObject) (SwitchSetAliasResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchSetAlias400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, nil, "switch.alias", map[string]any{"mac": b.Mac, "name": b.Name},
		func(c *switchui.Conn, _ string) (any, error) { return c.Alias(ctx, b.Mac, b.Name) })
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchSetAlias200JSONResponse(o.result), nil
	case switchBad:
		return SwitchSetAlias400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchSetAlias403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchSetAlias404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchSetAlias409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchSetAlias502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

func (s *Server) SwitchWake(ctx context.Context, req SwitchWakeRequestObject) (SwitchWakeResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchWake400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, nil, "switch.wake", map[string]any{"mac": b.Mac},
		func(c *switchui.Conn, _ string) (any, error) { return c.Wake(ctx, b.Mac) })
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchWake200JSONResponse(o.result), nil
	case switchBad:
		return SwitchWake400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchWake403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchWake404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchWake409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchWake502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

func (s *Server) SwitchLocate(ctx context.Context, req SwitchLocateRequestObject) (SwitchLocateResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchLocate400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, nil, "switch.locate", map[string]any{"seconds": b.Seconds},
		func(c *switchui.Conn, _ string) (any, error) { return c.Locate(ctx, b.Seconds) })
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchLocate200JSONResponse(o.result), nil
	case switchBad:
		return SwitchLocate400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchLocate403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchLocate404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchLocate409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchLocate502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

func (s *Server) SwitchSetFan(ctx context.Context, req SwitchSetFanRequestObject) (SwitchSetFanResponseObject, error) {
	b := req.Body
	if b == nil {
		return SwitchSetFan400JSONResponse{BadRequestJSONResponse(errBody("bad_input", "a body is required"))}, nil
	}
	profile, fixed, pwm := "", 0, 0
	if b.Profile != nil {
		profile = string(*b.Profile)
	}
	if b.Fixed != nil {
		fixed = *b.Fixed
	}
	if b.Pwm != nil {
		pwm = *b.Pwm
	}
	o, err := s.switchWrite(ctx, req.Id, b.Confirm, nil, "switch.fan",
		map[string]any{"mode": b.Mode, "profile": profile, "fixed": fixed, "pwm": pwm},
		func(c *switchui.Conn, _ string) (any, error) { return c.Fan(ctx, string(b.Mode), profile, fixed, pwm) })
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		return SwitchSetFan200JSONResponse(o.result), nil
	case switchBad:
		return SwitchSetFan400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchSetFan403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchSetFan404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchSetFan409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchSetFan502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}

// ---- pending -------------------------------------------------------------------

func (s *Server) SwitchPending(ctx context.Context, req SwitchPendingRequestObject) (SwitchPendingResponseObject, error) {
	conn, sc, err := s.switchConn(ctx, req.Id)
	switch {
	case errors.Is(err, ErrUnauthenticated):
		return nil, err
	case monitorMissing(err):
		return SwitchPending404JSONResponse{notFoundErr("instance")}, nil
	case err != nil:
		return SwitchPending502JSONResponse{monitorErr(err)}, nil
	}
	out, err := reshape[SwitchPending](switchPendingView(conn.Pending(), sc))
	if err != nil {
		return nil, err
	}
	return SwitchPending200JSONResponse(out), nil
}

func (s *Server) SwitchDiscardPending(ctx context.Context, req SwitchDiscardPendingRequestObject) (SwitchDiscardPendingResponseObject, error) {
	confirm := req.Body != nil && req.Body.Confirm
	var pending switchui.Pending
	o, err := s.switchWrite(ctx, req.Id, confirm, nil, "switch.pending.discard", map[string]any{},
		func(c *switchui.Conn, _ string) (any, error) {
			p, err := c.Discard(ctx)
			pending = p
			return map[string]any{}, err
		})
	if err != nil {
		return nil, err
	}
	switch o.kind {
	case switchOK:
		out, err := reshape[SwitchPending](pending)
		if err != nil {
			return nil, err
		}
		return SwitchDiscardPending200JSONResponse(out), nil
	case switchBad:
		return SwitchDiscardPending400JSONResponse{BadRequestJSONResponse(o.err)}, nil
	case switchForbidden:
		return SwitchDiscardPending403JSONResponse{ForbiddenJSONResponse(o.err)}, nil
	case switchMissing:
		return SwitchDiscardPending404JSONResponse{NotFoundJSONResponse(o.err)}, nil
	case switchConflict:
		return SwitchDiscardPending409JSONResponse{ConflictJSONResponse(o.err)}, nil
	}
	return SwitchDiscardPending502JSONResponse{UpstreamErrorJSONResponse(o.err)}, nil
}
