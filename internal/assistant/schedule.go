package assistant

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
)

// Routine schedules are standard five-field cron expressions, read in the
// routine's own time zone (the server's when empty).

var routineParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// RoutineLocation resolves a routine's time zone name.
func RoutineLocation(tz string) (*time.Location, error) {
	tz = strings.TrimSpace(tz)
	if tz == "" {
		return time.Local, nil
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("unknown time zone %q", tz)
	}
	return loc, nil
}

// ValidateRoutineSchedule checks a schedule and refuses one that fires more
// often than every 15 minutes: a routine is a model run, not a poller.
func ValidateRoutineSchedule(schedule, tz string) error {
	loc, err := RoutineLocation(tz)
	if err != nil {
		return err
	}
	sched, err := routineParser.Parse(strings.TrimSpace(schedule))
	if err != nil {
		return fmt.Errorf("invalid schedule %q: use five-field cron, e.g. \"0 18 * * 0\"", schedule)
	}
	first := sched.Next(time.Now().In(loc))
	second := sched.Next(first)
	third := sched.Next(second)
	if second.Sub(first) < 15*time.Minute || third.Sub(second) < 15*time.Minute {
		return fmt.Errorf("schedule %q runs more often than every 15 minutes", schedule)
	}
	return nil
}

// RoutineNextRun is the first time after after that the schedule fires.
func RoutineNextRun(schedule, tz string, after time.Time) (time.Time, error) {
	loc, err := RoutineLocation(tz)
	if err != nil {
		return time.Time{}, err
	}
	sched, err := routineParser.Parse(strings.TrimSpace(schedule))
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid schedule %q", schedule)
	}
	return sched.Next(after.In(loc)), nil
}

var dowNames = []string{"Sundays", "Mondays", "Tuesdays", "Wednesdays", "Thursdays", "Fridays", "Saturdays"}

// ScheduleText describes the common schedule shapes in words ("Sundays at
// 18:00", "Every day at 07:30", "Weekdays at 08:00", "Monthly on day 1 at
// 09:00") and falls back to the expression itself.
func ScheduleText(schedule string) string {
	f := strings.Fields(schedule)
	if len(f) != 5 {
		return schedule
	}
	min, errM := strconv.Atoi(f[0])
	hour, errH := strconv.Atoi(f[1])
	if errM != nil || errH != nil || min < 0 || min > 59 || hour < 0 || hour > 23 {
		return schedule
	}
	at := fmt.Sprintf("%02d:%02d", hour, min)
	dom, mon, dow := f[2], f[3], f[4]
	if mon != "*" {
		return schedule
	}
	switch {
	case dom == "*" && dow == "*":
		return "Every day at " + at
	case dom == "*" && (dow == "1-5" || dow == "MON-FRI"):
		return "Weekdays at " + at
	case dom == "*" && (dow == "0,6" || dow == "6,0" || dow == "SAT,SUN"):
		return "Weekends at " + at
	case dom == "*":
		days := strings.Split(dow, ",")
		names := make([]string, 0, len(days))
		for _, d := range days {
			n, err := strconv.Atoi(d)
			if err != nil || n < 0 || n > 7 {
				return schedule
			}
			names = append(names, dowNames[n%7])
		}
		return strings.Join(names, " and ") + " at " + at
	case dow == "*":
		if _, err := strconv.Atoi(dom); err == nil {
			return "Monthly on day " + dom + " at " + at
		}
	}
	return schedule
}
