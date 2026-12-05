package api

// Recorded playback, detections and stills from Aperture (the hand-off
// §5.2–5.5, rules in §5.7). JSON reads go through the generated API; the
// media bodies (playlist, segments, JPEGs) are raw routes registered in
// httpserver next to the SFTP ones, so <img> and hls.js load them from
// HomeHub's own origin with the session cookie and no headers. Nothing here
// writes to Aperture, and live video is not proxied: it stays
// browser→Aperture over the stream-token WebSocket.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/integrations/aperture"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/store"
)

// apertureFailure maps an Aperture call's error to HomeHub's status and
// Error body. A missing scope is a 403 the UI can explain, never a 502.
func apertureFailure(err error) (int, Error) {
	if errors.Is(err, aperture.ErrBadID) || errors.Is(err, aperture.ErrBadCursor) {
		return http.StatusBadRequest, errBody("bad_input", err.Error())
	}
	apiErr, ok := aperture.AsAPIError(err)
	if !ok {
		return http.StatusBadGateway, errBody("upstream", err.Error())
	}
	switch {
	case apiErr.ScopeMissing():
		return http.StatusForbidden, errBody("aperture_scope", apiErr.Error())
	case apiErr.Status == http.StatusForbidden && apiErr.Code == "forbidden.camera":
		return http.StatusForbidden, errBody("aperture_camera", apiErr.Error())
	case apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusGone:
		return http.StatusNotFound, errBody("not_found", apiErr.Error())
	case apiErr.Status == http.StatusBadRequest:
		return http.StatusBadRequest, errBody("bad_input", apiErr.Error())
	case apiErr.Status == http.StatusTooManyRequests:
		return http.StatusTooManyRequests, errBody("rate_limited", apiErr.Error())
	}
	return http.StatusBadGateway, errBody("upstream", apiErr.Error())
}

// apertureCamera resolves the instance and checks the caller may view the
// camera; a hidden camera is a 404, exactly like an unknown one.
func (s *Server) apertureCamera(ctx context.Context, instID uuid.UUID, cameraID string) (*aperture.Conn, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	conn, resource, err := s.apertureConn(ctx, id, instID)
	if err != nil {
		return nil, err
	}
	if !aperture.ValidID(cameraID) || !s.can(ctx, id, resource+"/camera/"+cameraID, rbac.LevelView) {
		return nil, store.ErrNotFound
	}
	return conn, nil
}

