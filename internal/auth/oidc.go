package auth

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"

	"github.com/TheOriUHD/homehub/internal/audit"
	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/vault"
)

const (
	// OIDCVaultScope and OIDCSecretName locate the client secret in the vault.
	OIDCVaultScope = "oidc"
	OIDCSecretName = "client_secret"

	// OIDCCallbackPath is appended to the app URL to form the redirect URI.
	OIDCCallbackPath = "/api/auth/oidc/callback"

	// DefaultNext is where a sign-in lands without a usable next value.
	DefaultNext = "/overview"

	// oidcFlowTTL bounds the time spent on the provider's pages.
	oidcFlowTTL = 10 * time.Minute

	oidcHTTPTimeout = 10 * time.Second
	maxNextLength   = 2048
)

// The refusal codes the login and account pages turn into a message.
const (
	OIDCNoAccount          = "no_account"
	OIDCAccountUnavailable = "account_unavailable"
	OIDCIdentityInUse      = "identity_in_use"
	OIDCNotConfigured      = "not_configured"
	OIDCProviderDown       = "provider_unavailable"
	OIDCCancelled          = "cancelled"
	OIDCRateLimited        = "rate_limited"
	OIDCFailed             = "failed"
)

// OIDCRefusal is a sign-in the flow turned down. Code goes back to the browser;
// Reason stays in the audit log, so a probing caller learns nothing about which
// check failed.
type OIDCRefusal struct {
	Code   string
	Reason string
	// Connect and Next tell the handler which page to send the message to.
	Connect bool
	Next    string
}

func (e *OIDCRefusal) Error() string { return "oidc sign-in refused: " + e.Reason }

// pendingOIDC is what a flow must remember between start and callback. It stays
// on the server under the state value: next, the PKCE verifier and the nonce
// never travel through the browser.
type pendingOIDC struct {
	BindingHash []byte
	Verifier    string
	Nonce       string
	Next        string
	Issuer      string
	ClientID    string
	// LinkUser and LinkSession are set for Connect sign-in: the flow belongs to
	// that signed-in session and cannot finish under any other.
	LinkUser    *uuid.UUID
	LinkSession *uuid.UUID
}

func (p *pendingOIDC) connect() bool { return p.LinkUser != nil }

// OIDCBegin describes a flow to start.
type OIDCBegin struct {
	Next string
	IP   string
	// LinkUser and LinkSession start Connect sign-in instead of a login.
	LinkUser    *uuid.UUID
	LinkSession *uuid.UUID
}

// OIDCRedirect is a started flow: where to send the browser, and the value to
// hold in the short-lived cookie that ties the flow to that browser.
type OIDCRedirect struct {
	AuthURL string
	Binding string
}

// OIDCFinish carries the callback request.
type OIDCFinish struct {
	State         string
	Code          string
	ProviderError string
	Binding       string
	IP            string
	UserAgent     string
	// CurrentUser and CurrentSession are the session on the callback request.
	CurrentUser    *uuid.UUID
	CurrentSession *uuid.UUID
}

// OIDCResult is a finished flow. Login is set when a session was issued, and
// Connected when the signed-in user was linked.
type OIDCResult struct {
	Next      string
	Login     *LoginOutcome
	Connected bool
}

// SafeNext returns raw if it is a path on this origin, otherwise DefaultNext.
// It accepts only what a browser cannot read as another site: browsers treat
// a backslash as a slash, skip tabs and newlines, and resolve dot segments
// before they look at the path, so all of those are refused outright, in the
// raw value and once percent-decoded.
func SafeNext(raw string) string {
	if !safeNext(raw) {
		return DefaultNext
	}
	return raw
}

func safeNext(raw string) bool {
	if raw == "" || len(raw) > maxNextLength || !safeNextText(raw) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" {
		return false
	}
	decoded, err := url.PathUnescape(u.EscapedPath())
	return err == nil && safeNextText(decoded)
}

