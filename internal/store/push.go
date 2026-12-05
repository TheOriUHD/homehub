package store

import (
	"context"

	"github.com/google/uuid"
)

// PushTarget is one signed-in app that can be woken by a push.
type PushTarget struct {
	SessionID   uuid.UUID `db:"id"`
	Token       string    `db:"apns_token"`
	Environment string    `db:"apns_env"`
}

// SetSessionPush stores the Apple push token of the app holding the session,
// taking it from any other session that had it (the same phone signed in
// again).
func (s *Store) SetSessionPush(ctx context.Context, sessionID uuid.UUID, token, env string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx,
		`update sessions set apns_token = null, apns_env = '' where apns_token = $1 and id <> $2`,
		token, sessionID); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx,
		`update sessions set apns_token = $2, apns_env = $3
		 where id = $1 and revoked_at is null and device_name <> ''`, sessionID, token, env)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return tx.Commit(ctx)
}

// ClearSessionPush forgets the push token of one session.
func (s *Store) ClearSessionPush(ctx context.Context, sessionID uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `update sessions set apns_token = null, apns_env = '' where id = $1`, sessionID)
	return err
}

// DropPushToken forgets a token Apple reported as no longer valid.
func (s *Store) DropPushToken(ctx context.Context, token string) error {
	_, err := s.pool.Exec(ctx, `update sessions set apns_token = null, apns_env = '' where apns_token = $1`, token)
	return err
}

// PushTargets lists the live, signed-in apps of a user that registered for push.
func (s *Store) PushTargets(ctx context.Context, userID uuid.UUID) ([]PushTarget, error) {
	return scanMany[PushTarget](s.pool.Query(ctx, `
		select s.id, s.apns_token, s.apns_env
		from sessions s join users u on u.id = s.user_id
		where s.user_id = $1 and s.apns_token is not null
		  and s.revoked_at is null and s.expires_at > now() and u.status = 'active'`, userID))
}

// HasPushTargets reports whether a user has any phone registered for push.
func (s *Store) HasPushTargets(ctx context.Context, userID uuid.UUID) bool {
	var n int
	_ = s.pool.QueryRow(ctx, `
		select count(*) from sessions
		where user_id = $1 and apns_token is not null and revoked_at is null and expires_at > now()`,
		userID).Scan(&n)
	return n > 0
}

// PushAllowed reports whether a user wants this event type on their phones
// (no preference row means yes).
func (s *Store) PushAllowed(ctx context.Context, userID uuid.UUID, eventType string) bool {
	var push bool
	err := s.pool.QueryRow(ctx,
		`select push from notification_prefs where user_id = $1 and event_type = $2`,
		userID, eventType).Scan(&push)
	if err != nil {
		return true
	}
	return push
}
