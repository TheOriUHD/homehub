package api

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/TheOriUHD/homehub/internal/store"
)

// The proactive engine's decisions that need no database: when a message may
// go out, when a follow-up is due and which slots are free, and the plain text
// every kind falls back to when no model can write it. Kept apart so each
// rule is tested on its own.

// Proactive message kinds, as stored in assistant_proactive_log.
const (
	proactiveReminder = "reminder"
	proactiveFollowUp = "follow_up"
	proactiveHeadsUp  = "heads_up"
	proactiveBrief    = "brief"
	proactiveRoutine  = "routine"
	// proactiveInitiative is a message the assistant decided on by itself:
	// news on something the person cares about, a correction to an earlier
	// message, something it noticed.
	proactiveInitiative = "initiative"
)

// proactiveVerdict is what the preferences make of one message right now.
type proactiveVerdict int

const (
	verdictSend  proactiveVerdict = iota
	verdictDefer                  // not now; a later sweep tries again
	verdictDrop                   // not at all (switched off, or over the cap for a low-value kind)
)

// parseHHMM reads a local "HH:MM".
func parseHHMM(s string) (int, int, bool) {
	h, m, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return 0, 0, false
	}
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, 0, false
	}
	return hh, mm, true
}

// atClock is the instant on t's local date (in loc) at the given "HH:MM";
// fallback is used when the clock cannot be read.
func atClock(t time.Time, hhmm, fallback string, loc *time.Location) time.Time {
	h, m, ok := parseHHMM(hhmm)
	if !ok {
		h, m, _ = parseHHMM(fallback)
	}
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), h, m, 0, 0, loc)
}

// localMidnight is the start of t's local day.
func localMidnight(t time.Time, loc *time.Location) time.Time {
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, loc)
}

// minuteOfDay is t's local clock as minutes since midnight.
func minuteOfDay(t time.Time, loc *time.Location) int {
	l := t.In(loc)
	return l.Hour()*60 + l.Minute()
}

// inQuietHours reports whether t falls in the person's quiet hours. Equal
// start and end means there are none; start after end wraps midnight.
func inQuietHours(t time.Time, prefs store.AssistantProactivePrefs, loc *time.Location) bool {
	sh, sm, ok1 := parseHHMM(prefs.QuietStart)
	eh, em, ok2 := parseHHMM(prefs.QuietEnd)
	if !ok1 || !ok2 {
		return false
	}
	start, end, now := sh*60+sm, eh*60+em, minuteOfDay(t, loc)
	switch {
	case start == end:
		return false
	case start < end:
		return now >= start && now < end
	default:
		return now >= start || now < end
	}
}

// quietEndOn is when quiet hours end on t's local date (the morning edge).
func quietEndOn(t time.Time, prefs store.AssistantProactivePrefs, loc *time.Location) time.Time {
	return atClock(t, prefs.QuietEnd, "07:00", loc)
}

// gateProactive applies the person's preferences to one message. Reminders
// and routines never come through here: the person asked for those at that
// time. sentToday is what already went out since local midnight (reminders
// excluded).
func gateProactive(kind string, prefs store.AssistantProactivePrefs, now time.Time, loc *time.Location, sentToday int) (proactiveVerdict, string) {
	if !prefs.Enabled {
		return verdictDrop, "proactive messages are switched off"
	}
	switch kind {
	case proactiveFollowUp:
		if !prefs.FollowUps {
			return verdictDrop, "follow-ups are switched off"
		}
	case proactiveHeadsUp:
		if !prefs.EventHeadsUp {
			return verdictDrop, "event heads-ups are switched off"
		}
	case proactiveBrief:
		if !prefs.MorningBrief {
			return verdictDrop, "the morning brief is switched off"
		}
	case proactiveInitiative:
		if !prefs.Initiatives {
			return verdictDrop, "messages on the assistant's own initiative are switched off"
		}
	}
	if inQuietHours(now, prefs, loc) {
		return verdictDefer, "quiet hours"
	}
	if prefs.MaxPerDay > 0 && sentToday >= prefs.MaxPerDay {
		if kind == proactiveFollowUp {
			// Worth saying tomorrow; the count starts again at midnight.
			return verdictDefer, "daily cap reached, the follow-up waits for tomorrow"
		}
		return verdictDrop, "daily cap reached"
	}
	return verdictSend, ""
}

// ---- follow-ups -----------------------------------------------------------