func safeNextText(s string) bool {
	if !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.ContainsRune(s, '\\') {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	path, _, _ := strings.Cut(s, "?")
	path, _, _ = strings.Cut(path, "#")
	for seg := range strings.SplitSeq(path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// OIDCButton reports what the login page needs: the label, and whether sign-in
// can start at all.
func (s *Service) OIDCButton(ctx context.Context) (enabled bool, label string) {
	cfg := s.settings.OIDC(ctx)
	return cfg.Enabled && cfg.IssuerURL != "" && cfg.ClientID != "" && s.settings.AppURL(ctx) != "", cfg.ButtonLabel
}

// oidcConfig loads the provider configuration a flow needs, refusing when
// provider sign-in is off or has no app URL to build the callback from.
func (s *Service) oidcConfig(ctx context.Context) (settings.OIDCConfig, string, bool) {
	enabled, _ := s.OIDCButton(ctx)
	if !enabled {
		return settings.OIDCConfig{}, "", false
	}
	return s.settings.OIDC(ctx), s.settings.AppURL(ctx) + OIDCCallbackPath, true
}

func (s *Service) oidcOAuthConfig(ctx context.Context, cfg settings.OIDCConfig, callback string, provider *oidc.Provider) (*oauth2.Config, error) {
	secret, err := s.vault.Open(ctx, OIDCVaultScope, OIDCSecretName)
	if err != nil && !errors.Is(err, vault.ErrNotFound) {
		return nil, err
	}
	return &oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: string(secret),
		RedirectURL:  callback,
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}, nil
}

func oidcContext(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, &http.Client{Timeout: oidcHTTPTimeout})
}

// BeginOIDC starts a flow: PKCE S256, state and nonce are generated here and
// kept server side, and the returned binding must come back from the same
// browser.
func (s *Service) BeginOIDC(ctx context.Context, in OIDCBegin) (*OIDCRedirect, error) {
	refuse := func(code, reason string) error {
		return &OIDCRefusal{Code: code, Reason: reason, Connect: in.LinkUser != nil, Next: in.Next}
	}
	if !s.ipLimiter.Allow("ip:" + in.IP) {
		return nil, refuse(OIDCRateLimited, "rate_limited")
	}
	cfg, callback, ok := s.oidcConfig(ctx)
	if !ok {
		return nil, refuse(OIDCNotConfigured, "not_configured")
	}
	ctx = oidcContext(ctx)
	provider, err := oidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		s.logger.Warn("oidc discovery failed", "error", err)
		return nil, refuse(OIDCProviderDown, "discovery_failed")
	}
	conf, err := s.oidcOAuthConfig(ctx, cfg, callback, provider)
	if err != nil {
		return nil, err
	}
	state, _, err := NewToken()
	if err != nil {
		return nil, err
	}
	nonce, _, err := NewToken()
	if err != nil {
		return nil, err
	}
	binding, bindingHash, err := NewToken()
	if err != nil {
		return nil, err
	}
	verifier := oauth2.GenerateVerifier()
	s.state.put("oidc:"+state, &pendingOIDC{
		BindingHash: bindingHash,
		Verifier:    verifier,
		Nonce:       nonce,
		Next:        in.Next,
		Issuer:      cfg.IssuerURL,
		ClientID:    cfg.ClientID,
		LinkUser:    in.LinkUser,
		LinkSession: in.LinkSession,
	}, oidcFlowTTL)
	return &OIDCRedirect{
		AuthURL: conf.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce)),
		Binding: binding,
	}, nil
}

// oidcClaims is what a verified ID token says about the person.
type oidcClaims struct {
	Issuer        string
	Subject       string
	Email         string
	EmailVerified bool
}

