package api

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/TheOriUHD/homehub/internal/grab"
	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/store"
)

// The link downloader. Like conversions it is personal data with no RBAC
// resource: every query is scoped by the caller's identity. Installing or
// updating the yt-dlp engine changes what the server runs, so that one action
// needs configure access to settings.

// SetGrab wires the downloader service (nil leaves the feature reporting it is unavailable).
func (s *Server) SetGrab(svc *grab.Service) { s.grab = svc }

// GrabTopic is the per-user live topic carrying download progress.
const GrabTopic = "grab"

func (s *Server) grabUnavailable() error {
	return errors.New("the downloader is not available on this server")
}

func (s *Server) ListGrabs(ctx context.Context, _ ListGrabsRequestObject) (ListGrabsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	rows, err := s.store.ListGrabs(ctx, id.User.ID)
	if err != nil {
		return nil, err
	}
	out := make(ListGrabs200JSONResponse, 0, len(rows))
	for i := range rows {
		out = append(out, toAPIGrab(&rows[i]))
	}
	return out, nil
}

func (s *Server) AddGrabs(ctx context.Context, req AddGrabsRequestObject) (AddGrabsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if s.grab == nil {
		return nil, s.grabUnavailable()
	}
	if req.Body == nil {
		return AddGrabs400JSONResponse{BadRequestJSONResponse(errBody("bad_request", "send links as urls or text"))}, nil
	}
	var urls []string
	if req.Body.Urls != nil {
		urls = append(urls, *req.Body.Urls...)
	}
	if req.Body.Text != nil {
		urls = append(urls, grab.ExtractURLs(*req.Body.Text)...)
	}
	// One list, no repeats, in the order given.
	seen := map[string]bool{}
	uniq := urls[:0:0]
	for _, u := range urls {
		if !seen[u] {
			seen[u] = true
			uniq = append(uniq, u)
		}
	}
	if len(uniq) == 0 {
		return AddGrabs400JSONResponse{BadRequestJSONResponse(errBody("no_links", "no links found"))}, nil
	}
	if len(uniq) > grab.MaxLinksPerRequest {
		return AddGrabs400JSONResponse{BadRequestJSONResponse(errBody("too_many_links", fmt.Sprintf("at most %d links at a time", grab.MaxLinksPerRequest)))}, nil
	}
	results, err := s.grab.Add(ctx, id.User.ID, uniq)
	if errors.Is(err, grab.ErrBusy) || errors.Is(err, grab.ErrOverQuota) {
		return AddGrabs400JSONResponse{BadRequestJSONResponse(errBody("limit", err.Error()))}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make(AddGrabs200JSONResponse, 0, len(results))
	for _, r := range results {
		item := GrabAddResult{Url: r.URL, Existing: r.Existing}
		if r.ID != uuid.Nil {
			rid := r.ID
			item.Id = &rid
		}
		if r.Error != "" {
			e := r.Error
			item.Error = &e
		}
		out = append(out, item)
	}
	return out, nil
}

func (s *Server) ClearGrabs(ctx context.Context, _ ClearGrabsRequestObject) (ClearGrabsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	ids, err := s.store.DeleteFinishedGrabs(ctx, id.User.ID)
	if err != nil {
		return nil, err
	}
	if s.grab != nil {
		for _, g := range ids {
			s.grab.RemoveFiles(g)
		}
	}
	return ClearGrabs204Response{}, nil
}

func (s *Server) DeleteGrab(ctx context.Context, req DeleteGrabRequestObject) (DeleteGrabResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	gone, err := s.store.DeleteGrab(ctx, id.User.ID, req.Id)
	if err != nil {
		return nil, err
	}
	if !gone {
		return DeleteGrab404JSONResponse{notFoundErr("download")}, nil
	}
	if s.grab != nil {
		s.grab.RemoveFiles(req.Id)
	}
	return DeleteGrab204Response{}, nil
}

func (s *Server) RetryGrab(ctx context.Context, req RetryGrabRequestObject) (RetryGrabResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if s.grab == nil {
		return nil, s.grabUnavailable()
	}
	ok, err := s.grab.Retry(ctx, id.User.ID, req.Id)
	if err != nil {
		return nil, err
	}
	if !ok {
		return RetryGrab404JSONResponse{notFoundErr("failed download")}, nil
	}
	return RetryGrab204Response{}, nil
}

func (s *Server) GrabStatus(ctx context.Context, _ GrabStatusRequestObject) (GrabStatusResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	return GrabStatus200JSONResponse(s.grabState(ctx, id)), nil
}

func (s *Server) grabState(ctx context.Context, id *httpctx.Identity) GrabEngineState {
	st := GrabEngineState{Engines: []GrabEngine{}, CanManage: s.can(ctx, id, ResSettings, rbac.LevelConfigure)}
	if s.grab == nil {
		return st
	}
	st.Ffmpeg = s.grab.HasMedia()
	for _, name := range []string{grab.EngineYtDlp, grab.EngineGalleryDl} {
		info := s.grab.Engines().Info(ctx, name)
		e := GrabEngine{Name: name, Installed: info.Installed, Managed: info.Managed}
		if info.Version != "" {
			v := info.Version
			e.Version = &v
		}
		st.Engines = append(st.Engines, e)
	}
	return st
}

func (s *Server) UpdateGrabEngine(ctx context.Context, _ UpdateGrabEngineRequestObject) (UpdateGrabEngineResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "grab.engine.update", ResSettings)
		return UpdateGrabEngine403JSONResponse{ForbiddenJSONResponse(errBody("forbidden", "you may not change the download engines"))}, nil
	}
	if s.grab == nil {
		return nil, s.grabUnavailable()
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	changed, err := s.grab.Engines().InstallYtDlp(cctx)
	if err != nil {
		s.audit.Log(ctx, actorFor(id), "grab.engine.update", ResSettings, "failure", map[string]any{"engine": grab.EngineYtDlp, "error": err.Error()})
		return UpdateGrabEngine400JSONResponse{BadRequestJSONResponse(errBody("install_failed", err.Error()))}, nil
	}
	s.audit.Log(ctx, actorFor(id), "grab.engine.update", ResSettings, "success", map[string]any{"engine": grab.EngineYtDlp, "changed": changed})
	return UpdateGrabEngine200JSONResponse(s.grabState(ctx, id)), nil
}

