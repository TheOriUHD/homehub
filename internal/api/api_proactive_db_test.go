package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TheOriUHD/homehub/internal/assistant"
	"github.com/TheOriUHD/homehub/internal/db"
	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/push"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/store"
)

// Database-backed: run with HOMEHUB_DATABASE_URL set (migrated here). One
// sweep over synthetic data for two people proves each gets only their own
// messages, through their own calendars, and a second sweep sends nothing.

type sentRecord struct {
	user uuid.UUID
	text string
}

type proactiveFakes struct {
	mu        sync.Mutex
	pushes    []sentRecord
	telegrams []sentRecord
	published []sentRecord
	learned   map[uuid.UUID]int
}

func (f *proactiveFakes) count() (int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.pushes), len(f.telegrams), len(f.published)
}

func seedProactiveUser(t *testing.T, st *store.Store, name string) *store.User {
	t.Helper()
	ctx := context.Background()
	var id uuid.UUID
	err := st.Pool().QueryRow(ctx, `insert into users (username, display_name, password_hash, status)
		values ($1, $2, 'x', 'active') returning id`, "test-proactive-"+name+"-"+uuid.NewString()[:8], name).Scan(&id)
	if err != nil {
		t.Fatalf("seed user: %v", err)
	}
	t.Cleanup(func() { _, _ = st.Pool().Exec(context.Background(), `delete from users where id = $1`, id) })
	u, err := st.GetUser(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func seedCalendar(t *testing.T, st *store.Store, name string) *store.Calendar {
	t.Helper()
	c, err := st.CreateCalendar(context.Background(), store.Calendar{Name: name, Color: "#336699", Kind: "local", Settings: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatalf("seed calendar: %v", err)
	}
	t.Cleanup(func() { _, _ = st.Pool().Exec(context.Background(), `delete from calendars where id = $1`, c.ID) })
	return c
}

func seedEvent(t *testing.T, st *store.Store, cal uuid.UUID, title, location string, start, end time.Time) {
	t.Helper()
	_, err := st.CreateCalendarEvent(context.Background(), store.CalendarEvent{
		CalendarID: cal, UID: uuid.NewString(), Title: title, Location: location, StartsAt: start, EndsAt: end,
	})
	if err != nil {
		t.Fatalf("seed event: %v", err)
	}
}

func TestProactiveSweepPerUserDB(t *testing.T) {
	dsn := os.Getenv("HOMEHUB_DATABASE_URL")
	if dsn == "" {
		t.Skip("HOMEHUB_DATABASE_URL not set")
	}
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	if err := db.Migrate(ctx, dsn, logger); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	st := store.New(pool)

	// A zone in which it is about noon now, so the test does not depend on
	// the hour it runs at (quiet hours are the defaults, 22:00 to 07:00).
	now := time.Now().Truncate(time.Second)
	sinceMidnight := now.UTC().Hour()*3600 + now.UTC().Minute()*60
	loc := time.FixedZone("test", 12*3600-sinceMidnight)

	alice := seedProactiveUser(t, st, "Alice")
	bob := seedProactiveUser(t, st, "Bob")
	calA := seedCalendar(t, st, "Alice's")
	calB := seedCalendar(t, st, "Bob's")
	grant := func(u *store.User, c *store.Calendar) {
		if err := st.ReplaceUserGrants(ctx, u.ID, []store.GrantSpec{
			{Selector: "calendar/" + c.ID.String(), Levels: []string{"view", "control"}, Effect: "allow"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	grant(alice, calA)
	grant(bob, calB)

	// Calendars: each has an event soon with a place (a heads-up), Alice's has
	// one with nothing to say, Bob's has a gym session that just ended.
	seedEvent(t, st, calA.ID, "Dentist", "Main St 4", now.Add(30*time.Minute), now.Add(90*time.Minute))
	seedEvent(t, st, calA.ID, "Focus time", "", now.Add(35*time.Minute), now.Add(95*time.Minute))
	seedEvent(t, st, calB.ID, "Bob private appointment", "Harbour Rd 9", now.Add(40*time.Minute), now.Add(70*time.Minute))
	seedEvent(t, st, calB.ID, "Gym session", "", now.Add(-3*time.Hour), now.Add(-2*time.Hour))
	if _, err := pool.Exec(ctx, `update calendar_events set created_at = now() - interval '1 hour'
		where calendar_id = any($1)`, []uuid.UUID{calA.ID, calB.ID}); err != nil {
		t.Fatal(err)
	}

	// Patterns: Alice's barber is due (suggest); Bob's driving lesson is due
	// (book); Bob's gym only counts occurrences.
	aliceLast := now.AddDate(0, 0, -30)
	if _, err := st.CreateAssistantPattern(ctx, store.AssistantEventPattern{
		UserID: alice.ID, Name: "Barber", Title: "Barber", DurationMin: 45,
		FollowUpMinDays: i32(28), FollowUpMaxDays: i32(42), FollowUpMode: "suggest", LastOccurrence: &aliceLast,
	}); err != nil {
		t.Fatal(err)
	}
	bobLast := now.AddDate(0, 0, -8)
	driving, err := st.CreateAssistantPattern(ctx, store.AssistantEventPattern{
		UserID: bob.ID, Name: "Driving lesson", Title: "Driving lesson", DurationMin: 90, Location: "Driving school",
		CalendarID: &calB.ID, ReminderMin: []int32{60},
		FollowUpMinDays: i32(7), FollowUpMaxDays: i32(10), FollowUpMode: "book", LastOccurrence: &bobLast,
	})
	if err != nil {
		t.Fatal(err)
	}
	gym, err := st.CreateAssistantPattern(ctx, store.AssistantEventPattern{UserID: bob.ID, Name: "Gym", Title: "Gym session"})
	if err != nil {
		t.Fatal(err)
	}

	// Reminders, one each, due a minute ago.
	remA, _ := st.CreateAssistantReminder(ctx, store.AssistantReminder{UserID: alice.ID, DueAt: now.Add(-time.Minute), Text: "call mum"})
	remB, _ := st.CreateAssistantReminder(ctx, store.AssistantReminder{UserID: bob.ID, DueAt: now.Add(-time.Minute), Text: "water plants"})
	if remA == nil || remB == nil {
		t.Fatal("seed reminders")
	}

	// A routine of Alice's, due.
	due := now.Add(-time.Minute)
	routine, err := st.CreateAssistantRoutine(ctx, store.AssistantRoutine{
		UserID: alice.ID, Name: "Morning check", Prompt: "How is the NAS?", Schedule: "0 9 * * *", Enabled: true, NextRunAt: &due,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Alice wants the brief now-ish; Bob keeps the defaults (no brief).
	prefsA := store.DefaultAssistantProactivePrefs(alice.ID)
	prefsA.MorningBrief = true
	prefsA.MorningBriefTime = now.Add(-10 * time.Minute).In(loc).Format("15:04")
	if _, err := st.PutAssistantProactivePrefs(ctx, prefsA); err != nil {
		t.Fatal(err)
	}

	fakes := &proactiveFakes{learned: map[uuid.UUID]int{}}
	srv := &Server{store: st, rbac: rbac.NewEngine(st), logger: logger}
	var booked []uuid.UUID
	p := newProactiveEngine(st, logger, proactiveDeps{
		now:         func() time.Time { return now },
		location:    func(context.Context) *time.Location { return loc },
		assistantOn: func(context.Context) bool { return true },
		write: func(context.Context, proactiveWrite) (string, error) {
			return "", errors.New("no model in tests")
		},
		push: func(_ context.Context, userID uuid.UUID, m push.Message) {
			fakes.mu.Lock()
			fakes.pushes = append(fakes.pushes, sentRecord{userID, m.Body})
			fakes.mu.Unlock()
		},
		telegram: func(_ context.Context, userID uuid.UUID, text string) bool {
			if userID != alice.ID {
				return false // only Alice has a linked chat
			}
			fakes.mu.Lock()
			fakes.telegrams = append(fakes.telegrams, sentRecord{userID, text})
			fakes.mu.Unlock()
			return true
		},
		publish: func(userID uuid.UUID, topic string, data any) {
			e := data.(AssistantProactiveEntry)
			fakes.mu.Lock()
			fakes.published = append(fakes.published, sentRecord{userID, e.Text})
			fakes.mu.Unlock()
		},
		calendars: func(ctx context.Context, u *store.User) ([]store.Calendar, error) {
			return srv.visibleCalendars(ctx, &httpctx.Identity{User: u})
		},
		createEvent: func(ctx context.Context, u *store.User, calID uuid.UUID, in CalendarEventInput) error {
			booked = append(booked, calID)
			place := ""
			if in.Location != nil {
				place = *in.Location
			}
			_, err := st.CreateCalendarEvent(ctx, store.CalendarEvent{
				CalendarID: calID, UID: uuid.NewString(), Title: in.Title, Location: place, StartsAt: in.StartsAt, EndsAt: in.EndsAt,
			})
			return err
		},
		problems: srv.proactiveProblems,
		runRoutine: func(ctx context.Context, u *store.User, r store.AssistantRoutine, conv string) (routineResult, error) {
			q, err := st.AddAssistantMessage(ctx, u.ID, store.AssistantChannelWeb, conv, "user", r.Prompt, nil, nil, nil)
			if err != nil {
				return routineResult{}, err
			}
			id, err := st.AddAssistantMessage(ctx, u.ID, store.AssistantChannelWeb, conv, "assistant", "NAS is fine, Sir.", nil, &q, nil)
			return routineResult{Text: "NAS is fine, Sir.", MessageID: id}, err
		},
		learn: func(_ context.Context, userID uuid.UUID) (int, error) {
			fakes.mu.Lock()
			fakes.learned[userID]++
			fakes.mu.Unlock()
			return 0, nil
		},
	})

	p.sweep(ctx)
	p.wg.Wait()

	kinds := func(u *store.User) (map[string]int, []store.AssistantProactiveEntry) {
		rows, err := st.ListAssistantProactive(ctx, u.ID, 100)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, r := range rows {
			out[r.Kind]++
		}
		return out, rows
	}
	gotA, rowsA := kinds(alice)
	gotB, rowsB := kinds(bob)
	wantA := map[string]int{"reminder": 1, "routine": 1, "heads_up": 1, "follow_up": 1, "brief": 1}
	wantB := map[string]int{"reminder": 1, "heads_up": 1, "follow_up": 1}
	if !sameCounts(gotA, wantA) {
		t.Fatalf("Alice got %v, want %v", gotA, wantA)
	}
	if !sameCounts(gotB, wantB) {
		t.Fatalf("Bob got %v, want %v", gotB, wantB)
	}

	// Nothing of one person's ever reaches the other.
	aliceOnly := []string{"Dentist", "call mum", "Barber", "NAS"}
	bobOnly := []string{"Bob private", "Harbour", "water plants", "Driving"}
	check := func(owner, other *store.User, rows []store.AssistantProactiveEntry, forbidden []string) {
		for _, r := range rows {
			for _, f := range forbidden {
				if strings.Contains(r.Text, f) {
					t.Errorf("%s's %s message mentions %q: %q", owner.DisplayName, r.Kind, f, r.Text)
				}
			}
			mine, err := st.ListAssistantMessages(ctx, owner.ID, store.AssistantChannelWeb, r.Conversation, 10)
			if err != nil || len(mine) == 0 {
				t.Errorf("%s's %s conversation %s is empty", owner.DisplayName, r.Kind, r.Conversation)
			}
			if r.MessageID == nil || mine[len(mine)-1].ID != *r.MessageID {
				t.Errorf("%s's %s entry does not point at its conversation's last message", owner.DisplayName, r.Kind)
			}
			theirs, _ := st.ListAssistantMessages(ctx, other.ID, store.AssistantChannelWeb, r.Conversation, 10)
			if len(theirs) != 0 {
				t.Errorf("%s can read %s's conversation", other.DisplayName, owner.DisplayName)
			}
			if !strings.HasPrefix(r.Conversation, "p-") {
				t.Errorf("conversation id %q", r.Conversation)
			}
		}
	}
	for _, r := range append(append([]store.AssistantProactiveEntry{}, rowsA...), rowsB...) {
		t.Logf("%s %s [%s]: %s", r.Kind, r.Ref, r.Title, r.Text)
	}
	check(alice, bob, rowsA, bobOnly)
	check(bob, alice, rowsB, aliceOnly)
	fakes.mu.Lock()
	for _, rec := range append(append([]sentRecord{}, fakes.pushes...), fakes.published...) {
		forbidden := bobOnly
		if rec.user == bob.ID {
			forbidden = aliceOnly
		}
		for _, f := range forbidden {
			if strings.Contains(rec.text, f) {
				t.Errorf("a delivery to %s carried %q", rec.user, f)
			}
		}
	}
	fakes.mu.Unlock()
	pushes, telegrams, published := fakes.count()
	if pushes != 8 || published != 8 || telegrams != 5 {
		t.Fatalf("deliveries: push %d published %d telegram %d, want 8 8 5", pushes, published, telegrams)
	}

	// Telegram: Alice's thread holds the five, marked; Bob's has nothing.
	tgA, _ := st.ListAssistantMessages(ctx, alice.ID, store.AssistantChannelTelegram, "", 20)
	tgB, _ := st.ListAssistantMessages(ctx, bob.ID, store.AssistantChannelTelegram, "", 20)
	if len(tgA) != 5 || len(tgB) != 0 {
		t.Fatalf("telegram threads: alice %d bob %d", len(tgA), len(tgB))
	}
	for _, m := range tgA {
		if !strings.Contains(string(m.ToolTrace), "proactiveKind") {
			t.Errorf("telegram copy without the proactive marker: %s", m.ToolTrace)
		}
	}

	// Reminders are marked sent; the routine moved on and finished ok.
	for _, u := range []*store.User{alice, bob} {
		rems, _ := st.ListAssistantReminders(ctx, u.ID)
		for _, r := range rems {
			if r.Source == "user" && r.Status != "sent" {
				t.Errorf("%s's reminder %q is %s", u.DisplayName, r.Text, r.Status)
			}
		}
	}
	r, _ := st.GetAssistantRoutine(ctx, alice.ID, routine.ID)
	if r.LastStatus != "ok" || r.NextRunAt == nil || !r.NextRunAt.After(now) {
		t.Fatalf("routine after run: status %q next %v", r.LastStatus, r.NextRunAt)
	}
	if _, err := st.GetAssistantRoutine(ctx, bob.ID, routine.ID); err == nil {
		t.Fatal("Bob can read Alice's routine")
	}

	// Bob's lesson was booked in his own calendar, with its reminder.
	if len(booked) != 1 || booked[0] != calB.ID {
		t.Fatalf("booked into %v, want Bob's calendar", booked)
	}
	rems, _ := st.ListAssistantReminders(ctx, bob.ID)
	found := false
	for _, rm := range rems {
		if rm.Source == "follow_up" && rm.PatternID != nil && *rm.PatternID == driving.ID && rm.Status == "pending" {
			found = true
		}
	}
	if !found {
		t.Error("the booked lesson's reminder is missing")
	}
	// The ended gym session counted once.
	g, _ := st.GetAssistantPattern(ctx, bob.ID, gym.ID)
	if g.Occurrences != 1 || g.LastOccurrence == nil {
		t.Fatalf("gym occurrences %d last %v", g.Occurrences, g.LastOccurrence)
	}

	// The second sweep sends nothing at all.
	p.sweep(ctx)
	p.wg.Wait()
	gotA2, _ := kinds(alice)
	gotB2, _ := kinds(bob)
	if !sameCounts(gotA2, wantA) || !sameCounts(gotB2, wantB) {
		t.Fatalf("second sweep added messages: %v %v", gotA2, gotB2)
	}
	if p2, t2, pub2 := fakes.count(); p2 != pushes || t2 != telegrams || pub2 != published {
		t.Fatalf("second sweep delivered again: %d %d %d", p2, t2, pub2)
	}
	g, _ = st.GetAssistantPattern(ctx, bob.ID, gym.ID)
	if g.Occurrences != 1 {
		t.Fatalf("occurrence counted twice: %d", g.Occurrences)
	}
	if len(booked) != 1 {
		t.Fatalf("booked again: %v", booked)
	}
	if fakes.learned[alice.ID] != 1 || fakes.learned[bob.ID] != 1 {
		t.Fatalf("learning ran %v", fakes.learned)
	}

	// A message that could not be written releases its claim, so it is
	// tried again rather than lost.
	failing := proactiveItem{Kind: proactiveReminder, Ref: "retry-me", Title: "Reminder", Bypass: true,
		Compose: func(context.Context, string) (string, *int64, error) { return "", nil, errors.New("boom") }}
	if _, _, err := p.deliver(ctx, alice, prefsA, loc, now, failing); err == nil {
		t.Fatal("a failed compose must report the error")
	}
	if claimed, _ := st.ProactiveClaimed(ctx, alice.ID, proactiveReminder, "retry-me"); claimed {
		t.Fatal("a failed message kept its claim")
	}
	failing.Compose = func(context.Context, string) (string, *int64, error) { return "second try", nil, nil }
	if _, out, err := p.deliver(ctx, alice, prefsA, loc, now, failing); err != nil || out != outcomeSent {
		t.Fatalf("retry: %v %v", out, err)
	}

	// Quiet hours defer a heads-up without claiming it.
	night := time.Date(2026, 12, 17, 23, 30, 0, 0, loc)
	held := proactiveItem{Kind: proactiveHeadsUp, Ref: "night", Title: "x",
		Compose: func(context.Context, string) (string, *int64, error) { return "x", nil, nil }}
	if _, out, _ := p.deliver(ctx, alice, prefsA, loc, night, held); out != outcomeDeferred {
		t.Fatalf("quiet hours: %v", out)
	}
	if claimed, _ := st.ProactiveClaimed(ctx, alice.ID, proactiveHeadsUp, "night"); claimed {
		t.Fatal("a deferred message was claimed")
	}

	// A routine already running is refused, not run twice.
	routineRunning.Store(routine.ID, struct{}{})
	if _, err := p.runRoutine(ctx, *routine, "x"); !errors.Is(err, ErrRoutineBusy) {
		t.Fatalf("busy routine: %v", err)
	}
	routineRunning.Delete(routine.ID)
}

func sameCounts(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range b {
		if a[k] != v {
			return false
		}
	}
	return true
}

// scriptedProvider answers a turn from a fixed list of replies.
type scriptedProvider struct {
	replies []assistant.Reply
	round   int
}

func (p *scriptedProvider) Chat(_ context.Context, _ string, _ assistant.System, _ []assistant.Turn, _ []assistant.ToolDef) (assistant.Reply, error) {
	if p.round >= len(p.replies) {
		return assistant.Reply{Text: "done"}, nil
	}
	r := p.replies[p.round]
	p.round++
	return r, nil
}

// A routine's turn never changes anything: an immediate control call is
// refused before it reaches the API, a risky one is held and listed in a
// closing note, and reads go through.
func TestRoutineTurnReadOnlyDB(t *testing.T) {
	dsn := os.Getenv("HOMEHUB_DATABASE_URL")
	if dsn == "" {
		t.Skip("HOMEHUB_DATABASE_URL not set")
	}
	ctx := context.Background()
	if err := db.Migrate(ctx, dsn, slog.New(slog.DiscardHandler)); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	st := store.New(pool)
	u := seedProactiveUser(t, st, "Carol")
	sys := uuid.NewString()

	var calls []string
	svc := &assistant.Service{Store: st, Toolbox: &assistant.Toolbox{
		Store: st,
		Call: func(_ context.Context, method, path string, _ any) (int, []byte) {
			calls = append(calls, method+" "+path)
			return 200, []byte(`[]`)
		},
	}}
	provider := &scriptedProvider{replies: []assistant.Reply{
		{Calls: []assistant.ToolCall{
			{ID: "1", Name: "ha_call_service", Input: json.RawMessage(`{"systemId":"` + sys + `","entityId":"light.hall","service":"turn_on"}`)},
			{ID: "2", Name: "docker_container_action", Input: json.RawMessage(`{"systemId":"` + sys + `","name":"web","action":"restart"}`)},
			{ID: "3", Name: "ha_entities", Input: json.RawMessage(`{"systemId":"` + sys + `"}`)},
		}},
		{Text: "The hall light is off and web looks stuck, Sir."},
	}}
	access := assistant.Access{UserID: u.ID, DisplayName: u.DisplayName,
		Can: func(string, string) bool { return true }, VisibleUnder: func(string) bool { return true }}
	r := store.AssistantRoutine{ID: uuid.New(), UserID: u.ID, Name: "Evening check", Prompt: "Check the house", Schedule: "0 20 * * *"}
	conv := "p-" + uuid.NewString()
	res, held, refused, err := runRoutineTurn(ctx, st, svc, provider, assistant.Config{Model: "test"}, access, r, conv, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range calls {
		if !strings.HasPrefix(c, "GET ") {
			t.Errorf("a routine reached the API with a write: %s", c)
		}
	}
	if len(calls) == 0 {
		t.Error("the read never ran")
	}
	if held != 1 || refused != 1 {
		t.Fatalf("held %d refused %d, want 1 1", held, refused)
	}
	if !strings.Contains(res.Text, "web looks stuck") || !strings.Contains(res.Text, "Nothing was changed") ||
		!strings.Contains(res.Text, "web") {
		t.Fatalf("delivered text: %q", res.Text)
	}
	msgs, _ := st.ListAssistantMessages(ctx, u.ID, store.AssistantChannelWeb, conv, 10)
	if len(msgs) != 3 || msgs[0].Role != "user" || msgs[len(msgs)-1].ID != res.MessageID {
		t.Fatalf("conversation: %d messages, leaf %d, want 3 ending at %d", len(msgs), msgs[len(msgs)-1].ID, res.MessageID)
	}
}
