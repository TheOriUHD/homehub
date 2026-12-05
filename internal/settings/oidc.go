package settings

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

const (
	keyOIDC = "oidc"

	// DefaultOIDCLabel names the sign-in button until an administrator changes it.
	DefaultOIDCLabel = "Pocket ID"

	maxOIDCLabel = 60
)

// OIDCConfig is the sign-in provider configuration. The client secret lives
// in the vault, not here.
type OIDCConfig struct {
	Enabled     bool   `json:"enabled"`
	IssuerURL   string `json:"issuerUrl"`
	ClientID    string `json:"clientId"`
	ButtonLabel string `json:"buttonLabel"`
}

// OIDC returns the provider configuration.
func (s *Service) OIDC(ctx context.Context) OIDCConfig {
	var cfg OIDCConfig
	s.get(ctx, keyOIDC, &cfg)
	if cfg.ButtonLabel == "" {
		cfg.ButtonLabel = DefaultOIDCLabel
	}
	return cfg
}

// SetOIDC validates and stores the provider configuration.
func (s *Service) SetOIDC(ctx context.Context, cfg OIDCConfig) error {
	cfg.IssuerURL = strings.TrimSpace(cfg.IssuerURL)
	cfg.ClientID = strings.TrimSpace(cfg.ClientID)
	cfg.ButtonLabel = strings.TrimSpace(cfg.ButtonLabel)
	if cfg.ButtonLabel == "" {
		cfg.ButtonLabel = DefaultOIDCLabel
	}
	if len([]rune(cfg.ButtonLabel)) > maxOIDCLabel {
		return fmt.Errorf("button label must be at most %d characters", maxOIDCLabel)
	}
	if cfg.IssuerURL != "" {
		if err := ValidateIssuerURL(cfg.IssuerURL); err != nil {
			return err
		}
	}
	if cfg.Enabled && (cfg.IssuerURL == "" || cfg.ClientID == "") {
		return fmt.Errorf("issuer URL and client ID are required to enable sign-in")
	}
	if err := s.store.SetSetting(ctx, keyOIDC, cfg); err != nil {
		return err
	}
	s.invalidate()
	return nil
}

// ValidateIssuerURL checks the shape of an issuer URL. A trailing slash is
// kept: an issuer is compared exactly, and some providers include one.
func ValidateIssuerURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("issuer URL must be an absolute http(s) URL, e.g. https://id.example.com")
	}
	return nil
}
