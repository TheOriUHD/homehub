package landing

import (
	"time"

	"github.com/TheOriUHD/homehub/internal/store"
)

// HistoryHours is how many hour bars a tile draws, and UptimeDays how far back
// the long figure reaches.
const (
	HistoryHours = 24
	UptimeDays   = 7
)

// Uptime is what a tile shows of its past. A nil bar or figure means no samples,
// which is not the same as down.
type Uptime struct {
	Bars []*float32
	Day  *float32
	Week *float32
}

func percent(up, down int) *float32 {
	if up+down == 0 {
		return nil
	}
	v := float32(up) * 100 / float32(up+down)
	return &v
}

// SummarizeUptime turns stored hours into per-tile bars, oldest first, ending
// with the hour now is in.
func SummarizeUptime(rows []store.LandingUptimeHour, now time.Time) map[string]Uptime {
	type totals struct{ up, down int }
	last := now.Truncate(time.Hour)
	bars := map[string][]totals{}
	day, week := map[string]totals{}, map[string]totals{}
	for _, row := range rows {
		age := int(last.Sub(row.Hour.Truncate(time.Hour)) / time.Hour)
		if age < 0 || age >= UptimeDays*24 {
			continue
		}
		w := week[row.TileKey]
		w.up, w.down = w.up+row.Up, w.down+row.Down
		week[row.TileKey] = w
		if age >= HistoryHours {
			continue
		}
		d := day[row.TileKey]
		d.up, d.down = d.up+row.Up, d.down+row.Down
		day[row.TileKey] = d
		if bars[row.TileKey] == nil {
			bars[row.TileKey] = make([]totals, HistoryHours)
		}
		bars[row.TileKey][HistoryHours-1-age] = totals{row.Up, row.Down}
	}
	out := make(map[string]Uptime, len(week))
	for key, w := range week {
		u := Uptime{Bars: make([]*float32, HistoryHours), Week: percent(w.up, w.down)}
		if d, ok := day[key]; ok {
			u.Day = percent(d.up, d.down)
		}
		for i, b := range bars[key] {
			u.Bars[i] = percent(b.up, b.down)
		}
		out[key] = u
	}
	return out
}
