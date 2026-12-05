package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/TheOriUHD/homehub/internal/auth"
	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/store"
)

// oidcFlowCookie ties a provider sign-in to the browser that started it. It
// is scoped to the OIDC endpoints and SameSite=Lax, which is what lets it (and
// the session cookie) survive the provider's top-level redirect back here.
const (
	oidcFlowCookie     = "homehub_oidc"
	oidcFlowCookiePath = "/api/auth/oidc"
	oidcFlowCookieAge  = 600 // seconds, matching the server-side flow lifetime
)

func setOIDCFlowCookie(ctx context.Context, value string) {
	r := httpctx.Request(ctx)
	http.SetCookie(httpctx.Writer(ctx), &http.Cookie{
		Name:     oidcFlowCookie,
		Value:    value,
		Path:     oidcFlowCookiePath,
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteLaxMode,
		MaxAge:   oidcFlowCookieAge,
	})
}

func clearOIDCFlowCookie(ctx context.Context) {
	http.SetCookie(httpctx.Writer(ctx), &http.Cookie{
		Name:     oidcFlowCookie,
		Path:     oidcFlowCookiePath,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// oidcPage is a same-origin destination carrying a refusal code or outcome.
func oidcPage(path string, query url.Values) string {
	if len(query) == 0 {
		return path
	}
	return path + "?" + query.Encode()
}

// oidcRefusalPage picks the page that shows a refusal. A signed-in browser
// goes to the account page, because the login page would bounce it onwards
// and lose the message.
func oidcRefusalPage(ref *auth.OIDCRefusal, signedIn bool) string {
	query := url.Values{"oidcError": {ref.Code}}
	if ref.Connect || signedIn {
		return oidcPage("/account", query)
	}
	if ref.Next != "" && ref.Next != auth.DefaultNext {
		query.Set("next", ref.Next)
	}
	return oidcPage("/login", query)
}

func oidcNoStore(ctx context.Context) {
	httpctx.Writer(ctx).Header().Set("Cache-Control", "no-store")
}

func (s *Server) GetOidcLoginConfig(ctx context.Context, _ GetOidcLoginConfigRequestObject) (GetOidcLoginConfigResponseObject, error) {
	enabled, label := s.auth.OIDCButton(ctx)
	out := OidcLoginConfig{Enabled: enabled, Label: label}
	if enabled {
		out.StartUrl = s.settings.AppURL(ctx) + "/api/auth/oidc/start"
	}
	return GetOidcLoginConfig200JSONResponse(out), nil
}

func (s *Server) OidcStart(ctx context.Context, req OidcStartRequestObject) (OidcStartResponseObject, error) {
	oidcNoStore(ctx)
	redirect := func(to string) (OidcStartResponseObject, error) {
		return OidcStart302Response{Headers: OidcStart302ResponseHeaders{Location: &to}}, nil
	}
	next := auth.DefaultNext
	if req.Params.Next != nil {
		next = auth.SafeNext(*req.Params.Next)
	}
	if httpctx.IdentityFrom(ctx) != nil {
		return redirect(next)
	}
	flow, err := s.auth.BeginOIDC(ctx, auth.OIDCBegin{Next: next, IP: ClientIP(httpctx.Request(ctx))})
	if err != nil {
		var refusal *auth.OIDCRefusal
		if !errors.As(err, &refusal) {
			s.logger.Error("oidc start failed", "error", err)
			refusal = &auth.OIDCRefusal{Code: auth.OIDCFailed, Next: next}
		}
		return redirect(oidcRefusalPage(refusal, false))
	}
	setOIDCFlowCookie(ctx, flow.Binding)
	return redirect(flow.AuthURL)
}

func (s *Server) OidcCallback(ctx context.Context, req OidcCallbackRequestObject) (OidcCallbackResponseObject, error) {
	oidcNoStore(ctx)
	redirect := func(to string) (OidcCallbackResponseObject, error) {
		return OidcCallback302Response{Headers: OidcCallback302ResponseHeaders{Location: &to}}, nil
	}
	r := httpctx.Request(ctx)
	in := auth.OIDCFinish{IP: ClientIP(r), UserAgent: r.UserAgent()}
	if req.Params.State != nil {
		in.State = *req.Params.State
	}
	if req.Params.Code != nil {
		in.Code = *req.Params.Code
	}
	if req.Params.Error != nil {
		in.ProviderError = *req.Params.Error
	}
	if c, err := r.Cookie(oidcFlowCookie); err == nil {
		in.Binding = c.Value
	}
	id := httpctx.IdentityFrom(ctx)
	if id != nil {
		in.CurrentUser, in.CurrentSession = &id.User.ID, &id.SessionID
	}
	clearOIDCFlowCookie(ctx)

	result, err := s.auth.FinishOIDC(ctx, in)
	if err != nil {
		var refusal *auth.OIDCRefusal
		if !errors.As(err, &refusal) {
			s.logger.Error("oidc callback failed", "error", err)
			refusal = &auth.OIDCRefusal{Code: auth.OIDCFailed}
		}
		return redirect(oidcRefusalPage(refusal, id != nil))
	}
	if result.Connected {
		return redirect(oidcPage("/account", url.Values{"oidcConnected": {"1"}}))
	}
	setSessionCookie(ctx, result.Login.SessionToken, result.Login.Session.ExpiresAt)
	return redirect(result.Next)
}

func (s *Server) OidcConnect(ctx context.Context, _ OidcConnectRequestObject) (OidcConnectResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return OidcConnect401JSONResponse{unauthorized()}, nil
	}
	r := httpctx.Request(ctx)
	// The provider returns to the app URL. Started from any other address the
	// flow cookie and the session would be on the wrong host, and the callback
	// could only fail. Origin is what the browser actually sees, so a proxy
	// that rewrites Host does not trip this.
	if origin := r.Header.Get("Origin"); origin != "" {
		if o, err := url.Parse(origin); err == nil {
			if app, err := url.Parse(s.settings.AppURL(ctx)); err == nil && app.Host != "" && !strings.EqualFold(o.Host, app.Host) {
				return OidcConnect409JSONResponse{ConflictJSONResponse(errBody("wrong_address",
					"open HomeHub at "+s.settings.AppURL(ctx)+" to connect sign-in"))}, nil
			}
		}
	}
	flow, err := s.auth.BeginOIDC(ctx, auth.OIDCBegin{
		Next: "/account", IP: ClientIP(r), LinkUser: &id.User.ID, LinkSession: &id.SessionID,
	})
	if err != nil {
		var refusal *auth.OIDCRefusal
		if errors.As(err, &refusal) {
			if refusal.Code == auth.OIDCRateLimited {
				return OidcConnect429JSONResponse{TooManyRequestsJSONResponse(errBody("rate_limited", auth.ErrRateLimited.Error()))}, nil
			}
			return OidcConnect409JSONResponse{ConflictJSONResponse(errBody(refusal.Code, "sign-in with a provider is not available right now"))}, nil
		}
		return nil, err
	}
	setOIDCFlowCookie(ctx, flow.Binding)
	return OidcConnect200JSONResponse{AuthUrl: flow.AuthURL}, nil
}

func (s *Server) ListIdentities(ctx context.Context, _ ListIdentitiesRequestObject) (ListIdentitiesResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	rows, err := s.store.ListUserIdentities(ctx, id.User.ID)
	if err != nil {
		return nil, err
	}
	out := make([]UserIdentity, 0, len(rows))
	for _, row := range rows {
		out = append(out, UserIdentity{Id: row.ID, Issuer: row.Issuer, CreatedAt: row.CreatedAt})
	}
	return ListIdentities200JSONResponse(out), nil
}

func (s *Server) DeleteIdentity(ctx context.Context, req DeleteIdentityRequestObject) (DeleteIdentityResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	err := s.auth.DisconnectOIDC(ctx, id.User.ID, req.Id, actorFor(id))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return DeleteIdentity404JSONResponse{notFoundErr("identity")}, nil
	case errors.Is(err, store.ErrLastSignIn):
		return DeleteIdentity409JSONResponse{ConflictJSONResponse(errBody("last_sign_in", err.Error()))}, nil
	case err != nil:
		return nil, err
	}
	return DeleteIdentity204Response{}, nil
}

func (s *Server) oidcSettings(ctx context.Context) OidcSettings {
	cfg := s.settings.OIDC(ctx)
	_, err := s.vault.Open(ctx, auth.OIDCVaultScope, auth.OIDCSecretName)
	out := OidcSettings{
		Enabled:         cfg.Enabled,
		IssuerUrl:       cfg.IssuerURL,
		ClientId:        cfg.ClientID,
		ButtonLabel:     cfg.ButtonLabel,
		HasClientSecret: err == nil,
	}
	if base := s.settings.AppURL(ctx); base != "" {
		out.CallbackUrl = base + auth.OIDCCallbackPath
	}
	return out
}

func (s *Server) GetOidcSettings(ctx context.Context, _ GetOidcSettingsRequestObject) (GetOidcSettingsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		return GetOidcSettings403JSONResponse{forbidden()}, nil
	}
	return GetOidcSettings200JSONResponse(s.oidcSettings(ctx)), nil
}

