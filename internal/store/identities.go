package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// ErrLastSignIn refuses an identity removal that would leave the user with no
// way to sign in.
var ErrLastSignIn = errors.New("this is the only way left to sign in to this account")

// UserIdentity links one external provider account to a HomeHub user.
type UserIdentity struct {
	ID        uuid.UUID `db:"id"`
	UserID    uuid.UUID `db:"user_id"`
	Issuer    string    `db:"issuer"`
	Subject   string    `db:"subject"`
	CreatedAt time.Time `db:"created_at"`
}

const identityCols = `id, user_id, issuer, subject, created_at`

// UserIdentityBySubject resolves a provider account, or ErrNotFound.
func (s *Store) UserIdentityBySubject(ctx context.Context, issuer, subject string) (*UserIdentity, error) {
	return scanOne[UserIdentity](s.pool.Query(ctx,
		`select `+identityCols+` from user_identities where issuer = $1 and subject = $2`, issuer, subject))
}

// ListUserIdentities returns a user's linked provider accounts, oldest first.
func (s *Store) ListUserIdentities(ctx context.Context, userID uuid.UUID) ([]UserIdentity, error) {
	return scanMany[UserIdentity](s.pool.Query(ctx,
		`select `+identityCols+` from user_identities where user_id = $1 order by created_at, id`, userID))
}

// LinkUserIdentity records the link and returns the row that now owns the
// provider account. That row can belong to someone else when two sign-ins
// race, so the caller compares UserID rather than assuming its insert won.
func (s *Store) LinkUserIdentity(ctx context.Context, userID uuid.UUID, issuer, subject string) (*UserIdentity, error) {
	if _, err := s.pool.Exec(ctx, `
		insert into user_identities (user_id, issuer, subject) values ($1, $2, $3)
		on conflict (issuer, subject) do nothing`, userID, issuer, subject); err != nil {
		return nil, err
	}
	return s.UserIdentityBySubject(ctx, issuer, subject)
}

// UsersByEmail returns every user holding this address, matched the way the
// users_email_key index treats it (lower-cased). The limit is enough for the
// caller's "exactly one" test.
func (s *Store) UsersByEmail(ctx context.Context, email string) ([]User, error) {
	return scanMany[User](s.pool.Query(ctx,
		`select `+userCols+` from users where lower(email) = lower($1) limit 2`, email))
}

// DeleteUserIdentity removes one of a user's identities unless that would
// leave no way to sign in: no password, no passkey, and no other identity from
// usableIssuer, the provider sign-in currently goes through ("" when provider
// sign-in is off, so no identity counts). The user row is locked for the check
// so two concurrent removals cannot each count the other as the survivor.
func (s *Store) DeleteUserIdentity(ctx context.Context, userID, id uuid.UUID, usableIssuer string) error {
	return s.WithTx(ctx, func(tx pgx.Tx) error {
		var hasPassword bool
		err := tx.QueryRow(ctx,
			`select password_hash is not null from users where id = $1 for update`, userID).Scan(&hasPassword)
		if err != nil {
			return notFound(err)
		}
		var mine, otherWays bool
		if err := tx.QueryRow(ctx, `
			select exists(select 1 from user_identities where id = $2 and user_id = $1),
			       exists(select 1 from webauthn_credentials where user_id = $1)
			    or exists(select 1 from user_identities
			              where user_id = $1 and id <> $2 and issuer = $3)`,
			userID, id, usableIssuer).Scan(&mine, &otherWays); err != nil {
			return err
		}
		if !mine {
			return ErrNotFound
		}
		if !hasPassword && !otherWays {
			return ErrLastSignIn
		}
		_, err = tx.Exec(ctx, `delete from user_identities where id = $1 and user_id = $2`, id, userID)
		return err
	})
}
