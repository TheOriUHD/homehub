package metrics

import (
	"testing"
	"time"

	"github.com/TheOriUHD/homehub/internal/store"
)

func TestBucketPoints(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	raw := []store.MetricPoint{
		{TS: t0.Add(30 * time.Second), Avg: 1, Min: 1, Max: 1},
		{TS: t0.Add(4 * time.Minute), Avg: 3, Min: 3, Max: 3},
		{TS: t0.Add(6 * time.Minute), Avg: 10, Min: 10, Max: 10},
	}
	got := bucketPoints(raw, 5*time.Minute)
	if len(got) != 2 || !got[0].TS.Equal(t0) || got[0].Avg != 2 || got[0].Min != 1 || got[0].Max != 3 ||
		!got[1].TS.Equal(t0.Add(5*time.Minute)) || got[1].Avg != 10 {
		t.Fatalf("got %+v", got)
	}
	if len(bucketPoints(nil, time.Hour)) != 0 {
		t.Fatal("empty")
	}
}
