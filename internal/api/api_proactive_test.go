package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/assistant"
	"github.com/TheOriUHD/homehub/internal/store"
)

func testPrefs() store.AssistantProactivePrefs {
	return store.DefaultAssistantProactivePrefs(uuid.New())
}

func TestInQuietHours(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 17, h, m, 0, 0, loc) }
	p := testPrefs() // 22:00 to 07:00, wrapping midnight
	cases := []struct {
		t    time.Time
		want bool
	}{
		{at(21, 59), false}, {at(22, 0), true}, {at(23, 30), true}, {at(0, 0), true},
		{at(6, 59), true}, {at(7, 0), false}, {at(12, 0), false},
	}
	for _, c := range cases {
		if got := inQuietHours(c.t, p, loc); got != c.want {
			t.Errorf("wrapping %s: got %v want %v", c.t.Format("15:04"), got, c.want)
		}
	}
	p.QuietStart, p.QuietEnd = "13:00", "15:00"
	if !inQuietHours(at(14, 0), p, loc) || inQuietHours(at(15, 0), p, loc) || inQuietHours(at(12, 59), p, loc) {
		t.Error("daytime quiet hours misread")
	}
	p.QuietStart, p.QuietEnd = "00:00", "00:00"
	if inQuietHours(at(3, 0), p, loc) {
		t.Error("equal start and end must mean no quiet hours")
	}
	// The zone matters: 21:30 UTC is 22:30 in CET.
	p = testPrefs()
	if !inQuietHours(time.Date(2026, 12, 17, 21, 30, 0, 0, time.UTC), p, loc) {
		t.Error("quiet hours must be read in the person's zone")
	}
}

func TestGateProactive(t *testing.T) {
	loc := time.UTC
	noon := time.Date(2026, 12, 17, 12, 0, 0, 0, loc)
	night := time.Date(2026, 12, 17, 23, 0, 0, 0, loc)
	p := testPrefs()
	p.MorningBrief = true

	if v, _ := gateProactive(proactiveHeadsUp, p, noon, loc, 0); v != verdictSend {
		t.Fatal("an ordinary heads-up at noon should go")
	}
	// Quiet hours defer every kind, never drop.
	for _, kind := range []string{proactiveHeadsUp, proactiveFollowUp, proactiveBrief} {
		if v, _ := gateProactive(kind, p, night, loc, 0); v != verdictDefer {
			t.Errorf("%s in quiet hours: want defer, got %v", kind, v)
		}
	}
	// Over the cap: low-value kinds drop, follow-ups wait for tomorrow.
	if v, _ := gateProactive(proactiveHeadsUp, p, noon, loc, p.MaxPerDay); v != verdictDrop {
		t.Error("heads-up over the cap should drop")
	}
	if v, _ := gateProactive(proactiveBrief, p, noon, loc, p.MaxPerDay); v != verdictDrop {
		t.Error("brief over the cap should drop")
	}
	if v, _ := gateProactive(proactiveFollowUp, p, noon, loc, p.MaxPerDay); v != verdictDefer {
		t.Error("follow-up over the cap should defer")
	}
	if v, _ := gateProactive(proactiveFollowUp, p, noon, loc, p.MaxPerDay-1); v != verdictSend {
		t.Error("one under the cap should still go")
	}
	// Switches.
	off := p
	off.Enabled = false
	if v, _ := gateProactive(proactiveFollowUp, off, noon, loc, 0); v != verdictDrop {
		t.Error("master switch off should drop")
	}
	off = p
	off.EventHeadsUp = false
	if v, _ := gateProactive(proactiveHeadsUp, off, noon, loc, 0); v != verdictDrop {
		t.Error("heads-up switch off should drop")
	}
	off = p
	off.FollowUps = false
	if v, _ := gateProactive(proactiveFollowUp, off, noon, loc, 0); v != verdictDrop {
		t.Error("follow-up switch off should drop")
	}
	off = p
	off.MorningBrief = false
	if v, _ := gateProactive(proactiveBrief, off, noon, loc, 0); v != verdictDrop {
		t.Error("brief switch off should drop")
	}
}

func i32(v int32) *int32 { return &v }

func barber(last time.Time) store.AssistantEventPattern {
	return store.AssistantEventPattern{
		ID: uuid.New(), Name: "Barber", Title: "Barber", DurationMin: 45,
		FollowUpMinDays: i32(28), FollowUpMaxDays: i32(42), FollowUpMode: "suggest",
		LastOccurrence: &last,
	}
}