func int64Or0(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func (s *Server) ApertureCoverage(ctx context.Context, req ApertureCoverageRequestObject) (ApertureCoverageResponseObject, error) {
	conn, err := s.apertureCamera(ctx, req.Id, req.CameraId)
	if err == ErrUnauthenticated {
		return nil, err
	}
	if err == store.ErrNotFound {
		return ApertureCoverage404JSONResponse{notFoundErr("camera")}, nil
	}
	if err == nil {
		var ranges []aperture.Range
		if ranges, err = conn.Coverage(ctx, req.CameraId, int64Or0(req.Params.From), int64Or0(req.Params.To)); err == nil {
			out := ApertureCoverage{Ranges: make([]struct {
				End   int64 `json:"end"`
				Start int64 `json:"start"`
			}, 0, len(ranges))}
			for _, r := range ranges {
				out.Ranges = append(out.Ranges, struct {
					End   int64 `json:"end"`
					Start int64 `json:"start"`
				}{End: r.End, Start: r.Start})
			}
			return ApertureCoverage200JSONResponse(out), nil
		}
	}
	switch status, body := apertureFailure(err); status {
	case http.StatusBadRequest:
		return ApertureCoverage400JSONResponse{BadRequestJSONResponse(body)}, nil
	case http.StatusForbidden:
		return ApertureCoverage403JSONResponse{ApertureForbiddenJSONResponse(body)}, nil
	case http.StatusNotFound:
		return ApertureCoverage404JSONResponse{NotFoundJSONResponse(body)}, nil
	case http.StatusTooManyRequests:
		return ApertureCoverage429JSONResponse{TooManyRequestsJSONResponse(body)}, nil
	default:
		return ApertureCoverage502JSONResponse{UpstreamErrorJSONResponse(body)}, nil
	}
}

func (s *Server) ApertureSegments(ctx context.Context, req ApertureSegmentsRequestObject) (ApertureSegmentsResponseObject, error) {
	conn, err := s.apertureCamera(ctx, req.Id, req.CameraId)
	if err == ErrUnauthenticated {
		return nil, err
	}
	if err == store.ErrNotFound {
		return ApertureSegments404JSONResponse{notFoundErr("camera")}, nil
	}
	if err == nil {
		var segs []aperture.Segment
		if segs, err = conn.Segments(ctx, req.CameraId, int64Or0(req.Params.From), int64Or0(req.Params.To)); err == nil {
			out := ApertureSegments{Segments: make([]struct {
				End   int64  `json:"end"`
				Id    string `json:"id"`
				Start int64  `json:"start"`
			}, 0, len(segs))}
			for _, seg := range segs {
				out.Segments = append(out.Segments, struct {
					End   int64  `json:"end"`
					Id    string `json:"id"`
					Start int64  `json:"start"`
				}{End: seg.End, Id: seg.ID, Start: seg.Start})
			}
			return ApertureSegments200JSONResponse(out), nil
		}
	}
	switch status, body := apertureFailure(err); status {
	case http.StatusBadRequest:
		return ApertureSegments400JSONResponse{BadRequestJSONResponse(body)}, nil
	case http.StatusForbidden:
		return ApertureSegments403JSONResponse{ApertureForbiddenJSONResponse(body)}, nil
	case http.StatusNotFound:
		return ApertureSegments404JSONResponse{NotFoundJSONResponse(body)}, nil
	case http.StatusTooManyRequests:
		return ApertureSegments429JSONResponse{TooManyRequestsJSONResponse(body)}, nil
	default:
		return ApertureSegments502JSONResponse{UpstreamErrorJSONResponse(body)}, nil
	}
}

func splitList(p *string) map[string]bool {
	if p == nil {
		return nil
	}
	out := map[string]bool{}
	for _, item := range strings.Split(*p, ",") {
		if item = strings.ToLower(strings.TrimSpace(item)); item != "" {
			out[item] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (s *Server) ApertureEvents(ctx context.Context, req ApertureEventsRequestObject) (ApertureEventsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	conn, resource, err := s.apertureConn(ctx, id, req.Id)
	if err == store.ErrNotFound {
		return ApertureEvents404JSONResponse{notFoundErr("system")}, nil
	}
	if err == nil {
		q := aperture.EventQuery{
			From:    int64Or0(req.Params.From),
			To:      int64Or0(req.Params.To),
			Cameras: splitList(req.Params.Cameras),
			Types:   splitList(req.Params.Types),
		}
		if req.Params.Limit != nil {
			q.Limit = *req.Params.Limit
		}
		if req.Params.Cursor != nil {
			q.Cursor = *req.Params.Cursor
		}
		// Per-camera RBAC, decided once per camera for the whole scan.
		allowed := map[string]bool{}
		q.Allowed = func(cameraID string) bool {
			ok, seen := allowed[cameraID]
			if !seen {
				ok = s.can(ctx, id, resource+"/camera/"+cameraID, rbac.LevelView)
				allowed[cameraID] = ok
			}
			return ok
		}
		var events []aperture.Event
		var next string
		if events, next, err = conn.Events(ctx, q); err == nil {
			out := ApertureEvents{Events: make([]ApertureEvent, 0, len(events))}
			if next != "" {
				out.NextCursor = &next
			}
			base := "/api/nvr/" + req.Id.String() + "/events/"
			for _, ev := range events {
				row := ApertureEvent{
					Id: ev.ID, CameraId: ev.CameraID, Type: ev.Type, Category: ev.Category,
					Labels: ev.Labels, Start: ev.Start, End: ev.End,
				}
				if row.Labels == nil {
					row.Labels = []string{}
				}
				if ev.Score != nil {
					v := float32(*ev.Score)
					row.Score = &v
				}
				if ev.Confidence != nil {
					v := float32(*ev.Confidence)
					row.Confidence = &v
				}
				if ev.HasThumb {
					u := base + ev.ID + "/thumb.jpg"
					row.ThumbUrl = &u
				}
				out.Events = append(out.Events, row)
			}
			return ApertureEvents200JSONResponse(out), nil
		}
	}
	switch status, body := apertureFailure(err); status {
	case http.StatusBadRequest:
		return ApertureEvents400JSONResponse{BadRequestJSONResponse(body)}, nil
	case http.StatusForbidden:
		return ApertureEvents403JSONResponse{ApertureForbiddenJSONResponse(body)}, nil
	case http.StatusNotFound:
		return ApertureEvents404JSONResponse{NotFoundJSONResponse(body)}, nil
	case http.StatusTooManyRequests:
		return ApertureEvents429JSONResponse{TooManyRequestsJSONResponse(body)}, nil
	default:
		return ApertureEvents502JSONResponse{UpstreamErrorJSONResponse(body)}, nil
	}
}

// ---- raw media routes -------------------------------------------------------

func writeApertureError(w http.ResponseWriter, err error) {
	status, body := apertureFailure(err)
	if apiErr, ok := aperture.AsAPIError(err); ok && status == http.StatusTooManyRequests && apiErr.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int((apiErr.RetryAfter+999_999_999)/1_000_000_000)))
	}
	writeRawError(w, status, body)
}

func writeRawError(w http.ResponseWriter, status int, body Error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// apertureRawCamera authenticates a raw media request and checks the
// caller may view {cameraId}.
func (s *Server) apertureRawCamera(w http.ResponseWriter, r *http.Request) (*aperture.Conn, uuid.UUID, string, bool) {
	instID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeRawError(w, http.StatusNotFound, Error(notFoundErr("system")))
		return nil, uuid.Nil, "", false
	}
	cameraID := chi.URLParam(r, "cameraId")
	conn, err := s.apertureCamera(r.Context(), instID, cameraID)
	switch {
	case err == ErrUnauthenticated:
		writeRawError(w, http.StatusUnauthorized, errBody("unauthorized", "sign in to continue"))
		return nil, uuid.Nil, "", false
	case err == store.ErrNotFound:
		writeRawError(w, http.StatusNotFound, Error(notFoundErr("camera")))
		return nil, uuid.Nil, "", false
	case err != nil:
		writeApertureError(w, err)
		return nil, uuid.Nil, "", false
	}
	return conn, instID, cameraID, true
}

func queryInt64(r *http.Request, name string) (int64, bool) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return n, err == nil && n >= 0
}

