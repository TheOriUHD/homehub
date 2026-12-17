package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The assistant's long-term state: memories, event patterns, reminders,
// routines, proactive preferences and the log of what it sent by itself.
//
// Every function here takes the owning user id and filters on it, also when
// a row id is given: a memory id from one person can never read, change or
// delete another person's row. The proactive engine's sweeps (DueReminders,
// DueRoutines) are the only functions that span users, and they return rows
// that each carry their own user id for the per-user work that follows.

// ---- memories ---------------------------------------------------------------

type AssistantMemory struct {
	ID         uuid.UUID  `db:"id" json:"id"`
	UserID     uuid.UUID  `db:"user_id" json:"-"`
	Kind       string     `db:"kind" json:"kind"`
	Subject    string     `db:"subject" json:"subject"`
	Content    string     `db:"content" json:"content"`
	Source     string     `db:"source" json:"source"`
	Pinned     bool       `db:"pinned" json:"pinned"`
	CreatedAt  time.Time  `db:"created_at" json:"createdAt"`
	UpdatedAt  time.Time  `db:"updated_at" json:"updatedAt"`
	LastUsedAt *time.Time `db:"last_used_at" json:"lastUsedAt,omitempty"`
}

const memoryCols = `id, user_id, kind, subject, content, source, pinned, created_at, updated_at, last_used_at`

// MaxAssistantMemories caps one person's memories, so a runaway model cannot
// fill the table.
const MaxAssistantMemories = 500

var ErrMemoryLimit = errors.New("the assistant already keeps the maximum number of memories for this user")

func (s *Store) ListAssistantMemories(ctx context.Context, userID uuid.UUID) ([]AssistantMemory, error) {
	return scanMany[AssistantMemory](s.pool.Query(ctx, `select `+memoryCols+`
		from assistant_memories where user_id = $1
		order by pinned desc, kind, updated_at desc`, userID))
}

