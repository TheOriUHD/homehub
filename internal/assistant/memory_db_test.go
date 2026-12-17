package assistant

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TheOriUHD/homehub/internal/db"
	"github.com/TheOriUHD/homehub/internal/store"
)

// The assistant's long-term side against a real database: pattern filling
// in create_calendar_event, the calendar learner, follow-up slots, and the
// rule that matters most, that one person's assistant can never see or
// change another person's memories, patterns, reminders or routines.
// Database-backed: run with HOMEHUB_DATABASE_URL set (migrated on first use).
// Everything seeded is removed after.

var migrateOnce sync.Once

func brainStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("HOMEHUB_DATABASE_URL")
	if dsn == "" {
		t.Skip("HOMEHUB_DATABASE_URL not set")
	}
	var merr error
	migrateOnce.Do(func() {
		merr = db.Migrate(context.Background(), dsn, slog.New(slog.NewTextHandler(io.Discard, nil)))
	})
	if merr != nil {
		t.Fatalf("migrate: %v", merr)
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return store.New(pool)
}

// probeUser makes a throwaway disabled user; its rows go with it.
func probeUser(t *testing.T, st *store.Store) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	err := st.Pool().QueryRow(ctx,
		`insert into users (username, display_name, password_hash, status)
		 values ($1, 'Brain probe', 'x', 'disabled') returning id`, "test-probe-"+uuid.NewString()[:8]).Scan(&id)
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() { _, _ = st.Pool().Exec(context.Background(), `delete from users where id = $1`, id) })
	return id
}

func probeCalendar(t *testing.T, st *store.Store, name, kind string) store.Calendar {
	t.Helper()
	cal, err := st.CreateCalendar(context.Background(), store.Calendar{
		Name: name + "-" + uuid.NewString()[:6], Kind: kind, Color: "#888888", Settings: json.RawMessage(`{}`),
	})
	if err != nil {
		t.Fatalf("seed calendar: %v", err)
	}
	t.Cleanup(func() { _, _ = st.DeleteCalendar(context.Background(), cal.ID) })
	return *cal
}

func probeEvent(t *testing.T, st *store.Store, cal uuid.UUID, title, loc string, start time.Time, dur time.Duration, allDay bool, rrule string) {
	t.Helper()
	_, err := st.CreateCalendarEvent(context.Background(), store.CalendarEvent{
		CalendarID: cal, UID: uuid.NewString(), Title: title, Location: loc,
		StartsAt: start, EndsAt: start.Add(dur), AllDay: allDay, RRule: rrule, Exdates: []time.Time{},
	})
	if err != nil {
		t.Fatalf("seed event: %v", err)
	}
}

// grant gives the user view on exactly these calendars.
func grant(t *testing.T, st *store.Store, user uuid.UUID, cals ...store.Calendar) {
	t.Helper()
	specs := make([]store.GrantSpec, 0, len(cals))
	for _, c := range cals {
		specs = append(specs, store.GrantSpec{Selector: "calendar/" + c.ID.String(), Levels: []string{"view", "control"}, Effect: "allow"})
	}
	if err := st.ReplaceUserGrants(context.Background(), user, specs); err != nil {
		t.Fatalf("grant: %v", err)
	}
}

// accessFor sees only the given calendars, the way the API's closure would.
func accessFor(user uuid.UUID, cals ...store.Calendar) Access {
	ok := map[string]bool{}
	for _, c := range cals {
		ok["calendar/"+c.ID.String()] = true
	}
	return Access{UserID: user, DisplayName: "Probe", Can: func(res, _ string) bool { return ok[res] }}
}

type capturedCall struct {
	bodies []map[string]any
}