func TestPlanFollowUp(t *testing.T) {
	loc := time.UTC
	prefs := testPrefs() // quiet ends 07:00
	last := time.Date(2026, 11, 1, 10, 30, 0, 0, loc)
	p := barber(last)

	// Opens at quiet end on last + 28 days, not before.
	open := time.Date(2026, 11, 29, 7, 0, 0, 0, loc)
	if _, ok := planFollowUp(p, open.Add(-time.Minute), prefs, loc); ok {
		t.Fatal("window must not open before the morning of the due day")
	}
	plan, ok := planFollowUp(p, open, prefs, loc)
	if !ok {
		t.Fatal("window should be open at quiet end on the due day")
	}
	if !plan.OpenAt.Equal(open) || plan.Hour != 10 || plan.Minute != 30 || plan.Duration != 45*time.Minute {
		t.Fatalf("plan: %+v", plan)
	}
	if !plan.From.Equal(time.Date(2026, 11, 29, 0, 0, 0, 0, loc)) || !plan.To.Equal(time.Date(2026, 12, 13, 0, 0, 0, 0, loc)) {
		t.Fatalf("window %s..%s", plan.From, plan.To)
	}

	// Late: the window has closed, choices still come from today on.
	late := time.Date(2026, 12, 20, 9, 0, 0, 0, loc)
	plan, ok = planFollowUp(p, late, prefs, loc)
	if !ok || !plan.From.Equal(time.Date(2026, 12, 20, 0, 0, 0, 0, loc)) || plan.To.Before(plan.From.AddDate(0, 0, 6)) {
		t.Fatalf("late plan: ok=%v %+v", ok, plan)
	}

	// Not configured.
	off := p
	off.FollowUpMode = "off"
	if _, ok := planFollowUp(off, late, prefs, loc); ok {
		t.Error("mode off must not plan")
	}
	never := p
	never.LastOccurrence = nil
	if _, ok := planFollowUp(never, late, prefs, loc); ok {
		t.Error("a pattern that never happened must not plan")
	}
	noMin := p
	noMin.FollowUpMinDays = nil
	if _, ok := planFollowUp(noMin, late, prefs, loc); ok {
		t.Error("no min days must not plan")
	}
}

func TestFindFreeSlots(t *testing.T) {
	loc := time.UTC
	day := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, loc) }
	plan := followUpPlan{From: day(1, 0, 0), To: day(10, 0, 0), Hour: 10, Minute: 0, Duration: time.Hour}

	// Busy on the 1st over the slot, a touching (not overlapping) event on the 2nd.
	busy := []busySpan{{day(1, 9, 30), day(1, 10, 15)}, {day(2, 11, 0), day(2, 12, 0)}}
	slots := findFreeSlots(plan, busy, day(1, 0, 0), 2, loc)
	if len(slots) != 2 || !slots[0].Equal(day(2, 10, 0)) {
		t.Fatalf("first free slot: %v", slots)
	}
	// The second choice is a couple of days later, not the next day.
	if !slots[1].Equal(day(4, 10, 0)) {
		t.Fatalf("second slot should be two days after the first: %v", slots)
	}
	// notBefore skips a slot today that is too soon.
	slots = findFreeSlots(plan, nil, day(1, 9, 0), 1, loc)
	if len(slots) != 1 || !slots[0].Equal(day(1, 10, 0)) {
		t.Fatalf("slot after notBefore: %v", slots)
	}
	slots = findFreeSlots(plan, nil, day(1, 10, 1), 1, loc)
	if !slots[0].Equal(day(2, 10, 0)) {
		t.Fatalf("a passed slot must be skipped: %v", slots)
	}
	// Everything busy: nothing.
	all := []busySpan{{day(1, 0, 0), day(11, 0, 0)}}
	if s := findFreeSlots(plan, all, day(1, 0, 0), 2, loc); len(s) != 0 {
		t.Fatalf("no free slot expected: %v", s)
	}
	// A short window still yields two choices even when they neighbour.
	short := followUpPlan{From: day(1, 0, 0), To: day(2, 0, 0), Hour: 10, Duration: time.Hour}
	if s := findFreeSlots(short, nil, day(1, 0, 0), 2, loc); len(s) != 2 || !s[1].Equal(day(2, 10, 0)) {
		t.Fatalf("short window: %v", s)
	}
}

func TestFollowUpRefDedupe(t *testing.T) {
	last := time.Date(2026, 11, 1, 10, 30, 0, 0, time.UTC)
	p := barber(last)
	a := followUpRef(p)
	later := last.Add(3 * time.Hour)
	p2 := p
	p2.LastOccurrence = &later
	if followUpRef(p2) != a {
		t.Error("the same day's occurrence is the same cycle")
	}
	next := last.AddDate(0, 0, 35)
	p3 := p
	p3.LastOccurrence = &next
	if followUpRef(p3) == a {
		t.Error("a new occurrence must open a new cycle")
	}
	other := barber(last)
	if followUpRef(other) == a {
		t.Error("two patterns must never share a ref")
	}
}

