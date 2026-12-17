-- +goose Up
-- The assistant's long-term side, always per user: nothing here is ever read
-- across users, and every store function takes the user id as its first
-- filter.

-- What the assistant knows about one person: lasting facts, preferences, the
-- people and places in their life. Saved when they say something lasting, or
-- by them on the memory page. subject is a short handle ("driving school"),
-- content the fact itself.
create table assistant_memories (
    id           uuid primary key default gen_random_uuid(),
    user_id      uuid not null references users (id) on delete cascade,
    kind         text not null check (kind in ('fact', 'preference', 'person', 'place')),
    subject      text not null default '',
    content      text not null,
    source       text not null default 'assistant' check (source in ('assistant', 'user')),
    pinned       boolean not null default false,
    created_at   timestamptz not null default now(),
    updated_at   timestamptz not null default now(),
    last_used_at timestamptz
);
create index assistant_memories_user_idx on assistant_memories (user_id, kind, updated_at desc);

-- Event patterns: how a recurring kind of appointment usually looks, so "driving
-- lesson Tuesday 3pm" becomes a complete event. Learned from the calendar
-- (source 'learned', confirmed false until the person keeps or edits it) or
-- told directly. follow_up_* is when the next one is due after one happened:
-- 'suggest' asks, 'book' puts it in, 'off' does nothing.
create table assistant_event_patterns (
    id                 uuid primary key default gen_random_uuid(),
    user_id            uuid not null references users (id) on delete cascade,
    name               text not null,
    match_terms        text[] not null default '{}',
    title              text not null,
    duration_min       integer not null default 60 check (duration_min between 0 and 10080),
    all_day            boolean not null default false,
    location           text not null default '',
    notes              text not null default '',
    calendar_id        uuid,
    reminder_min       integer[] not null default '{}',
    follow_up_min_days integer check (follow_up_min_days between 1 and 730),
    follow_up_max_days integer check (follow_up_max_days between 1 and 730),
    follow_up_mode     text not null default 'off' check (follow_up_mode in ('off', 'suggest', 'book')),
    source             text not null default 'user' check (source in ('user', 'assistant', 'learned')),
    confirmed          boolean not null default true,
    -- A learned pattern the person deleted: kept as a tombstone so the
    -- learner does not bring it back, hidden everywhere else.
    dismissed          boolean not null default false,
    occurrences        integer not null default 0,
    last_occurrence    timestamptz,
    created_at         timestamptz not null default now(),
    updated_at         timestamptz not null default now(),
    unique (user_id, name)
);

-- One-off reminders the assistant will deliver itself at due_at.
create table assistant_reminders (
    id         uuid primary key default gen_random_uuid(),
    user_id    uuid not null references users (id) on delete cascade,
    due_at     timestamptz not null,
    text       text not null,
    status     text not null default 'pending' check (status in ('pending', 'sent', 'cancelled')),
    source     text not null default 'user' check (source in ('user', 'follow_up')),
    pattern_id uuid references assistant_event_patterns (id) on delete set null,
    created_at timestamptz not null default now(),
    sent_at    timestamptz
);
create index assistant_reminders_due_idx on assistant_reminders (due_at) where status = 'pending';
create index assistant_reminders_user_idx on assistant_reminders (user_id, due_at);

-- Routines: a stored prompt the assistant runs on a schedule, as the person,
-- and delivers like any other proactive message. schedule is a five-field
-- cron expression read in the routine's time zone.
create table assistant_routines (
    id          uuid primary key default gen_random_uuid(),
    user_id     uuid not null references users (id) on delete cascade,
    name        text not null,
    prompt      text not null,
    schedule    text not null,
    timezone    text not null default '',
    enabled     boolean not null default true,
    next_run_at timestamptz,
    last_run_at timestamptz,
    last_status text not null default '' check (last_status in ('', 'ok', 'failed', 'skipped')),
    last_output text not null default '',
    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now()
);
create index assistant_routines_due_idx on assistant_routines (next_run_at) where enabled;
create index assistant_routines_user_idx on assistant_routines (user_id);

-- What the assistant may start by itself, per person. A missing row means the
-- defaults below. Quiet hours are local "HH:MM"; a message that falls inside
-- them waits until they end (reminders the person set for that time excepted).
create table assistant_proactive_prefs (
    user_id            uuid primary key references users (id) on delete cascade,
    enabled            boolean not null default true,
    follow_ups         boolean not null default true,
    event_heads_up     boolean not null default true,
    heads_up_minutes   integer not null default 60 check (heads_up_minutes between 5 and 1440),
    morning_brief      boolean not null default false,
    morning_brief_time text not null default '07:30',
    quiet_start        text not null default '22:00',
    quiet_end          text not null default '07:00',
    max_per_day        integer not null default 8 check (max_per_day between 1 and 50),
    -- initiatives: the assistant may write on its own when it finds something
    -- worth saying (news on an interest, a correction to an earlier message).
    initiatives        boolean not null default true,
    updated_at         timestamptz not null default now()
);

-- Every message the assistant started on its own. (user_id, kind, ref) makes
-- each one go out once: a follow-up for one past event, a heads-up for one
-- event start, a brief for one day. conversation is the app conversation the
-- message opens, so a reply carries on from it.
create table assistant_proactive_log (
    id           uuid primary key default gen_random_uuid(),
    user_id      uuid not null references users (id) on delete cascade,
    kind         text not null check (kind in ('reminder', 'follow_up', 'heads_up', 'brief', 'routine', 'initiative')),
    ref          text not null,
    title        text not null default '',
    text         text not null,
    conversation text not null,
    message_id   bigint references assistant_messages (id) on delete set null,
    sent_at      timestamptz not null default now(),
    read_at      timestamptz,
    unique (user_id, kind, ref)
);
create index assistant_proactive_log_user_idx on assistant_proactive_log (user_id, sent_at desc);

-- +goose Down
drop table assistant_proactive_log;
drop table assistant_proactive_prefs;
drop table assistant_routines;
drop table assistant_reminders;
drop table assistant_event_patterns;
drop table assistant_memories;