func (c *capturedCall) fn(_ context.Context, method, path string, body any) (int, []byte) {
	raw, _ := json.Marshal(body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	c.bodies = append(c.bodies, m)
	return 201, []byte(`{}`)
}

func run(t *testing.T, tb *Toolbox, access Access, name string, args map[string]any) (map[string]any, error) {
	t.Helper()
	raw, _ := json.Marshal(args)
	out, err := tb.RunTool(context.Background(), access, name, raw)
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(out)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m, nil
}

func mustRun(t *testing.T, tb *Toolbox, access Access, name string, args map[string]any) map[string]any {
	t.Helper()
	m, err := run(t, tb, access, name, args)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return m
}

// "I got a driving lesson on Tuesday at 3" becomes a complete event.
func TestCreateEventFillsFromPattern(t *testing.T) {
	st := brainStore(t)
	user := probeUser(t, st)
	other := probeCalendar(t, st, "test-probe-home", "local")
	school := probeCalendar(t, st, "test-probe-school", "local")
	access := accessFor(user, other, school)
	call := &capturedCall{}
	tb := &Toolbox{Store: st, Call: call.fn}

	mustRun(t, tb, access, "save_event_pattern", map[string]any{
		"name": "Driving lesson", "title": "Fahrstunde", "matchTerms": []string{"Fahrstunde"},
		"durationMin": 90, "location": "Fahrschule Weber, Hauptstr. 1", "calendar": school.Name,
		"notes": "bring the learner's permit",
	})

	res := mustRun(t, tb, access, "create_calendar_event", map[string]any{"title": "driving lesson", "start": "2027-01-12 15:00"})
	if len(call.bodies) != 1 {
		t.Fatalf("expected one create call, got %d", len(call.bodies))
	}
	ev := call.bodies[0]["event"].(map[string]any)
	if ev["title"] != "Fahrstunde" {
		t.Errorf("title = %v, want the pattern's title", ev["title"])
	}
	if ev["location"] != "Fahrschule Weber, Hauptstr. 1" || ev["description"] != "bring the learner's permit" {
		t.Errorf("location/notes not filled: %v / %v", ev["location"], ev["description"])
	}
	start, _ := time.Parse(time.RFC3339, ev["startsAt"].(string))
	end, _ := time.Parse(time.RFC3339, ev["endsAt"].(string))
	if end.Sub(start) != 90*time.Minute {
		t.Errorf("duration = %s, want 90m", end.Sub(start))
	}
	if call.bodies[0]["calendarId"] != school.ID.String() {
		t.Errorf("calendar = %v, want the pattern's", call.bodies[0]["calendarId"])
	}
	if res["pattern"] != "Driving lesson" || res["filledFromPattern"] == nil {
		t.Errorf("result must say which pattern filled what: %v", res)
	}
	p, err := st.GetAssistantPatternByName(context.Background(), user, "Driving lesson")
	if err != nil || p.Occurrences != 1 || p.LastOccurrence == nil || !p.LastOccurrence.Equal(start) {
		t.Fatalf("occurrence not recorded: %+v %v", p, err)
	}

	// What the model does pass wins; the rest still comes from the pattern.
	mustRun(t, tb, access, "create_calendar_event", map[string]any{
		"title": "Fahrstunde Autobahn", "start": "2027-01-19 15:00", "end": "2027-01-19 17:00",
		"location": "Treffpunkt Bahnhof", "calendar": other.Name,
	})
	ev = call.bodies[1]["event"].(map[string]any)
	if ev["title"] != "Fahrstunde Autobahn" || ev["location"] != "Treffpunkt Bahnhof" {
		t.Errorf("explicit fields overwritten: %v", ev)
	}
	if call.bodies[1]["calendarId"] != other.ID.String() {
		t.Errorf("explicit calendar overwritten")
	}
	if ev["description"] != "bring the learner's permit" {
		t.Errorf("unpassed notes not filled: %v", ev["description"])
	}
	start, _ = time.Parse(time.RFC3339, ev["startsAt"].(string))
	end, _ = time.Parse(time.RFC3339, ev["endsAt"].(string))
	if end.Sub(start) != 2*time.Hour {
		t.Errorf("explicit end ignored: %s", end.Sub(start))
	}

	// No pattern, no change from the old behaviour.
	mustRun(t, tb, access, "create_calendar_event", map[string]any{"title": "Lunch with Sam", "start": "2027-01-20 12:00"})
	ev = call.bodies[2]["event"].(map[string]any)
	start, _ = time.Parse(time.RFC3339, ev["startsAt"].(string))
	end, _ = time.Parse(time.RFC3339, ev["endsAt"].(string))
	if end.Sub(start) != time.Hour || ev["location"] != "" {
		t.Errorf("an unrelated event was filled: %v", ev)
	}

	// A named pattern that does not exist is an error, not a silent default.
	if _, err := run(t, tb, access, "create_calendar_event", map[string]any{"pattern": "Opera", "start": "2027-01-21 19:00"}); err == nil {
		t.Error("an unknown pattern must be refused")
	}
}

// The learner finds the haircut rhythm, leaves holidays, series and other
// people's calendars alone, and never rewrites a confirmed pattern.
func TestLearnPatterns(t *testing.T) {
	st := brainStore(t)
	ctx := context.Background()
	user := probeUser(t, st)
	mine := probeCalendar(t, st, "test-probe-mine", "local")
	hidden := probeCalendar(t, st, "test-probe-hidden", "local")
	trash := probeCalendar(t, st, "test-probe-muell", "trash")
	grant(t, st, user, mine, trash)

	now := time.Now()
	base := time.Date(now.Year(), now.Month(), now.Day(), 10, 0, 0, 0, time.Local)
	// Barber every ~5 weeks at the same place, mostly.
	for i, gap := range []int{-180, -145, -110, -75, -40} {
		loc := "Salon Kurz"
		if i == 2 {
			loc = ""
		}
		probeEvent(t, st, mine.ID, "Barber", loc, base.AddDate(0, 0, gap), 45*time.Minute, false, "")
	}
	// Fahrstunde, numbered, irregular: a pattern without a follow-up.
	for i, gap := range []int{-60, -55, -30, -4} {
		probeEvent(t, st, mine.ID, "Fahrstunde "+string(rune('1'+i)), "Fahrschule", base.AddDate(0, 0, gap), 90*time.Minute, false, "")
	}
	// Holidays, a weekly series and a multi-day trip: none of them patterns.
	for _, gap := range []int{-300, -200, -100} {
		probeEvent(t, st, mine.ID, "Weihnachten", "", base.AddDate(0, 0, gap), 24*time.Hour, true, "")
		probeEvent(t, st, mine.ID, "Holiday trip", "", base.AddDate(0, 0, gap+3), 72*time.Hour, true, "")
	}
	probeEvent(t, st, mine.ID, "Standup", "", base.AddDate(0, 0, -90), 15*time.Minute, false, "FREQ=WEEKLY")
	// A calendar the user may not see, and one they may see but is a trash schedule.
	for _, gap := range []int{-90, -60, -30, -1} {
		probeEvent(t, st, hidden.ID, "Board meeting", "HQ", base.AddDate(0, 0, gap), time.Hour, false, "")
		probeEvent(t, st, trash.ID, "Restmüll", "", base.AddDate(0, 0, gap), 24*time.Hour, true, "")
	}
	// A confirmed pattern the person set up, which the calendar disagrees with.
	for _, gap := range []int{-50, -20, -2} {
		probeEvent(t, st, mine.ID, "Dentist", "Somewhere else", base.AddDate(0, 0, gap), 30*time.Minute, false, "")
	}
	dentist, err := st.CreateAssistantPattern(ctx, store.AssistantEventPattern{
		UserID: user, Name: "Dentist", Title: "Dentist", DurationMin: 60, Location: "Dr. Zahn", Source: "user", Confirmed: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	added, err := LearnPatterns(ctx, st, user)
	if err != nil {
		t.Fatalf("learn: %v", err)
	}
	if added != 2 {
		t.Errorf("added = %d, want 2 (Barber, Fahrstunde)", added)
	}
	pats, _ := st.ListAssistantPatterns(ctx, user)
	byName := map[string]store.AssistantEventPattern{}
	for _, p := range pats {
		byName[p.Name] = p
	}
	for _, never := range []string{"Board meeting", "Weihnachten", "Holiday trip", "Standup", "Restmüll"} {
		if _, ok := byName[never]; ok {
			t.Errorf("%q must not be learned", never)
		}
	}
	barber, ok := byName["Barber"]
	if !ok {
		t.Fatalf("barber not learned: %+v", pats)
	}
	if barber.Source != "learned" || barber.Confirmed {
		t.Errorf("a learned pattern must be unconfirmed: %+v", barber)
	}
	if barber.DurationMin != 45 || barber.Location != "Salon Kurz" || barber.CalendarID == nil || *barber.CalendarID != mine.ID {
		t.Errorf("barber shape wrong: %+v", barber)
	}
	if barber.FollowUpMode != "suggest" || barber.FollowUpMinDays == nil || *barber.FollowUpMinDays != 28 || *barber.FollowUpMaxDays != 42 {
		t.Errorf("barber follow-up wrong: mode=%s %v-%v", barber.FollowUpMode, deref(barber.FollowUpMinDays), deref(barber.FollowUpMaxDays))
	}
	if barber.Occurrences != 5 || barber.LastOccurrence == nil || !barber.LastOccurrence.Equal(base.AddDate(0, 0, -40)) {
		t.Errorf("barber stats wrong: %d %v", barber.Occurrences, barber.LastOccurrence)
	}
	fahr, ok := byName["Fahrstunde"]
	if !ok {
		t.Fatalf("Fahrstunde not learned: %v", pats)
	}
	if fahr.FollowUpMode != "off" || fahr.DurationMin != 90 {
		t.Errorf("an irregular pattern must not get a follow-up: %+v", fahr)
	}
	if MatchPattern([]store.AssistantEventPattern{fahr}, "Fahrstunde 9") == nil {
		t.Error("the learned Fahrstunde must match its numbered siblings")
	}
	d := byName["Dentist"]
	if d.Location != "Dr. Zahn" || d.DurationMin != 60 || !d.Confirmed || d.Source != "user" {
		t.Errorf("a confirmed pattern was rewritten: %+v", d)
	}
	if d.Occurrences != 3 || d.LastOccurrence == nil {
		t.Errorf("confirmed pattern counters not refreshed: %+v", d)
	}
	_ = dentist

	// Running again adds nothing.
	if again, err := LearnPatterns(ctx, st, user); err != nil || again != 0 {
		t.Errorf("second run added %d (%v)", again, err)
	}
}

func deref(p *int32) any {
	if p == nil {
		return nil
	}
	return *p
}

// "I was just at the barber": logged, and the follow-up offers free slots.
func TestLogOccurrenceSuggestsFreeSlots(t *testing.T) {
	st := brainStore(t)
	user := probeUser(t, st)
	cal := probeCalendar(t, st, "test-probe-cal", "local")
	access := accessFor(user, cal)
	tb := &Toolbox{Store: st}

	mustRun(t, tb, access, "save_event_pattern", map[string]any{
		"name": "Barber", "durationMin": 45, "followUpMinDays": 28, "followUpMaxDays": 42,
	})
	res := mustRun(t, tb, access, "log_pattern_occurrence", map[string]any{"pattern": "barber"})
	fu, ok := res["followUp"].(map[string]any)
	if !ok {
		t.Fatalf("no follow-up: %v", res)
	}
	if fu["mode"] != "suggest" {
		t.Errorf("a window given without a mode means suggest: %v", fu["mode"])
	}
	slots, _ := fu["slots"].([]any)
	if len(slots) != 3 {
		t.Fatalf("want 3 slots, got %v", fu)
	}
	now := time.Now()
	for _, s := range slots {
		at, err := time.ParseInLocation(localLayout, s.(string), time.Local)
		if err != nil {
			t.Fatal(err)
		}
		if d := at.Sub(now); d < 27*24*time.Hour || d > 43*24*time.Hour {
			t.Errorf("slot %v is outside the 28-42 day window", at)
		}
	}

	// Already booked: nothing to suggest.
	probeEvent(t, st, cal.ID, "Barber", "", now.AddDate(0, 0, 30), 45*time.Minute, false, "")
	res = mustRun(t, tb, access, "suggest_follow_up", map[string]any{"pattern": "Barber"})
	if res["alreadyBooked"] == nil {
		t.Errorf("a booked follow-up must be reported, got %v", res)
	}
}

func TestRememberDedupesAndRefusesSecrets(t *testing.T) {
	st := brainStore(t)
	user := probeUser(t, st)
	tb := &Toolbox{Store: st}
	access := Access{UserID: user}

	mustRun(t, tb, access, "remember", map[string]any{"kind": "place", "subject": "Driving school", "content": "Fahrschule Weber, Hauptstr. 1"})
	res := mustRun(t, tb, access, "remember", map[string]any{"kind": "place", "subject": "driving school", "content": "Fahrschule Weber, Hauptstr. 3"})
	if res["updated"] != true || res["previous"] != "Fahrschule Weber, Hauptstr. 1" {
		t.Errorf("same subject must update: %v", res)
	}
	all, _ := st.ListAssistantMemories(context.Background(), user)
	if len(all) != 1 || all[0].Content != "Fahrschule Weber, Hauptstr. 3" {
		t.Fatalf("duplicated or not updated: %+v", all)
	}
	if _, err := run(t, tb, access, "remember", map[string]any{"subject": "wifi", "content": "the wifi password is hunter2"}); err == nil {
		t.Error("a password must not be saved")
	}
	got := mustRun(t, tb, access, "recall", map[string]any{"query": "weber"})
	if mems, _ := got["memories"].([]any); len(mems) != 1 {
		t.Errorf("recall: %v", got)
	}
	mustRun(t, tb, access, "forget", map[string]any{"subject": "Driving school"})
	if all, _ := st.ListAssistantMemories(context.Background(), user); len(all) != 0 {
		t.Errorf("forget left %d", len(all))
	}
}

func TestReminderAndRoutineTools(t *testing.T) {
	st := brainStore(t)
	user := probeUser(t, st)
	tb := &Toolbox{Store: st}
	access := Access{UserID: user}

	if _, err := run(t, tb, access, "schedule_reminder", map[string]any{"at": "2020-01-01 10:00", "text": "too late"}); err == nil {
		t.Error("a past reminder must be refused")
	}
	res := mustRun(t, tb, access, "schedule_reminder", map[string]any{"at": "in 2 hours", "text": "Take the laundry out"})
	due, _ := time.ParseInLocation(localLayout, res["due"].(string), time.Local)
	if d := time.Until(due); d < 118*time.Minute || d > 121*time.Minute {
		t.Errorf("due = %v", due)
	}
	mustRun(t, tb, access, "cancel_reminder", map[string]any{"text": "laundry"})
	list := mustRun(t, tb, access, "list_reminders", nil)
	if p, _ := list["pending"].([]any); len(p) != 0 {
		t.Errorf("cancelled reminder still pending: %v", list)
	}

	if _, err := run(t, tb, access, "create_routine", map[string]any{"name": "Spam", "prompt": "hi", "schedule": "* * * * *"}); err == nil {
		t.Error("a per-minute routine must be refused")
	}
	r := mustRun(t, tb, access, "create_routine", map[string]any{"name": "Weekly summary", "prompt": "Summarize my week", "schedule": "0 18 * * 0"})
	rt := r["routine"].(map[string]any)
	if rt["scheduleText"] != "Sundays at 18:00" || rt["nextRun"] == nil {
		t.Errorf("routine = %v", rt)
	}
	up := mustRun(t, tb, access, "update_routine", map[string]any{"name": "weekly summary", "enabled": false})
	if up["routine"].(map[string]any)["enabled"] != false {
		t.Errorf("pause failed: %v", up)
	}
	rows, _ := st.ListAssistantRoutines(context.Background(), user)
	if len(rows) != 1 || rows[0].NextRunAt != nil {
		t.Errorf("a paused routine must have no next run: %+v", rows)
	}
	mustRun(t, tb, access, "delete_routine", map[string]any{"name": "Weekly summary"})
}

// The hard rule: B's assistant cannot read or touch anything of A's.
func TestOnePersonCannotReachAnothersMemory(t *testing.T) {
	st := brainStore(t)
	ctx := context.Background()
	userA, userB := probeUser(t, st), probeUser(t, st)
	calA := probeCalendar(t, st, "test-probe-a", "local")
	calB := probeCalendar(t, st, "test-probe-b", "local")
	a, b := accessFor(userA, calA), accessFor(userB, calB)
	call := &capturedCall{}
	tb := &Toolbox{Store: st, Call: call.fn}

	mem := mustRun(t, tb, a, "remember", map[string]any{"kind": "person", "subject": "barber", "content": "A's barber is Tony at Salon Kurz"})
	memID := mem["id"].(string)
	mustRun(t, tb, a, "save_event_pattern", map[string]any{"name": "Barber", "location": "Salon Kurz", "durationMin": 45, "calendar": calA.Name, "followUpMinDays": 28, "followUpMaxDays": 42})
	rem := mustRun(t, tb, a, "schedule_reminder", map[string]any{"at": "in 3 hours", "text": "A's private reminder"})
	remID := rem["id"].(string)
	rt := mustRun(t, tb, a, "create_routine", map[string]any{"name": "A routine", "prompt": "A's private prompt", "schedule": "0 7 * * *"})
	rtID := rt["routine"].(map[string]any)["id"].(string)

	// Reads come back empty.
	for name, field := range map[string]string{"recall": "memories", "list_event_patterns": "patterns", "list_routines": "routines"} {
		out := mustRun(t, tb, b, name, nil)
		if items, _ := out[field].([]any); len(items) != 0 {
			t.Errorf("%s leaked A's rows to B: %v", name, out)
		}
	}
	if out := mustRun(t, tb, b, "recall", map[string]any{"query": "barber tony"}); len(out["memories"].([]any)) != 0 {
		t.Errorf("recall search leaked: %v", out)
	}
	if out := mustRun(t, tb, b, "list_reminders", nil); len(out["pending"].([]any)) != 0 {
		t.Errorf("list_reminders leaked: %v", out)
	}

	// Writes by A's ids or names are refused.
	refused := []struct {
		tool string
		args map[string]any
	}{
		{"update_memory", map[string]any{"id": memID, "content": "hijacked"}},
		{"update_memory", map[string]any{"subject": "barber", "content": "hijacked"}},
		{"forget", map[string]any{"id": memID}},
		{"forget", map[string]any{"subject": "barber"}},
		{"delete_event_pattern", map[string]any{"name": "Barber"}},
		{"log_pattern_occurrence", map[string]any{"pattern": "Barber"}},
		{"suggest_follow_up", map[string]any{"pattern": "Barber"}},
		{"cancel_reminder", map[string]any{"id": remID}},
		{"cancel_reminder", map[string]any{"text": "private"}},
		{"update_routine", map[string]any{"id": rtID, "prompt": "hijacked"}},
		{"update_routine", map[string]any{"name": "A routine", "prompt": "hijacked"}},
		{"delete_routine", map[string]any{"id": rtID}},
		{"create_calendar_event", map[string]any{"pattern": "Barber", "start": "2027-02-01 10:00"}},
	}
	for _, r := range refused {
		if _, err := run(t, tb, b, r.tool, r.args); err == nil {
			t.Errorf("%s %v by B succeeded on A's data", r.tool, r.args)
		}
	}

	// B saving a pattern by A's name makes B's own, not A's.
	mustRun(t, tb, b, "save_event_pattern", map[string]any{"name": "Barber", "location": "B's place"})
	// B's event titled like A's pattern is not filled from A's pattern.
	mustRun(t, tb, b, "create_calendar_event", map[string]any{"title": "Barber", "start": "2027-02-01 10:00"})
	if ev := call.bodies[len(call.bodies)-1]["event"].(map[string]any); ev["location"] != "B's place" {
		t.Errorf("B's event filled from the wrong pattern: %v", ev)
	}

	// A's rows are exactly as A left them.
	m, err := st.GetAssistantMemory(ctx, userA, uuid.MustParse(memID))
	if err != nil || m.Content != "A's barber is Tony at Salon Kurz" {
		t.Errorf("A's memory changed: %+v %v", m, err)
	}
	pA, err := st.GetAssistantPatternByName(ctx, userA, "Barber")
	if err != nil || pA.Location != "Salon Kurz" || pA.Occurrences != 0 {
		t.Errorf("A's pattern changed: %+v %v", pA, err)
	}
	rems, _ := st.ListAssistantReminders(ctx, userA)
	if len(rems) != 1 || rems[0].Status != "pending" {
		t.Errorf("A's reminder changed: %+v", rems)
	}
	rA, err := st.GetAssistantRoutine(ctx, userA, uuid.MustParse(rtID))
	if err != nil || rA.Prompt != "A's private prompt" {
		t.Errorf("A's routine changed: %+v %v", rA, err)
	}

	// B's context block knows nothing of A.
	svc := &Service{Store: st, Toolbox: tb}
	ctxB := svc.PersonalContext(ctx, b, "when is my barber appointment with tony")
	if strings.Contains(ctxB, "Tony") || strings.Contains(ctxB, "Salon Kurz") {
		t.Errorf("B's context shows A's memory:\n%s", ctxB)
	}
	ctxA := svc.PersonalContext(ctx, a, "barber")
	t.Logf("A context:\n%s", ctxA)
	if !strings.Contains(ctxA, "Tony") || !strings.Contains(ctxA, "Barber") || !strings.Contains(ctxA, "Local date and time") {
		t.Errorf("A's own context is missing what A saved:\n%s", ctxA)
	}
	if m, _ := st.GetAssistantMemory(ctx, userA, uuid.MustParse(memID)); m.LastUsedAt == nil {
		t.Error("a memory shown in context must be marked used")
	}

	// LearnPatterns for B reads only B's calendars.
	grant(t, st, userB, calB)
	for _, gap := range []int{-90, -60, -30} {
		probeEvent(t, st, calA.ID, "A's therapy", "", time.Now().AddDate(0, 0, gap), time.Hour, false, "")
	}
	if _, err := LearnPatterns(ctx, st, userB); err != nil {
		t.Fatal(err)
	}
	if p, err := st.GetAssistantPatternByName(ctx, userB, "A's therapy"); err == nil {
		t.Errorf("B learned from A's calendar: %+v", p)
	}
}
