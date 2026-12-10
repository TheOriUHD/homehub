// Package httpserver assembles the HTTP surface: middleware, the generated
// API handler, the WebSocket endpoint, the OpenAPI document, and the embedded
// frontend.
package httpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"

	"github.com/TheOriUHD/homehub/internal/api"
	"github.com/TheOriUHD/homehub/internal/auth"
	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/integrations/minecraft"
	"github.com/TheOriUHD/homehub/internal/settings"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/term"
	"github.com/TheOriUHD/homehub/internal/ws"
)

type Deps struct {
	// DataDir is where an optional wallpaper.webp is read from.
	DataDir  string
	Logger   *slog.Logger
	Auth     *auth.Service
	API      *api.Server
	Hub      *ws.Hub
	Settings *settings.Service
	Term     *term.Manager
	// MC terminates the Minecraft companion agent WebSocket.
	MC *minecraft.Registry
	// UI is the embedded frontend; nil in development builds, where the Vite
	// dev server serves the frontend and proxies /api here.
	UI fs.FS
	// Helper serves the caddy-reader installer and binaries (nil without
	// the helper build tag). Deliberately unauthenticated: the binary is
	// not a secret, and curl cannot log in.
	Helper fs.FS
	// Demo makes every change answer 403 demo_read_only (see `homehub demo`).
	Demo bool
}

func Handler(deps Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(recoverer(deps.Logger))
	r.Use(securityHeaders(contentSecurityPolicy(deps.UI)))

	if deps.Helper != nil {
		registerHelperRoutes(r, deps.Helper)
	}
	// Published calendars: the token in the URL is the credential, so this
	// sits outside /api and its session middleware — a phone's calendar app
	// cannot log in.
	r.Get("/calendar/feed/{token}", deps.API.HandleCalendarFeed)
	r.Get("/wallpaper", wallpaperHandler(deps.DataDir))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok")
	})

	r.Route("/api", func(apiRouter chi.Router) {
		apiRouter.Use(withHTTPContext)
		apiRouter.Use(demoReadOnly(deps.Demo))
		apiRouter.Use(jsonBodyLimit)
		apiRouter.Use(sessionMiddleware(deps))
		apiRouter.Use(originGuard(deps))

		apiRouter.Get("/ws", wsHandler(deps))
		apiRouter.Get("/term/{sessionID}", termHandler(deps))
		// Workspace cloud: multipart uploads of any file type, raw downloads.
		// Registered directly (not via the generated API) so bodies stream.
		apiRouter.Post("/files/upload", deps.API.HandleFileUpload)
		apiRouter.Get("/files/{id}/download", deps.API.HandleFileDownload)
		// SFTP: file bodies stream through, so they skip the generated API.
		apiRouter.Put("/sftp/sessions/{id}/upload", deps.API.HandleSFTPUpload)
		apiRouter.Get("/sftp/sessions/{id}/download", deps.API.HandleSFTPDownload)
		apiRouter.Get("/sftp/sessions/{id}/zip", deps.API.HandleSFTPZip)
		apiRouter.Post("/sftp/sessions/{id}/zip", deps.API.HandleSFTPZip)
		// Aperture recorded media: playlist, segments and stills come from
		// HomeHub's origin so <img> and hls.js need no headers (Aperture has
		// no CORS). Live video is never proxied; it stays on the WebSocket.
		apiRouter.Get("/nvr/{id}/cameras/{cameraId}/hls", deps.API.HandleApertureHLS)
		apiRouter.Get("/nvr/{id}/cameras/{cameraId}/seg/{segFile}", deps.API.HandleApertureSegment)
		apiRouter.Get("/nvr/{id}/cameras/{cameraId}/snapshot.jpg", deps.API.HandleApertureSnapshot)
		apiRouter.Get("/nvr/{id}/cameras/{cameraId}/frame.jpg", deps.API.HandleApertureFrame)
		apiRouter.Get("/nvr/{id}/events/{eventId}/thumb.jpg", deps.API.HandleApertureEventThumb)
		// Link downloader: finished files stream with Range support, and the
		// zip streams without buffering.
		apiRouter.Get("/grab/zip", deps.API.HandleGrabZip)
		apiRouter.Post("/grab/zip-link", deps.API.HandleGrabZipLink)
		apiRouter.Get("/grab/zip/{token}/{name}", deps.API.HandleGrabZipToken)
		apiRouter.Head("/grab/zip/{token}/{name}", deps.API.HandleGrabZipToken)
		apiRouter.Post("/grab/share-report", deps.API.HandleGrabShareReport)
		apiRouter.Get("/grab/{id}/files/{fileId}", deps.API.HandleGrabFile)
		apiRouter.Get("/grab/{id}/files/{fileId}/thumb", deps.API.HandleGrabThumb)
		// IP scanner: streams NDJSON results as hosts complete.
		apiRouter.Post("/netscan", deps.API.HandleNetscan)
		// Assistant: streamed turn (NDJSON) + confirmed write actions.
		apiRouter.Post("/assistant/chat/stream", deps.API.HandleAssistantChatStream)
		apiRouter.Post("/assistant/actions/apply", deps.API.HandleAssistantApply)
		// Moonraker webcams: proxy the printer's MJPEG stream / snapshot so the
		// browser can show it over HTTPS and from off-LAN (registered raw so the
		// long-lived stream body isn't buffered by the generated handlers).
		apiRouter.Get("/moonraker/{id}/webcam/stream", deps.API.HandleMoonrakerWebcamStream)
		apiRouter.Get("/moonraker/{id}/webcam/snapshot", deps.API.HandleMoonrakerWebcamSnapshot)
		// Companion agents authenticate with pairing codes/tokens, not sessions.
		apiRouter.Get("/mc/agent", func(w http.ResponseWriter, r *http.Request) {
			deps.MC.HandleAgent(w, r, api.ClientIP(r))
		})
		apiRouter.Get("/openapi.json", specHandler(deps.Logger))

		strict := api.NewStrictHandlerWithOptions(deps.API, nil, api.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  requestErrorHandler,
			ResponseErrorHandlerFunc: responseErrorHandler(deps.Logger),
		})
		api.HandlerWithOptions(strict, api.ChiServerOptions{
			BaseRouter:       apiRouter,
			ErrorHandlerFunc: requestErrorHandler,
		})
	})

	r.NotFound(spaHandler(deps.UI, deps.Settings.Look))
	return r
}

