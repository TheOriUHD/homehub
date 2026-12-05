package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/vault"
)

// VaultScope and VaultKey locate the .p8 signing key in the vault.
const (
	VaultScope = "apns"
	VaultKey   = "p8"
)

// Service routes notifications to the phones of the users they are for.
type Service struct {
	store    *store.Store
	settings *settings.Service
	vault    *vault.Vault
	client   *Client
	logger   *slog.Logger

	mu     sync.Mutex
	keySum [32]byte
	key    *ecdsa.PrivateKey
}

func NewService(st *store.Store, set *settings.Service, v *vault.Vault, logger *slog.Logger) *Service {
	return &Service{store: st, settings: set, vault: v, client: NewClient(), logger: logger.With("component", "push")}
}

// Credentials returns what signs requests, or ErrNotConfigured.
func (s *Service) Credentials(ctx context.Context) (Credentials, error) {
	cfg := s.settings.APNs(ctx)
	if !cfg.Enabled {
		return Credentials{}, ErrNotConfigured
	}
	raw, err := s.vault.Open(ctx, VaultScope, VaultKey)
	if err != nil || len(raw) == 0 {
		return Credentials{}, ErrNotConfigured
	}
	sum := sha256.Sum256(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == nil || sum != s.keySum {
		k, err := ParseKey(raw)
		if err != nil {
			return Credentials{}, err
		}
		s.key, s.keySum = k, sum
	}
	return Credentials{KeyID: cfg.KeyID, TeamID: cfg.TeamID, BundleID: cfg.BundleID, Key: s.key}, nil
}

// Configured reports whether pushes can go out.
func (s *Service) Configured(ctx context.Context) bool {
	_, err := s.Credentials(ctx)
	return err == nil
}

// ToUser sends m to every phone of the user that registered for push, if the
// user lets eventType through. It returns at once; delivery happens in the
// background and never blocks or fails the caller.
func (s *Service) ToUser(ctx context.Context, userID uuid.UUID, eventType string, m Message) {
	if s == nil {
		return
	}
	cr, err := s.Credentials(ctx)
	if err != nil {
		return
	}
	if eventType != "" && !s.store.PushAllowed(ctx, userID, eventType) {
		return
	}
	targets, err := s.store.PushTargets(ctx, userID)
	if err != nil || len(targets) == 0 {
		return
	}
	go func() {
		bg, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		for _, t := range targets {
			s.deliver(bg, cr, t, m)
		}
	}()
}

// deliver sends to one device, retrying a transient failure once and
// forgetting a token Apple no longer knows. Logs carry no message text.
func (s *Service) deliver(ctx context.Context, cr Credentials, t store.PushTarget, m Message) error {
	err := s.client.Send(ctx, cr, t.Environment, t.Token, m)
	if err != nil && !errors.Is(err, ErrGone) && ctx.Err() == nil {
		time.Sleep(3 * time.Second)
		err = s.client.Send(ctx, cr, t.Environment, t.Token, m)
	}
	switch {
	case errors.Is(err, ErrGone):
		_ = s.store.DropPushToken(ctx, t.Token)
		s.logger.Info("push token dropped, the app is gone from that phone", "session", t.SessionID)
	case err != nil:
		s.logger.Warn("push not delivered", "session", t.SessionID, "error", err)
	}
	return err
}

// TestResult is the outcome for one phone of a test push.
type TestResult struct {
	SessionID uuid.UUID
	Err       error
}

// Test sends a test push to the caller's own phones and waits for the answers.
func (s *Service) Test(ctx context.Context, userID uuid.UUID, m Message) ([]TestResult, error) {
	cr, err := s.Credentials(ctx)
	if err != nil {
		return nil, err
	}
	targets, err := s.store.PushTargets(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]TestResult, 0, len(targets))
	for _, t := range targets {
		out = append(out, TestResult{SessionID: t.SessionID, Err: s.deliver(ctx, cr, t, m)})
	}
	return out, nil
}
