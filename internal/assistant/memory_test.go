package assistant

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/store"
)

func pat(name, title string, terms ...string) store.AssistantEventPattern {
	return store.AssistantEventPattern{ID: uuid.New(), Name: name, Title: title, MatchTerms: terms, Confirmed: true, DurationMin: 60}
}

func TestMatchPatternWordsNotSubstrings(t *testing.T) {
	pats := []store.AssistantEventPattern{
		pat("Driving lesson", "Fahrstunde", "fahrschule"),
		pat("Barber", "Friseur", "haircut"),
		pat("Car", "Car service"),
	}
	cases := []struct {
		text string
		want string
	}{
		{"I got a driving lesson on Tuesday at 3", "Driving lesson"},
		{"Driving lessons next week", "Driving lesson"},
		{"Fahrstunden am Dienstag", "Driving lesson"},
		{"FAHRSTUNDE 7", "Driving lesson"},
		{"I was just at the barber", "Barber"},
		{"Friseurtermin am Freitag", "Barber"},
		{"Herrenfriseur", "Barber"},
		{"Frisör", ""}, // a different spelling is a match term's job
		{"need a haircut", "Barber"},
		{"scary movie", ""},       // "car" inside "scary" is not the car
		{"cardigan shopping", ""}, // nor at the start of a longer word
		{"car service on Monday", "Car"},
	}
	for _, c := range cases {
		got := MatchPattern(pats, c.text)
		name := ""
		if got != nil {
			name = got.Name
		}
		if name != c.want {
			t.Errorf("MatchPattern(%q) = %q, want %q", c.text, name, c.want)
		}
	}
}

func TestMatchPatternUmlautsAndLongestTerm(t *testing.T) {
	pats := []store.AssistantEventPattern{
		pat("Arzt", "Arzt"),
		pat("Zahnarzt", "Zahnarzt", "zahnärztin"),
	}
	if got := MatchPattern(pats, "Termin bei der Zahnärztin"); got == nil || got.Name != "Zahnarzt" {
		t.Fatalf("umlaut term not matched: %+v", got)
	}
	if got := MatchPattern(pats, "Zahnarzt Kontrolle"); got == nil || got.Name != "Zahnarzt" {
		t.Fatalf("the longest term must win: %+v", got)
	}
}

func TestMatchPatternPrefersConfirmedOnTie(t *testing.T) {
	learned := pat("Yoga", "Yoga")
	learned.Confirmed = false
	confirmed := pat("Yoga class", "Yoga")
	got := MatchPattern([]store.AssistantEventPattern{learned, confirmed}, "yoga tonight")
	if got == nil || got.Name != "Yoga class" {
		t.Fatalf("tie must go to the confirmed pattern: %+v", got)
	}
}

// A learned pattern is a guess, so it fills only an event with its own title.
func TestUnconfirmedPatternMatchesOnlyItsOwnTitle(t *testing.T) {
	learned := pat("Team sync", "Team sync")
	learned.Confirmed = false
	pats := []store.AssistantEventPattern{learned}
	if matchForEvent(pats, "Team sync") == nil || matchForEvent(pats, "Team sync #4") == nil {
		t.Fatal("own title must match")
	}
	if p := matchForEvent(pats, "Team sync with the vendor about pricing"); p != nil {
		t.Fatalf("an unconfirmed pattern matched a merely similar title: %+v", p)
	}
}

