package assistant

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Reminder times arrive the way people say them. The model is asked for an
// absolute local time, but "in 20 minutes", "tomorrow 9:00" and "20:30" are
// common enough, in English and German, that they are read here too, in the
// server's time zone (the household's), so a model that does arithmetic
// badly cannot set a reminder for the wrong hour.

var (
	relRe   = regexp.MustCompile(`^(?:in\s+)?(\d+(?:[.,]\d+)?|an?|one|eine[mnr]?|ein|half an|einer halben|eine halbe)\s*([a-zäöü]+)$`)
	clockRe = regexp.MustCompile(`^(?:at\s+|um\s+)?(\d{1,2})(?:[:.](\d{2}))?\s*(am|pm|uhr|h)?$`)
)

// unitOf maps a spoken unit to its length.
func unitOf(u string) (time.Duration, bool) {
	switch u {
	case "m", "min", "mins", "minute", "minutes", "minuten":
		return time.Minute, true
	case "hr", "hrs", "hour", "hours", "std", "stunde", "stunden":
		return time.Hour, true
	case "d", "day", "days", "tag", "tage", "tagen":
		return 24 * time.Hour, true
	case "w", "week", "weeks", "woche", "wochen":
		return 7 * 24 * time.Hour, true
	}
	return 0, false
}

// parseClock reads "9", "9:30", "21.30", "8pm", "20 Uhr" as minutes after
// midnight.
func parseClock(s string) (int, bool) {
	m := clockRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	h, _ := strconv.Atoi(m[1])
	mins := 0
	if m[2] != "" {
		mins, _ = strconv.Atoi(m[2])
	}
	switch m[3] {
	case "pm":
		if h < 12 {
			h += 12
		}
	case "am":
		if h == 12 {
			h = 0
		}
	}
	if h > 23 || mins > 59 {
		return 0, false
	}
	return h*60 + mins, true
}

// defaultReminderHour is used when only a day is given.
const defaultReminderHour = 9

// resolveDue turns a reminder time into an instant. It returns a short note
// when it had to interpret (a bare time that already passed today is
// tomorrow's).
func resolveDue(s string, now time.Time) (time.Time, string, error) {
	raw := strings.TrimSpace(s)
	low := strings.ToLower(raw)
	if low == "" {
		return time.Time{}, "", fmt.Errorf("a reminder needs a time")
	}
	loc := now.Location()

	if m := relRe.FindStringSubmatch(low); m != nil {
		unit, ok := unitOf(m[2])
		if ok {
			var n float64
			switch m[1] {
			case "half an", "einer halben", "eine halbe":
				n = 0.5
			case "a", "an", "one", "ein", "eine", "einen", "einem", "einer":
				n = 1
			default:
				n, _ = strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
			}
			if n > 0 {
				return now.Add(time.Duration(n * float64(unit))).Truncate(time.Second), "", nil
			}
		}
	}

	day := func(offset int) time.Time {
		d := now.In(loc)
		return time.Date(d.Year(), d.Month(), d.Day()+offset, 0, 0, 0, 0, loc)
	}
	for _, rel := range []struct {
		words  []string
		offset int
	}{
		{[]string{"day after tomorrow", "übermorgen", "uebermorgen"}, 2},
		{[]string{"tomorrow", "morgen"}, 1},
		{[]string{"today", "heute", "tonight", "heute abend"}, 0},
	} {
		for _, w := range rel.words {
			if low != w && !strings.HasPrefix(low, w+" ") {
				continue
			}
			rest := strings.TrimSpace(strings.TrimPrefix(low, w))
			mins := defaultReminderHour * 60
			if w == "tonight" || w == "heute abend" {
				mins = 19 * 60
			}
			if rest != "" {
				m, ok := parseClock(rest)
				if !ok {
					return time.Time{}, "", fmt.Errorf("could not read the time in %q; use e.g. 2026-08-25 10:00", raw)
				}
				mins = m
			}
			return day(rel.offset).Add(time.Duration(mins) * time.Minute), "", nil
		}
	}

	if mins, ok := parseClock(low); ok {
		t := day(0).Add(time.Duration(mins) * time.Minute)
		if !t.After(now) {
			return day(1).Add(time.Duration(mins) * time.Minute), "that time has passed today, so it is set for tomorrow", nil
		}
		return t, "", nil
	}

	t, dateOnly, err := parseWhen(raw)
	if err != nil {
		return time.Time{}, "", fmt.Errorf("could not read the time %q; use a local time like 2026-08-25 10:00, or \"in 20 minutes\"", raw)
	}
	if dateOnly {
		t = time.Date(t.Year(), t.Month(), t.Day(), defaultReminderHour, 0, 0, 0, loc)
	}
	return t, "", nil
}
