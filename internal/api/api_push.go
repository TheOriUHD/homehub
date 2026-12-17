package api

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/notify"
	"github.com/TheOriUHD/homehub/internal/push"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/store"
)

// SetPush wires the phones as a delivery target of signal notices.
func (s *Server) SetPush(p *push.Service) { s.push = p }

// pushSignalsEvent is the preference key for the alerts the notice policy
// lets through (immediately or as a digest).
const pushSignalsEvent = "signals"

func pushEventTypes() []string {
	return append([]string{pushSignalsEvent, pushAssistantEvent}, notify.EventTypes...)
}

// ---- the app registers its push token ---------------------------------------

func (s *Server) RegisterDevicePush(ctx context.Context, req RegisterDevicePushRequestObject) (RegisterDevicePushResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	cur, err := s.store.GetSession(ctx, id.SessionID)
	if err != nil || !cur.IsDevice() {
		return RegisterDevicePush403JSONResponse{ForbiddenJSONResponse(errBody("not_device_session",
			"only an installed app signed in with a device token can register for push"))}, nil
	}
	token, ok := push.NormalizeToken(req.Body.ApnsToken)
	if !ok {
		return RegisterDevicePush400JSONResponse{BadRequestJSONResponse(errBody("bad_token", "apnsToken must be the device token as hex"))}, nil
	}
	if err := s.store.SetSessionPush(ctx, id.SessionID, token, string(req.Body.Environment)); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return RegisterDevicePush403JSONResponse{ForbiddenJSONResponse(errBody("not_device_session", "this session cannot register for push"))}, nil
		}
		return nil, err
	}
	s.audit.Log(ctx, actorFor(id), "push.register", "", "success",
		map[string]any{"sessionId": id.SessionID, "environment": string(req.Body.Environment)})
	return RegisterDevicePush204Response{}, nil
}

func (s *Server) UnregisterDevicePush(ctx context.Context, _ UnregisterDevicePushRequestObject) (UnregisterDevicePushResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if err := s.store.ClearSessionPush(ctx, id.SessionID); err != nil {
		return nil, err
	}
	return UnregisterDevicePush204Response{}, nil
}

// ---- configuration -------------------------------------------------------------

func (s *Server) pushConfig(ctx context.Context) PushConfig {
	cfg := s.settings.APNs(ctx)
	raw, err := s.vault.Open(ctx, push.VaultScope, push.VaultKey)
	return PushConfig{
		Enabled: cfg.Enabled, KeyId: cfg.KeyID, TeamId: cfg.TeamID, BundleId: cfg.BundleID,
		HasKey:     err == nil && len(raw) > 0,
		Configured: s.push != nil && s.push.Configured(ctx),
	}
}

func (s *Server) GetPushConfig(ctx context.Context, _ GetPushConfigRequestObject) (GetPushConfigResponseObject, error) {
	if httpctx.IdentityFrom(ctx) == nil {
		return nil, ErrUnauthenticated
	}
	return GetPushConfig200JSONResponse(s.pushConfig(ctx)), nil
}

func (s *Server) PutPushConfig(ctx context.Context, req PutPushConfigRequestObject) (PutPushConfigResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "push.configure", ResSettings)
		return PutPushConfig403JSONResponse{forbidden()}, nil
	}
	b := req.Body
	cfg := settings.APNsConfig{
		Enabled:  b.Enabled,
		KeyID:    strings.ToUpper(strings.TrimSpace(b.KeyId)),
		TeamID:   strings.ToUpper(strings.TrimSpace(b.TeamId)),
		BundleID: strings.TrimSpace(b.BundleId),
	}
	if cfg.BundleID == "" {
		cfg.BundleID = settings.DefaultBundleID
	}
	bad := func(code, msg string) (PutPushConfigResponseObject, error) {
		return PutPushConfig400JSONResponse{BadRequestJSONResponse(errBody(code, msg))}, nil
	}
	if cfg.Enabled || cfg.KeyID != "" || cfg.TeamID != "" {
		if err := push.ValidIDs(cfg.KeyID, cfg.TeamID, cfg.BundleID); err != nil {
			return bad("invalid_push", err.Error())
		}
	}
	keyChanged := false
	if b.P8 != nil && strings.TrimSpace(*b.P8) != "" {
		p8 := []byte(strings.TrimSpace(*b.P8) + "\n")
		if _, err := push.ParseKey(p8); err != nil {
			return bad("invalid_key", err.Error())
		}
		if err := s.vault.Seal(ctx, push.VaultScope, push.VaultKey, p8); err != nil {
			return nil, err
		}
		keyChanged = true
	}
	if cfg.Enabled {
		if raw, err := s.vault.Open(ctx, push.VaultScope, push.VaultKey); err != nil || len(raw) == 0 {
			return bad("no_key", "add the .p8 key file before switching push on")
		}
	}
	if err := s.settings.SetAPNs(ctx, cfg); err != nil {
		return nil, err
	}
	s.audit.Log(ctx, actorFor(id), "push.configure", ResSettings, "success", map[string]any{
		"enabled": cfg.Enabled, "keyId": cfg.KeyID, "teamId": cfg.TeamID, "bundleId": cfg.BundleID, "keyChanged": keyChanged,
	})
	return PutPushConfig200JSONResponse(s.pushConfig(ctx)), nil
}