func (s *Server) PutOidcSettings(ctx context.Context, req PutOidcSettingsRequestObject) (PutOidcSettingsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "settings.oidc_update", ResSettings)
		return PutOidcSettings403JSONResponse{forbidden()}, nil
	}
	cfg := settings.OIDCConfig{
		Enabled:     req.Body.Enabled,
		IssuerURL:   req.Body.IssuerUrl,
		ClientID:    req.Body.ClientId,
		ButtonLabel: req.Body.ButtonLabel,
	}
	if err := s.settings.SetOIDC(ctx, cfg); err != nil {
		return PutOidcSettings400JSONResponse{BadRequestJSONResponse(errBody("invalid_oidc_settings", err.Error()))}, nil
	}
	secretChanged := false
	if req.Body.ClientSecret != nil && *req.Body.ClientSecret != "" {
		if err := s.vault.Seal(ctx, auth.OIDCVaultScope, auth.OIDCSecretName, []byte(*req.Body.ClientSecret)); err != nil {
			return nil, err
		}
		secretChanged = true
	}
	saved := s.oidcSettings(ctx)
	s.audit.Log(ctx, actorFor(id), "settings.oidc_update", ResSettings, "success", map[string]any{
		"enabled": saved.Enabled, "issuerUrl": saved.IssuerUrl, "clientId": saved.ClientId, "secretChanged": secretChanged,
	})
	return PutOidcSettings200JSONResponse(saved), nil
}

func (s *Server) TestOidcSettings(ctx context.Context, req TestOidcSettingsRequestObject) (TestOidcSettingsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "settings.oidc_test", ResSettings)
		return TestOidcSettings403JSONResponse{forbidden()}, nil
	}
	issuer := strings.TrimSpace(req.Body.IssuerUrl)
	if err := settings.ValidateIssuerURL(issuer); err != nil {
		return TestOidcSettings200JSONResponse(TestConnectionResult{Ok: false, Message: err.Error()}), nil
	}
	detail, err := s.auth.DiscoverOIDC(ctx, issuer)
	if err != nil {
		return TestOidcSettings200JSONResponse(TestConnectionResult{Ok: false, Message: err.Error()}), nil
	}
	return TestOidcSettings200JSONResponse(TestConnectionResult{Ok: true, Message: "provider discovery succeeded", Detail: &detail}), nil
}
