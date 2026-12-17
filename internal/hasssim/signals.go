package hasssim

import (
	"fmt"
	"hash/fnv"
	"math"
	"time"
)

// The numeric sensors are pure functions of time, so the live value, the
// 24 hours of backfilled history, and the recorder answers all agree, and a
// restart picks up exactly where the curve left off.

// zone is the simulated home's clock (get_config reports Europe/Berlin).
var zone = func() *time.Location {
	if loc, err := time.LoadLocation("Europe/Berlin"); err == nil {
		return loc
	}
	return time.FixedZone("CET", 3600)
}()

// hourOfDay is the local time as fractional hours, 0..24.
func hourOfDay(t time.Time) float64 {
	l := t.In(zone)
	return float64(l.Hour()) + float64(l.Minute())/60 + float64(l.Second())/3600
}

func weekend(t time.Time) bool {
	d := t.In(zone).Weekday()
	return d == time.Saturday || d == time.Sunday
}

// daily peaks at peakHour and bottoms out twelve hours later.
func daily(t time.Time, peakHour float64) float64 {
	return math.Cos(2 * math.Pi * (hourOfDay(t) - peakHour) / 24)
}

// wave is a slow wiggle with a period in minutes and a per-sensor phase.
func wave(t time.Time, periodMin float64, key string) float64 {
	return math.Sin(2*math.Pi*float64(t.Unix())/60/periodMin + phase(key))
}

// bump is a bell around a local hour, width in hours.
func bump(t time.Time, center, width float64) float64 {
	d := (hourOfDay(t) - center) / width
	return math.Exp(-d * d)
}

func phase(key string) float64 {
	return float64(hash(key)%6283) / 1000
}

func hash(parts ...any) uint32 {
	h := fnv.New32a()
	for _, p := range parts {
		fmt.Fprint(h, p, "|")
	}
	return h.Sum32()
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// ---- rooms -----------------------------------------------------------------

func roomTemp(area string, t time.Time) float64 {
	w := 0.18*wave(t, 53, area+"t") + 0.06*wave(t, 11, area+"t2")
	switch area {
	case "living_room":
		return 21.2 + 0.7*daily(t, 19) + 0.6*bump(t, 20.5, 1.5) + w
	case "kitchen":
		return 20.6 + 0.5*daily(t, 18) + 1.4*bump(t, 12.6, 0.6) + 1.8*bump(t, 19, 0.7) + w
	case "bedroom":
		return 18.9 + 0.5*daily(t, 21) + 0.4*bump(t, 7, 0.8) + w
	case "office":
		v := 20.4 + 0.5*daily(t, 15) + w
		if !weekend(t) {
			v += 0.7 * bump(t, 14, 3)
		}
		return v
	case "bathroom":
		return 22.1 + 0.4*daily(t, 19) + 1.6*bump(t, 7.3, 0.4) + 0.9*bump(t, 21.5, 0.4) + w
	case "hallway":
		return 19.6 + 0.4*daily(t, 18) + w
	case "garden":
		return 3.1 + 3.4*daily(t, 14.5) + 0.5*wave(t, 97, "garden") + 0.2*wave(t, 23, "garden2")
	}
	return 20
}

func roomHumidity(area string, t time.Time) float64 {
	w := 1.2*wave(t, 71, area+"h") + 0.4*wave(t, 17, area+"h2")
	switch area {
	case "bathroom":
		return 54 + 21*bump(t, 7.4, 0.35) + 14*bump(t, 21.6, 0.35) + w
	case "kitchen":
		return 47 + 6*bump(t, 12.7, 0.6) + 8*bump(t, 19.1, 0.7) + w
	case "bedroom":
		return 49 + 4*daily(t, 6) + w
	case "garden":
		return 82 - 9*daily(t, 14.5) + 2*w
	}
	return 44 - 2*daily(t, 15) + w
}

func co2(area string, t time.Time) float64 {
	w := 25*wave(t, 41, area+"c") + 10*wave(t, 9, area+"c2")
	switch area {
	case "office":
		v := 470 + w
		if !weekend(t) {
			// Two work blocks, aired at lunch.
			v += 520*bump(t, 11.2, 1.4) + 430*bump(t, 15.6, 1.3)
		}
		return v
	case "living_room":
		return 520 + 380*bump(t, 20.5, 1.8) + 120*bump(t, 8, 0.8) + w
	}
	return 500 + w
}

// ---- power -----------------------------------------------------------------

// washerPower is one wash cycle a day from 10:00 to 11:30: a heating phase,
// then the drum, then a spin.
func washerPower(t time.Time) float64 {
	h := hourOfDay(t)
	switch {
	case h >= 10 && h < 10.3:
		return 1950 + 60*wave(t, 3, "washheat")
	case h >= 10.3 && h < 11.25:
		return 140 + 70*math.Abs(wave(t, 2, "washdrum"))
	case h >= 11.25 && h < 11.5:
		return 420 + 90*wave(t, 1.5, "washspin")
	}
	return 0.4
}

func deskPower(t time.Time) float64 {
	h := hourOfDay(t)
	if !weekend(t) && h >= 8.5 && h < 18 {
		return 92 + 18*wave(t, 13, "desk") + 6*wave(t, 3, "desk2")
	}
	return 2.6
}

func housePower(t time.Time) float64 {
	v := 230 + 25*wave(t, 29, "base") + 15*wave(t, 7, "base2") // fridge, network, standby
	v += 260*bump(t, 7.2, 0.6) + 520*bump(t, 19.5, 2)          // mornings and evenings
	v += 1700*bump(t, 12.6, 0.3) + 2100*bump(t, 19, 0.35)      // cooking
	v += 90 * bump(t, 17.5, 4)                                 // lights after dark
	return v + washerPower(t) + deskPower(t)
}

// energyToday integrates house power since local midnight, in kWh.
func energyToday(t time.Time) float64 {
	l := t.In(zone)
	midnight := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, zone)
	const step = 5 * time.Minute
	var kwh float64
	for at := midnight; at.Before(t); at = at.Add(step) {
		d := step
		if rest := t.Sub(at); rest < d {
			d = rest
		}
		kwh += housePower(at) / 1000 * d.Hours()
	}
	return kwh
}