// FinishOIDC verifies the callback and then signs in or links. A state value is
// good for one attempt, whatever happens to it.
func (s *Service) FinishOIDC(ctx context.Context, in OIDCFinish) (*OIDCResult, error) {
	if !s.ipLimiter.Allow("ip:" + in.IP) {
		return nil, &OIDCRefusal{Code: OIDCRateLimited, Reason: "rate_limited"}
	}
	actor := audit.Actor{Kind: "user", Name: "oidc", IP: in.IP}
	v, ok := s.state.take("oidc:" + in.State)
	if !ok {
		s.auditOIDC(ctx, nil, actor, "bad_state")
		return nil, &OIDCRefusal{Code: OIDCFailed, Reason: "bad_state"}
	}
	p := v.(*pendingOIDC)
	if subtle.ConstantTimeCompare(HashToken(in.Binding), p.BindingHash) != 1 {
		return nil, s.refuseOIDC(ctx, p, actor, OIDCFailed, "bad_binding")
	}
	if in.ProviderError != "" {
		if in.ProviderError == "access_denied" {
			return nil, s.refuseOIDC(ctx, p, actor, OIDCCancelled, "access_denied")
		}
		return nil, s.refuseOIDC(ctx, p, actor, OIDCFailed, "provider_error")
	}
	if in.Code == "" {
		return nil, s.refuseOIDC(ctx, p, actor, OIDCFailed, "no_code")
	}
	cfg, callback, ok := s.oidcConfig(ctx)
	if !ok {
		return nil, s.refuseOIDC(ctx, p, actor, OIDCNotConfigured, "not_configured")
	}
	if cfg.IssuerURL != p.Issuer || cfg.ClientID != p.ClientID {
		return nil, s.refuseOIDC(ctx, p, actor, OIDCFailed, "config_changed")
	}
	claims, code, reason, err := s.verifyOIDC(ctx, cfg, callback, p, in.Code)
	if err != nil {
		return nil, err
	}
	if reason != "" {
		return nil, s.refuseOIDC(ctx, p, actor, code, reason)
	}
	if claims.Email != "" {
		actor.Name = claims.Email
	}
	if p.connect() {
		return s.finishOIDCConnect(ctx, p, claims, in, actor)
	}
	return s.finishOIDCLogin(ctx, p, claims, in, actor)
}

// verifyOIDC redeems the code and checks everything the ID token promises:
// signature, issuer, audience, expiry and nonce. A refusal comes back as a
// code and reason; err is reserved for faults on this side.
func (s *Service) verifyOIDC(ctx context.Context, cfg settings.OIDCConfig, callback string, p *pendingOIDC, code string) (_ *oidcClaims, refusal, reason string, _ error) {
	ctx = oidcContext(ctx)
	provider, err := oidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		s.logger.Warn("oidc discovery failed", "error", err)
		return nil, OIDCProviderDown, "discovery_failed", nil
	}
	conf, err := s.oidcOAuthConfig(ctx, cfg, callback, provider)
	if err != nil {
		return nil, "", "", err
	}
	token, err := conf.Exchange(ctx, code, oauth2.VerifierOption(p.Verifier))
	if err != nil {
		s.logger.Warn("oidc code exchange failed", "error", err)
		return nil, OIDCFailed, "token_exchange", nil
	}
	raw, _ := token.Extra("id_token").(string)
	if raw == "" {
		return nil, OIDCFailed, "no_id_token", nil
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID}).Verify(ctx, raw)
	if err != nil {
		s.logger.Warn("oidc id token rejected", "error", err)
		return nil, OIDCFailed, "id_token_rejected", nil
	}
	if idToken.Issuer != cfg.IssuerURL {
		return nil, OIDCFailed, "wrong_issuer", nil
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(p.Nonce)) != 1 {
		return nil, OIDCFailed, "bad_nonce", nil
	}
	if idToken.Subject == "" {
		return nil, OIDCFailed, "no_subject", nil
	}
	var extra struct {
		Email         string          `json:"email"`
		EmailVerified json.RawMessage `json:"email_verified"`
		AuthorizedFor string          `json:"azp"`
	}
	if err := idToken.Claims(&extra); err != nil {
		s.logger.Warn("oidc claims unreadable", "error", err)
		return nil, OIDCFailed, "bad_claims", nil
	}
	if extra.AuthorizedFor != "" && extra.AuthorizedFor != cfg.ClientID {
		return nil, OIDCFailed, "wrong_azp", nil
	}
	return &oidcClaims{
		Issuer:  idToken.Issuer,
		Subject: idToken.Subject,
		Email:   extra.Email,
		// Exactly the JSON value true. Absent, false and the string "true"
		// all mean the provider did not vouch for this address.
		EmailVerified: bytes.Equal(bytes.TrimSpace(extra.EmailVerified), []byte("true")),
	}, "", "", nil
}