// ---- middleware ------------------------------------------------------------

// termReadLimit is the per-message cap on console sockets. Framebuffer
// updates dominate; 64 MiB is far above any single legitimate message while
// still bounding a hostile one.
const termReadLimit = 64 << 20

// maxJSONBody caps ordinary JSON request bodies. Generous for legitimate API
// payloads, small enough that a single request can't exhaust memory.
const maxJSONBody = 8 << 20 // 8 MiB

// streamingBodyPaths are the raw routes that legitimately stream large or
// bespoke bodies and set their OWN http.MaxBytesReader; the generic JSON cap
// must not wrap them (it would truncate a 512 MiB upload at 8 MiB).
var streamingBodyPaths = map[string]bool{
	"/api/files/upload":            true,
	"/api/netscan":                 true,
	"/api/assistant/chat/stream":   true,
	"/api/assistant/actions/apply": true,
}

// largeBodyPaths are generated (strict-handler) endpoints that take a
// multipart upload rather than JSON. They can't set their own MaxBytesReader
// — the generated wrapper has already handed them a multipart reader — so
// their larger, route-specific cap is applied here instead of maxJSONBody.
// Without this the converter's advertised 1 GiB/file died at 8 MiB.
var largeBodyPaths = map[string]int64{
	"/api/convert": api.MaxConvertRequestBytes,
}

// isSFTPUpload matches the upload route, whose path carries a session id. A
// transfer's size is the remote disk's business, so it has no cap of its own.
func isSFTPUpload(path string) bool {
	return strings.HasPrefix(path, "/api/sftp/sessions/") && strings.HasSuffix(path, "/upload")
}

// jsonBodyLimit wraps the request body of the generated JSON endpoints in
// a MaxBytesReader so an unbounded (even pre-auth) POST can't OOM the process.
// Runs before sessionMiddleware so /api/auth/login is covered too.
func jsonBodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && !streamingBodyPaths[r.URL.Path] && !isSFTPUpload(r.URL.Path) {
			limit := int64(maxJSONBody)
			if l, ok := largeBodyPaths[r.URL.Path]; ok && r.Method == http.MethodPost {
				limit = l
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}

func withHTTPContext(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(httpctx.WithHTTP(r.Context(), w, r)))
	})
}