// ---- binary ----------------------------------------------------------------

// motion reports movement in two-minute slots, likelier in busy hours.
func motion(area string, t time.Time) bool {
	h := hourOfDay(t)
	var p uint32
	switch area {
	case "hallway":
		switch {
		case h >= 6.5 && h < 8.5, h >= 17 && h < 22.5:
			p = 35
		case h >= 8.5 && h < 17:
			p = 10
		default:
			p = 1
		}
	case "garden":
		switch {
		case h >= 8 && h < 16.5:
			p = 6
		default:
			p = 2 // foxes
		}
	}
	return hash(area, t.Unix()/120)%100 < p
}

// window reports a fixed airing routine.
func window(id string, t time.Time) bool {
	h := hourOfDay(t)
	switch id {
	case "bathroom":
		return h >= 7.75 && h < 8.1
	case "bedroom":
		return h >= 7 && h < 7.25
	case "kitchen":
		return h >= 19.6 && h < 19.75
	}
	return false
}

// frontDoor is open for a minute when someone leaves or comes home.
func frontDoor(t time.Time) bool {
	h := hourOfDay(t)
	for _, at := range []float64{7.7, 12.9, 17.9, 18.4} {
		if h >= at && h < at+1.0/60 {
			return true
		}
	}
	return false
}

// ---- climate ---------------------------------------------------------------

// climateTarget is the heating schedule, for history.
func climateTarget(area string, t time.Time) float64 {
	h := hourOfDay(t)
	switch area {
	case "living_room":
		if h >= 6 && h < 23 {
			return 21.5
		}
		return 18
	case "bedroom":
		return 19
	case "office":
		if !weekend(t) && h >= 7.5 && h < 18.5 {
			return 21
		}
		return 17.5
	case "bathroom":
		if (h >= 6 && h < 9) || (h >= 20 && h < 22.5) {
			return 23
		}
		return 20
	}
	return 20
}

// sunUp is a December day at 52°N.
func sunUp(t time.Time) bool {
	h := hourOfDay(t)
	return h >= 8.2 && h < 16.25
}