func writeStill(w http.ResponseWriter, m aperture.Media, cacheControl string) {
	w.Header().Set("Content-Type", m.ContentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(m.Body)))
	// Aperture marks stills public; they are behind HomeHub's auth, so no
	// shared cache may keep them.
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if m.LastModified != "" {
		w.Header().Set("Last-Modified", m.LastModified)
	}
	_, _ = w.Write(m.Body)
}

// HandleApertureHLS serves the VOD playlist with segment URIs pointed at
// HomeHub's segment route: GET /api/nvr/{id}/cameras/{cameraId}/hls?from&to
func (s *Server) HandleApertureHLS(w http.ResponseWriter, r *http.Request) {
	conn, instID, cameraID, ok := s.apertureRawCamera(w, r)
	if !ok {
		return
	}
	from, okFrom := queryInt64(r, "from")
	to, okTo := queryInt64(r, "to")
	if !okFrom || !okTo {
		writeRawError(w, http.StatusBadRequest, errBody("bad_input", "from and to are epoch milliseconds"))
		return
	}
	segBase := "/api/nvr/" + instID.String() + "/cameras/" + cameraID + "/seg/"
	playlist, err := conn.Playlist(r.Context(), cameraID, from, to, segBase)
	if err != nil {
		writeApertureError(w, err)
		return
	}
	if tok := r.URL.Query().Get("mt"); tok != "" {
		// A player that fetched the playlist with a media token gets
		// segment URLs that carry it too, since it sends no headers.
		playlist = withMediaToken(playlist, segBase, tok)
	}
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, playlist)
}