func TestNormTitleDropsCounters(t *testing.T) {
	for in, want := range map[string]string{
		"Fahrstunde 7":     "fahrstunde",
		"Fahrstunde #8":    "fahrstunde",
		"Physio (3)":       "physio",
		"  Barber  ":       "barber",
		"Übung":            "uebung",
		"2027":             "2027",
		"Meeting 2 Review": "meeting 2 review",
	} {
		if got := normTitle(in); got != want {
			t.Errorf("normTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLooksLikeHoliday(t *testing.T) {
	for _, s := range []string{"Weihnachten", "1. Weihnachtsfeiertag", "Christmas Day", "Birthday of Anna", "Geburtstag Max", "Tag der Deutschen Einheit"} {
		if !looksLikeHoliday(s) {
			t.Errorf("%q should look like a holiday", s)
		}
	}
	for _, s := range []string{"Barber", "Fahrstunde", "Dentist"} {
		if looksLikeHoliday(s) {
			t.Errorf("%q is an appointment, not a holiday", s)
		}
	}
}

func days(start time.Time, gaps ...int) []time.Time {
	out := []time.Time{start}
	for _, g := range gaps {
		start = start.AddDate(0, 0, g)
		out = append(out, start)
	}
	return out
}

func TestFollowUpWindowNeedsARegularRhythm(t *testing.T) {
	base := time.Date(2026, 1, 10, 0, 0, 0, 0, time.Local)
	lo, hi, ok := followUpWindow(days(base, 35, 33, 37, 35))
	if !ok || lo != 28 || hi != 42 {
		t.Fatalf("five-weekly haircut: got %d-%d ok=%v, want 28-42", lo, hi, ok)
	}
	if _, _, ok := followUpWindow(days(base, 3, 60, 5, 90)); ok {
		t.Fatal("an irregular rhythm must not produce a window")
	}
	if _, _, ok := followUpWindow(days(base, 2, 2, 2)); ok {
		t.Fatal("gaps under a week must not produce a window")
	}
	if _, _, ok := followUpWindow(days(base, 30)); ok {
		t.Fatal("two occurrences are not a rhythm")
	}
}

func TestPrefsFromHistory(t *testing.T) {
	// Three Tuesdays around 15:00 and one Thursday.
	starts := []time.Time{
		time.Date(2026, 9, 1, 15, 0, 0, 0, time.Local),
		time.Date(2026, 9, 8, 15, 10, 0, 0, time.Local),
		time.Date(2026, 9, 15, 14, 50, 0, 0, time.Local),
		time.Date(2026, 9, 17, 15, 0, 0, 0, time.Local),
	}
	p := prefsFromHistory(starts)
	if p.weekday != int(time.Tuesday) || p.minuteOfDay != 15*60 || !p.known {
		t.Fatalf("prefs = %+v, want Tuesday 15:00", p)
	}
	if q := prefsFromHistory(nil); q.known || q.weekday != -1 {
		t.Fatalf("no history must mean no preference: %+v", q)
	}
}

func TestFreeSlotsAvoidBusyAndPreferTheUsualDay(t *testing.T) {
	// Window Mon 2027-01-04 .. Sun 2027-01-17; usual Tuesday 15:00, 90 min.
	from := time.Date(2027, 1, 4, 0, 0, 0, 0, time.Local)
	to := time.Date(2027, 1, 17, 23, 59, 0, 0, time.Local)
	pref := slotPrefs{weekday: int(time.Tuesday), minuteOfDay: 15 * 60, known: true}
	busy := []busySpan{{
		start: time.Date(2027, 1, 5, 14, 0, 0, 0, time.Local),
		end:   time.Date(2027, 1, 5, 16, 0, 0, 0, time.Local),
	}}
	slots := freeSlots(from, to, 90*time.Minute, pref, busy, 3)
	if len(slots) != 3 {
		t.Fatalf("want 3 slots, got %v", slots)
	}
	if slots[0].Day() == 5 {
		t.Fatalf("a busy Tuesday was offered: %v", slots)
	}
	tuesdays := 0
	for _, s := range slots {
		if s.Hour() != 15 || s.Minute() != 0 {
			t.Errorf("slot %v is not at the usual time", s)
		}
		if s.Weekday() == time.Sunday {
			t.Errorf("a Sunday was offered: %v", s)
		}
		if s.Weekday() == time.Tuesday {
			tuesdays++
		}
	}
	if tuesdays != 1 { // the 12th; the 5th is busy
		t.Errorf("the free usual day must be among the slots: %v", slots)
	}
	for i := 1; i < len(slots); i++ {
		if slots[i].Before(slots[i-1]) {
			t.Fatalf("slots must be in date order: %v", slots)
		}
	}
}

func TestResolveDue(t *testing.T) {
	now := time.Date(2026, 12, 17, 18, 30, 0, 0, time.Local)
	at := func(y int, mo time.Month, d, h, m int) time.Time {
		return time.Date(y, mo, d, h, m, 0, 0, time.Local)
	}
	cases := []struct {
		in   string
		want time.Time
		note bool
	}{
		{"in 20 minutes", now.Add(20 * time.Minute), false},
		{"in 2 hours", now.Add(2 * time.Hour), false},
		{"in einer Stunde", now.Add(time.Hour), false},
		{"in half an hour", now.Add(30 * time.Minute), false},
		{"in 3 Tagen", now.Add(72 * time.Hour), false},
		{"in 1,5 Stunden", now.Add(90 * time.Minute), false},
		{"tomorrow 9:00", at(2026, 12, 18, 9, 0), false},
		{"morgen um 7", at(2026, 12, 18, 7, 0), false},
		{"tomorrow at 8pm", at(2026, 12, 18, 20, 0), false},
		{"tomorrow", at(2026, 12, 18, 9, 0), false},
		{"übermorgen 10:15", at(2026, 12, 19, 10, 15), false},
		{"today 21:00", at(2026, 12, 17, 21, 0), false},
		{"20:45", at(2026, 12, 17, 20, 45), false},
		{"8:00", at(2026, 12, 18, 8, 0), true}, // already past today
		{"20 Uhr", at(2026, 12, 17, 20, 0), false},
		{"2027-01-05 10:00", at(2027, 1, 5, 10, 0), false},
		{"2027-01-05", at(2027, 1, 5, 9, 0), false},
	}
	for _, c := range cases {
		got, note, err := resolveDue(c.in, now)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if !got.Equal(c.want) {
			t.Errorf("%q = %v, want %v", c.in, got, c.want)
		}
		if (note != "") != c.note {
			t.Errorf("%q note = %q", c.in, note)
		}
	}
	for _, bad := range []string{"", "someday", "tomorrow at teatime", "25:00"} {
		if _, _, err := resolveDue(bad, now); err == nil {
			t.Errorf("%q must not resolve", bad)
		}
	}
	// A time in the past resolves, and the tool refuses it.
	if got, _, err := resolveDue("2026-12-17 08:00", now); err != nil || !got.Before(now) {
		t.Errorf("an explicit past time must come back as past: %v %v", got, err)
	}
}

func TestRoutineScheduleValidation(t *testing.T) {
	for _, ok := range []string{"0 18 * * 0", "30 7 * * 1-5", "0 9 1 * *", "*/15 * * * *"} {
		if err := ValidateRoutineSchedule(ok, ""); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"* * * * *", "*/5 * * * *", "0 18 * *", "every sunday", ""} {
		if err := ValidateRoutineSchedule(bad, ""); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
	if err := ValidateRoutineSchedule("0 18 * * 0", "Mars/Olympus"); err == nil {
		t.Error("an unknown time zone must be refused")
	}
	next, err := nextRunFor("0 18 * * 0", "Europe/Berlin", true)
	if err != nil || next == nil || next.In(mustLoc(t, "Europe/Berlin")).Weekday() != time.Sunday || !next.After(time.Now()) {
		t.Fatalf("next run = %v, %v", next, err)
	}
	if next, err := nextRunFor("0 18 * * 0", "", false); err != nil || next != nil {
		t.Fatalf("a paused routine has no next run: %v %v", next, err)
	}
	if got := ScheduleText("0 18 * * 0"); got != "Sundays at 18:00" {
		t.Errorf("ScheduleText = %q", got)
	}
}

func mustLoc(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skip("no tzdata: ", err)
	}
	return loc
}

func TestLooksSecret(t *testing.T) {
	for _, s := range []string{"wifi password is hunter2", "My PIN is 1234", "API key sk-123", "Bank IBAN DE00 1234"} {
		if !looksSecret(s) {
			t.Errorf("%q must be refused", s)
		}
	}
	for _, s := range []string{"Driving school is Fahrschule Weber", "Prefers mornings", "Secret Santa with the family", "Sister Anna lives in Köln"} {
		if looksSecret(s) {
			t.Errorf("%q is not a secret", s)
		}
	}
}

func TestMemoryLinesOrderAndBudget(t *testing.T) {
	now := time.Now()
	mk := func(subject string, age time.Duration, pinned bool) store.AssistantMemory {
		return store.AssistantMemory{ID: uuid.New(), Kind: "fact", Subject: subject, Content: strings.Repeat("x", 40), Pinned: pinned, UpdatedAt: now.Add(-age)}
	}
	old := mk("old", 48*time.Hour, false)
	newer := mk("newer", time.Hour, false)
	pinned := mk("core", 100*time.Hour, true)
	related := mk("related", 200*time.Hour, false)
	all := []store.AssistantMemory{pinned, old, newer, related}
	text, shown := memoryLines(all, []store.AssistantMemory{related}, 10000)
	order := []string{"core", "related", "newer", "old"}
	last := -1
	for _, s := range order {
		i := strings.Index(text, "] "+s+":")
		if i < 0 || i < last {
			t.Fatalf("order wrong, want %v:\n%s", order, text)
		}
		last = i
	}
	if len(shown) != 4 {
		t.Fatalf("shown = %d", len(shown))
	}
	_, shown = memoryLines(all, nil, 130)
	if len(shown) != 2 {
		t.Fatalf("budget not applied: %d shown", len(shown))
	}
}

func TestLocalClockLine(t *testing.T) {
	line := localClockLine(time.Date(2026, 12, 17, 18, 5, 0, 0, time.Local))
	if !strings.Contains(line, "Thursday 17 December 2026") || !strings.Contains(line, "18:05") || !strings.Contains(line, "UTC") {
		t.Fatalf("clock line = %q", line)
	}
}
