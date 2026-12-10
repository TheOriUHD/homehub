package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/audit"
	"github.com/TheOriUHD/homehub/internal/auth"
	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/vault"
)

// A watch's companion token works while the phone's device token does, and
// ends with it. Database-backed: run with HOMEHUB_DATABASE_URL set.
func TestCompanionTokenEndsWithThePhone(t *testing.T) {
	pool := oidcDatabase(t)
	ctx := context.Background()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	st := store.New(pool)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	vlt, err := vault.Open(pool, t.TempDir(), base64.StdEncoding.EncodeToString(key), logger)
	if err != nil {
		t.Fatal(err)
	}
	set := settings.New(st)
	svc := auth.New(st, vlt, audit.New(st, logger), set, logger)
	u, err := st.CreateUser(ctx, "c-"+uuid.NewString()[:8], "Test", nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	_, phone, err := svc.IssueDeviceSession(ctx, u.ID, "127.0.0.1", "test", "Phone", "ios", "")
	if err != nil {
		t.Fatal(err)
	}
	watchToken, watch, err := svc.IssueCompanionSession(ctx, phone, "127.0.0.1", "test", "Watch", "watchos", "Watch7,1")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetSession(ctx, watch.ID); err != nil || got.CompanionOf == nil || *got.CompanionOf != phone.ID {
		t.Fatalf("companion link: %+v %v", got, err)
	}
	if _, _, err := svc.ValidateSession(ctx, watchToken, "127.0.0.1"); err != nil {
		t.Fatalf("watch token refused while the phone is live: %v", err)
	}
	if err := svc.RevokeSession(ctx, phone.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.ValidateSession(ctx, watchToken, "127.0.0.1"); err == nil {
		t.Fatal("watch token still works after the phone was signed out")
	}
	if got, _ := st.GetSession(ctx, watch.ID); got == nil || got.RevokedAt == nil {
		t.Fatal("watch session not revoked with the phone")
	}
}
