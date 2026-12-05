package patchpilot

import (
	"strings"
	"testing"
	"time"

	"github.com/TheOriUHD/homehub/internal/store"
)

func TestChainStep(t *testing.T) {
	now := time.Date(2026, 12, 5, 6, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	delay := 15 * time.Minute
	cases := []struct {
		name   string
		run    *store.PatchpilotRun
		want   chainAction
		reason string
	}{
		{"no run yet", nil, chainWait, ""},
		{"still running", &store.PatchpilotRun{Status: "running"}, chainWait, ""},
		{"delay not passed", &store.PatchpilotRun{Status: "success", FinishedAt: at(-10 * time.Minute)}, chainWait, ""},
		{"delay passed", &store.PatchpilotRun{Status: "success", FinishedAt: at(-15 * time.Minute)}, chainRun, ""},
		{"failed", &store.PatchpilotRun{Status: "failed", FinishedAt: at(-time.Hour)}, chainSkip, "ended failed"},
		{"partial", &store.PatchpilotRun{Status: "partial", FinishedAt: at(-time.Hour)}, chainSkip, "ended partial"},
		{"cancelled", &store.PatchpilotRun{Status: "cancelled", FinishedAt: at(-time.Hour)}, chainSkip, "ended cancelled"},
		{"too late", &store.PatchpilotRun{Status: "success", FinishedAt: at(-7 * time.Hour)}, chainSkip, "too long ago"},
	}
	for _, tc := range cases {
		got, reason := chainStep(tc.run, "Monthly Host Patch", delay, now)
		if got != tc.want || !strings.Contains(reason, tc.reason) {
			t.Errorf("%s: got %v %q", tc.name, got, reason)
		}
	}
}
