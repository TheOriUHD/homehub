package settings

import "context"

const keyAPNs = "apns"

// APNsConfig says how HomeHub signs in to Apple's push service. The .p8
// signing key itself lives in the vault, not here.
type APNsConfig struct {
	Enabled  bool   `json:"enabled"`
	KeyID    string `json:"keyId"`
	TeamID   string `json:"teamId"`
	BundleID string `json:"bundleId"`
}

// DefaultBundleID is the iOS app's bundle identifier.
const DefaultBundleID = "com.theoriuhd.homehub"

// APNs returns the push configuration.
func (s *Service) APNs(ctx context.Context) APNsConfig {
	cfg := APNsConfig{BundleID: DefaultBundleID}
	s.get(ctx, keyAPNs, &cfg)
	if cfg.BundleID == "" {
		cfg.BundleID = DefaultBundleID
	}
	return cfg
}

// SetAPNs stores the push configuration (validated by the caller).
func (s *Service) SetAPNs(ctx context.Context, cfg APNsConfig) error {
	if err := s.store.SetSetting(ctx, keyAPNs, cfg); err != nil {
		return err
	}
	s.invalidate()
	return nil
}
