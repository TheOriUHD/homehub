package api

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TheOriUHD/homehub/internal/audit"
	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/store"
)

// Database-backed: run with HOMEHUB_DATABASE_URL set. One person's assistant
// memory, patterns, reminders, routines and proactive messages are theirs
// alone: another signed-in user gets 404 for every id, sees none of them in
// their lists, and cannot point a pattern at a calendar they cannot see.

type memFixture struct {
	s  *Server
	st *store.Store
}

func newMemFixture(t *testing.T) *memFixture {
	t.Helper()
	dsn := os.Getenv("HOMEHUB_DATABASE_URL")
	if dsn == "" {
		t.Skip("HOMEHUB_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	st := store.New(pool)
	logger := slog.New(slog.DiscardHandler)
	return &memFixture{
		s:  &Server{store: st, rbac: rbac.NewEngine(st), audit: audit.New(st, logger), logger: logger},
		st: st,
	}
}

func (f *memFixture) user(t *testing.T, grants ...store.GrantSpec) (context.Context, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	u, err := f.st.CreateUser(ctx, "mem-"+uuid.NewString()[:8], "Probe", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = f.st.Pool().Exec(context.Background(), `delete from users where id = $1`, u.ID) })
	if len(grants) > 0 {
		if err := f.st.ReplaceUserGrants(ctx, u.ID, grants); err != nil {
			t.Fatal(err)
		}
	}
	return httpctx.WithIdentity(ctx, &httpctx.Identity{User: u, SessionID: uuid.New()}), u.ID
}

func want[T any](t *testing.T, what string, got any) T {
	t.Helper()
	v, ok := got.(T)
	if !ok {
		t.Fatalf("%s: got %T %+v", what, got, got)
	}
	return v
}

func TestAssistantMemoryIsPerUser(t *testing.T) {
	f := newMemFixture(t)
	a, aID := f.user(t)
	b, _ := f.user(t)
	s := f.s

	// A's rows, through the same handlers the app uses.
	subject := "driving"
	mres, err := s.CreateAssistantMemory(a, CreateAssistantMemoryRequestObject{Body: &AssistantMemoryInput{
		Kind: "fact", Subject: &subject, Content: "Driving lessons are 90 minutes at the school on Main Street",
	}})
	if err != nil {
		t.Fatal(err)
	}
	mem := want[CreateAssistantMemory201JSONResponse](t, "create memory", mres)
	if mem.Source != "user" {
		t.Fatalf("a memory saved by hand should say so, got %q", mem.Source)
	}

	dur, minD, maxD := 90, 28, 42
	mode := AssistantEventPatternInputFollowUpMode("suggest")
	pres, err := s.CreateAssistantPattern(a, CreateAssistantPatternRequestObject{Body: &AssistantEventPatternInput{
		Name: "barber", Title: "Barber", DurationMin: &dur, FollowUpMinDays: &minD, FollowUpMaxDays: &maxD, FollowUpMode: &mode,
	}})
	if err != nil {
		t.Fatal(err)
	}
	pat := want[CreateAssistantPattern201JSONResponse](t, "create pattern", pres)
	if !pat.Confirmed || pat.Source != "user" {
		t.Fatalf("a pattern made by hand is confirmed: %+v", pat)
	}
	last := time.Now().Add(-24 * time.Hour).Truncate(time.Second)
	if err := f.st.SetAssistantPatternStats(context.Background(), aID, pat.Id, 1, &last); err != nil {
		t.Fatal(err)
	}

	rres, err := s.CreateAssistantReminder(a, CreateAssistantReminderRequestObject{Body: &CreateAssistantReminderJSONRequestBody{
		DueAt: time.Now().Add(time.Hour), Text: "Call the garage",
	}})
	if err != nil {
		t.Fatal(err)
	}
	rem := want[CreateAssistantReminder201JSONResponse](t, "create reminder", rres)

	tres, err := s.CreateAssistantRoutine(a, CreateAssistantRoutineRequestObject{Body: &AssistantRoutineInput{
		Name: "Weekly review", Prompt: "Summarise my week", Schedule: "0 18 * * 0",
	}})
	if err != nil {
		t.Fatal(err)
	}
	rt := want[CreateAssistantRoutine201JSONResponse](t, "create routine", tres)
	if rt.NextRunAt == nil || rt.ScheduleText != "Sundays at 18:00" {
		t.Fatalf("routine schedule not worked out: %+v", rt)
	}

	entry, ok, err := f.st.ClaimAssistantProactive(context.Background(), store.AssistantProactiveEntry{
		UserID: aID, Kind: "brief", Ref: "test-" + uuid.NewString(), Title: "Morning", Text: "Good morning", Conversation: "p-test",
	})
	if err != nil || !ok {
		t.Fatalf("seed proactive entry: %v %v", ok, err)
	}

	// B sees none of it.
	if res, _ := s.ListAssistantMemories(b, ListAssistantMemoriesRequestObject{}); len(want[ListAssistantMemories200JSONResponse](t, "B memories", res)) != 0 {
		t.Fatal("B listed A's memories")
	}
	if res, _ := s.ListAssistantPatterns(b, ListAssistantPatternsRequestObject{}); len(want[ListAssistantPatterns200JSONResponse](t, "B patterns", res)) != 0 {
		t.Fatal("B listed A's patterns")
	}
	if res, _ := s.ListAssistantReminders(b, ListAssistantRemindersRequestObject{}); len(want[ListAssistantReminders200JSONResponse](t, "B reminders", res)) != 0 {
		t.Fatal("B listed A's reminders")
	}
	if res, _ := s.ListAssistantRoutines(b, ListAssistantRoutinesRequestObject{}); len(want[ListAssistantRoutines200JSONResponse](t, "B routines", res)) != 0 {
		t.Fatal("B listed A's routines")
	}
	if res, _ := s.ListAssistantProactiveFeed(b, ListAssistantProactiveFeedRequestObject{}); len(want[ListAssistantProactiveFeed200JSONResponse](t, "B feed", res)) != 0 {
		t.Fatal("B listed A's proactive messages")
	}

	// And cannot touch any of it by id.
	res1, _ := s.UpdateAssistantMemory(b, UpdateAssistantMemoryRequestObject{Id: mem.Id, Body: &AssistantMemoryInput{Kind: "fact", Content: "overwritten"}})
	want[UpdateAssistantMemory404JSONResponse](t, "B update A's memory", res1)
	res2, _ := s.DeleteAssistantMemory(b, DeleteAssistantMemoryRequestObject{Id: mem.Id})
	want[DeleteAssistantMemory404JSONResponse](t, "B delete A's memory", res2)
	res3, _ := s.UpdateAssistantPattern(b, UpdateAssistantPatternRequestObject{Id: pat.Id, Body: &AssistantEventPatternInput{Name: "x", Title: "x"}})
	want[UpdateAssistantPattern404JSONResponse](t, "B update A's pattern", res3)
	res4, _ := s.DeleteAssistantPattern(b, DeleteAssistantPatternRequestObject{Id: pat.Id})
	want[DeleteAssistantPattern404JSONResponse](t, "B delete A's pattern", res4)
	res5, _ := s.CancelAssistantReminder(b, CancelAssistantReminderRequestObject{Id: rem.Id})
	want[CancelAssistantReminder404JSONResponse](t, "B cancel A's reminder", res5)
	res6, _ := s.UpdateAssistantRoutine(b, UpdateAssistantRoutineRequestObject{Id: rt.Id, Body: &AssistantRoutineInput{Name: "x", Prompt: "x", Schedule: "0 9 * * *"}})
	want[UpdateAssistantRoutine404JSONResponse](t, "B update A's routine", res6)
	res7, _ := s.RunAssistantRoutine(b, RunAssistantRoutineRequestObject{Id: rt.Id})
	want[RunAssistantRoutine404JSONResponse](t, "B run A's routine", res7)
	res8, _ := s.DeleteAssistantRoutine(b, DeleteAssistantRoutineRequestObject{Id: rt.Id})
	want[DeleteAssistantRoutine404JSONResponse](t, "B delete A's routine", res8)
	res9, _ := s.MarkAssistantProactiveRead(b, MarkAssistantProactiveReadRequestObject{Id: entry.ID})
	want[MarkAssistantProactiveRead404JSONResponse](t, "B mark A's message read", res9)

	// A's rows are untouched, and A's own list shows the follow-up window.
	got, err := f.st.GetAssistantMemory(context.Background(), aID, mem.Id)
	if err != nil || got.Content != mem.Content {
		t.Fatalf("A's memory changed: %+v %v", got, err)
	}
	pl := want[ListAssistantPatterns200JSONResponse](t, "A patterns", must(s.ListAssistantPatterns(a, ListAssistantPatternsRequestObject{})))
	if len(pl) != 1 || pl[0].NextDueFrom == nil || !pl[0].NextDueFrom.Equal(last.AddDate(0, 0, 28)) || !pl[0].NextDueUntil.Equal(last.AddDate(0, 0, 42)) {
		t.Fatalf("follow-up window: %+v", pl)
	}
	if len(want[ListAssistantReminders200JSONResponse](t, "A reminders", must(s.ListAssistantReminders(a, ListAssistantRemindersRequestObject{})))) != 1 {
		t.Fatal("A's reminder gone")
	}
	if len(want[ListAssistantRoutines200JSONResponse](t, "A routines", must(s.ListAssistantRoutines(a, ListAssistantRoutinesRequestObject{})))) != 1 {
		t.Fatal("A's routine gone")
	}
	want[MarkAssistantProactiveRead204Response](t, "A marks own message", must(s.MarkAssistantProactiveRead(a, MarkAssistantProactiveReadRequestObject{Id: entry.ID})))
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestAssistantPatternCalendarMustBeVisible(t *testing.T) {
	f := newMemFixture(t)
	ctx := context.Background()
	cal, err := f.st.CreateCalendar(ctx, store.Calendar{Name: "Probe " + uuid.NewString()[:8], Color: "#4797ff", Kind: "local", Settings: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = f.st.DeleteCalendar(context.Background(), cal.ID) })

	blind, _ := f.user(t)
	seeing, _ := f.user(t, store.GrantSpec{Selector: calendarResource(cal.ID), Levels: []string{"view"}, Effect: "allow"})
	calID := cal.ID

	res, err := f.s.CreateAssistantPattern(blind, CreateAssistantPatternRequestObject{Body: &AssistantEventPatternInput{
		Name: "dentist", Title: "Dentist", CalendarId: &calID,
	}})
	if err != nil {
		t.Fatal(err)
	}
	want[CreateAssistantPattern400JSONResponse](t, "pattern on an unseen calendar", res)

	res, err = f.s.CreateAssistantPattern(seeing, CreateAssistantPatternRequestObject{Body: &AssistantEventPatternInput{
		Name: "dentist", Title: "Dentist", CalendarId: &calID,
	}})
	if err != nil {
		t.Fatal(err)
	}
	want[CreateAssistantPattern201JSONResponse](t, "pattern on a visible calendar", res)

	dup, _ := f.s.CreateAssistantPattern(seeing, CreateAssistantPatternRequestObject{Body: &AssistantEventPatternInput{Name: "Dentist", Title: "Again"}})
	want[CreateAssistantPattern409JSONResponse](t, "duplicate name", dup)
}

func TestAssistantInputValidation(t *testing.T) {
	f := newMemFixture(t)
	a, _ := f.user(t)
	past, _ := f.s.CreateAssistantReminder(a, CreateAssistantReminderRequestObject{Body: &CreateAssistantReminderJSONRequestBody{
		DueAt: time.Now().Add(-time.Hour), Text: "too late",
	}})
	want[CreateAssistantReminder400JSONResponse](t, "reminder in the past", past)

	skew, _ := f.s.CreateAssistantReminder(a, CreateAssistantReminderRequestObject{Body: &CreateAssistantReminderJSONRequestBody{
		DueAt: time.Now().Add(-10 * time.Second), Text: "just now",
	}})
	want[CreateAssistantReminder201JSONResponse](t, "reminder within clock skew", skew)

	often, _ := f.s.CreateAssistantRoutine(a, CreateAssistantRoutineRequestObject{Body: &AssistantRoutineInput{
		Name: "spam", Prompt: "ping", Schedule: "* * * * *",
	}})
	want[CreateAssistantRoutine400JSONResponse](t, "every-minute routine", often)

	off := false
	disabled := want[CreateAssistantRoutine201JSONResponse](t, "disabled routine", must(f.s.CreateAssistantRoutine(a, CreateAssistantRoutineRequestObject{Body: &AssistantRoutineInput{
		Name: "off", Prompt: "ping", Schedule: "0 9 * * 1-5", Enabled: &off,
	}})))
	if disabled.NextRunAt != nil {
		t.Fatal("a disabled routine has no next run")
	}

	mode := AssistantEventPatternInputFollowUpMode("book")
	noWindow, _ := f.s.CreateAssistantPattern(a, CreateAssistantPatternRequestObject{Body: &AssistantEventPatternInput{
		Name: "x", Title: "x", FollowUpMode: &mode,
	}})
	want[CreateAssistantPattern400JSONResponse](t, "follow-up without interval", noWindow)

	prefs := AssistantProactivePrefs{Enabled: true, HeadsUpMinutes: 60, MorningBriefTime: "7:30", QuietStart: "22:00", QuietEnd: "07:00", MaxPerDay: 8}
	bad, _ := f.s.PutAssistantProactivePrefs(a, PutAssistantProactivePrefsRequestObject{Body: &prefs})
	want[PutAssistantProactivePrefs400JSONResponse](t, "bad clock", bad)
	prefs.MorningBriefTime = "07:30"
	want[PutAssistantProactivePrefs200JSONResponse](t, "good prefs", must(f.s.PutAssistantProactivePrefs(a, PutAssistantProactivePrefsRequestObject{Body: &prefs})))

	if _, err := f.s.ListAssistantMemories(context.Background(), ListAssistantMemoriesRequestObject{}); err != ErrUnauthenticated {
		t.Fatalf("no session: %v", err)
	}
}