// ---- raw handlers: file bodies stream with Range support --------------------

// grabFileFor loads a file of the caller's, or writes the error response.
func (s *Server) grabFileFor(w http.ResponseWriter, r *http.Request) (*store.Grab, *store.GrabFile, bool) {
	ctx := r.Context()
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		http.Error(w, "sign in first", http.StatusUnauthorized)
		return nil, nil, false
	}
	gid, err1 := uuid.Parse(chi.URLParam(r, "id"))
	fid, err2 := uuid.Parse(chi.URLParam(r, "fileId"))
	if err1 != nil || err2 != nil || s.grab == nil {
		http.NotFound(w, r)
		return nil, nil, false
	}
	g, err := s.store.GetGrab(ctx, id.User.ID, gid)
	if err != nil || g.Status != "done" {
		if err != nil && !errors.Is(err, pgx.ErrNoRows) && !errors.Is(err, store.ErrNotFound) {
			http.Error(w, "error", http.StatusInternalServerError)
			return nil, nil, false
		}
		http.NotFound(w, r)
		return nil, nil, false
	}
	for i := range g.Files {
		if g.Files[i].ID == fid {
			return g, &g.Files[i], true
		}
	}
	http.NotFound(w, r)
	return nil, nil, false
}

// HandleGrabFile serves one finished file: GET /api/grab/{id}/files/{fileId}.
// With ?inline=1 it is shown in the page (previews, the share sheet's fetch);
// otherwise it is sent as an attachment. Range requests work, which a phone's
// video player needs.
func (s *Server) HandleGrabFile(w http.ResponseWriter, r *http.Request) {
	g, f, ok := s.grabFileFor(w, r)
	if !ok {
		return
	}
	blob, err := os.Open(s.grab.FilePath(g.ID, *f))
	if err != nil {
		http.Error(w, "the file is gone", http.StatusGone)
		return
	}
	defer blob.Close()
	disp := "attachment"
	if r.URL.Query().Get("inline") == "1" {
		disp = "inline"
	}
	w.Header().Set("Content-Type", f.Mime)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": f.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, f.Name, g.CreatedAt, blob)
}

// HandleGrabThumb serves a file's thumbnail: GET /api/grab/{id}/files/{fileId}/thumb.
func (s *Server) HandleGrabThumb(w http.ResponseWriter, r *http.Request) {
	g, f, ok := s.grabFileFor(w, r)
	if !ok {
		return
	}
	if !f.HasThumb {
		http.NotFound(w, r)
		return
	}
	blob, err := os.Open(s.grab.ThumbPath(g.ID, f.ID))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer blob.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=3600")
	http.ServeContent(w, r, "thumb.jpg", g.CreatedAt, blob)
}