// sessionMiddleware resolves the session cookie into an identity and gates
// accounts in the forced-password-change state to the endpoints that state
// needs.
func sessionMiddleware(deps Deps) func(http.Handler) http.Handler {
	// Open to every session, in any state. Anonymous requests are not gated
	// here at all: each handler decides whether it needs an identity.
	mustChangeAllowed := map[string]bool{
		"/api/public/landing": true,
		"/api/auth/password":  true,
		"/api/auth/me":        true,
		"/api/auth/logout":    true,
		"/api/setup/status":   true,
		// Browser navigations with no page to show a 403 on. Neither touches
		// the password gate: a sign-in from here is gated in its own session.
		"/api/auth/oidc/start":    true,
		"/api/auth/oidc/callback": true,
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// A browser sends the session cookie; an installed app sends its
			// device token as a bearer token. Both name a session row.
			token := ""
			if cookie, err := r.Cookie(api.SessionCookie); err == nil {
				token = cookie.Value
			}
			if token == "" {
				if h := r.Header.Get("Authorization"); len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
					token = strings.TrimSpace(h[7:])
				}
			}
			if token != "" {
				sess, user, verr := deps.Auth.ValidateSession(r.Context(), token, api.ClientIP(r))
				if verr == nil {
					id := &httpctx.Identity{
						User:       user,
						SessionID:  sess.ID,
						ViewAsRole: sess.ViewAsRoleID,
						IP:         api.ClientIP(r),
						UserAgent:  r.UserAgent(),
					}
					if user.MustChangePassword && !mustChangeAllowed[r.URL.Path] {
						writeJSONError(w, http.StatusForbidden, "password_change_required",
							"set a new password before continuing")
						return
					}
					r = r.WithContext(httpctx.WithIdentity(r.Context(), id))
				} else if !errors.Is(verr, store.ErrNotFound) {
					deps.Logger.Error("session validation failed", "error", verr)
				}
			}
			// A player with no headers (AVPlayer, <video>) reading a camera's
			// recordings brings a media token in the query instead.
			if httpctx.IdentityFrom(r.Context()) == nil && strings.HasPrefix(r.URL.Path, "/api/nvr/") {
				if id := deps.API.MediaIdentity(r); id != nil {
					r = r.WithContext(httpctx.WithIdentity(r.Context(), id))
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// originGuard blocks cross-site state-changing requests. Browser requests
// carry Sec-Fetch-Site and/or Origin; requests without either (curl, scripts)
// cannot be driven by a victim's browser and pass through.
func originGuard(deps Deps) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
				next.ServeHTTP(w, r)
				return
			}
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" {
				if site == "same-origin" || site == "none" {
					next.ServeHTTP(w, r)
					return
				}
				writeJSONError(w, http.StatusForbidden, "cross_site_blocked", "cross-site requests are not allowed")
				return
			}
			origin := r.Header.Get("Origin")
			if origin == "" || origin == "null" {
				next.ServeHTTP(w, r)
				return
			}
			if originAllowed(origin, r, deps.Settings.AppURL(r.Context())) {
				next.ServeHTTP(w, r)
				return
			}
			writeJSONError(w, http.StatusForbidden, "cross_site_blocked", "cross-site requests are not allowed")
		})
	}
}

func originAllowed(origin string, r *http.Request, appURL string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	if appURL != "" {
		if au, err := url.Parse(appURL); err == nil && strings.EqualFold(u.Host, au.Host) {
			return true
		}
	}
	return false
}

func recoverer(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					logger.Error("panic in request handler",
						"path", r.URL.Path, "panic", rec, "stack", string(debug.Stack()))
					writeJSONError(w, http.StatusInternalServerError, "internal", "something went wrong — check the server logs")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// ---- endpoints -------------------------------------------------------------

func wsHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := httpctx.IdentityFrom(r.Context())
		if id == nil {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized", "sign in to continue")
			return
		}
		patterns := []string{r.Host}
		if appURL := deps.Settings.AppURL(r.Context()); appURL != "" {
			if u, err := url.Parse(appURL); err == nil && u.Host != "" {
				patterns = append(patterns, u.Host)
			}
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: patterns})
		if err != nil {
			return // Accept already replied
		}
		ctx, release := bindToSession(r.Context(), deps, id, conn)
		defer release()
		deps.Hub.Serve(ctx, conn, id.User.ID, id.ViewAsRole)
		conn.Close(websocket.StatusNormalClosure, "bye")
	}
}