// followUpPlan is where the next appointment of a pattern belongs.
type followUpPlan struct {
	// OpenAt is when the window opened, in the morning after quiet hours.
	OpenAt time.Time
	// From and To bound the days slots may fall on (local midnights, To
	// inclusive).
	From, To time.Time
	// Hour and Minute are the pattern's usual time of day.
	Hour, Minute int
	Duration     time.Duration
	AllDay       bool
}

// followUpRef names one follow-up cycle: one message per pattern per last
// occurrence.
func followUpRef(p store.AssistantEventPattern) string {
	if p.LastOccurrence == nil {
		return p.ID.String()
	}
	return p.ID.String() + "@" + p.LastOccurrence.UTC().Format("2006-01-02")
}

// planFollowUp decides whether a pattern's follow-up is due now and where
// the next one would go. ok is false when the pattern has no follow-up, has
// never happened, or the window has not opened yet.
func planFollowUp(p store.AssistantEventPattern, now time.Time, prefs store.AssistantProactivePrefs, loc *time.Location) (followUpPlan, bool) {
	if p.FollowUpMode != "suggest" && p.FollowUpMode != "book" {
		return followUpPlan{}, false
	}
	if p.LastOccurrence == nil || p.FollowUpMinDays == nil || *p.FollowUpMinDays < 1 {
		return followUpPlan{}, false
	}
	minDays := int(*p.FollowUpMinDays)
	maxDays := minDays + 7
	if p.FollowUpMaxDays != nil && int(*p.FollowUpMaxDays) >= minDays {
		maxDays = int(*p.FollowUpMaxDays)
	}
	last := p.LastOccurrence.In(loc)
	lastDay := localMidnight(last, loc)
	openDay := lastDay.AddDate(0, 0, minDays)
	plan := followUpPlan{
		OpenAt:   quietEndOn(openDay, prefs, loc),
		Hour:     last.Hour(),
		Minute:   last.Minute(),
		Duration: time.Duration(p.DurationMin) * time.Minute,
		AllDay:   p.AllDay,
	}
	if plan.Duration <= 0 {
		plan.Duration = time.Hour
	}
	if now.Before(plan.OpenAt) {
		return plan, false
	}
	plan.From = openDay
	if today := localMidnight(now, loc); plan.From.Before(today) {
		plan.From = today
	}
	plan.To = lastDay.AddDate(0, 0, maxDays)
	// A window that has (nearly) closed still gets real choices: a late
	// suggestion beats none.
	if min := plan.From.AddDate(0, 0, 6); plan.To.Before(min) {
		plan.To = plan.From.AddDate(0, 0, 13)
	}
	return plan, true
}

// busySpan is a stretch of time already taken in the person's calendars.
type busySpan struct{ Start, End time.Time }

// findFreeSlots walks the plan's days and returns up to n starts at the usual
// time that clash with nothing, none earlier than notBefore. The second
// choice is preferably a couple of days after the first, so the person gets
// a real choice rather than two neighbouring days.
func findFreeSlots(plan followUpPlan, busy []busySpan, notBefore time.Time, n int, loc *time.Location) []time.Time {
	if n <= 0 {
		return nil
	}
	var free []time.Time
	for day := plan.From; !day.After(plan.To); day = day.AddDate(0, 0, 1) {
		var start, end time.Time
		if plan.AllDay {
			start = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, loc)
			end = start.AddDate(0, 0, 1)
			if start.Before(localMidnight(notBefore, loc).AddDate(0, 0, 1)) {
				continue
			}
		} else {
			start = time.Date(day.Year(), day.Month(), day.Day(), plan.Hour, plan.Minute, 0, 0, loc)
			end = start.Add(plan.Duration)
			if start.Before(notBefore) {
				continue
			}
		}
		clash := false
		for _, b := range busy {
			if b.Start.Before(end) && b.End.After(start) {
				clash = true
				break
			}
		}
		if !clash {
			free = append(free, start)
		}
	}
	if len(free) <= n {
		return free
	}
	out := []time.Time{free[0]}
	for _, t := range free[1:] {
		if len(out) == n {
			break
		}
		if t.Sub(out[len(out)-1]) >= 48*time.Hour {
			out = append(out, t)
		}
	}
	for _, t := range free[1:] {
		if len(out) == n {
			break
		}
		if !containsTime(out, t) {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Before(out[j]) })
	return out
}

func containsTime(list []time.Time, t time.Time) bool {
	for _, x := range list {
		if x.Equal(t) {
			return true
		}
	}
	return false
}

