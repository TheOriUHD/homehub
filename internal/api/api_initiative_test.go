package api

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/TheOriUHD/homehub/internal/db"
	"github.com/TheOriUHD/homehub/internal/push"
	"github.com/TheOriUHD/homehub/internal/store"
)

func TestParseInitiative(t *testing.T) {
	cases := []struct {
		in    string
		send  bool
		title string
		text  string
	}{
		{"SKIP", false, "", ""},
		{"I looked around.\n\nSKIP", false, "", ""},
		{"Let me search.\n\nSEND\nTITLE: Swift Student Challenge 2027\nSubmissions open on 2 February.\nhttps://developer.apple.com/swift-student-challenge/",
			true, "Swift Student Challenge 2027", "Submissions open on 2 February.\nhttps://developer.apple.com/swift-student-challenge/"},
		{"**SEND**\n**TITLE:** Nachtrag\nKurzer Nachtrag zum Camaro: das Angebot gilt nur bis Freitag.", true, "Nachtrag", "Kurzer Nachtrag zum Camaro: das Angebot gilt nur bis Freitag."},
		{"SEND\nNo title line here\nbody", false, "", ""},
		{"SEND\nTITLE: x", false, "", ""},
		{"Here is a message for you.", false, "", ""},
		{"SEND\nTITLE: x\n" + strings.Repeat("a", initiativeMaxText+1), false, "", ""},
	}
	for _, c := range cases {
		title, text, send := parseInitiative(c.in)
		if send != c.send || title != c.title || text != c.text {
			t.Errorf("parseInitiative(%q) = %q, %q, %v", c.in, title, text, send)
		}
	}
}

func TestInitiativeSlots(t *testing.T) {
	loc := time.FixedZone("test", 3600)
	id := uuid.New()
	off := initiativeOffset(id)
	if off < 0 || off >= 45*time.Minute {
		t.Fatalf("offset out of range: %v", off)
	}
	day := time.Date(2026, 12, 17, 0, 0, 0, 0, loc)
	at := day.Add(11*time.Hour + off)
	if ref, ok := dueInitiativeSlot(id, at.Add(5*time.Minute), loc); !ok || ref != "2026-12-17#am" {
		t.Fatalf("morning slot not open: %q %v", ref, ok)
	}
	if _, ok := dueInitiativeSlot(id, at.Add(-time.Minute), loc); ok {
		t.Fatal("slot open before its time")
	}
	if _, ok := dueInitiativeSlot(id, at.Add(initiativeWindow), loc); ok {
		t.Fatal("slot still open after its window")
	}
	pm := day.Add(17*time.Hour + 30*time.Minute + off)
	if ref, ok := dueInitiativeSlot(id, pm, loc); !ok || ref != "2026-12-17#pm" {
		t.Fatalf("evening slot not open: %q %v", ref, ok)
	}
}

func TestInitiativeGate(t *testing.T) {
	loc := time.UTC
	noon := time.Date(2026, 12, 17, 12, 0, 0, 0, loc)
	prefs := store.DefaultAssistantProactivePrefs(uuid.New())
	if v, _ := gateProactive(proactiveInitiative, prefs, noon, loc, 0); v != verdictSend {
		t.Fatal("initiatives are on by default")
	}
	prefs.Initiatives = false
	if v, _ := gateProactive(proactiveInitiative, prefs, noon, loc, 0); v != verdictDrop {
		t.Fatal("switched-off initiatives must be dropped")
	}
	prefs.Initiatives = true
	if v, _ := gateProactive(proactiveInitiative, prefs, noon, loc, prefs.MaxPerDay); v != verdictDrop {
		t.Fatal("the daily cap applies to initiatives")
	}
	if v, _ := gateProactive(proactiveInitiative, prefs, noon.Add(11*time.Hour), loc, 0); v == verdictSend {
		t.Fatal("quiet hours apply to initiatives")
	}
}