// finishOIDCLogin resolves the identity to an existing user and signs them in.
// There is deliberately no path from here to CreateUser: a provider account
// that matches nobody is refused.
func (s *Service) finishOIDCLogin(ctx context.Context, p *pendingOIDC, claims *oidcClaims, in OIDCFinish, actor audit.Actor) (*OIDCResult, error) {
	user, link, reason, err := s.resolveOIDCUser(ctx, claims)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, s.refuseOIDC(ctx, p, actor, OIDCNoAccount, reason)
	}
	actor.ID, actor.Name = &user.ID, user.Username
	if reason := s.oidcUserBlocked(user, in.IP); reason != "" {
		return nil, s.refuseOIDC(ctx, p, actor, OIDCAccountUnavailable, reason)
	}
	if link {
		owner, err := s.store.LinkUserIdentity(ctx, user.ID, claims.Issuer, claims.Subject)
		if err != nil {
			return nil, err
		}
		if owner.UserID != user.ID {
			return nil, s.refuseOIDC(ctx, p, actor, OIDCIdentityInUse, "lost_link_race")
		}
		s.audit.Log(ctx, actor, "auth.oidc_linked", "", audit.OutcomeSuccess,
			map[string]any{"issuer": claims.Issuer, "via": "verified_email"})
	}
	out, err := s.finishLogin(ctx, user, in.IP, in.UserAgent, "oidc")
	if err != nil {
		return nil, err
	}
	return &OIDCResult{Next: p.Next, Login: out}, nil
}

// resolveOIDCUser finds the user an identity belongs to. It returns link=true
// when the match came from the email address and the identity is new. A nil
// user carries the reason nobody matched.
func (s *Service) resolveOIDCUser(ctx context.Context, claims *oidcClaims) (_ *store.User, link bool, reason string, _ error) {
	known, err := s.store.UserIdentityBySubject(ctx, claims.Issuer, claims.Subject)
	if err == nil {
		user, err := s.store.GetUser(ctx, known.UserID)
		if err != nil {
			return nil, false, "", err
		}
		return user, false, "", nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return nil, false, "", err
	}
	if !claims.EmailVerified {
		return nil, false, "email_not_verified", nil
	}
	if claims.Email == "" {
		return nil, false, "no_email", nil
	}
	users, err := s.store.UsersByEmail(ctx, claims.Email)
	if err != nil {
		return nil, false, "", err
	}
	switch len(users) {
	case 0:
		return nil, false, "no_matching_user", nil
	case 1:
		// "Link once": a user already linked at this issuer has a subject, so
		// a new one with the same address is someone else, for instance a
		// provider that reassigned the email. Connect sign-in is the way to
		// change it, from inside the account.
		linked, err := s.store.ListUserIdentities(ctx, users[0].ID)
		if err != nil {
			return nil, false, "", err
		}
		for _, id := range linked {
			if id.Issuer == claims.Issuer {
				return nil, false, "already_linked", nil
			}
		}
		return &users[0], true, "", nil
	default:
		return nil, false, "ambiguous_email", nil
	}
}

// oidcUserBlocked reports why a user may not sign in, or "". The provider
// vouches for the person, not for their standing here, so the same refusals
// that apply to a password apply to it.
func (s *Service) oidcUserBlocked(user *store.User, ip string) string {
	if user.Status != "active" {
		return "disabled"
	}
	if user.LockedUntil != nil && user.LockedUntil.After(time.Now()) {
		return "locked"
	}
	if until, _ := s.throttle.check(user.Username, ip); !until.IsZero() {
		return "locked"
	}
	return ""
}