// HandleGrabZip streams the caller's finished files as one zip:
// GET /api/grab/zip, optionally narrowed with repeated ?file=<fileId>. The
// media is already compressed, so entries are stored, not deflated, which
// keeps the stream fast and its memory flat.
func (s *Server) HandleGrabZip(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		http.Error(w, "sign in first", http.StatusUnauthorized)
		return
	}
	if s.grab == nil {
		http.NotFound(w, r)
		return
	}
	want := map[uuid.UUID]bool{}
	for _, v := range r.URL.Query()["file"] {
		if u, err := uuid.Parse(v); err == nil {
			want[u] = true
		}
	}
	grabs, err := s.store.ListGrabs(ctx, id.User.ID)
	if err != nil {
		http.Error(w, "error", http.StatusInternalServerError)
		return
	}
	type entry struct {
		path, name string
		size       int64
		when       time.Time
	}
	var entries []entry
	seen := map[string]int{}
	// Oldest first, so the archive reads in the order the links were pasted.
	for i := len(grabs) - 1; i >= 0; i-- {
		g := grabs[i]
		if g.Status != "done" {
			continue
		}
		for _, f := range g.Files {
			if len(want) > 0 && !want[f.ID] {
				continue
			}
			entries = append(entries, entry{s.grab.FilePath(g.ID, f), uniqueName(seen, f.Name), f.Bytes, g.CreatedAt})
		}
	}
	if len(entries) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{
		"filename": "downloads-" + time.Now().Format("2006-01-02-1504") + ".zip"}))
	w.Header().Set("Cache-Control", "no-store")
	zw := zip.NewWriter(w)
	for _, e := range entries {
		f, err := os.Open(e.path)
		if err != nil {
			continue
		}
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Store, Modified: e.when}
		hdr.SetMode(0o644)
		out, err := zw.CreateHeader(hdr)
		if err == nil {
			_, err = io.Copy(out, f)
		}
		f.Close()
		if err != nil {
			return // the client went away; the archive is abandoned
		}
	}
	_ = zw.Close()
}

// ---- mapping ----------------------------------------------------------------

func toAPIGrab(g *store.Grab) Grab {
	out := Grab{
		Id: g.ID, Url: g.URL, Status: GrabStatus(g.Status), Stage: g.Stage, Progress: g.Progress,
		Platform: g.Platform, Title: g.Title, Uploader: g.Uploader, CreatedAt: g.CreatedAt, ExpiresAt: g.ExpiresAt,
		Files: make([]GrabFile, 0, len(g.Files)),
	}
	if g.Error != "" {
		e := g.Error
		out.Error = &e
	}
	if g.Status == "running" && g.Items > 1 && g.Item > 0 {
		item, items := g.Item, g.Items
		out.Item, out.Items = &item, &items
	}
	if g.FinishedAt != nil {
		out.FinishedAt = g.FinishedAt
	}
	for _, f := range g.Files {
		gf := GrabFile{
			Id: f.ID, Kind: GrabFileKind(f.Kind), Name: f.Name, Mime: f.Mime, Bytes: f.Bytes, Width: f.Width, Height: f.Height,
			DurationMs: f.DurationMs, HasAudio: f.HasAudio, HasThumb: f.HasThumb,
		}
		if f.Note != "" {
			n := f.Note
			gf.Note = &n
		}
		out.Files = append(out.Files, gf)
	}
	return out
}

// redditLoginState reports the saved Reddit login; the account name is shown
// only to those who may manage it, the cookies never.
func (s *Server) redditLoginState(ctx context.Context, id *httpctx.Identity) GrabRedditLogin {
	out := GrabRedditLogin{CanManage: s.can(ctx, id, ResSettings, rbac.LevelConfigure)}
	l, ok := grab.LoadRedditLogin(ctx, s.vault)
	out.Saved = ok
	if !ok || !out.CanManage {
		return out
	}
	if l.Account != "" {
		a := l.Account
		out.Account = &a
	}
	if l.Checked != "" {
		c := GrabRedditLoginChecked(l.Checked)
		out.Checked = &c
	}
	if !l.CheckedAt.IsZero() {
		t := l.CheckedAt
		out.CheckedAt = &t
	}
	return out
}

func (s *Server) GetGrabRedditLogin(ctx context.Context, _ GetGrabRedditLoginRequestObject) (GetGrabRedditLoginResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	return GetGrabRedditLogin200JSONResponse(s.redditLoginState(ctx, id)), nil
}