// Database-backed: a check that decides to send opens a conversation with the
// message and reaches the phone; one that decides not to leaves no trace; the
// prompt carries the person's own earlier proactive messages and what they
// said, never another person's.
func TestInitiativeDB(t *testing.T) {
	dsn := os.Getenv("HOMEHUB_DATABASE_URL")
	if dsn == "" {
		t.Skip("HOMEHUB_DATABASE_URL not set")
	}
	ctx := context.Background()
	logger := slog.New(slog.DiscardHandler)
	if err := db.Migrate(ctx, dsn, logger); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	st := store.New(pool)

	now := time.Now().Truncate(time.Second)
	loc := time.UTC
	alice := seedProactiveUser(t, st, "Alice")
	bob := seedProactiveUser(t, st, "Bob")

	// Alice talked about the Swift Student Challenge and was already sent
	// something about a car; Bob talked about something else.
	if _, err := st.AddAssistantMessage(ctx, alice.ID, store.AssistantChannelWeb, "c1", "user",
		"I want to enter the Swift Student Challenge next year", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddAssistantMessage(ctx, bob.ID, store.AssistantChannelWeb, "c2", "user",
		"Bob's secret garden plans", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.ClaimAssistantProactive(ctx, store.AssistantProactiveEntry{
		UserID: alice.ID, Kind: proactiveInitiative, Ref: "earlier", Title: "Free Camaro offer", Conversation: "p-earlier",
	}); err != nil || !ok {
		t.Fatalf("seed entry: %v %v", ok, err)
	}
	if err := pool.QueryRow(ctx, `update assistant_proactive_log set text = 'The garage 56 Camaro is free to collect.'
		where user_id = $1 and ref = 'earlier' returning 1`, alice.ID).Scan(new(int)); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var prompts []string
	var pushed []push.Message
	answer := "SEND\nTITLE: Swift Student Challenge 2027\nApplications open in February. https://developer.apple.com/swift-student-challenge/"
	p := newProactiveEngine(st, logger, proactiveDeps{
		now:         func() time.Time { return now },
		location:    func(context.Context) *time.Location { return loc },
		assistantOn: func(context.Context) bool { return true },
		push: func(_ context.Context, _ uuid.UUID, m push.Message) {
			mu.Lock()
			pushed = append(pushed, m)
			mu.Unlock()
		},
		telegram: func(context.Context, uuid.UUID, string) bool { return false },
		publish:  func(uuid.UUID, string, any) {},
		think: func(_ context.Context, _ *store.User, prompt string) (string, error) {
			mu.Lock()
			prompts = append(prompts, prompt)
			mu.Unlock()
			return answer, nil
		},
	})
	prefs := store.DefaultAssistantProactivePrefs(alice.ID)
	prefs.QuietStart, prefs.QuietEnd = "00:00", "00:00"

	sent, err := p.runInitiative(ctx, alice, prefs, loc, now, "slot-1")
	if err != nil || !sent {
		t.Fatalf("send: %v %v", sent, err)
	}
	prompt := prompts[0]
	for _, want := range []string{"Swift Student Challenge next year", "garage 56 Camaro", "SKIP"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if strings.Contains(prompt, "garden") {
		t.Error("another person's words reached the prompt")
	}
	feed, err := st.ListAssistantProactive(ctx, alice.ID, 10)
	if err != nil || len(feed) != 2 || feed[0].Kind != proactiveInitiative || feed[0].Title != "Swift Student Challenge 2027" {
		t.Fatalf("feed: %+v %v", feed, err)
	}
	msgs, err := st.ListAssistantMessages(ctx, alice.ID, store.AssistantChannelWeb, feed[0].Conversation, 10)
	if err != nil || len(msgs) != 1 || msgs[0].Role != "assistant" || !strings.Contains(msgs[0].Content, "February") {
		t.Fatalf("conversation: %+v %v", msgs, err)
	}
	if len(pushed) != 1 || pushed[0].Title != "Swift Student Challenge 2027" {
		t.Fatalf("push: %+v", pushed)
	}

	// The same slot never sends twice.
	if sent, err := p.runInitiative(ctx, alice, prefs, loc, now, "slot-1"); err != nil || sent {
		t.Fatalf("duplicate slot sent again: %v %v", sent, err)
	}

	// A check that finds nothing leaves no trace.
	answer = "Looked at the news and the homelab.\n\nSKIP"
	if sent, err := p.runInitiative(ctx, alice, prefs, loc, now, "slot-2"); err != nil || sent {
		t.Fatalf("skip: %v %v", sent, err)
	}
	if feed, _ := st.ListAssistantProactive(ctx, alice.ID, 10); len(feed) != 2 {
		t.Fatalf("a skipped check left an entry: %d", len(feed))
	}

	// Switched off: considerInitiative does not even ask.
	prefs.Initiatives = false
	if _, err := st.PutAssistantProactivePrefs(ctx, prefs); err != nil {
		t.Fatal(err)
	}
	n := len(prompts)
	for _, slot := range initiativeSlots {
		at := atClock(now, slot.At, slot.At, loc).Add(initiativeOffset(alice.ID) + time.Minute)
		p.considerInitiative(ctx, alice, at, loc)
	}
	p.wg.Wait()
	if len(prompts) != n {
		t.Fatal("a switched-off person was checked")
	}
}
