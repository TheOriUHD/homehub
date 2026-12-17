package api

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/assistant"
	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/store"
)

// The assistant's long-term side, as the person sees and edits it: what it
// remembers, how recurring appointments look, reminders, routines, what it may
// start on its own, and the messages it did start.
//
// Every handler acts for the caller alone. The store filters each read and
// write by the caller's user id, so an id from someone else's list answers
// 404 exactly like one that never existed. Audit entries name the action and
// the row, never the remembered content: what a person told their assistant is
// theirs, not the audit log's.

const auditPersonal = "" // per-user rows carry no resource, like push.register

func (s *Server) auditAssistant(ctx context.Context, id *httpctx.Identity, action string, details map[string]any) {
	s.audit.Log(ctx, actorFor(id), action, auditPersonal, "success", details)
}

func badReq(msg string) BadRequestJSONResponse {
	return BadRequestJSONResponse(errBody("invalid", msg))
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }

// ---- memories ---------------------------------------------------------------

var memoryKinds = map[string]bool{"fact": true, "preference": true, "person": true, "place": true}

func toAPIMemory(m store.AssistantMemory) AssistantMemory {
	return AssistantMemory{
		Id: m.ID, Kind: AssistantMemoryKind(m.Kind), Subject: m.Subject, Content: m.Content,
		Source: AssistantMemorySource(m.Source), Pinned: m.Pinned,
		CreatedAt: m.CreatedAt, UpdatedAt: m.UpdatedAt, LastUsedAt: m.LastUsedAt,
	}
}

func memoryFromInput(in *AssistantMemoryInput) (store.AssistantMemory, string) {
	if in == nil {
		return store.AssistantMemory{}, "body required"
	}
	m := store.AssistantMemory{Kind: string(in.Kind), Content: strings.TrimSpace(in.Content)}
	if !memoryKinds[m.Kind] {
		return m, "kind must be fact, preference, person or place"
	}
	if in.Subject != nil {
		m.Subject = strings.TrimSpace(*in.Subject)
	}
	if runeLen(m.Subject) > 120 {
		return m, "subject is longer than 120 characters"
	}
	if m.Content == "" {
		return m, "content is required"
	}
	if runeLen(m.Content) > 2000 {
		return m, "content is longer than 2000 characters"
	}
	if in.Pinned != nil {
		m.Pinned = *in.Pinned
	}
	return m, ""
}

func (s *Server) ListAssistantMemories(ctx context.Context, _ ListAssistantMemoriesRequestObject) (ListAssistantMemoriesResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	rows, err := s.store.ListAssistantMemories(ctx, id.User.ID)
	if err != nil {
		return nil, err
	}
	out := make(ListAssistantMemories200JSONResponse, 0, len(rows))
	for _, m := range rows {
		out = append(out, toAPIMemory(m))
	}
	return out, nil
}