// SendTestPush is the caller's own button: it reaches only their phones.
func (s *Server) SendTestPush(ctx context.Context, _ SendTestPushRequestObject) (SendTestPushResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if s.push == nil {
		return SendTestPush400JSONResponse{BadRequestJSONResponse(errBody("not_configured", "push is not set up on this server"))}, nil
	}
	results, err := s.push.Test(ctx, id.User.ID, push.Message{
		Title: "HomeHub", Body: "Test notification. Push works on this phone.",
		ThreadID: "test", Link: "/account",
	})
	if errors.Is(err, push.ErrNotConfigured) {
		return SendTestPush400JSONResponse{BadRequestJSONResponse(errBody("not_configured", "push is not set up on this server"))}, nil
	}
	if err != nil {
		return SendTestPush400JSONResponse{BadRequestJSONResponse(errBody("push_failed", err.Error()))}, nil
	}
	type row = struct {
		Error     *string   `json:"error,omitempty"`
		Ok        bool      `json:"ok"`
		SessionId uuid.UUID `json:"sessionId"`
	}
	out := SendTestPush200JSONResponse{Results: []row{}}
	for _, r := range results {
		e := row{SessionId: r.SessionID, Ok: r.Err == nil}
		if r.Err != nil {
			msg := r.Err.Error()
			e.Error = &msg
		}
		out.Results = append(out.Results, e)
	}
	s.audit.Log(ctx, actorFor(id), "push.test", "", "success", map[string]any{"phones": len(results)})
	return out, nil
}

// ---- signal notices to phones ---------------------------------------------------

// pushNotice sends a notice the gate and policy let through to the phones of
// every user who can see signals and lets them through to push.
func (s *Server) pushNotice(ctx context.Context, sig store.Signal, event, text string) {
	if s.push == nil || !s.push.Configured(ctx) {
		return
	}
	users, err := s.store.ListUsers(ctx)
	if err != nil {
		return
	}
	title := sig.Title
	if sig.SourceName != "" && event != "digest" && !strings.Contains(strings.ToLower(title), strings.ToLower(sig.SourceName)) {
		title = sig.SourceName + ": " + title
	}
	if event == "recovered" {
		title = "Resolved: " + title
	}
	m := push.Message{
		Title:    title,
		Body:     text,
		ThreadID: "signals:" + threadOf(sig),
		Link:     signalLink(sig, event),
		Urgent:   sig.Severity == "critical" && event != "recovered" && event != "digest",
		Collapse: "signal:" + sig.Key,
	}
	if event == "digest" {
		m.Collapse = ""
	}
	for _, u := range users {
		if u.Status != "active" {
			continue
		}
		if hidden, err := s.store.SignalsHiddenForUser(ctx, u.ID); err != nil || hidden {
			continue
		}
		s.push.ToUser(ctx, u.ID, pushSignalsEvent, m)
	}
}

func threadOf(sig store.Signal) string {
	if sig.SourceType != "" {
		return sig.SourceType
	}
	return "homehub"
}

// signalLink is the web page that shows the signal's source; the app maps it
// to its own screen.
func signalLink(sig store.Signal, event string) string {
	if event == "digest" || sig.SourceID == nil {
		return "/signals"
	}
	id := url.PathEscape(sig.SourceID.String())
	switch sig.SourceType {
	case "aperture":
		return "/nvr/" + id
	case "patchpilot":
		return "/patchpilot/" + id
	case "proxmox":
		return "/pve/" + id
	case "homeassistant":
		return "/ha/" + id
	case "docker":
		return "/docker/" + id
	case "tailscale":
		return "/ts/" + id
	case "truenas":
		return "/truenas"
	case "minecraft":
		return "/mc"
	case "calendar":
		return "/calendar"
	}
	return "/signals"
}
