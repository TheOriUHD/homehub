package assistant

import (
	"context"
	"errors"
	"math"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/calendar"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/store"
)

// ---- matching -----------------------------------------------------------------

// foldText lowercases, folds German umlauts and sharp s, and reduces
// everything that is not a letter or digit to single spaces, padded with one
// space on each side: " friseur termin ". Matching on this shape makes word
// boundaries a plain " " check.
func foldText(s string) string {
	var b strings.Builder
	b.WriteByte(' ')
	space := true
	for _, r := range strings.ToLower(s) {
		switch r {
		case 'ä':
			b.WriteString("ae")
			space = false
			continue
		case 'ö':
			b.WriteString("oe")
			space = false
			continue
		case 'ü':
			b.WriteString("ue")
			space = false
			continue
		case 'ß':
			b.WriteString("ss")
			space = false
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
			continue
		}
		if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	if !space {
		b.WriteByte(' ')
	}
	return b.String()
}

// inflections are the endings a term may carry and still be the same word:
// English plurals and the common German ones ("Fahrstunden", "Termine").
var inflections = map[string]bool{"s": true, "es": true, "e": true, "n": true, "en": true, "er": true, "ern": true}

// termMatches reports whether the folded term occurs in the folded text as a
// word: starting at a word boundary (or, for a long term, as the tail of a
// compound like "Herrenfriseur"), and ending at one, with an inflection, or
// (for a long term) as the head of a compound like "Friseurtermin".
func termMatches(text, term string) bool {
	term = strings.TrimSpace(term)
	if term == "" {
		return false
	}
	n := len([]rune(term))
	for from := 0; ; {
		i := strings.Index(text[from:], term)
		if i < 0 {
			return false
		}
		i += from
		from = i + 1
		startOK := text[i-1] == ' ' || n >= 6
		if !startOK {
			continue
		}
		rest := text[i+len(term):]
		end := strings.IndexByte(rest, ' ')
		if end < 0 {
			end = len(rest)
		}
		tail := rest[:end]
		if tail == "" || inflections[tail] || n >= 5 {
			return true
		}
	}
}

// MatchPattern returns the pattern an event title (or a person's phrase like
// "driving lesson on Tuesday") belongs to, or nil. Shared by the calendar
// tools and the proactive engine so both agree on what counts as one.
//
// Terms (the name, the title and the match terms) match as words, case- and
// umlaut-insensitively, with plural and German endings allowed, so "Barber"
// does not match "Barbershop quartet" by accident but "Fahrstunden" finds
// "Fahrstunde". The longest matching term wins; on a tie a confirmed pattern
// beats a learned one.
func MatchPattern(patterns []store.AssistantEventPattern, text string) *store.AssistantEventPattern {
	folded := foldText(text)
	var best *store.AssistantEventPattern
	bestLen := 0
	for i := range patterns {
		p := &patterns[i]
		terms := append([]string{p.Name, p.Title}, p.MatchTerms...)
		for _, term := range terms {
			ft := strings.TrimSpace(foldText(term))
			if ft == "" || !termMatches(folded, ft) {
				continue
			}
			l := len(ft)
			if l > bestLen || (l == bestLen && best != nil && !best.Confirmed && p.Confirmed) {
				best, bestLen = p, l
			}
		}
	}
	return best
}

// normTitle is the grouping key for calendar titles: folded, with trailing
// counters dropped, so "Fahrstunde 7" and "Fahrstunde #8" are one thing.
func normTitle(title string) string {
	f := strings.Fields(foldText(title))
	for len(f) > 1 {
		last := strings.TrimLeft(f[len(f)-1], "#")
		if last == "" || strings.IndexFunc(last, func(r rune) bool { return !unicode.IsDigit(r) }) < 0 {
			f = f[:len(f)-1]
			continue
		}
		break
	}
	return strings.Join(f, " ")
}

// stripCounter drops trailing counters from a title as written, keeping its
// casing: "Fahrstunde #8" becomes "Fahrstunde".
func stripCounter(title string) string {
	f := strings.Fields(title)
	for len(f) > 1 {
		last := strings.Trim(f[len(f)-1], "#()[].:-")
		if last == "" || strings.IndexFunc(last, func(r rune) bool { return !unicode.IsDigit(r) }) < 0 {
			f = f[:len(f)-1]
			continue
		}
		break
	}
	return strings.Join(f, " ")
}

// holidayWords mark imported holiday, birthday and vacation entries, which
// recur but are nobody's appointment.
var holidayWords = []string{
	"holiday", "feiertag", "ferien", "birthday", "geburtstag", "christmas", "weihnacht",
	"ostern", "easter", "neujahr", "new year", "silvester", "pfingsten", "himmelfahrt",
	"fronleichnam", "reformationstag", "allerheiligen", "tag der deutschen einheit",
	"karfreitag", "ostermontag", "pfingstmontag", "namenstag", "anniversary", "jahrestag",
	"school vacation", "schulferien", "daylight saving", "sommerzeit", "winterzeit",
}

func looksLikeHoliday(s string) bool {
	f := foldText(s)
	for _, w := range holidayWords {
		if strings.Contains(f, " "+strings.TrimSpace(foldText(w))) {
			return true
		}
	}
	return false
}

// learnableCalendar leaves out trash schedules and feeds that are holidays or
// birthdays by name.
func learnableCalendar(c store.Calendar) bool {
	if c.Kind == "trash" {
		return false
	}
	return !looksLikeHoliday(c.Name)
}

// ---- learning -----------------------------------------------------------------

// learnBack and learnAhead bound the history the learner reads: a year back
// for the shape of things, and what is already booked ahead for the last
// occurrence (a booked haircut means no follow-up is due yet).
const (
	learnBack       = 365 * 24 * time.Hour
	learnAhead      = 180 * 24 * time.Hour
	learnMinCount   = 3
	learnMaxPerRun  = 20
	learnMaxCV      = 0.35
	learnMinGapDays = 7.0
)

// userCalendars returns the calendars the user may view, by the same rule
// the REST API and the calendar tools apply, evaluated from the user's own
// grants. It never falls back to every calendar.
func userCalendars(ctx context.Context, st *store.Store, userID uuid.UUID) ([]store.Calendar, error) {
	grants, err := st.UserGrants(ctx, userID)
	if err != nil {
		return nil, err
	}
	cals, err := st.ListCalendars(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.Calendar, 0, len(cals))
	for _, c := range cals {
		if rbac.Evaluate(grants, "calendar/"+c.ID.String(), rbac.LevelView) {
			out = append(out, c)
		}
	}
	return out, nil
}

// occurrence is one event instance as the learner sees it.
type occurrence struct {
	title    string
	start    time.Time
	end      time.Time
	allDay   bool
	location string
	calendar uuid.UUID
}

// learnInstances expands the calendars' events over the learning window and
// keeps the ones that can be part of a pattern: single (not series) events,
// no multi-day all-day spans, nothing that looks like a holiday.
func learnInstances(ctx context.Context, st *store.Store, cals []store.Calendar, now time.Time) ([]occurrence, error) {
	ids := make([]uuid.UUID, 0, len(cals))
	for _, c := range cals {
		if learnableCalendar(c) {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	from, to := now.Add(-learnBack), now.Add(learnAhead)
	rows, err := st.ListCalendarEventsInRange(ctx, ids, from, to)
	if err != nil {
		return nil, err
	}
	var out []occurrence
	for _, in := range calendar.Expand(rows, from, to) {
		if in.Recurring || strings.TrimSpace(in.Title) == "" || looksLikeHoliday(in.Title) {
			continue
		}
		if in.AllDay && in.End.Sub(in.Start) > 25*time.Hour {
			continue
		}
		out = append(out, occurrence{
			title: strings.TrimSpace(in.Title), start: in.Start, end: in.End, allDay: in.AllDay,
			location: strings.TrimSpace(in.Location), calendar: in.CalendarID,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].start.Before(out[j].start) })
	return out, nil
}

// learnedShape is what a group of occurrences says about the appointment.
type learnedShape struct {
	title       string
	durationMin int
	allDay      bool
	location    string
	calendar    *uuid.UUID
	followMin   *int32
	followMax   *int32
	count       int
	last        *time.Time
}

// shapeOf summarises a group (sorted by start). past is how many of them have
// already begun, the count the threshold applies to.
func shapeOf(group []occurrence, now time.Time) (learnedShape, int) {
	var sh learnedShape
	titles := map[string]int{}
	locs := map[string]int{}
	calsUsed := map[uuid.UUID]int{}
	var durs []float64
	allDay := 0
	past := 0
	var days []time.Time
	for _, o := range group {
		titles[stripCounter(o.title)]++
		if o.location != "" {
			locs[o.location]++
		}
		calsUsed[o.calendar]++
		if o.allDay {
			allDay++
		} else {
			durs = append(durs, o.end.Sub(o.start).Minutes())
		}
		if !o.start.After(now) {
			past++
		}
		// Two entries on one day are one appointment for interval purposes.
		day := time.Date(o.start.Year(), o.start.Month(), o.start.Day(), 0, 0, 0, 0, o.start.Location())
		if len(days) == 0 || !days[len(days)-1].Equal(day) {
			days = append(days, day)
		}
		s := o.start
		sh.last = &s
	}
	sh.count = len(group)
	sh.title = mostCommon(titles)
	sh.allDay = allDay*2 > len(group)
	if !sh.allDay && len(durs) > 0 {
		sh.durationMin = int(math.Round(median(durs)))
		if sh.durationMin > 10080 {
			sh.durationMin = 10080
		}
	}
	if loc := mostCommon(locs); loc != "" && locs[loc]*5 >= len(group)*2 {
		sh.location = loc
	}
	var bestCal uuid.UUID
	bestN := 0
	for id, n := range calsUsed {
		if n > bestN || (n == bestN && id.String() < bestCal.String()) {
			bestCal, bestN = id, n
		}
	}
	if bestN > 0 {
		sh.calendar = &bestCal
	}
	if minD, maxD, ok := followUpWindow(days); ok {
		sh.followMin, sh.followMax = &minD, &maxD
	}
	return sh, past
}

// followUpWindow reads a regular rhythm out of appointment days: when the
// gaps are steady (coefficient of variation at most learnMaxCV) and at least a
// week, the next one is due between 0.8 and 1.2 times the usual gap.
func followUpWindow(days []time.Time) (int32, int32, bool) {
	if len(days) < learnMinCount {
		return 0, 0, false
	}
	gaps := make([]float64, 0, len(days)-1)
	for i := 1; i < len(days); i++ {
		gaps = append(gaps, days[i].Sub(days[i-1]).Hours()/24)
	}
	med := median(gaps)
	if med < learnMinGapDays {
		return 0, 0, false
	}
	mean, sd := meanSD(gaps)
	if mean <= 0 || sd/mean > learnMaxCV {
		return 0, 0, false
	}
	lo := int32(math.Round(med * 0.8))
	hi := int32(math.Round(med * 1.2))
	lo = max(1, min(lo, 730))
	hi = max(lo, min(hi, 730))
	return lo, hi, true
}

// LearnPatterns looks through one user's calendar history and saves the
// recurring appointments it finds as unconfirmed patterns, refreshing the
// counters of existing ones. It returns how many patterns it added.
//
// Only calendars the user may view are read, by their own grants. Fields of a
// confirmed pattern are never changed; a learned one still unconfirmed is
// refreshed with what the calendar says now.
func LearnPatterns(ctx context.Context, st *store.Store, userID uuid.UUID) (int, error) {
	if st == nil || userID == uuid.Nil {
		return 0, errors.New("no user")
	}
	now := time.Now()
	cals, err := userCalendars(ctx, st, userID)
	if err != nil {
		return 0, err
	}
	occs, err := learnInstances(ctx, st, cals, now)
	if err != nil {
		return 0, err
	}
	existing, err := st.ListAssistantPatternsForLearning(ctx, userID)
	if err != nil {
		return 0, err
	}

	// Each occurrence goes to the existing pattern it matches, else to its
	// title group. Unconfirmed learned patterns match only their own title,
	// the same restraint the calendar tool applies.
	byPattern := map[uuid.UUID][]occurrence{}
	groups := map[string][]occurrence{}
	var order []string
	for _, o := range occs {
		if p := matchForEvent(existing, o.title); p != nil {
			byPattern[p.ID] = append(byPattern[p.ID], o)
			continue
		}
		key := normTitle(o.title)
		if key == "" {
			continue
		}
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], o)
	}

	for i := range existing {
		p := existing[i]
		group := byPattern[p.ID]
		if len(group) == 0 || p.Dismissed {
			continue
		}
		sh, _ := shapeOf(group, now)
		count := max(sh.count, p.Occurrences)
		last := sh.last
		if p.LastOccurrence != nil && (last == nil || p.LastOccurrence.After(*last)) {
			last = p.LastOccurrence
		}
		if err := st.SetAssistantPatternStats(ctx, userID, p.ID, count, last); err != nil {
			return 0, err
		}
		if p.Confirmed || p.Source != "learned" {
			continue
		}
		p.DurationMin, p.AllDay, p.Location, p.CalendarID = sh.durationMin, sh.allDay, sh.location, sh.calendar
		p.FollowUpMinDays, p.FollowUpMaxDays = sh.followMin, sh.followMax
		p.FollowUpMode = "off"
		if sh.followMin != nil {
			p.FollowUpMode = "suggest"
		}
		if _, err := st.UpdateAssistantPattern(ctx, p); err != nil {
			return 0, err
		}
	}

	added := 0
	for _, key := range order {
		if added >= learnMaxPerRun {
			break
		}
		group := groups[key]
		sh, past := shapeOf(group, now)
		if past < learnMinCount {
			continue
		}
		p := store.AssistantEventPattern{
			UserID: userID, Name: sh.title, Title: sh.title, DurationMin: sh.durationMin,
			AllDay: sh.allDay, Location: sh.location, CalendarID: sh.calendar,
			FollowUpMinDays: sh.followMin, FollowUpMaxDays: sh.followMax, FollowUpMode: "off",
			Source: "learned", Confirmed: false, Occurrences: sh.count, LastOccurrence: sh.last,
		}
		if sh.followMin != nil {
			p.FollowUpMode = "suggest"
		}
		if key != strings.TrimSpace(foldText(sh.title)) {
			p.MatchTerms = []string{key}
		}
		_, err := st.CreateAssistantPattern(ctx, p)
		switch {
		case errors.Is(err, store.ErrPatternLimit):
			return added, nil
		case errors.Is(err, store.ErrPatternNameTaken):
			continue
		case err != nil:
			return added, err
		}
		added++
	}
	return added, nil
}

// matchForEvent is MatchPattern with the restraint learned patterns need: a
// confirmed pattern matches by any of its terms, an unconfirmed one only when
// the title is its own title, give or take a counter.
func matchForEvent(patterns []store.AssistantEventPattern, title string) *store.AssistantEventPattern {
	if p := MatchPattern(confirmedOnly(patterns), title); p != nil {
		return p
	}
	key := normTitle(title)
	for i := range patterns {
		p := &patterns[i]
		if p.Confirmed {
			continue
		}
		if normTitle(p.Title) == key || normTitle(p.Name) == key {
			return p
		}
		for _, t := range p.MatchTerms {
			if normTitle(t) == key {
				return p
			}
		}
	}
	return nil
}

func confirmedOnly(patterns []store.AssistantEventPattern) []store.AssistantEventPattern {
	out := make([]store.AssistantEventPattern, 0, len(patterns))
	for _, p := range patterns {
		if p.Confirmed {
			out = append(out, p)
		}
	}
	return out
}

// ---- follow-up slots ------------------------------------------------------------

// busySpan is a stretch of time already taken in the person's calendars.
type busySpan struct{ start, end time.Time }

// slotPrefs is when a pattern's appointments usually happen, read from its
// history: a weekday (or -1 for none) and a time of day in minutes.
type slotPrefs struct {
	weekday     int
	minuteOfDay int
	known       bool
}

// prefsFromHistory takes the usual weekday (when at least half fall on it)
// and the median start time, rounded to a quarter hour.
func prefsFromHistory(starts []time.Time) slotPrefs {
	if len(starts) == 0 {
		return slotPrefs{weekday: -1, minuteOfDay: 10 * 60}
	}
	wd := map[time.Weekday]int{}
	var mins []float64
	for _, s := range starts {
		l := s.Local()
		wd[l.Weekday()]++
		mins = append(mins, float64(l.Hour()*60+l.Minute()))
	}
	pref := slotPrefs{weekday: -1, known: true}
	for d := time.Sunday; d <= time.Saturday; d++ {
		if n := wd[d]; n*2 >= len(starts) && (pref.weekday < 0 || n > wd[time.Weekday(pref.weekday)]) {
			pref.weekday = int(d)
		}
	}
	m := int(math.Round(median(mins)/15)) * 15
	pref.minuteOfDay = max(0, min(m, 23*60+45))
	return pref
}

// freeSlots proposes up to n starts within [from, to] that do not collide
// with busy, at the preferred time of day: days on the preferred weekday
// first, then the others in date order. Sundays are left out unless they are
// the preferred day. With no history, a few ordinary times are tried.
func freeSlots(from, to time.Time, dur time.Duration, pref slotPrefs, busy []busySpan, n int) []time.Time {
	if dur <= 0 {
		dur = time.Hour
	}
	times := []int{pref.minuteOfDay}
	if !pref.known {
		times = []int{10 * 60, 14 * 60, 16 * 60}
	}
	free := func(s time.Time) bool {
		e := s.Add(dur)
		for _, b := range busy {
			if s.Before(b.end) && b.start.Before(e) {
				return false
			}
		}
		return true
	}
	loc := time.Local
	day := time.Date(from.In(loc).Year(), from.In(loc).Month(), from.In(loc).Day(), 0, 0, 0, 0, loc)
	var preferred, others []time.Time
	for ; !day.After(to); day = day.AddDate(0, 0, 1) {
		wd := int(day.Weekday())
		if wd == 0 && pref.weekday != 0 {
			continue
		}
		for _, m := range times {
			s := day.Add(time.Duration(m) * time.Minute)
			if s.Before(from) || s.After(to) || !free(s) {
				continue
			}
			if pref.weekday >= 0 && wd == pref.weekday {
				preferred = append(preferred, s)
			} else {
				others = append(others, s)
			}
			break
		}
	}
	out := append(preferred, others...)
	if len(out) > n {
		// Keep the choice spread: earliest first within the preference order.
		out = out[:n]
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

// ---- small statistics -------------------------------------------------------------

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return (s[m-1] + s[m]) / 2
}

func meanSD(v []float64) (float64, float64) {
	if len(v) == 0 {
		return 0, 0
	}
	var sum float64
	for _, x := range v {
		sum += x
	}
	mean := sum / float64(len(v))
	var sq float64
	for _, x := range v {
		sq += (x - mean) * (x - mean)
	}
	return mean, math.Sqrt(sq / float64(len(v)))
}

func mostCommon(m map[string]int) string {
	best, bestN := "", 0
	for k, n := range m {
		if n > bestN || (n == bestN && k < best) {
			best, bestN = k, n
		}
	}
	return best
}
