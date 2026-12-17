package hasssim

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"time"
)

// Sample is one historic metric observation, shaped like the homeassistant
// driver's Collect output: sensors under their device class (or "value")
// with their unit, binary sensors as "state" 0/1, climate entities as
// current_temperature and target_temperature in °C.
type Sample struct {
	EntityID string
	Metric   string
	Unit     string
	TS       time.Time
	Value    float64
}

// Samples replays the clock-driven home over [from, to) every step, for
// backfilling HomeHub's own history.
func (s *Server) Samples(from, to time.Time, step time.Duration) []Sample {
	type series struct {
		id, metric, unit string
		value            func(time.Time) (float64, bool)
	}
	var all []series
	s.mu.Lock()
	for _, id := range s.order {
		e := s.entities[id]
		domain, objectID, _ := strings.Cut(id, ".")
		switch domain {
		case "sensor":
			metric := "value"
			if dc, ok := e.attrs["device_class"].(string); ok && dc != "" {
				metric = dc
			}
			unit, _ := e.attrs["unit_of_measurement"].(string)
			live, fixed := e.live, e.state
			all = append(all, series{id, metric, unit, func(t time.Time) (float64, bool) {
				st := fixed
				if live != nil {
					st = live(t)
				}
				v, err := strconv.ParseFloat(st, 64)
				return v, err == nil
			}})
		case "binary_sensor":
			if live := e.live; live != nil {
				all = append(all, series{id, "state", "", func(t time.Time) (float64, bool) {
					if live(t) == "on" {
						return 1, true
					}
					return 0, true
				}})
			}
		case "climate":
			all = append(all,
				series{id, "current_temperature", "°C", func(t time.Time) (float64, bool) { return round(roomTemp(objectID, t), 1), true }},
				series{id, "target_temperature", "°C", func(t time.Time) (float64, bool) { return climateTarget(objectID, t), true }})
		}
	}
	s.mu.Unlock()

	var out []Sample
	for t := from; t.Before(to); t = t.Add(step) {
		for _, sr := range all {
			if v, ok := sr.value(t); ok {
				out = append(out, Sample{EntityID: sr.id, Metric: sr.metric, Unit: sr.unit, TS: t, Value: v})
			}
		}
	}
	return out
}

func parseTime(raw json.RawMessage, fallback time.Time) time.Time {
	var str string
	if json.Unmarshal(raw, &str) != nil || str == "" {
		return fallback
	}
	if t, err := time.Parse(time.RFC3339Nano, str); err == nil {
		return t
	}
	return fallback
}

func unixSec(t time.Time) float64 { return float64(t.UnixNano()) / 1e9 }

// history answers history/history_during_period in Home Assistant's
// compressed form: {entity_id: [{"s": state, "a": attrs, "lu": seconds}]}.
func (s *Server) history(id int64, msg map[string]json.RawMessage) map[string]any {
	now := time.Now()
	start := parseTime(msg["start_time"], now.Add(-24*time.Hour))
	end := parseTime(msg["end_time"], now)
	if end.After(now) {
		end = now
	}
	var ids []string
	_ = json.Unmarshal(msg["entity_ids"], &ids)
	var noAttrs, minimal bool
	_ = json.Unmarshal(msg["no_attributes"], &noAttrs)
	_ = json.Unmarshal(msg["minimal_response"], &minimal)
	if len(ids) == 0 {
		return fail(id, "invalid_format", "required key not provided @ data['entity_ids']")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]any{}
	for _, eid := range ids {
		e, found := s.entities[eid]
		if !found {
			continue
		}
		point := func(state string, at time.Time, first bool) map[string]any {
			p := map[string]any{"s": state, "lu": unixSec(at)}
			if !noAttrs && (!minimal || first) {
				p["a"] = e.snapshot()["attributes"]
			}
			return p
		}
		var rows []map[string]any
		if e.live == nil {
			at := e.changed
			if at.Before(start) {
				at = start
			}
			rows = append(rows, point(e.state, at, true))
		} else {
			last := ""
			for t := start; t.Before(end); t = t.Add(time.Minute) {
				if st := e.live(t); st != last || len(rows) == 0 {
					rows = append(rows, point(st, t, len(rows) == 0))
					last = st
				}
			}
		}
		out[eid] = rows
	}
	return ok(id, out)
}

// statistics answers recorder/statistics_during_period for the clock-driven
// numeric sensors: mean/min/max for measurements, state/sum/change for
// totals.
func (s *Server) statistics(id int64, msg map[string]json.RawMessage) map[string]any {
	now := time.Now()
	start := parseTime(msg["start_time"], now.Add(-24*time.Hour))
	end := parseTime(msg["end_time"], now)
	if end.After(now) {
		end = now
	}
	var ids []string
	var period string
	_ = json.Unmarshal(msg["statistic_ids"], &ids)
	_ = json.Unmarshal(msg["period"], &period)
	var size time.Duration
	switch period {
	case "5minute":
		size = 5 * time.Minute
	case "hour", "":
		size = time.Hour
	case "day":
		size = 24 * time.Hour
	case "week":
		size = 7 * 24 * time.Hour
	default:
		return fail(id, "invalid_format", "value must be one of ['5minute', 'day', 'hour', 'week', 'month'] for dictionary value @ data['period']")
	}
	if end.Sub(start)/size > 5000 {
		return fail(id, "invalid_format", "too many statistic rows requested")
	}

	s.mu.Lock()
	type stat struct {
		live  func(time.Time) string
		total bool
	}
	var want = map[string]stat{}
	for _, sid := range ids {
		e, found := s.entities[sid]
		if !found || e.live == nil || !strings.HasPrefix(sid, "sensor.") {
			continue
		}
		total := e.attrs["state_class"] == "total_increasing"
		want[sid] = stat{e.live, total}
	}
	s.mu.Unlock()

	out := map[string]any{}
	sampleStep := size / 12
	if sampleStep < time.Minute {
		sampleStep = time.Minute
	}
	for sid, st := range want {
		var rows []map[string]any
		var sum float64
		bucket := start.Truncate(size)
		for ; bucket.Before(end); bucket = bucket.Add(size) {
			bEnd := bucket.Add(size)
			row := map[string]any{"start": bucket.UnixMilli(), "end": bEnd.UnixMilli()}
			if st.total {
				at := bEnd
				if at.After(now) {
					at = now
				}
				first, _ := strconv.ParseFloat(st.live(bucket), 64)
				last, _ := strconv.ParseFloat(st.live(at.Add(-time.Second)), 64)
				change := last - first
				if change < 0 { // the daily meter reset at midnight
					change = last
				}
				sum += change
				row["state"], row["sum"], row["change"] = round(last, 3), round(sum, 3), round(change, 3)
			} else {
				lo, hi, acc, n := math.Inf(1), math.Inf(-1), 0.0, 0
				for t := bucket; t.Before(bEnd) && t.Before(now); t = t.Add(sampleStep) {
					v, err := strconv.ParseFloat(st.live(t), 64)
					if err != nil {
						continue
					}
					lo, hi, acc, n = math.Min(lo, v), math.Max(hi, v), acc+v, n+1
				}
				if n == 0 {
					continue
				}
				row["mean"], row["min"], row["max"] = round(acc/float64(n), 3), lo, hi
			}
			rows = append(rows, row)
		}
		out[sid] = rows
	}
	return ok(id, out)
}