// SearchAssistantMemories finds memories whose subject or content contains
// any of the words in query (case-insensitive), best matches first.
func (s *Store) SearchAssistantMemories(ctx context.Context, userID uuid.UUID, query string, limit int) ([]AssistantMemory, error) {
	words := searchWords(query)
	if len(words) == 0 {
		return []AssistantMemory{}, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	pats := make([]string, len(words))
	for i, w := range words {
		pats[i] = likeContains(w)
	}
	return scanMany[AssistantMemory](s.pool.Query(ctx, `select `+memoryCols+`
		from assistant_memories m
		where user_id = $1
		  and exists (select 1 from unnest($2::text[]) p
		              where m.subject ilike p or m.content ilike p)
		order by (select count(*) from unnest($2::text[]) p
		          where m.subject ilike p or m.content ilike p) desc,
		         pinned desc, updated_at desc
		limit $3`, userID, pats, limit))
}

func (s *Store) GetAssistantMemory(ctx context.Context, userID, id uuid.UUID) (*AssistantMemory, error) {
	return scanOne[AssistantMemory](s.pool.Query(ctx, `select `+memoryCols+`
		from assistant_memories where user_id = $1 and id = $2`, userID, id))
}

func (s *Store) CreateAssistantMemory(ctx context.Context, m AssistantMemory) (*AssistantMemory, error) {
	var n int
	if err := s.pool.QueryRow(ctx, `select count(*) from assistant_memories where user_id = $1`, m.UserID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= MaxAssistantMemories {
		return nil, ErrMemoryLimit
	}
	if m.Source == "" {
		m.Source = "assistant"
	}
	return scanOne[AssistantMemory](s.pool.Query(ctx, `
		insert into assistant_memories (user_id, kind, subject, content, source, pinned)
		values ($1, $2, $3, $4, $5, $6)
		returning `+memoryCols, m.UserID, m.Kind, m.Subject, m.Content, m.Source, m.Pinned))
}

// UpdateAssistantMemory replaces the editable fields.
func (s *Store) UpdateAssistantMemory(ctx context.Context, m AssistantMemory) (*AssistantMemory, error) {
	return scanOne[AssistantMemory](s.pool.Query(ctx, `
		update assistant_memories
		   set kind = $3, subject = $4, content = $5, pinned = $6, updated_at = now()
		 where user_id = $1 and id = $2
		returning `+memoryCols, m.UserID, m.ID, m.Kind, m.Subject, m.Content, m.Pinned))
}

func (s *Store) DeleteAssistantMemory(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `delete from assistant_memories where user_id = $1 and id = $2`, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// TouchAssistantMemories marks memories as used by a turn.
func (s *Store) TouchAssistantMemories(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `update assistant_memories set last_used_at = now()
		where user_id = $1 and id = any($2)`, userID, ids)
	return err
}

// ---- event patterns ---------------------------------------------------------

type AssistantEventPattern struct {
	ID              uuid.UUID  `db:"id" json:"id"`
	UserID          uuid.UUID  `db:"user_id" json:"-"`
	Name            string     `db:"name" json:"name"`
	MatchTerms      []string   `db:"match_terms" json:"matchTerms"`
	Title           string     `db:"title" json:"title"`
	DurationMin     int        `db:"duration_min" json:"durationMin"`
	AllDay          bool       `db:"all_day" json:"allDay"`
	Location        string     `db:"location" json:"location"`
	Notes           string     `db:"notes" json:"notes"`
	CalendarID      *uuid.UUID `db:"calendar_id" json:"calendarId,omitempty"`
	ReminderMin     []int32    `db:"reminder_min" json:"reminderMin"`
	FollowUpMinDays *int32     `db:"follow_up_min_days" json:"followUpMinDays,omitempty"`
	FollowUpMaxDays *int32     `db:"follow_up_max_days" json:"followUpMaxDays,omitempty"`
	FollowUpMode    string     `db:"follow_up_mode" json:"followUpMode"`
	Source          string     `db:"source" json:"source"`
	Confirmed       bool       `db:"confirmed" json:"confirmed"`
	Dismissed       bool       `db:"dismissed" json:"-"`
	Occurrences     int        `db:"occurrences" json:"occurrences"`
	LastOccurrence  *time.Time `db:"last_occurrence" json:"lastOccurrence,omitempty"`
	CreatedAt       time.Time  `db:"created_at" json:"createdAt"`
	UpdatedAt       time.Time  `db:"updated_at" json:"updatedAt"`
}

const patternCols = `id, user_id, name, match_terms, title, duration_min, all_day, location, notes,
	calendar_id, reminder_min, follow_up_min_days, follow_up_max_days, follow_up_mode, source,
	confirmed, dismissed, occurrences, last_occurrence, created_at, updated_at`

// MaxAssistantPatterns caps one person's event patterns.
const MaxAssistantPatterns = 200

var ErrPatternLimit = errors.New("the assistant already keeps the maximum number of event patterns for this user")

// ErrPatternNameTaken: the user already has a pattern by that name.
var ErrPatternNameTaken = errors.New("an event pattern with that name already exists")

func (s *Store) ListAssistantPatterns(ctx context.Context, userID uuid.UUID) ([]AssistantEventPattern, error) {
	return scanMany[AssistantEventPattern](s.pool.Query(ctx, `select `+patternCols+`
		from assistant_event_patterns where user_id = $1 and not dismissed order by confirmed desc, name`, userID))
}

// ListAssistantPatternsForLearning includes the learned patterns the person
// deleted, so the calendar learner neither recreates nor refreshes them.
func (s *Store) ListAssistantPatternsForLearning(ctx context.Context, userID uuid.UUID) ([]AssistantEventPattern, error) {
	return scanMany[AssistantEventPattern](s.pool.Query(ctx, `select `+patternCols+`
		from assistant_event_patterns where user_id = $1 order by confirmed desc, name`, userID))
}

func (s *Store) GetAssistantPattern(ctx context.Context, userID, id uuid.UUID) (*AssistantEventPattern, error) {
	return scanOne[AssistantEventPattern](s.pool.Query(ctx, `select `+patternCols+`
		from assistant_event_patterns where user_id = $1 and id = $2 and not dismissed`, userID, id))
}

// GetAssistantPatternByName finds a pattern by its name, case-insensitively.
func (s *Store) GetAssistantPatternByName(ctx context.Context, userID uuid.UUID, name string) (*AssistantEventPattern, error) {
	return scanOne[AssistantEventPattern](s.pool.Query(ctx, `select `+patternCols+`
		from assistant_event_patterns where user_id = $1 and lower(name) = lower($2) and not dismissed`, userID, strings.TrimSpace(name)))
}

func normPattern(p *AssistantEventPattern) {
	p.Name = strings.TrimSpace(p.Name)
	terms := make([]string, 0, len(p.MatchTerms))
	seen := map[string]bool{}
	for _, t := range p.MatchTerms {
		t = strings.ToLower(strings.TrimSpace(t))
		if t != "" && !seen[t] {
			seen[t] = true
			terms = append(terms, t)
		}
	}
	p.MatchTerms = terms
	if p.ReminderMin == nil {
		p.ReminderMin = []int32{}
	}
	if p.FollowUpMode == "" {
		p.FollowUpMode = "off"
	}
	if p.Source == "" {
		p.Source = "user"
	}
}

func (s *Store) CreateAssistantPattern(ctx context.Context, p AssistantEventPattern) (*AssistantEventPattern, error) {
	normPattern(&p)
	var n int
	if err := s.pool.QueryRow(ctx, `select count(*) from assistant_event_patterns where user_id = $1`, p.UserID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= MaxAssistantPatterns {
		return nil, ErrPatternLimit
	}
	// A name the person deleted as a learned pattern is theirs again to use.
	if _, err := s.pool.Exec(ctx, `delete from assistant_event_patterns
		where user_id = $1 and lower(name) = lower($2) and dismissed`, p.UserID, p.Name); err != nil {
		return nil, err
	}
	row, err := scanOne[AssistantEventPattern](s.pool.Query(ctx, `
		insert into assistant_event_patterns (user_id, name, match_terms, title, duration_min, all_day,
			location, notes, calendar_id, reminder_min, follow_up_min_days, follow_up_max_days,
			follow_up_mode, source, confirmed, occurrences, last_occurrence)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
		returning `+patternCols,
		p.UserID, p.Name, p.MatchTerms, p.Title, p.DurationMin, p.AllDay, p.Location, p.Notes,
		p.CalendarID, p.ReminderMin, p.FollowUpMinDays, p.FollowUpMaxDays, p.FollowUpMode,
		p.Source, p.Confirmed, p.Occurrences, p.LastOccurrence))
	if err != nil && IsUniqueViolation(err) {
		return nil, ErrPatternNameTaken
	}
	return row, err
}

// UpdateAssistantPattern replaces every editable field (not the counters).
func (s *Store) UpdateAssistantPattern(ctx context.Context, p AssistantEventPattern) (*AssistantEventPattern, error) {
	normPattern(&p)
	row, err := scanOne[AssistantEventPattern](s.pool.Query(ctx, `
		update assistant_event_patterns
		   set name = $3, match_terms = $4, title = $5, duration_min = $6, all_day = $7,
		       location = $8, notes = $9, calendar_id = $10, reminder_min = $11,
		       follow_up_min_days = $12, follow_up_max_days = $13, follow_up_mode = $14,
		       confirmed = $15, updated_at = now()
		 where user_id = $1 and id = $2 and not dismissed
		returning `+patternCols,
		p.UserID, p.ID, p.Name, p.MatchTerms, p.Title, p.DurationMin, p.AllDay, p.Location, p.Notes,
		p.CalendarID, p.ReminderMin, p.FollowUpMinDays, p.FollowUpMaxDays, p.FollowUpMode, p.Confirmed))
	if err != nil && IsUniqueViolation(err) {
		return nil, ErrPatternNameTaken
	}
	return row, err
}

// RecordAssistantPatternOccurrence notes that an event of this pattern took
// place at (or is booked for) when. last_occurrence only moves forward.
func (s *Store) RecordAssistantPatternOccurrence(ctx context.Context, userID, id uuid.UUID, when time.Time) error {
	_, err := s.pool.Exec(ctx, `update assistant_event_patterns
		set occurrences = occurrences + 1,
		    last_occurrence = greatest(coalesce(last_occurrence, $3), $3)
		where user_id = $1 and id = $2`, userID, id, when)
	return err
}

// SetAssistantPatternStats sets the counters outright (the calendar learner
// recomputes them from history).
func (s *Store) SetAssistantPatternStats(ctx context.Context, userID, id uuid.UUID, occurrences int, last *time.Time) error {
	_, err := s.pool.Exec(ctx, `update assistant_event_patterns
		set occurrences = $3, last_occurrence = $4 where user_id = $1 and id = $2`, userID, id, occurrences, last)
	return err
}

// DeleteAssistantPattern removes a pattern. A learned one the person never
// kept becomes a tombstone instead, so the calendar learner does not bring
// it back the next day.
func (s *Store) DeleteAssistantPattern(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `update assistant_event_patterns set dismissed = true, updated_at = now()
		where user_id = $1 and id = $2 and source = 'learned' and not confirmed and not dismissed`, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	tag, err = s.pool.Exec(ctx, `delete from assistant_event_patterns where user_id = $1 and id = $2 and not dismissed`, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- reminders --------------------------------------------------------------

type AssistantReminder struct {
	ID        uuid.UUID  `db:"id" json:"id"`
	UserID    uuid.UUID  `db:"user_id" json:"-"`
	DueAt     time.Time  `db:"due_at" json:"dueAt"`
	Text      string     `db:"text" json:"text"`
	Status    string     `db:"status" json:"status"`
	Source    string     `db:"source" json:"source"`
	PatternID *uuid.UUID `db:"pattern_id" json:"patternId,omitempty"`
	CreatedAt time.Time  `db:"created_at" json:"createdAt"`
	SentAt    *time.Time `db:"sent_at" json:"sentAt,omitempty"`
}

const reminderCols = `id, user_id, due_at, text, status, source, pattern_id, created_at, sent_at`

// MaxPendingReminders caps one person's pending reminders.
const MaxPendingReminders = 200

var ErrReminderLimit = errors.New("too many pending reminders for this user")

// ListAssistantReminders returns pending reminders first (soonest first),
// then up to 50 sent or cancelled ones from the last 30 days.
func (s *Store) ListAssistantReminders(ctx context.Context, userID uuid.UUID) ([]AssistantReminder, error) {
	return scanMany[AssistantReminder](s.pool.Query(ctx, `
		(select `+reminderCols+` from assistant_reminders
		  where user_id = $1 and status = 'pending' order by due_at)
		union all
		(select `+reminderCols+` from assistant_reminders
		  where user_id = $1 and status <> 'pending' and created_at > now() - interval '30 days'
		  order by coalesce(sent_at, created_at) desc limit 50)`, userID))
}

func (s *Store) CreateAssistantReminder(ctx context.Context, r AssistantReminder) (*AssistantReminder, error) {
	var n int
	if err := s.pool.QueryRow(ctx, `select count(*) from assistant_reminders
		where user_id = $1 and status = 'pending'`, r.UserID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= MaxPendingReminders {
		return nil, ErrReminderLimit
	}
	if r.Source == "" {
		r.Source = "user"
	}
	return scanOne[AssistantReminder](s.pool.Query(ctx, `
		insert into assistant_reminders (user_id, due_at, text, source, pattern_id)
		values ($1, $2, $3, $4, $5) returning `+reminderCols,
		r.UserID, r.DueAt, r.Text, r.Source, r.PatternID))
}

// CancelAssistantReminder cancels a pending reminder.
func (s *Store) CancelAssistantReminder(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `update assistant_reminders set status = 'cancelled'
		where user_id = $1 and id = $2 and status = 'pending'`, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DueAssistantReminders returns pending reminders due by now, across users.
func (s *Store) DueAssistantReminders(ctx context.Context, now time.Time, limit int) ([]AssistantReminder, error) {
	return scanMany[AssistantReminder](s.pool.Query(ctx, `select `+reminderCols+`
		from assistant_reminders where status = 'pending' and due_at <= $1
		order by due_at limit $2`, now, limit))
}

// MarkAssistantReminderSent claims a pending reminder; false when another
// sweep already took it.
func (s *Store) MarkAssistantReminderSent(ctx context.Context, userID, id uuid.UUID) (bool, error) {
	tag, err := s.pool.Exec(ctx, `update assistant_reminders set status = 'sent', sent_at = now()
		where user_id = $1 and id = $2 and status = 'pending'`, userID, id)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ---- routines ---------------------------------------------------------------

type AssistantRoutine struct {
	ID         uuid.UUID  `db:"id" json:"id"`
	UserID     uuid.UUID  `db:"user_id" json:"-"`
	Name       string     `db:"name" json:"name"`
	Prompt     string     `db:"prompt" json:"prompt"`
	Schedule   string     `db:"schedule" json:"schedule"`
	Timezone   string     `db:"timezone" json:"timezone"`
	Enabled    bool       `db:"enabled" json:"enabled"`
	NextRunAt  *time.Time `db:"next_run_at" json:"nextRunAt,omitempty"`
	LastRunAt  *time.Time `db:"last_run_at" json:"lastRunAt,omitempty"`
	LastStatus string     `db:"last_status" json:"lastStatus"`
	LastOutput string     `db:"last_output" json:"lastOutput"`
	CreatedAt  time.Time  `db:"created_at" json:"createdAt"`
	UpdatedAt  time.Time  `db:"updated_at" json:"updatedAt"`
}

const routineCols = `id, user_id, name, prompt, schedule, timezone, enabled, next_run_at, last_run_at,
	last_status, last_output, created_at, updated_at`

// MaxAssistantRoutines caps one person's routines.
const MaxAssistantRoutines = 30

var ErrRoutineLimit = errors.New("too many routines for this user")

func (s *Store) ListAssistantRoutines(ctx context.Context, userID uuid.UUID) ([]AssistantRoutine, error) {
	return scanMany[AssistantRoutine](s.pool.Query(ctx, `select `+routineCols+`
		from assistant_routines where user_id = $1 order by name`, userID))
}

func (s *Store) GetAssistantRoutine(ctx context.Context, userID, id uuid.UUID) (*AssistantRoutine, error) {
	return scanOne[AssistantRoutine](s.pool.Query(ctx, `select `+routineCols+`
		from assistant_routines where user_id = $1 and id = $2`, userID, id))
}

// CreateAssistantRoutine stores a routine; the caller computes NextRunAt.
func (s *Store) CreateAssistantRoutine(ctx context.Context, r AssistantRoutine) (*AssistantRoutine, error) {
	var n int
	if err := s.pool.QueryRow(ctx, `select count(*) from assistant_routines where user_id = $1`, r.UserID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= MaxAssistantRoutines {
		return nil, ErrRoutineLimit
	}
	return scanOne[AssistantRoutine](s.pool.Query(ctx, `
		insert into assistant_routines (user_id, name, prompt, schedule, timezone, enabled, next_run_at)
		values ($1, $2, $3, $4, $5, $6, $7) returning `+routineCols,
		r.UserID, r.Name, r.Prompt, r.Schedule, r.Timezone, r.Enabled, r.NextRunAt))
}

// UpdateAssistantRoutine replaces the editable fields and the next run.
func (s *Store) UpdateAssistantRoutine(ctx context.Context, r AssistantRoutine) (*AssistantRoutine, error) {
	return scanOne[AssistantRoutine](s.pool.Query(ctx, `
		update assistant_routines
		   set name = $3, prompt = $4, schedule = $5, timezone = $6, enabled = $7,
		       next_run_at = $8, updated_at = now()
		 where user_id = $1 and id = $2 returning `+routineCols,
		r.UserID, r.ID, r.Name, r.Prompt, r.Schedule, r.Timezone, r.Enabled, r.NextRunAt))
}

func (s *Store) DeleteAssistantRoutine(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `delete from assistant_routines where user_id = $1 and id = $2`, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DueAssistantRoutines returns enabled routines whose next run has come,
// across users.
func (s *Store) DueAssistantRoutines(ctx context.Context, now time.Time, limit int) ([]AssistantRoutine, error) {
	return scanMany[AssistantRoutine](s.pool.Query(ctx, `select `+routineCols+`
		from assistant_routines where enabled and next_run_at <= $1
		order by next_run_at limit $2`, now, limit))
}

// ClaimAssistantRoutineRun moves a due routine's next run forward, so only
// one sweep runs it; false when another sweep already did.
func (s *Store) ClaimAssistantRoutineRun(ctx context.Context, userID, id uuid.UUID, was time.Time, next *time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `update assistant_routines set next_run_at = $4, last_run_at = now()
		where user_id = $1 and id = $2 and next_run_at = $3`, userID, id, was, next)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// FinishAssistantRoutineRun records how a run went.
func (s *Store) FinishAssistantRoutineRun(ctx context.Context, userID, id uuid.UUID, status, output string) error {
	if len(output) > 8000 {
		output = output[:8000]
	}
	_, err := s.pool.Exec(ctx, `update assistant_routines set last_status = $3, last_output = $4, last_run_at = now()
		where user_id = $1 and id = $2`, userID, id, status, output)
	return err
}

// ---- proactive preferences --------------------------------------------------

type AssistantProactivePrefs struct {
	UserID           uuid.UUID `db:"user_id" json:"-"`
	Enabled          bool      `db:"enabled" json:"enabled"`
	FollowUps        bool      `db:"follow_ups" json:"followUps"`
	EventHeadsUp     bool      `db:"event_heads_up" json:"eventHeadsUp"`
	HeadsUpMinutes   int       `db:"heads_up_minutes" json:"headsUpMinutes"`
	MorningBrief     bool      `db:"morning_brief" json:"morningBrief"`
	MorningBriefTime string    `db:"morning_brief_time" json:"morningBriefTime"`
	QuietStart       string    `db:"quiet_start" json:"quietStart"`
	QuietEnd         string    `db:"quiet_end" json:"quietEnd"`
	MaxPerDay        int       `db:"max_per_day" json:"maxPerDay"`
	Initiatives      bool      `db:"initiatives" json:"initiatives"`
	UpdatedAt        time.Time `db:"updated_at" json:"updatedAt"`
}

// DefaultAssistantProactivePrefs mirrors the table defaults.
func DefaultAssistantProactivePrefs(userID uuid.UUID) AssistantProactivePrefs {
	return AssistantProactivePrefs{
		UserID: userID, Enabled: true, FollowUps: true, EventHeadsUp: true, HeadsUpMinutes: 60,
		MorningBrief: false, MorningBriefTime: "07:30", QuietStart: "22:00", QuietEnd: "07:00", MaxPerDay: 8,
		Initiatives: true,
	}
}

const proactivePrefCols = `user_id, enabled, follow_ups, event_heads_up, heads_up_minutes, morning_brief,
	morning_brief_time, quiet_start, quiet_end, max_per_day, initiatives, updated_at`

// GetAssistantProactivePrefs returns the stored preferences, or the defaults.
func (s *Store) GetAssistantProactivePrefs(ctx context.Context, userID uuid.UUID) (AssistantProactivePrefs, error) {
	row, err := scanOne[AssistantProactivePrefs](s.pool.Query(ctx, `select `+proactivePrefCols+`
		from assistant_proactive_prefs where user_id = $1`, userID))
	if errors.Is(err, ErrNotFound) || errors.Is(err, pgx.ErrNoRows) {
		return DefaultAssistantProactivePrefs(userID), nil
	}
	if err != nil {
		return AssistantProactivePrefs{}, err
	}
	return *row, nil
}

func (s *Store) PutAssistantProactivePrefs(ctx context.Context, p AssistantProactivePrefs) (AssistantProactivePrefs, error) {
	row, err := scanOne[AssistantProactivePrefs](s.pool.Query(ctx, `
		insert into assistant_proactive_prefs (user_id, enabled, follow_ups, event_heads_up, heads_up_minutes,
			morning_brief, morning_brief_time, quiet_start, quiet_end, max_per_day, initiatives, updated_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, now())
		on conflict (user_id) do update set
			enabled = excluded.enabled, follow_ups = excluded.follow_ups,
			event_heads_up = excluded.event_heads_up, heads_up_minutes = excluded.heads_up_minutes,
			morning_brief = excluded.morning_brief, morning_brief_time = excluded.morning_brief_time,
			quiet_start = excluded.quiet_start, quiet_end = excluded.quiet_end,
			max_per_day = excluded.max_per_day, initiatives = excluded.initiatives, updated_at = now()
		returning `+proactivePrefCols,
		p.UserID, p.Enabled, p.FollowUps, p.EventHeadsUp, p.HeadsUpMinutes, p.MorningBrief,
		p.MorningBriefTime, p.QuietStart, p.QuietEnd, p.MaxPerDay, p.Initiatives))
	if err != nil {
		return AssistantProactivePrefs{}, err
	}
	return *row, nil
}

// ---- proactive log ----------------------------------------------------------

type AssistantProactiveEntry struct {
	ID           uuid.UUID  `db:"id" json:"id"`
	UserID       uuid.UUID  `db:"user_id" json:"-"`
	Kind         string     `db:"kind" json:"kind"`
	Ref          string     `db:"ref" json:"ref"`
	Title        string     `db:"title" json:"title"`
	Text         string     `db:"text" json:"text"`
	Conversation string     `db:"conversation" json:"conversation"`
	MessageID    *int64     `db:"message_id" json:"messageId,omitempty"`
	SentAt       time.Time  `db:"sent_at" json:"sentAt"`
	ReadAt       *time.Time `db:"read_at" json:"readAt,omitempty"`
}

const proactiveCols = `id, user_id, kind, ref, title, text, conversation, message_id, sent_at, read_at`

// ClaimAssistantProactive records that a proactive message of kind about ref
// is going out to the user; false when one already went (the dedupe that
// keeps every follow-up, heads-up and brief to one delivery).
func (s *Store) ClaimAssistantProactive(ctx context.Context, e AssistantProactiveEntry) (*AssistantProactiveEntry, bool, error) {
	row, err := scanOne[AssistantProactiveEntry](s.pool.Query(ctx, `
		insert into assistant_proactive_log (user_id, kind, ref, title, text, conversation, message_id)
		values ($1, $2, $3, $4, $5, $6, $7)
		on conflict (user_id, kind, ref) do nothing
		returning `+proactiveCols, e.UserID, e.Kind, e.Ref, e.Title, e.Text, e.Conversation, e.MessageID))
	if errors.Is(err, ErrNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return row, true, nil
}

// ProactiveClaimed reports whether a message of kind about ref already went out.
func (s *Store) ProactiveClaimed(ctx context.Context, userID uuid.UUID, kind, ref string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `select exists(select 1 from assistant_proactive_log
		where user_id = $1 and kind = $2 and ref = $3)`, userID, kind, ref).Scan(&ok)
	return ok, err
}

// UpdateAssistantProactiveText fills in the text and thread message once the
// message is written (the claim comes first so two sweeps never both write).
func (s *Store) UpdateAssistantProactiveText(ctx context.Context, userID, id uuid.UUID, title, text string, messageID *int64) error {
	_, err := s.pool.Exec(ctx, `update assistant_proactive_log set title = $3, text = $4, message_id = $5
		where user_id = $1 and id = $2`, userID, id, title, text, messageID)
	return err
}

// DeleteAssistantProactive drops a claim whose message could not be sent, so
// a later sweep may try again.
func (s *Store) DeleteAssistantProactive(ctx context.Context, userID, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `delete from assistant_proactive_log where user_id = $1 and id = $2`, userID, id)
	return err
}

// CountAssistantProactiveSince counts what went out to the user since t,
// reminders excluded (a reminder the person set always goes out).
func (s *Store) CountAssistantProactiveSince(ctx context.Context, userID uuid.UUID, t time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `select count(*) from assistant_proactive_log
		where user_id = $1 and sent_at >= $2 and kind <> 'reminder'`, userID, t).Scan(&n)
	return n, err
}

func (s *Store) ListAssistantProactive(ctx context.Context, userID uuid.UUID, limit int) ([]AssistantProactiveEntry, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return scanMany[AssistantProactiveEntry](s.pool.Query(ctx, `select `+proactiveCols+`
		from assistant_proactive_log where user_id = $1 and text <> ''
		order by sent_at desc limit $2`, userID, limit))
}

func (s *Store) MarkAssistantProactiveRead(ctx context.Context, userID, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `update assistant_proactive_log set read_at = coalesce(read_at, now())
		where user_id = $1 and id = $2`, userID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ---- helpers ----------------------------------------------------------------

// searchWords splits a query into lowercased words of two or more letters.
func searchWords(q string) []string {
	f := strings.FieldsFunc(strings.ToLower(q), func(r rune) bool {
		return !(r == '-' || r == '\'' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r > 127)
	})
	out := make([]string, 0, len(f))
	for _, w := range f {
		if len([]rune(w)) >= 2 {
			out = append(out, w)
		}
	}
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

// AssistantUserLine is one thing the person said to the assistant.
type AssistantUserLine struct {
	Content   string    `db:"content"`
	CreatedAt time.Time `db:"created_at"`
}

// RecentAssistantUserLines is what the person said to the assistant since a
// time, newest first, across every conversation and channel: the proactive
// engine reads it for what they have been interested in lately.
func (s *Store) RecentAssistantUserLines(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]AssistantUserLine, error) {
	if limit <= 0 || limit > 200 {
		limit = 40
	}
	return scanMany[AssistantUserLine](s.pool.Query(ctx, `select content, created_at
		from assistant_messages
		where user_id = $1 and role = 'user' and created_at >= $2 and content <> ''
		order by created_at desc limit $3`, userID, since, limit))
}
