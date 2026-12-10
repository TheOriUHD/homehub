package store

import (
	"context"
	"time"

	"github.com/google/uuid"
)

type Session struct {
	ID           uuid.UUID  `db:"id"`
	UserID       uuid.UUID  `db:"user_id"`
	CreatedAt    time.Time  `db:"created_at"`
	LastSeenAt   time.Time  `db:"last_seen_at"`
	ExpiresAt    time.Time  `db:"expires_at"`
	IP           string     `db:"ip"`
	UserAgent    string     `db:"user_agent"`
	RevokedAt    *time.Time `db:"revoked_at"`
	ViewAsRoleID *uuid.UUID `db:"view_as_role_id"`
	// Set on a session issued to an installed app (see 00052).
	DeviceName     string `db:"device_name"`
	DevicePlatform string `db:"device_platform"`
	DeviceModel    string `db:"device_model"`
	// Set on a companion device's session (see 00055): the phone's session.
	CompanionOf *uuid.UUID `db:"companion_of"`
}

// IsDevice reports whether the session belongs to an installed app.
func (s *Session) IsDevice() bool { return s.DeviceName != "" }

const sessionCols = `id, user_id, created_at, last_seen_at, expires_at, ip, user_agent, revoked_at, view_as_role_id,
	device_name, device_platform, device_model, companion_of`

func (s *Store) CreateSession(ctx context.Context, userID uuid.UUID, tokenHash []byte, expiresAt time.Time, ip, userAgent string) (*Session, error) {
	return scanOne[Session](s.pool.Query(ctx, `
		insert into sessions (user_id, token_hash, expires_at, ip, user_agent)
		values ($1, $2, $3, $4, $5)
		returning `+sessionCols,
		userID, tokenHash, expiresAt, ip, userAgent))
}

// CreateDeviceSession issues a session to an installed app.
// CreateCompanionSession issues a device session tied to a parent device
// session; it lives only while the parent does.
func (s *Store) CreateCompanionSession(ctx context.Context, parent uuid.UUID, userID uuid.UUID, tokenHash []byte, expiresAt time.Time, ip, userAgent, name, platform, model string) (*Session, error) {
	return scanOne[Session](s.pool.Query(ctx, `
		insert into sessions (user_id, token_hash, expires_at, ip, user_agent, device_name, device_platform, device_model, companion_of)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		returning `+sessionCols,
		userID, tokenHash, expiresAt, ip, userAgent, name, platform, model, parent))
}

func (s *Store) CreateDeviceSession(ctx context.Context, userID uuid.UUID, tokenHash []byte, expiresAt time.Time, ip, userAgent, name, platform, model string) (*Session, error) {
	return scanOne[Session](s.pool.Query(ctx, `
		insert into sessions (user_id, token_hash, expires_at, ip, user_agent, device_name, device_platform, device_model)
		values ($1, $2, $3, $4, $5, $6, $7, $8)
		returning `+sessionCols,
		userID, tokenHash, expiresAt, ip, userAgent, name, platform, model))
}

// SessionByTokenHash resolves a live (unrevoked, unexpired) session and its
// user in one round trip. Returns ErrNotFound for anything not usable.
func (s *Store) SessionByTokenHash(ctx context.Context, tokenHash []byte) (*Session, *User, error) {
	row := s.pool.QueryRow(ctx, `
		select s.id, s.user_id, s.created_at, s.last_seen_at, s.expires_at, s.ip, s.user_agent,
		       s.revoked_at, s.view_as_role_id, s.device_name, s.device_platform, s.device_model,
		       u.id, u.username, u.display_name, u.email, u.password_hash, u.must_change_password,
		       u.status, u.failed_login_count, u.locked_until, u.password_changed_at, u.last_login_at,
		       u.created_at, u.updated_at
		from sessions s
		join users u on u.id = s.user_id
		where s.token_hash = $1
		  and s.revoked_at is null
		  and s.expires_at > now()
		  and u.status = 'active'
		  and (s.companion_of is null or exists (
		        select 1 from sessions p
		        where p.id = s.companion_of and p.revoked_at is null and p.expires_at > now()))`,
		tokenHash)
	var sess Session
	var u User
	err := row.Scan(
		&sess.ID, &sess.UserID, &sess.CreatedAt, &sess.LastSeenAt, &sess.ExpiresAt, &sess.IP, &sess.UserAgent,
		&sess.RevokedAt, &sess.ViewAsRoleID, &sess.DeviceName, &sess.DevicePlatform, &sess.DeviceModel,
		&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.PasswordHash, &u.MustChangePassword,
		&u.Status, &u.FailedLoginCount, &u.LockedUntil, &u.PasswordChangedAt, &u.LastLoginAt,
		&u.CreatedAt, &u.UpdatedAt)
	if err != nil {
		return nil, nil, notFound(err)
	}
	return &sess, &u, nil
}

// TouchSession refreshes last-seen and (rolling expiry) pushes expires_at out.
func (s *Store) TouchSession(ctx context.Context, id uuid.UUID, ip string, expiresAt time.Time) error {
	_, err := s.pool.Exec(ctx,
		`update sessions set last_seen_at = now(), ip = $2, expires_at = $3 where id = $1`,
		id, ip, expiresAt)
	return err
}

func (s *Store) SetSessionViewAs(ctx context.Context, id uuid.UUID, roleID *uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `update sessions set view_as_role_id = $2 where id = $1`, id, roleID)
	return err
}

func (s *Store) RevokeSession(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx,
		`update sessions set revoked_at = now(), apns_token = null, apns_env = '' where id = $1 and revoked_at is null`, id)
	if err == nil {
		// Its companions (a watch paired with this phone) end with it.
		_, _ = s.pool.Exec(ctx,
			`update sessions set revoked_at = now(), apns_token = null, apns_env = '' where companion_of = $1 and revoked_at is null`, id)
	}
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RevokeUserSessions revokes all of a user's sessions, optionally sparing one
// (the caller's own).
func (s *Store) RevokeUserSessions(ctx context.Context, userID uuid.UUID, except *uuid.UUID) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		update sessions set revoked_at = now(), apns_token = null, apns_env = ''
		where user_id = $1 and revoked_at is null and ($2::uuid is null or id <> $2)`,
		userID, except)
	return tag.RowsAffected(), err
}

func (s *Store) GetSession(ctx context.Context, id uuid.UUID) (*Session, error) {
	return scanOne[Session](s.pool.Query(ctx,
		`select `+sessionCols+` from sessions where id = $1`, id))
}

// ListUserSessions returns live sessions, newest activity first.
func (s *Store) ListUserSessions(ctx context.Context, userID uuid.UUID) ([]Session, error) {
	return scanMany[Session](s.pool.Query(ctx, `
		select `+sessionCols+` from sessions
		where user_id = $1 and revoked_at is null and expires_at > now()
		order by last_seen_at desc`, userID))
}

// CleanupSessions removes rows that are expired or long-revoked.
func (s *Store) CleanupSessions(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		delete from sessions
		where expires_at < now() - interval '7 days'
		   or revoked_at < now() - interval '7 days'`)
	return tag.RowsAffected(), err
}

// CompanionSessionIDs lists the companion sessions paired with a session.
func (s *Store) CompanionSessionIDs(ctx context.Context, parent uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `select id from sessions where companion_of = $1`, parent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