// finishOIDCConnect links the provider account to the signed-in user who
// started the flow. An identity that already belongs to someone else stays
// with them.
func (s *Service) finishOIDCConnect(ctx context.Context, p *pendingOIDC, claims *oidcClaims, in OIDCFinish, actor audit.Actor) (*OIDCResult, error) {
	actor.ID = p.LinkUser
	if in.CurrentUser == nil || in.CurrentSession == nil ||
		*in.CurrentUser != *p.LinkUser || *in.CurrentSession != *p.LinkSession {
		return nil, s.refuseOIDC(ctx, p, actor, OIDCFailed, "session_mismatch")
	}
	user, err := s.store.GetUser(ctx, *p.LinkUser)
	if err != nil {
		return nil, s.refuseOIDC(ctx, p, actor, OIDCFailed, "user_gone")
	}
	actor.Name, actor.SessionID = user.Username, p.LinkSession
	if reason := s.oidcUserBlocked(user, in.IP); reason != "" {
		return nil, s.refuseOIDC(ctx, p, actor, OIDCAccountUnavailable, reason)
	}
	owner, err := s.store.LinkUserIdentity(ctx, user.ID, claims.Issuer, claims.Subject)
	if err != nil {
		return nil, err
	}
	if owner.UserID != user.ID {
		return nil, s.refuseOIDC(ctx, p, actor, OIDCIdentityInUse, "identity_in_use")
	}
	s.audit.Log(ctx, actor, "auth.oidc_linked", "", audit.OutcomeSuccess,
		map[string]any{"issuer": claims.Issuer, "via": "connect"})
	return &OIDCResult{Next: p.Next, Connected: true}, nil
}

// DisconnectOIDC removes one of the user's linked identities, refusing if that
// would leave no way to sign in.
func (s *Service) DisconnectOIDC(ctx context.Context, userID, identityID uuid.UUID, actor audit.Actor) error {
	usableIssuer := ""
	if cfg, _, ok := s.oidcConfig(ctx); ok {
		usableIssuer = cfg.IssuerURL
	}
	if err := s.store.DeleteUserIdentity(ctx, userID, identityID, usableIssuer); err != nil {
		if errors.Is(err, store.ErrLastSignIn) {
			s.audit.Log(ctx, actor, "auth.oidc_unlinked", "", audit.OutcomeFailure, map[string]any{"reason": "last_sign_in"})
		}
		return err
	}
	s.audit.Log(ctx, actor, "auth.oidc_unlinked", "", audit.OutcomeSuccess, map[string]any{"identityId": identityID})
	return nil
}

// DiscoverOIDC runs provider discovery for the settings Test button.
func (s *Service) DiscoverOIDC(ctx context.Context, issuer string) (map[string]any, error) {
	ctx = oidcContext(ctx)
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Authorization string   `json:"authorization_endpoint"`
		Token         string   `json:"token_endpoint"`
		JWKS          string   `json:"jwks_uri"`
		PKCE          []string `json:"code_challenge_methods_supported"`
	}
	if err := provider.Claims(&doc); err != nil {
		return nil, fmt.Errorf("read discovery document: %w", err)
	}
	return map[string]any{
		"issuer":                issuer,
		"authorizationEndpoint": doc.Authorization,
		"tokenEndpoint":         doc.Token,
		"jwksUri":               doc.JWKS,
		"pkceMethods":           doc.PKCE,
	}, nil
}

func (s *Service) refuseOIDC(ctx context.Context, p *pendingOIDC, actor audit.Actor, code, reason string) error {
	s.auditOIDC(ctx, p, actor, reason)
	return &OIDCRefusal{Code: code, Reason: reason, Connect: p.connect(), Next: p.Next}
}

func (s *Service) auditOIDC(ctx context.Context, p *pendingOIDC, actor audit.Actor, reason string) {
	action := "auth.login"
	if p != nil && p.connect() {
		action = "auth.oidc_linked"
	}
	s.audit.Log(ctx, actor, action, "", audit.OutcomeFailure, map[string]any{"method": "oidc", "reason": reason})
}