// termHandler upgrades a one-time terminal session ticket to its bridged
// WebSocket (SSH shell, VNC console, or serial console).
func termHandler(deps Deps) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := httpctx.IdentityFrom(r.Context())
		if id == nil {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized", "sign in to continue")
			return
		}
		sessionID := chi.URLParam(r, "sessionID")
		session, ok := deps.Term.Take(sessionID, id.User.ID)
		if !ok {
			// This used to fail silently, which made "the console just doesn't
			// connect" impossible to diagnose: a consumed ticket (double dial)
			// and an expired one look identical from the browser.
			deps.Logger.Warn("terminal session rejected",
				"session", sessionID, "user", id.User.ID, "origin", r.Header.Get("Origin"))
			writeJSONError(w, http.StatusNotFound, "session_expired",
				"terminal session expired or already used — reopen the console")
			return
		}
		deps.Logger.Info("terminal session opened", "session", sessionID, "user", id.User.ID)
		patterns := []string{r.Host}
		if appURL := deps.Settings.AppURL(r.Context()); appURL != "" {
			if u, err := url.Parse(appURL); err == nil && u.Host != "" {
				patterns = append(patterns, u.Host)
			}
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			OriginPatterns: patterns,
			// Terminal streams are raw byte pipes; permessage-deflate only
			// adds latency here.
			CompressionMode: websocket.CompressionDisabled,
		})
		if err != nil {
			// Most often an Origin the patterns don't cover — silent until now.
			deps.Logger.Warn("terminal websocket upgrade failed",
				"error", err, "origin", r.Header.Get("Origin"), "patterns", patterns)
			return
		}
		// coder/websocket caps a single message at 32 KB by default and CLOSES
		// the connection when it's exceeded. A VNC framebuffer update (a waking
		// screen redraws everything) is far larger, which killed the console
		// moments after it connected. Consoles are raw byte pipes — give them
		// room, while still bounding a hostile message.
		conn.SetReadLimit(termReadLimit)
		ctx, release := bindToSession(r.Context(), deps, id, conn)
		defer release()
		if err := session.Open(ctx, conn); err != nil && ctx.Err() == nil {
			deps.Logger.Warn("terminal session ended with error", "error", err)
			term.SendControl(ctx, conn, term.ControlFrame{Type: "error", Message: err.Error()})
		}
		conn.Close(websocket.StatusNormalClosure, "session closed")
	}
}

// sessionRecheckInterval is how often a long-lived socket re-checks the
// session it was opened under, for revocations that bypass the auth service
// (an admin disabling the user, the session simply expiring).
const sessionRecheckInterval = 30 * time.Second

// bindToSession ties a WebSocket to the login session that opened it: the
// socket authenticated once at upgrade, so without this a terminal or
// console stayed open after its session was logged out or revoked. Logout and
// revocation through the auth service close it immediately; anything else is
// noticed within sessionRecheckInterval. Closing the conn (not just
// cancelling ctx) is what unblocks bridges sitting in a read.
func bindToSession(parent context.Context, deps Deps, id *httpctx.Identity, conn *websocket.Conn) (context.Context, func()) {
	ctx, cancel := context.WithCancel(parent)
	kill := func() {
		cancel()
		conn.Close(websocket.StatusPolicyViolation, "signed out")
	}
	untrack := deps.Auth.TrackConnection(id.SessionID, id.User.ID, kill)
	go func() {
		t := time.NewTicker(sessionRecheckInterval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if !deps.Auth.SessionActive(ctx, id.SessionID) {
					kill()
					return
				}
			}
		}
	}()
	return ctx, func() {
		untrack()
		cancel()
	}
}

