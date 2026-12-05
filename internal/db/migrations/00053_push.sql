-- +goose Up
-- Push notifications to installed apps. A device session (00052) may carry
-- the Apple push token of the app that holds it; revoking the session or
-- signing out clears it, so a phone that is signed out gets nothing.
alter table sessions
  add column apns_token text,
  add column apns_env text not null default '';
-- One token belongs to one session: an app that signs in again moves it.
create unique index sessions_apns_token on sessions (apns_token) where apns_token is not null;

-- Per event type: whether it reaches the user's phones. On by default, the
-- app having asked for permission is the opt-in.
alter table notification_prefs add column push boolean not null default true;

-- +goose Down
alter table notification_prefs drop column push;
drop index if exists sessions_apns_token;
alter table sessions drop column apns_token, drop column apns_env;
