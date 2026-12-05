-- +goose Up
-- External sign-in identities: one provider account (issuer plus subject)
-- belongs to at most one HomeHub user. Nothing here creates a user; a row only
-- ever points at an account that already exists.
create table user_identities (
    id         uuid primary key default gen_random_uuid(),
    user_id    uuid not null references users (id) on delete cascade,
    issuer     text not null,
    subject    text not null,
    created_at timestamptz not null default now(),
    unique (issuer, subject)
);
create index user_identities_user_idx on user_identities (user_id);

-- +goose Down
drop table user_identities;