func (s *Server) PutGrabRedditLogin(ctx context.Context, req PutGrabRedditLoginRequestObject) (PutGrabRedditLoginResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "grab.reddit.save", ResSettings)
		return PutGrabRedditLogin403JSONResponse{ForbiddenJSONResponse(errBody("forbidden", "you may not change the Reddit login"))}, nil
	}
	if req.Body == nil {
		return PutGrabRedditLogin400JSONResponse{BadRequestJSONResponse(errBody("invalid_body", "cookies are required"))}, nil
	}
	cookies, err := grab.NormalizeRedditCookies(req.Body.Cookies)
	if err != nil {
		return PutGrabRedditLogin400JSONResponse{BadRequestJSONResponse(errBody("no_cookies", err.Error()))}, nil
	}
	account, checked := grab.CheckRedditLogin(ctx, cookies)
	l := grab.RedditLogin{Cookies: cookies, Account: account, Checked: checked, CheckedAt: time.Now().UTC()}
	if err := grab.SaveRedditLogin(ctx, s.vault, l); err != nil {
		return nil, err
	}
	s.audit.Log(ctx, actorFor(id), "grab.reddit.save", ResSettings, "success", map[string]any{"checked": checked})
	return PutGrabRedditLogin200JSONResponse(s.redditLoginState(ctx, id)), nil
}

func (s *Server) DeleteGrabRedditLogin(ctx context.Context, _ DeleteGrabRedditLoginRequestObject) (DeleteGrabRedditLoginResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "grab.reddit.forget", ResSettings)
		return DeleteGrabRedditLogin403JSONResponse{ForbiddenJSONResponse(errBody("forbidden", "you may not change the Reddit login"))}, nil
	}
	if err := grab.ForgetRedditLogin(ctx, s.vault); err != nil {
		return nil, err
	}
	s.audit.Log(ctx, actorFor(id), "grab.reddit.forget", ResSettings, "success", nil)
	return DeleteGrabRedditLogin204Response{}, nil
}

// xLoginState reports the saved X login; the account name is shown
// only to those who may manage it, the cookies never.
func (s *Server) xLoginState(ctx context.Context, id *httpctx.Identity) GrabRedditLogin {
	out := GrabRedditLogin{CanManage: s.can(ctx, id, ResSettings, rbac.LevelConfigure)}
	l, ok := grab.LoadXLogin(ctx, s.vault)
	out.Saved = ok
	if !ok || !out.CanManage {
		return out
	}
	if l.Account != "" {
		a := l.Account
		out.Account = &a
	}
	if l.Checked != "" {
		c := GrabRedditLoginChecked(l.Checked)
		out.Checked = &c
	}
	if !l.CheckedAt.IsZero() {
		t := l.CheckedAt
		out.CheckedAt = &t
	}
	return out
}

func (s *Server) GetGrabXLogin(ctx context.Context, _ GetGrabXLoginRequestObject) (GetGrabXLoginResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	return GetGrabXLogin200JSONResponse(s.xLoginState(ctx, id)), nil
}

func (s *Server) PutGrabXLogin(ctx context.Context, req PutGrabXLoginRequestObject) (PutGrabXLoginResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "grab.x.save", ResSettings)
		return PutGrabXLogin403JSONResponse{ForbiddenJSONResponse(errBody("forbidden", "you may not change the X login"))}, nil
	}
	if req.Body == nil {
		return PutGrabXLogin400JSONResponse{BadRequestJSONResponse(errBody("invalid_body", "cookies are required"))}, nil
	}
	cookies, err := grab.NormalizeXCookies(req.Body.Cookies)
	if err != nil {
		return PutGrabXLogin400JSONResponse{BadRequestJSONResponse(errBody("no_cookies", err.Error()))}, nil
	}
	account, checked := grab.CheckXLogin(ctx, cookies)
	l := grab.RedditLogin{Cookies: cookies, Account: account, Checked: checked, CheckedAt: time.Now().UTC()}
	if err := grab.SaveXLogin(ctx, s.vault, l); err != nil {
		return nil, err
	}
	s.audit.Log(ctx, actorFor(id), "grab.x.save", ResSettings, "success", map[string]any{"checked": checked})
	return PutGrabXLogin200JSONResponse(s.xLoginState(ctx, id)), nil
}

func (s *Server) DeleteGrabXLogin(ctx context.Context, _ DeleteGrabXLoginRequestObject) (DeleteGrabXLoginResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if !s.can(ctx, id, ResSettings, rbac.LevelConfigure) {
		s.deniedAudit(ctx, id, "grab.x.forget", ResSettings)
		return DeleteGrabXLogin403JSONResponse{ForbiddenJSONResponse(errBody("forbidden", "you may not change the X login"))}, nil
	}
	if err := grab.ForgetXLogin(ctx, s.vault); err != nil {
		return nil, err
	}
	s.audit.Log(ctx, actorFor(id), "grab.x.forget", ResSettings, "success", nil)
	return DeleteGrabXLogin204Response{}, nil
}