func TestRoutineMayCall(t *testing.T) {
	allowed := [][2]string{
		{http.MethodGet, "/docker/x/containers"},
		{http.MethodPost, "/ssh-known-hosts/check"},
		{http.MethodPost, "/calendar/events"},
	}
	for _, c := range allowed {
		if !routineMayCall(c[0], c[1]) {
			t.Errorf("%s %s should be allowed", c[0], c[1])
		}
	}
	refused := [][2]string{
		{http.MethodPost, "/docker/x/containers/y/restart"},
		{http.MethodPost, "/ha/x/services/light/turn_on"},
		{http.MethodPut, "/calendar/events/123"},
		{http.MethodDelete, "/calendar/events/123"},
		{http.MethodPost, "/dns/x/blocking"},
		{http.MethodPost, "/signals/dismiss"},
	}
	for _, c := range refused {
		if routineMayCall(c[0], c[1]) {
			t.Errorf("%s %s must be refused in a routine", c[0], c[1])
		}
	}
}

func TestComposeFallsBack(t *testing.T) {
	p := newProactiveEngine(nil, slog.New(slog.DiscardHandler), proactiveDeps{})
	if got := p.compose(context.Background(), proactiveWrite{}, "plain"); got != "plain" {
		t.Fatalf("no writer: %q", got)
	}
	p.d.write = func(context.Context, proactiveWrite) (string, error) { return "", errors.New("model down") }
	if got := p.compose(context.Background(), proactiveWrite{}, "plain"); got != "plain" {
		t.Fatalf("model error: %q", got)
	}
	p.d.write = func(context.Context, proactiveWrite) (string, error) { return "Barber's due, Sir. Tuesday works.", nil }
	if got := p.compose(context.Background(), proactiveWrite{Must: []string{"Tue 1 Dec 10:00"}}, "plain"); got != "plain" {
		t.Fatalf("a text missing the slot must fall back: %q", got)
	}
	p.d.write = func(context.Context, proactiveWrite) (string, error) { return "Tue 1 Dec 10:00 is free, Sir.", nil }
	if got := p.compose(context.Background(), proactiveWrite{Must: []string{"Tue 1 Dec 10:00"}}, "plain"); !strings.Contains(got, "is free") {
		t.Fatalf("a good text should be used: %q", got)
	}
}

func TestTemplates(t *testing.T) {
	loc := time.UTC
	last := time.Date(2026, 11, 1, 10, 30, 0, 0, loc)
	p := barber(last)
	now := time.Date(2026, 12, 3, 8, 0, 0, 0, loc)
	slots := []time.Time{time.Date(2026, 12, 4, 10, 30, 0, 0, loc), time.Date(2026, 12, 7, 10, 30, 0, 0, loc)}
	s := templateFollowUpSuggest(p, slots, now, loc)
	for _, want := range []string{"4 weeks", "Barber", "Fri 4 Dec 10:30", "Mon 7 Dec 10:30", "book"} {
		if !strings.Contains(s, want) {
			t.Errorf("suggest text %q lacks %q", s, want)
		}
	}
	ev := proactiveEvent{Title: "Dentist", Location: "Main St 4", Notes: "bring\nthe card", Start: time.Date(2026, 12, 3, 9, 15, 0, 0, loc)}
	h := templateHeadsUp(ev, loc)
	if !strings.Contains(h, "09:15") || !strings.Contains(h, "Main St 4") || !strings.Contains(h, "bring the card") {
		t.Errorf("heads-up text: %q", h)
	}
	if strings.Contains(reminderText("call mum"), "!") || strings.Contains(h, "!") || strings.Contains(s, "!") {
		t.Error("no exclamation marks")
	}
}

func TestRoutineNote(t *testing.T) {
	if routineNote(nil, 0) != "" {
		t.Fatal("nothing held, no note")
	}
	n := routineNote([]assistant.PendingAction{{Summary: "Restart container web"}}, 0)
	if !strings.Contains(n, "Restart container web") || !strings.Contains(n, "approval") || strings.Contains(n, "!") {
		t.Fatalf("note: %q", n)
	}
	if n := routineNote(nil, 2); !strings.Contains(n, "Nothing was changed") {
		t.Fatalf("refused note: %q", n)
	}
}
