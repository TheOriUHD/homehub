package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/store"
)

// Media tokens let a player that cannot send headers (AVPlayer, a <video>
// element) read one camera's recordings and stills: ?mt=<token> on GETs
// under /api/nvr/{id}/cameras/{cameraId}/. A token stands for the session
// that minted it, so revoking the session ends it, and the handlers still
// check permissions on every request; the token only says who is asking.

const mediaTokenTTL = 6 * time.Hour

type mediaGrant struct {
	sessionID uuid.UUID
	prefix    string // /api/nvr/{id}/cameras/{cameraId}/
	expires   time.Time
}

var mediaTokens = struct {
	sync.Mutex
	m map[string]mediaGrant
}{m: map[string]mediaGrant{}}

func (s *Server) ApertureMediaToken(ctx context.Context, req ApertureMediaTokenRequestObject) (ApertureMediaTokenResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if _, err := s.apertureCamera(ctx, req.Id, req.CameraId); err != nil {
		if err == store.ErrNotFound {
			return ApertureMediaToken404JSONResponse{notFoundErr("camera")}, nil
		}
		return nil, err
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	token := hex.EncodeToString(b)
	now := time.Now()
	g := mediaGrant{
		sessionID: id.SessionID,
		prefix:    "/api/nvr/" + req.Id.String() + "/cameras/" + req.CameraId + "/",
		expires:   now.Add(mediaTokenTTL),
	}
	mediaTokens.Lock()
	for k, v := range mediaTokens.m {
		if now.After(v.expires) {
			delete(mediaTokens.m, k)
		}
	}
	mediaTokens.m[token] = g
	mediaTokens.Unlock()
	return ApertureMediaToken200JSONResponse{Token: token, ExpiresAt: g.expires}, nil
}

// MediaIdentity resolves ?mt= on a request that brought no session: only a
// GET or HEAD inside the camera the token was minted for, only while the
// session behind it is live.
func (s *Server) MediaIdentity(r *http.Request) *httpctx.Identity {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return nil
	}
	tok := r.URL.Query().Get("mt")
	if tok == "" {
		return nil
	}
	mediaTokens.Lock()
	g, ok := mediaTokens.m[tok]
	mediaTokens.Unlock()
	if !ok || time.Now().After(g.expires) || !strings.HasPrefix(r.URL.Path, g.prefix) ||
		strings.Contains(r.URL.Path[len(g.prefix):], "..") {
		return nil
	}
	ctx := r.Context()
	sess, err := s.store.GetSession(ctx, g.sessionID)
	if err != nil || sess.RevokedAt != nil || time.Now().After(sess.ExpiresAt) {
		return nil
	}
	user, err := s.store.GetUser(ctx, sess.UserID)
	if err != nil || user.Status != "active" || user.MustChangePassword {
		return nil
	}
	return &httpctx.Identity{
		User: user, SessionID: sess.ID, ViewAsRole: sess.ViewAsRoleID,
		IP: ClientIP(r), UserAgent: r.UserAgent(),
	}
}

// withMediaToken appends ?mt= to every segment line of a playlist.
func withMediaToken(playlist, segBase, tok string) string {
	lines := strings.Split(playlist, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, segBase) {
			sep := "?"
			if strings.Contains(l, "?") {
				sep = "&"
			}
			lines[i] = l + sep + "mt=" + tok
		}
	}
	return strings.Join(lines, "\n")
}