// HandleApertureSegment streams one recorded MPEG-TS segment, Range
// forwarded: GET /api/nvr/{id}/cameras/{cameraId}/seg/{segId}.ts
func (s *Server) HandleApertureSegment(w http.ResponseWriter, r *http.Request) {
	conn, _, cameraID, ok := s.apertureRawCamera(w, r)
	if !ok {
		return
	}
	segID := strings.TrimSuffix(chi.URLParam(r, "segFile"), ".ts")
	if !aperture.ValidID(segID) {
		writeRawError(w, http.StatusNotFound, Error(notFoundErr("segment")))
		return
	}
	resp, err := conn.OpenSegment(r.Context(), cameraID, segID, r.Header.Get("Range"))
	if err != nil {
		writeApertureError(w, err)
		return
	}
	defer resp.Body.Close()
	for _, h := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified"} {
		if v := resp.Header.Get(h); v != "" {
			w.Header().Set(h, v)
		}
	}
	w.Header().Set("Content-Type", "video/mp2t")
	// A finished segment never changes; only this browser may keep it.
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(resp.StatusCode)
	copyFlush(w, resp.Body)
}

// HandleApertureSnapshot serves the camera's current still (≤10 s old in
// HomeHub's cache): GET /api/nvr/{id}/cameras/{cameraId}/snapshot.jpg
func (s *Server) HandleApertureSnapshot(w http.ResponseWriter, r *http.Request) {
	conn, _, cameraID, ok := s.apertureRawCamera(w, r)
	if !ok {
		return
	}
	m, err := conn.Snapshot(r.Context(), cameraID)
	if err != nil {
		writeApertureError(w, err)
		return
	}
	writeStill(w, m, "private, no-store")
}

// HandleApertureFrame serves the recorded 320 px still at t (epoch ms,
// floored to the second): GET /api/nvr/{id}/cameras/{cameraId}/frame.jpg?t=
func (s *Server) HandleApertureFrame(w http.ResponseWriter, r *http.Request) {
	conn, _, cameraID, ok := s.apertureRawCamera(w, r)
	if !ok {
		return
	}
	t, okT := queryInt64(r, "t")
	if !okT || t == 0 {
		writeRawError(w, http.StatusBadRequest, errBody("bad_input", "t is required, in epoch milliseconds"))
		return
	}
	m, err := conn.Frame(r.Context(), cameraID, t)
	if err != nil {
		writeApertureError(w, err)
		return
	}
	writeStill(w, m, "private, max-age=1800")
}

// HandleApertureEventThumb serves an event's thumbnail after checking the
// caller may view the event's camera: GET /api/nvr/{id}/events/{eventId}/thumb.jpg
func (s *Server) HandleApertureEventThumb(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		writeRawError(w, http.StatusUnauthorized, errBody("unauthorized", "sign in to continue"))
		return
	}
	instID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeRawError(w, http.StatusNotFound, Error(notFoundErr("system")))
		return
	}
	conn, resource, err := s.apertureConn(ctx, id, instID)
	if err == store.ErrNotFound {
		writeRawError(w, http.StatusNotFound, Error(notFoundErr("system")))
		return
	}
	if err != nil {
		writeApertureError(w, err)
		return
	}
	eventID := chi.URLParam(r, "eventId")
	if !aperture.ValidID(eventID) {
		writeRawError(w, http.StatusNotFound, Error(notFoundErr("event")))
		return
	}
	cameraID, err := conn.EventCamera(ctx, eventID)
	if err != nil {
		writeApertureError(w, err)
		return
	}
	if !s.can(ctx, id, resource+"/camera/"+cameraID, rbac.LevelView) {
		writeRawError(w, http.StatusNotFound, Error(notFoundErr("event")))
		return
	}
	m, err := conn.Thumb(ctx, eventID)
	if err != nil {
		writeApertureError(w, err)
		return
	}
	writeStill(w, m, "private, max-age=86400")
}