func specHandler(logger *slog.Logger) http.HandlerFunc {
	var cached []byte
	return func(w http.ResponseWriter, r *http.Request) {
		if cached == nil {
			swagger, err := api.GetSwagger()
			if err != nil {
				logger.Error("load embedded openapi spec", "error", err)
				writeJSONError(w, http.StatusInternalServerError, "internal", "spec unavailable")
				return
			}
			cached, err = swagger.MarshalJSON()
			if err != nil {
				writeJSONError(w, http.StatusInternalServerError, "internal", "spec unavailable")
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(cached)
	}
}

// spaHandler serves the embedded frontend with an index.html fallback for
// client-side routes. index.html carries the app's look on <html>, so the
// page's first paint is already in it; look is nil in tests that do not care.
func spaHandler(ui fs.FS, look func(context.Context) string) http.HandlerFunc {
	if ui == nil {
		return func(w http.ResponseWriter, r *http.Request) {
			writeJSONError(w, http.StatusNotFound, "no_ui",
				"this build has no embedded UI — in development run the frontend with `make dev-web`")
		}
	}
	fileServer := http.FileServer(http.FS(ui))
	return func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path != "" && path != "index.html" {
			if f, err := ui.Open(path); err == nil {
				_ = f.Close()
				// Hashed assets are immutable; everything else must revalidate.
				if strings.HasPrefix(path, "assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		index, err := fs.ReadFile(ui, "index.html")
		if err != nil {
			http.Error(w, "frontend missing from build", http.StatusInternalServerError)
			return
		}
		if look != nil {
			index = stampLook(index, look(r.Context()))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	}
}

// stampLook puts data-look on the page's <html> tag. Only the tag changes, so
// the CSP hashes of the inline scripts still hold.
func stampLook(index []byte, look string) []byte {
	const tag = "<html"
	i := bytes.Index(index, []byte(tag))
	if i < 0 || (look != "classic" && look != "glass" && look != "console") {
		return index
	}
	out := make([]byte, 0, len(index)+24)
	out = append(out, index[:i+len(tag)]...)
	out = append(out, ` data-look="`+look+`"`...)
	return append(out, index[i+len(tag):]...)
}

// ---- error writing ---------------------------------------------------------

func requestErrorHandler(w http.ResponseWriter, _ *http.Request, _ error) {
	// The raw err (JSON parser positions, wrapped store/provider messages) is
	// not echoed to the caller — that leaks internal structure. Strict handlers
	// that want a specific client message return a typed 4xx response instead.
	writeJSONError(w, http.StatusBadRequest, "bad_request", "invalid request")
}

func responseErrorHandler(logger *slog.Logger) func(http.ResponseWriter, *http.Request, error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		if errors.Is(err, api.ErrUnauthenticated) {
			writeJSONError(w, http.StatusUnauthorized, "unauthorized", "sign in to continue")
			return
		}
		if errors.Is(err, api.ErrForbidden) {
			writeJSONError(w, http.StatusForbidden, "forbidden", "you do not have permission for this")
			return
		}
		logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
		writeJSONError(w, http.StatusInternalServerError, "internal", "something went wrong — check the server logs")
	}
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"code": code, "message": message})
}

// NewServer wraps the handler in an http.Server with sane timeouts. Write
// timeout is deliberately absent: the WebSocket and CSV export endpoints hold
// long-lived response streams.
func NewServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
}

// registerHelperRoutes serves the caddy-reader install contract: the
// installer script with __BASE_URL__ replaced by the request's own origin,
// the three static binaries, and the checksum file.
func registerHelperRoutes(r chi.Router, helperFS fs.FS) {
	r.Get("/helper/install.sh", func(w http.ResponseWriter, req *http.Request) {
		raw, err := fs.ReadFile(helperFS, "install.sh")
		if err != nil {
			http.NotFound(w, req)
			return
		}
		scheme := "http"
		if req.TLS != nil || req.Header.Get("X-Forwarded-Proto") == "https" {
			scheme = "https"
		}
		origin := scheme + "://" + req.Host
		body := strings.ReplaceAll(string(raw), "__BASE_URL__", origin)
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		_, _ = w.Write([]byte(body))
	})
	for _, name := range []string{
		"caddy-reader-linux-amd64", "caddy-reader-linux-arm64", "caddy-reader-linux-armv7", "SHA256SUMS",
	} {
		name := name
		r.Get("/helper/"+name, func(w http.ResponseWriter, req *http.Request) {
			raw, err := fs.ReadFile(helperFS, name)
			if err != nil {
				http.NotFound(w, req)
				return
			}
			if name == "SHA256SUMS" {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			} else {
				w.Header().Set("Content-Type", "application/octet-stream")
			}
			_, _ = w.Write(raw)
		})
	}
}

// wallpaperHandler serves the picture behind the glass from the data dir, so a
// licensed image never has to enter the repository. Without one it answers 404
// and the page falls back to the painted scene built into the bundle. It is
// public: the landing page shows it to visitors who are not signed in.
func wallpaperHandler(dataDir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if dataDir == "" {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(filepath.Join(dataDir, "wallpaper.webp"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/webp")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeContent(w, r, "wallpaper.webp", info.ModTime(), f)
	}
}
