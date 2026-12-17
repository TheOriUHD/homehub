package assistant

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/TheOriUHD/homehub/internal/store"
)

// A message the assistant started on its own is labelled as such in the
// history a turn sees, and is not mistaken for a pushed alert.
func TestHistoryTurnsLabelProactiveMessages(t *testing.T) {
	marker, _ := json.Marshal(ProactiveMarker{Kind: "follow_up", Ref: "x"})
	steps, _ := json.Marshal([]StepInfo{{Tool: "list_systems"}})
	at := time.Date(2026, 12, 17, 9, 5, 0, 0, time.Local)
	rows := []store.AssistantMessage{
		{Role: "assistant", Content: "Barber is due, Sir.", ToolTrace: marker, CreatedAt: at},
		{Role: "user", Content: "book the first one"},
		{Role: "assistant", Content: "Done.", ToolTrace: steps},
	}
	turns := historyTurns(rows)
	if !strings.HasPrefix(turns[0].Text, "[Message you sent on your own Thu 17 Dec 09:05] Barber is due") {
		t.Fatalf("proactive message label: %q", turns[0].Text)
	}
	if turns[2].Text != "Done." || turns[1].Text != "book the first one" {
		t.Fatalf("ordinary messages changed: %+v", turns)
	}
	if noticeMarkerOf(marker) != nil {
		t.Fatal("a proactive marker must not read as an alert")
	}
}