// ---- plain text -------------------------------------------------------------

const proactiveWhen = "Mon 2 Jan 15:04"

// slotText renders one proposed start.
func slotText(t time.Time, allDay bool, loc *time.Location) string {
	if allDay {
		return t.In(loc).Format("Mon 2 Jan")
	}
	return t.In(loc).Format(proactiveWhen)
}

// sinceText says how long ago a date was, the way a person would.
func sinceText(last, now time.Time) string {
	days := int(now.Sub(last).Hours() / 24)
	switch {
	case days >= 14:
		return fmt.Sprintf("%d weeks", days/7)
	case days == 1:
		return "a day"
	default:
		return fmt.Sprintf("%d days", days)
	}
}

func reminderText(text string) string {
	return "A reminder you asked for, Sir: " + strings.TrimSpace(text)
}

func templateHeadsUp(ev proactiveEvent, loc *time.Location) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s at %s, Sir", oneLine(ev.Title, 120), ev.Start.In(loc).Format("15:04"))
	if ev.Location != "" {
		fmt.Fprintf(&b, ", at %s", oneLine(ev.Location, 160))
	}
	b.WriteString(".")
	if notes := oneLine(ev.Notes, 200); notes != "" {
		b.WriteString(" Notes: " + notes)
	}
	return b.String()
}

func templateFollowUpSuggest(p store.AssistantEventPattern, slots []time.Time, now time.Time, loc *time.Location) string {
	what := patternLabel(p)
	var b strings.Builder
	fmt.Fprintf(&b, "It has been %s since your last %s, Sir.", sinceText(*p.LastOccurrence, now), what)
	switch len(slots) {
	case 0:
		b.WriteString(" I could not find a free slot at the usual time. Want me to look at other times?")
	case 1:
		fmt.Fprintf(&b, " %s is free. Should I book it?", slotText(slots[0], p.AllDay, loc))
	default:
		fmt.Fprintf(&b, " %s or %s are free. Should I book one?", slotText(slots[0], p.AllDay, loc), slotText(slots[1], p.AllDay, loc))
	}
	return b.String()
}

func templateFollowUpBooked(p store.AssistantEventPattern, at time.Time, calendarName string, loc *time.Location) string {
	var b strings.Builder
	fmt.Fprintf(&b, "I booked your next %s for %s", patternLabel(p), slotText(at, p.AllDay, loc))
	if p.Location != "" {
		fmt.Fprintf(&b, " at %s", oneLine(p.Location, 120))
	}
	if calendarName != "" {
		fmt.Fprintf(&b, " in %s", calendarName)
	}
	b.WriteString(", Sir. Say if it should move.")
	return b.String()
}

// briefFacts is what the morning brief covers.
type briefFacts struct {
	Events    []proactiveEvent
	Reminders []store.AssistantReminder
	Problems  []string
}

func templateBrief(f briefFacts, loc *time.Location) string {
	var b strings.Builder
	b.WriteString("Good morning, Sir.")
	if len(f.Events) == 0 {
		b.WriteString(" Nothing in the calendar today.")
	} else {
		b.WriteString(" Today:")
		for _, ev := range f.Events {
			b.WriteString("\n- " + eventLine(ev, loc))
		}
	}
	if len(f.Reminders) > 0 {
		b.WriteString("\nReminders:")
		for _, r := range f.Reminders {
			b.WriteString("\n- " + r.DueAt.In(loc).Format("15:04") + " " + oneLine(r.Text, 160))
		}
	}
	if len(f.Problems) > 0 {
		b.WriteString("\nNeeds a look:")
		for _, p := range f.Problems {
			b.WriteString("\n- " + p)
		}
	}
	return b.String()
}

// eventLine is one event as a brief or prompt line.
func eventLine(ev proactiveEvent, loc *time.Location) string {
	line := oneLine(ev.Title, 120)
	if ev.AllDay {
		line = "all day: " + line
	} else {
		line = ev.Start.In(loc).Format("15:04") + " " + line
	}
	if ev.Location != "" {
		line += " (" + oneLine(ev.Location, 120) + ")"
	}
	return line
}

// patternLabel is how a pattern reads in a sentence.
func patternLabel(p store.AssistantEventPattern) string {
	if t := strings.TrimSpace(p.Title); t != "" {
		return oneLine(t, 80)
	}
	return oneLine(p.Name, 80)
}

// oneLine flattens and clips text from a calendar or a model.
func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}