func (s *Server) CreateAssistantMemory(ctx context.Context, req CreateAssistantMemoryRequestObject) (CreateAssistantMemoryResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	m, msg := memoryFromInput(req.Body)
	if msg != "" {
		return CreateAssistantMemory400JSONResponse{badReq(msg)}, nil
	}
	m.UserID = id.User.ID
	m.Source = "user"
	row, err := s.store.CreateAssistantMemory(ctx, m)
	if errors.Is(err, store.ErrMemoryLimit) {
		return CreateAssistantMemory400JSONResponse{badReq(err.Error())}, nil
	}
	if err != nil {
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.memory_create", map[string]any{"memoryId": row.ID, "kind": row.Kind})
	return CreateAssistantMemory201JSONResponse(toAPIMemory(*row)), nil
}

func (s *Server) UpdateAssistantMemory(ctx context.Context, req UpdateAssistantMemoryRequestObject) (UpdateAssistantMemoryResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	m, msg := memoryFromInput(req.Body)
	if msg != "" {
		return UpdateAssistantMemory400JSONResponse{badReq(msg)}, nil
	}
	m.UserID, m.ID = id.User.ID, req.Id
	row, err := s.store.UpdateAssistantMemory(ctx, m)
	if errors.Is(err, store.ErrNotFound) {
		return UpdateAssistantMemory404JSONResponse{notFoundErr("memory")}, nil
	}
	if err != nil {
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.memory_update", map[string]any{"memoryId": row.ID, "kind": row.Kind, "pinned": row.Pinned})
	return UpdateAssistantMemory200JSONResponse(toAPIMemory(*row)), nil
}

func (s *Server) DeleteAssistantMemory(ctx context.Context, req DeleteAssistantMemoryRequestObject) (DeleteAssistantMemoryResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	err := s.store.DeleteAssistantMemory(ctx, id.User.ID, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return DeleteAssistantMemory404JSONResponse{notFoundErr("memory")}, nil
	}
	if err != nil {
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.memory_delete", map[string]any{"memoryId": req.Id})
	return DeleteAssistantMemory204Response{}, nil
}

// ---- event patterns ---------------------------------------------------------

var followUpModes = map[string]bool{"off": true, "suggest": true, "book": true}

func toAPIPattern(p store.AssistantEventPattern) AssistantEventPattern {
	out := AssistantEventPattern{
		Id: p.ID, Name: p.Name, MatchTerms: p.MatchTerms, Title: p.Title,
		DurationMin: p.DurationMin, AllDay: p.AllDay, Location: p.Location, Notes: p.Notes,
		CalendarId:   p.CalendarID,
		FollowUpMode: AssistantEventPatternFollowUpMode(p.FollowUpMode),
		Source:       AssistantEventPatternSource(p.Source),
		Confirmed:    p.Confirmed, Occurrences: p.Occurrences, LastOccurrence: p.LastOccurrence,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	if out.MatchTerms == nil {
		out.MatchTerms = []string{}
	}
	out.ReminderMin = make([]int, 0, len(p.ReminderMin))
	for _, r := range p.ReminderMin {
		out.ReminderMin = append(out.ReminderMin, int(r))
	}
	if p.FollowUpMinDays != nil {
		out.FollowUpMinDays = ptr(int(*p.FollowUpMinDays))
	}
	if p.FollowUpMaxDays != nil {
		out.FollowUpMaxDays = ptr(int(*p.FollowUpMaxDays))
	}
	out.NextDueFrom, out.NextDueUntil = patternWindow(p)
	return out
}

// patternWindow is when the next one is due: the follow-up interval counted
// from the last time it took place. Nothing when either is unknown.
func patternWindow(p store.AssistantEventPattern) (*time.Time, *time.Time) {
	if p.LastOccurrence == nil || p.FollowUpMinDays == nil || p.FollowUpMaxDays == nil {
		return nil, nil
	}
	from := p.LastOccurrence.AddDate(0, 0, int(*p.FollowUpMinDays))
	until := p.LastOccurrence.AddDate(0, 0, int(*p.FollowUpMaxDays))
	return &from, &until
}

// patternFromInput validates the body; the calendar is checked separately
// because it needs the caller.
func patternFromInput(in *AssistantEventPatternInput) (store.AssistantEventPattern, string) {
	if in == nil {
		return store.AssistantEventPattern{}, "body required"
	}
	p := store.AssistantEventPattern{
		Name:         strings.TrimSpace(in.Name),
		Title:        strings.TrimSpace(in.Title),
		FollowUpMode: "off",
		CalendarID:   in.CalendarId,
	}
	if p.Name == "" {
		return p, "name is required"
	}
	if runeLen(p.Name) > 80 {
		return p, "name is longer than 80 characters"
	}
	if p.Title == "" {
		return p, "title is required"
	}
	if runeLen(p.Title) > 200 {
		return p, "title is longer than 200 characters"
	}
	if in.MatchTerms != nil {
		if len(*in.MatchTerms) > 20 {
			return p, "at most 20 match words"
		}
		for _, t := range *in.MatchTerms {
			if runeLen(strings.TrimSpace(t)) > 60 {
				return p, "a match word is longer than 60 characters"
			}
		}
		p.MatchTerms = *in.MatchTerms
	}
	if in.DurationMin != nil {
		if *in.DurationMin < 0 || *in.DurationMin > 10080 {
			return p, "duration must be between 0 and 10080 minutes"
		}
		p.DurationMin = *in.DurationMin
	}
	if in.AllDay != nil {
		p.AllDay = *in.AllDay
	}
	if in.Location != nil {
		p.Location = strings.TrimSpace(*in.Location)
		if runeLen(p.Location) > 300 {
			return p, "location is longer than 300 characters"
		}
	}
	if in.Notes != nil {
		p.Notes = strings.TrimSpace(*in.Notes)
		if runeLen(p.Notes) > 2000 {
			return p, "notes are longer than 2000 characters"
		}
	}
	if in.ReminderMin != nil {
		if len(*in.ReminderMin) > 5 {
			return p, "at most 5 reminders"
		}
		seen := map[int]bool{}
		for _, r := range *in.ReminderMin {
			if r < 0 || r > 40320 {
				return p, "a reminder must be between 0 and 40320 minutes before the start"
			}
			if !seen[r] {
				seen[r] = true
				p.ReminderMin = append(p.ReminderMin, int32(r))
			}
		}
	}
	minD, maxD := in.FollowUpMinDays, in.FollowUpMaxDays
	if minD == nil && maxD != nil {
		minD = maxD
	}
	if maxD == nil && minD != nil {
		maxD = minD
	}
	if minD != nil {
		if *minD < 1 || *minD > 730 || *maxD < 1 || *maxD > 730 {
			return p, "follow-up days must be between 1 and 730"
		}
		if *minD > *maxD {
			return p, "the earliest follow-up day comes after the latest"
		}
		lo, hi := int32(*minD), int32(*maxD)
		p.FollowUpMinDays, p.FollowUpMaxDays = &lo, &hi
	}
	if in.FollowUpMode != nil {
		p.FollowUpMode = string(*in.FollowUpMode)
		if !followUpModes[p.FollowUpMode] {
			return p, "follow-up mode must be off, suggest or book"
		}
	}
	if p.FollowUpMode != "off" && p.FollowUpMinDays == nil {
		return p, "set when the next one is due before turning follow-ups on"
	}
	return p, ""
}

// patternNameTaken: names are unique per person regardless of case, because
// that is how the assistant looks them up ("Barber" and "barber" are one).
func (s *Server) patternNameTaken(ctx context.Context, userID uuid.UUID, name string, self uuid.UUID) (bool, error) {
	other, err := s.store.GetAssistantPatternByName(ctx, userID, name)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return other.ID != self, nil
}

// patternCalendarOK: a pattern may only name a calendar the caller can see.
// One they cannot see answers as missing, like everywhere else.
func (s *Server) patternCalendarOK(ctx context.Context, id *httpctx.Identity, calID *uuid.UUID) bool {
	if calID == nil {
		return true
	}
	_, found, _ := s.calendarAllowed(ctx, id, *calID, rbac.LevelView, "")
	return found
}

func (s *Server) ListAssistantPatterns(ctx context.Context, _ ListAssistantPatternsRequestObject) (ListAssistantPatternsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	rows, err := s.store.ListAssistantPatterns(ctx, id.User.ID)
	if err != nil {
		return nil, err
	}
	out := make(ListAssistantPatterns200JSONResponse, 0, len(rows))
	for _, p := range rows {
		out = append(out, toAPIPattern(p))
	}
	return out, nil
}

func (s *Server) CreateAssistantPattern(ctx context.Context, req CreateAssistantPatternRequestObject) (CreateAssistantPatternResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	p, msg := patternFromInput(req.Body)
	if msg != "" {
		return CreateAssistantPattern400JSONResponse{badReq(msg)}, nil
	}
	if !s.patternCalendarOK(ctx, id, p.CalendarID) {
		return CreateAssistantPattern400JSONResponse{badReq("no such calendar")}, nil
	}
	if taken, err := s.patternNameTaken(ctx, id.User.ID, p.Name, uuid.Nil); err != nil {
		return nil, err
	} else if taken {
		return CreateAssistantPattern409JSONResponse{ConflictJSONResponse(errBody("name_taken", store.ErrPatternNameTaken.Error()))}, nil
	}
	p.UserID, p.Source, p.Confirmed = id.User.ID, "user", true
	row, err := s.store.CreateAssistantPattern(ctx, p)
	switch {
	case errors.Is(err, store.ErrPatternNameTaken):
		return CreateAssistantPattern409JSONResponse{ConflictJSONResponse(errBody("name_taken", err.Error()))}, nil
	case errors.Is(err, store.ErrPatternLimit):
		return CreateAssistantPattern400JSONResponse{badReq(err.Error())}, nil
	case err != nil:
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.pattern_create", map[string]any{"patternId": row.ID})
	return CreateAssistantPattern201JSONResponse(toAPIPattern(*row)), nil
}

func (s *Server) UpdateAssistantPattern(ctx context.Context, req UpdateAssistantPatternRequestObject) (UpdateAssistantPatternResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	p, msg := patternFromInput(req.Body)
	if msg != "" {
		return UpdateAssistantPattern400JSONResponse{badReq(msg)}, nil
	}
	if _, err := s.store.GetAssistantPattern(ctx, id.User.ID, req.Id); errors.Is(err, store.ErrNotFound) {
		return UpdateAssistantPattern404JSONResponse{notFoundErr("event pattern")}, nil
	} else if err != nil {
		return nil, err
	}
	if !s.patternCalendarOK(ctx, id, p.CalendarID) {
		return UpdateAssistantPattern400JSONResponse{badReq("no such calendar")}, nil
	}
	if taken, err := s.patternNameTaken(ctx, id.User.ID, p.Name, req.Id); err != nil {
		return nil, err
	} else if taken {
		return UpdateAssistantPattern409JSONResponse{ConflictJSONResponse(errBody("name_taken", store.ErrPatternNameTaken.Error()))}, nil
	}
	// Saving is the person keeping it, also for one learned from the calendar.
	p.UserID, p.ID, p.Confirmed = id.User.ID, req.Id, true
	row, err := s.store.UpdateAssistantPattern(ctx, p)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return UpdateAssistantPattern404JSONResponse{notFoundErr("event pattern")}, nil
	case errors.Is(err, store.ErrPatternNameTaken):
		return UpdateAssistantPattern409JSONResponse{ConflictJSONResponse(errBody("name_taken", err.Error()))}, nil
	case err != nil:
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.pattern_update", map[string]any{"patternId": row.ID})
	return UpdateAssistantPattern200JSONResponse(toAPIPattern(*row)), nil
}

func (s *Server) DeleteAssistantPattern(ctx context.Context, req DeleteAssistantPatternRequestObject) (DeleteAssistantPatternResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	err := s.store.DeleteAssistantPattern(ctx, id.User.ID, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return DeleteAssistantPattern404JSONResponse{notFoundErr("event pattern")}, nil
	}
	if err != nil {
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.pattern_delete", map[string]any{"patternId": req.Id})
	return DeleteAssistantPattern204Response{}, nil
}

// ---- reminders --------------------------------------------------------------

// reminderSkew lets a reminder set for "now" through despite clock drift
// between the phone and the server.
const reminderSkew = 30 * time.Second

func toAPIReminder(r store.AssistantReminder) AssistantReminder {
	return AssistantReminder{
		Id: r.ID, DueAt: r.DueAt, Text: r.Text,
		Status: AssistantReminderStatus(r.Status), Source: AssistantReminderSource(r.Source),
		PatternId: r.PatternID, CreatedAt: r.CreatedAt, SentAt: r.SentAt,
	}
}

func (s *Server) ListAssistantReminders(ctx context.Context, _ ListAssistantRemindersRequestObject) (ListAssistantRemindersResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	rows, err := s.store.ListAssistantReminders(ctx, id.User.ID)
	if err != nil {
		return nil, err
	}
	out := make(ListAssistantReminders200JSONResponse, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAPIReminder(r))
	}
	return out, nil
}

func (s *Server) CreateAssistantReminder(ctx context.Context, req CreateAssistantReminderRequestObject) (CreateAssistantReminderResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if req.Body == nil {
		return CreateAssistantReminder400JSONResponse{badReq("body required")}, nil
	}
	text := strings.TrimSpace(req.Body.Text)
	switch {
	case text == "":
		return CreateAssistantReminder400JSONResponse{badReq("text is required")}, nil
	case runeLen(text) > 500:
		return CreateAssistantReminder400JSONResponse{badReq("text is longer than 500 characters")}, nil
	case req.Body.DueAt.Before(time.Now().Add(-reminderSkew)):
		return CreateAssistantReminder400JSONResponse{badReq("the reminder time has already passed")}, nil
	case req.Body.DueAt.After(time.Now().AddDate(5, 0, 0)):
		return CreateAssistantReminder400JSONResponse{badReq("the reminder time is more than five years away")}, nil
	}
	row, err := s.store.CreateAssistantReminder(ctx, store.AssistantReminder{
		UserID: id.User.ID, DueAt: req.Body.DueAt, Text: text, Source: "user",
	})
	if errors.Is(err, store.ErrReminderLimit) {
		return CreateAssistantReminder400JSONResponse{badReq(err.Error())}, nil
	}
	if err != nil {
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.reminder_create", map[string]any{"reminderId": row.ID, "dueAt": row.DueAt})
	return CreateAssistantReminder201JSONResponse(toAPIReminder(*row)), nil
}

func (s *Server) CancelAssistantReminder(ctx context.Context, req CancelAssistantReminderRequestObject) (CancelAssistantReminderResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	err := s.store.CancelAssistantReminder(ctx, id.User.ID, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return CancelAssistantReminder404JSONResponse{notFoundErr("pending reminder")}, nil
	}
	if err != nil {
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.reminder_cancel", map[string]any{"reminderId": req.Id})
	return CancelAssistantReminder204Response{}, nil
}

// ---- routines ---------------------------------------------------------------

func toAPIRoutine(r store.AssistantRoutine) AssistantRoutine {
	return AssistantRoutine{
		Id: r.ID, Name: r.Name, Prompt: r.Prompt, Schedule: r.Schedule,
		ScheduleText: assistant.ScheduleText(r.Schedule), Timezone: r.Timezone, Enabled: r.Enabled,
		NextRunAt: r.NextRunAt, LastRunAt: r.LastRunAt,
		LastStatus: AssistantRoutineLastStatus(r.LastStatus), LastOutput: r.LastOutput,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// routineFromInput validates the body and works out the next run (none while
// the routine is off).
func routineFromInput(in *AssistantRoutineInput, now time.Time) (store.AssistantRoutine, string) {
	if in == nil {
		return store.AssistantRoutine{}, "body required"
	}
	r := store.AssistantRoutine{
		Name:     strings.TrimSpace(in.Name),
		Prompt:   strings.TrimSpace(in.Prompt),
		Schedule: strings.Join(strings.Fields(in.Schedule), " "),
		Enabled:  true,
	}
	if in.Timezone != nil {
		r.Timezone = strings.TrimSpace(*in.Timezone)
	}
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
	}
	switch {
	case r.Name == "":
		return r, "name is required"
	case runeLen(r.Name) > 80:
		return r, "name is longer than 80 characters"
	case r.Prompt == "":
		return r, "say what the routine should do"
	case runeLen(r.Prompt) > 2000:
		return r, "the instructions are longer than 2000 characters"
	case len(r.Timezone) > 64:
		return r, "time zone is longer than 64 characters"
	}
	if err := assistant.ValidateRoutineSchedule(r.Schedule, r.Timezone); err != nil {
		return r, err.Error()
	}
	if r.Enabled {
		next, err := assistant.RoutineNextRun(r.Schedule, r.Timezone, now)
		if err != nil {
			return r, err.Error()
		}
		r.NextRunAt = &next
	}
	return r, ""
}

func (s *Server) ListAssistantRoutines(ctx context.Context, _ ListAssistantRoutinesRequestObject) (ListAssistantRoutinesResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	rows, err := s.store.ListAssistantRoutines(ctx, id.User.ID)
	if err != nil {
		return nil, err
	}
	out := make(ListAssistantRoutines200JSONResponse, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAPIRoutine(r))
	}
	return out, nil
}

func (s *Server) CreateAssistantRoutine(ctx context.Context, req CreateAssistantRoutineRequestObject) (CreateAssistantRoutineResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	r, msg := routineFromInput(req.Body, time.Now())
	if msg != "" {
		return CreateAssistantRoutine400JSONResponse{badReq(msg)}, nil
	}
	r.UserID = id.User.ID
	row, err := s.store.CreateAssistantRoutine(ctx, r)
	if errors.Is(err, store.ErrRoutineLimit) {
		return CreateAssistantRoutine400JSONResponse{badReq(err.Error())}, nil
	}
	if err != nil {
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.routine_create", map[string]any{"routineId": row.ID, "schedule": row.Schedule, "enabled": row.Enabled})
	return CreateAssistantRoutine201JSONResponse(toAPIRoutine(*row)), nil
}

func (s *Server) UpdateAssistantRoutine(ctx context.Context, req UpdateAssistantRoutineRequestObject) (UpdateAssistantRoutineResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	r, msg := routineFromInput(req.Body, time.Now())
	if msg != "" {
		return UpdateAssistantRoutine400JSONResponse{badReq(msg)}, nil
	}
	r.UserID, r.ID = id.User.ID, req.Id
	row, err := s.store.UpdateAssistantRoutine(ctx, r)
	if errors.Is(err, store.ErrNotFound) {
		return UpdateAssistantRoutine404JSONResponse{notFoundErr("routine")}, nil
	}
	if err != nil {
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.routine_update", map[string]any{"routineId": row.ID, "schedule": row.Schedule, "enabled": row.Enabled})
	return UpdateAssistantRoutine200JSONResponse(toAPIRoutine(*row)), nil
}

func (s *Server) DeleteAssistantRoutine(ctx context.Context, req DeleteAssistantRoutineRequestObject) (DeleteAssistantRoutineResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	err := s.store.DeleteAssistantRoutine(ctx, id.User.ID, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return DeleteAssistantRoutine404JSONResponse{notFoundErr("routine")}, nil
	}
	if err != nil {
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.routine_delete", map[string]any{"routineId": req.Id})
	return DeleteAssistantRoutine204Response{}, nil
}

func (s *Server) RunAssistantRoutine(ctx context.Context, req RunAssistantRoutineRequestObject) (RunAssistantRoutineResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if _, err := s.store.GetAssistantRoutine(ctx, id.User.ID, req.Id); errors.Is(err, store.ErrNotFound) {
		return RunAssistantRoutine404JSONResponse{notFoundErr("routine")}, nil
	} else if err != nil {
		return nil, err
	}
	entry, err := s.RunRoutineNow(ctx, id.User.ID, req.Id)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return RunAssistantRoutine404JSONResponse{notFoundErr("routine")}, nil
	case errors.Is(err, ErrRoutineBusy):
		return RunAssistantRoutine409JSONResponse{ConflictJSONResponse(errBody("busy", err.Error()))}, nil
	case err != nil:
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.routine_run", map[string]any{"routineId": req.Id})
	return RunAssistantRoutine200JSONResponse(toAPIProactive(*entry)), nil
}

// ---- proactive preferences and feed ----------------------------------------

var clockRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func toAPIProactivePrefs(p store.AssistantProactivePrefs) AssistantProactivePrefs {
	return AssistantProactivePrefs{
		Enabled: p.Enabled, FollowUps: p.FollowUps, EventHeadsUp: p.EventHeadsUp,
		HeadsUpMinutes: p.HeadsUpMinutes, MorningBrief: p.MorningBrief,
		MorningBriefTime: p.MorningBriefTime, QuietStart: p.QuietStart, QuietEnd: p.QuietEnd,
		MaxPerDay: p.MaxPerDay, Initiatives: &p.Initiatives,
	}
}

func (s *Server) GetAssistantProactivePrefs(ctx context.Context, _ GetAssistantProactivePrefsRequestObject) (GetAssistantProactivePrefsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	p, err := s.store.GetAssistantProactivePrefs(ctx, id.User.ID)
	if err != nil {
		return nil, err
	}
	return GetAssistantProactivePrefs200JSONResponse(toAPIProactivePrefs(p)), nil
}

func validProactivePrefs(b *AssistantProactivePrefs) string {
	if b == nil {
		return "body required"
	}
	for name, v := range map[string]string{
		"morning brief time": b.MorningBriefTime, "quiet hours start": b.QuietStart, "quiet hours end": b.QuietEnd,
	} {
		if !clockRe.MatchString(v) {
			return fmt.Sprintf("%s must be a time like 07:30", name)
		}
	}
	if b.HeadsUpMinutes < 5 || b.HeadsUpMinutes > 1440 {
		return "the heads-up must come between 5 and 1440 minutes before"
	}
	if b.MaxPerDay < 1 || b.MaxPerDay > 50 {
		return "the daily cap must be between 1 and 50"
	}
	return ""
}

func (s *Server) PutAssistantProactivePrefs(ctx context.Context, req PutAssistantProactivePrefsRequestObject) (PutAssistantProactivePrefsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if msg := validProactivePrefs(req.Body); msg != "" {
		return PutAssistantProactivePrefs400JSONResponse{badReq(msg)}, nil
	}
	b := req.Body
	// An older client does not know about initiatives: keep what is stored.
	current, err := s.store.GetAssistantProactivePrefs(ctx, id.User.ID)
	if err != nil {
		return nil, err
	}
	initiatives := current.Initiatives
	if b.Initiatives != nil {
		initiatives = *b.Initiatives
	}
	saved, err := s.store.PutAssistantProactivePrefs(ctx, store.AssistantProactivePrefs{
		UserID: id.User.ID, Enabled: b.Enabled, FollowUps: b.FollowUps, EventHeadsUp: b.EventHeadsUp,
		HeadsUpMinutes: b.HeadsUpMinutes, MorningBrief: b.MorningBrief, MorningBriefTime: b.MorningBriefTime,
		QuietStart: b.QuietStart, QuietEnd: b.QuietEnd, MaxPerDay: b.MaxPerDay, Initiatives: initiatives,
	})
	if err != nil {
		return nil, err
	}
	s.auditAssistant(ctx, id, "assistant.proactive_prefs", map[string]any{
		"enabled": saved.Enabled, "followUps": saved.FollowUps, "eventHeadsUp": saved.EventHeadsUp,
		"morningBrief": saved.MorningBrief, "maxPerDay": saved.MaxPerDay, "initiatives": saved.Initiatives,
	})
	return PutAssistantProactivePrefs200JSONResponse(toAPIProactivePrefs(saved)), nil
}

func toAPIProactive(e store.AssistantProactiveEntry) AssistantProactiveEntry {
	return AssistantProactiveEntry{
		Id: e.ID, Kind: AssistantProactiveEntryKind(e.Kind), Title: e.Title, Text: e.Text,
		Conversation: e.Conversation, SentAt: e.SentAt, ReadAt: e.ReadAt,
	}
}

func (s *Server) ListAssistantProactiveFeed(ctx context.Context, req ListAssistantProactiveFeedRequestObject) (ListAssistantProactiveFeedResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	limit := 50
	if req.Params.Limit != nil && *req.Params.Limit >= 1 && *req.Params.Limit <= 200 {
		limit = *req.Params.Limit
	}
	rows, err := s.store.ListAssistantProactive(ctx, id.User.ID, limit)
	if err != nil {
		return nil, err
	}
	out := make(ListAssistantProactiveFeed200JSONResponse, 0, len(rows))
	for _, e := range rows {
		out = append(out, toAPIProactive(e))
	}
	return out, nil
}

func (s *Server) MarkAssistantProactiveRead(ctx context.Context, req MarkAssistantProactiveReadRequestObject) (MarkAssistantProactiveReadResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	err := s.store.MarkAssistantProactiveRead(ctx, id.User.ID, req.Id)
	if errors.Is(err, store.ErrNotFound) {
		return MarkAssistantProactiveRead404JSONResponse{notFoundErr("message")}, nil
	}
	if err != nil {
		return nil, err
	}
	return MarkAssistantProactiveRead204Response{}, nil
}
