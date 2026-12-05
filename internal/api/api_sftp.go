package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/httpctx"
	"github.com/TheOriUHD/homehub/internal/netguard"
	"github.com/TheOriUHD/homehub/internal/rbac"
	"github.com/TheOriUHD/homehub/internal/sftpbrowser"
	"github.com/TheOriUHD/homehub/internal/store"
	"github.com/TheOriUHD/homehub/internal/term"
)

// sftpDialTime bounds connecting and logging in.
const sftpDialTime = 20 * time.Second

// sftpResource is what a connection's audit entries point at.
func sftpResource(s *sftpbrowser.Session) string { return sftpTargetName(s.Target) }

// mayUseSFTP is the bar for a session: reading and writing as the login is what
// a shell gives, so it takes what a shell takes. A manual connection names no
// host a grant could point at, so it takes shell on all of them.
func (s *Server) mayUseSFTP(ctx context.Context, id *httpctx.Identity, hostID *uuid.UUID) bool {
	if hostID == nil {
		return s.can(ctx, id, ResSSHHosts, rbac.LevelShell)
	}
	return s.canShellOnSSHHost(ctx, id, *hostID)
}

// sftpSession resolves a session and re-checks the right to it. A grant taken
// away mid-session ends the session at the next call.
func (s *Server) sftpSession(ctx context.Context, id *httpctx.Identity, sessionID string) (*sftpbrowser.Session, error) {
	session, err := s.sftp.Get(id.User.ID, sessionID)
	if err != nil {
		return nil, err
	}
	if !s.mayUseSFTP(ctx, id, session.HostID) {
		_ = s.sftp.Close(id.User.ID, sessionID)
		return nil, sftpbrowser.ErrGone
	}
	return session, nil
}

func toAPISftpSession(session *sftpbrowser.Session) SftpSession {
	return SftpSession{
		Id: session.ID, Label: session.Label, Host: session.Host, Port: session.Port, Username: session.Username,
		Home: session.Home, OpenedAt: session.OpenedAt, Fingerprint: session.Fingerprint,
		Manual: session.HostID == nil, HostId: session.HostID,
	}
}

func sftpErr(err error) BadRequestJSONResponse {
	return BadRequestJSONResponse(errBody("sftp_failed", sftpbrowser.Friendly(err)))
}

func (s *Server) SftpListSessions(ctx context.Context, _ SftpListSessionsRequestObject) (SftpListSessionsResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	out := SftpListSessions200JSONResponse{}
	for _, session := range s.sftp.List(id.User.ID) {
		if s.mayUseSFTP(ctx, id, session.HostID) {
			out = append(out, toAPISftpSession(session))
		}
	}
	return out, nil
}

func (s *Server) SftpConnect(ctx context.Context, req SftpConnectRequestObject) (SftpConnectResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	var target term.SSHTarget
	info := sftpbrowser.Target{HostID: req.Body.HostId}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if !s.mayUseSFTP(ctx, id, req.Body.HostId) {
		s.deniedAudit(ctx, id, "sftp.connect", ResSSHHosts)
		return SftpConnect403JSONResponse{forbidden()}, nil
	}
	if req.Body.HostId != nil {
		h, err := s.store.GetSSHHost(ctx, *req.Body.HostId)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return SftpConnect404JSONResponse{notFoundErr("SSH host")}, nil
			}
			return nil, err
		}
		if target, err = s.sshTargetForHost(ctx, h); err != nil {
			return SftpConnect400JSONResponse{BadRequestJSONResponse(errBody("no_secret", err.Error()))}, nil
		}
		info.Label = h.Name
	} else {
		text := func(v *string) string {
			if v == nil {
				return ""
			}
			return strings.TrimSpace(*v)
		}
		target = term.SSHTarget{Host: text(req.Body.Host), Port: 22, Username: text(req.Body.Username), AuthType: "password"}
		if req.Body.Port != nil {
			target.Port = *req.Body.Port
		}
		if req.Body.AuthType != nil {
			target.AuthType = string(*req.Body.AuthType)
		}
		if req.Body.Secret != nil {
			target.Secret = *req.Body.Secret
		}
		if req.Body.Passphrase != nil {
			target.Passphrase = *req.Body.Passphrase
		}
		if target.Host == "" || target.Username == "" || target.Secret == "" {
			return SftpConnect400JSONResponse{BadRequestJSONResponse(errBody("invalid_target", "host, username and a password or key are required"))}, nil
		}
		// A typed-in address is whatever someone typed, so HomeHub's own
		// loopback services stay out of reach. Registry hosts are configured
		// on purpose and may well be this machine.
		dialer = netguard.Dialer(10 * time.Second)
		info.Label = target.Username + "@" + target.Host
	}
	info.Host, info.Port, info.Username = target.Host, target.Port, target.Username

	dctx, cancel := context.WithTimeout(ctx, sftpDialTime)
	defer cancel()
	client, fingerprint, err := term.DialSSHThrough(dctx, target, dialer)
	if err != nil {
		s.audit.Log(ctx, actorFor(id), "sftp.connect", sftpTargetName(info), "failure", map[string]any{"host": info.Host})
		return SftpConnect400JSONResponse{BadRequestJSONResponse(errBody("connect_failed", err.Error()))}, nil
	}
	session, err := s.sftp.Open(id.User.ID, info, client, fingerprint)
	if err != nil {
		return SftpConnect400JSONResponse{BadRequestJSONResponse(errBody("connect_failed", err.Error()))}, nil
	}
	s.audit.Log(ctx, actorFor(id), "sftp.connect", sftpResource(session), "success",
		map[string]any{"host": info.Host, "username": info.Username})
	return SftpConnect200JSONResponse(toAPISftpSession(session)), nil
}

func sftpTargetName(t sftpbrowser.Target) string {
	if t.HostID != nil {
		return sshHostResource(*t.HostID)
	}
	return "ssh/manual/" + net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
}

func (s *Server) SftpDisconnect(ctx context.Context, req SftpDisconnectRequestObject) (SftpDisconnectResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if err := s.sftp.Close(id.User.ID, req.Id); err != nil {
		return SftpDisconnect404JSONResponse{notFoundErr("connection")}, nil
	}
	return SftpDisconnect204Response{}, nil
}

func (s *Server) SftpList(ctx context.Context, req SftpListRequestObject) (SftpListResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	session, err := s.sftpSession(ctx, id, req.Id)
	if err != nil {
		return SftpList404JSONResponse{notFoundErr("connection")}, nil
	}
	raw := ""
	if req.Params.Path != nil {
		raw = *req.Params.Path
	}
	dir, err := session.Clean(raw)
	if err != nil {
		return SftpList400JSONResponse{sftpErr(err)}, nil
	}
	listing, err := session.List(dir)
	if err != nil {
		return SftpList400JSONResponse{sftpErr(err)}, nil
	}
	out, err := reshape[SftpListing](listing)
	if err != nil {
		return nil, err
	}
	return SftpList200JSONResponse(out), nil
}

func (s *Server) SftpMkdir(ctx context.Context, req SftpMkdirRequestObject) (SftpMkdirResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	session, err := s.sftpSession(ctx, id, req.Id)
	if err != nil {
		return SftpMkdir404JSONResponse{notFoundErr("connection")}, nil
	}
	dir, err := session.Clean(req.Body.Path)
	if err == nil {
		err = session.Mkdir(dir)
	}
	if err != nil {
		return SftpMkdir400JSONResponse{sftpErr(err)}, nil
	}
	s.audit.Log(ctx, actorFor(id), "sftp.mkdir", sftpResource(session), "success", map[string]any{"path": dir})
	return SftpMkdir204Response{}, nil
}

func (s *Server) SftpRename(ctx context.Context, req SftpRenameRequestObject) (SftpRenameResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	session, err := s.sftpSession(ctx, id, req.Id)
	if err != nil {
		return SftpRename404JSONResponse{notFoundErr("connection")}, nil
	}
	from, err := session.Clean(req.Body.From)
	if err != nil {
		return SftpRename400JSONResponse{sftpErr(err)}, nil
	}
	to, err := session.Clean(req.Body.To)
	if err != nil {
		return SftpRename400JSONResponse{sftpErr(err)}, nil
	}
	overwrite := req.Body.Overwrite != nil && *req.Body.Overwrite
	if err := session.Rename(from, to, overwrite); err != nil {
		if errors.Is(err, sftpbrowser.ErrExists) {
			return SftpRename409JSONResponse{ConflictJSONResponse(errBody("exists", err.Error()))}, nil
		}
		return SftpRename400JSONResponse{sftpErr(err)}, nil
	}
	s.audit.Log(ctx, actorFor(id), "sftp.rename", sftpResource(session), "success", map[string]any{"from": from, "to": to})
	return SftpRename204Response{}, nil
}

func (s *Server) SftpChmod(ctx context.Context, req SftpChmodRequestObject) (SftpChmodResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	session, err := s.sftpSession(ctx, id, req.Id)
	if err != nil {
		return SftpChmod404JSONResponse{notFoundErr("connection")}, nil
	}
	p, err := session.Clean(req.Body.Path)
	if err != nil {
		return SftpChmod400JSONResponse{sftpErr(err)}, nil
	}
	mode, err := strconv.ParseUint(req.Body.Mode, 8, 32)
	if err != nil || mode > 0o7777 {
		return SftpChmod400JSONResponse{BadRequestJSONResponse(errBody("invalid_mode", "mode must be octal, like 0644"))}, nil
	}
	recursive := req.Body.Recursive != nil && *req.Body.Recursive
	if err := session.Chmod(ctx, p, uint32(mode), recursive); err != nil {
		return SftpChmod400JSONResponse{sftpErr(err)}, nil
	}
	s.audit.Log(ctx, actorFor(id), "sftp.chmod", sftpResource(session), "success",
		map[string]any{"path": p, "mode": req.Body.Mode, "recursive": recursive})
	return SftpChmod204Response{}, nil
}

func (s *Server) SftpReadText(ctx context.Context, req SftpReadTextRequestObject) (SftpReadTextResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	session, err := s.sftpSession(ctx, id, req.Id)
	if err != nil {
		return SftpReadText404JSONResponse{notFoundErr("connection")}, nil
	}
	p, err := session.Clean(req.Params.Path)
	if err != nil {
		return SftpReadText400JSONResponse{sftpErr(err)}, nil
	}
	text, err := session.ReadText(p)
	if err != nil {
		return SftpReadText400JSONResponse{sftpErr(err)}, nil
	}
	s.audit.Log(ctx, actorFor(id), "sftp.read", sftpResource(session), "success", map[string]any{"path": p})
	out, err := reshape[SftpText](text)
	if err != nil {
		return nil, err
	}
	return SftpReadText200JSONResponse(out), nil
}

func (s *Server) SftpWriteText(ctx context.Context, req SftpWriteTextRequestObject) (SftpWriteTextResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	session, err := s.sftpSession(ctx, id, req.Id)
	if err != nil {
		return SftpWriteText404JSONResponse{notFoundErr("connection")}, nil
	}
	p, err := session.Clean(req.Body.Path)
	if err != nil {
		return SftpWriteText400JSONResponse{sftpErr(err)}, nil
	}
	saved, err := session.WriteText(p, req.Body.Content, req.Body.ExpectedModified)
	if err != nil {
		if errors.Is(err, sftpbrowser.ErrChanged) || errors.Is(err, sftpbrowser.ErrExists) {
			return SftpWriteText409JSONResponse{ConflictJSONResponse(errBody("conflict", err.Error()))}, nil
		}
		return SftpWriteText400JSONResponse{sftpErr(err)}, nil
	}
	s.audit.Log(ctx, actorFor(id), "sftp.write", sftpResource(session), "success", map[string]any{"path": p})
	out, err := reshape[SftpText](saved)
	if err != nil {
		return nil, err
	}
	return SftpWriteText200JSONResponse(out), nil
}

func (s *Server) SftpListTasks(ctx context.Context, _ SftpListTasksRequestObject) (SftpListTasksResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	out, err := reshape[[]SftpTask](s.sftp.Tasks(id.User.ID))
	if err != nil {
		return nil, err
	}
	return SftpListTasks200JSONResponse(out), nil
}

func (s *Server) SftpStartTask(ctx context.Context, req SftpStartTaskRequestObject) (SftpStartTaskResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	source, err := s.sftpSession(ctx, id, req.Body.SessionId)
	if err != nil {
		return SftpStartTask404JSONResponse{notFoundErr("connection")}, nil
	}
	spec := sftpbrowser.Spec{Kind: string(req.Body.Kind), Source: source, Conflict: sftpbrowser.ConflictSkip}
	if req.Body.Conflict != nil {
		spec.Conflict = string(*req.Body.Conflict)
	}
	for _, raw := range req.Body.Paths {
		p, err := source.Clean(raw)
		if err != nil || raw == "" {
			return SftpStartTask400JSONResponse{BadRequestJSONResponse(errBody("invalid_path", "paths must be absolute"))}, nil
		}
		spec.Paths = append(spec.Paths, p)
	}
	details := map[string]any{"kind": spec.Kind, "paths": spec.Paths}
	if spec.Kind != sftpbrowser.KindDelete {
		if req.Body.TargetSessionId == nil || req.Body.TargetDir == nil {
			return SftpStartTask400JSONResponse{BadRequestJSONResponse(errBody("invalid_target", "a target folder is required"))}, nil
		}
		if spec.Target, err = s.sftpSession(ctx, id, *req.Body.TargetSessionId); err != nil {
			return SftpStartTask404JSONResponse{notFoundErr("connection")}, nil
		}
		if spec.Dir, err = spec.Target.Clean(*req.Body.TargetDir); err != nil || *req.Body.TargetDir == "" {
			return SftpStartTask400JSONResponse{BadRequestJSONResponse(errBody("invalid_path", "the target folder must be absolute"))}, nil
		}
		details["target"] = sftpResource(spec.Target)
		details["dir"] = spec.Dir
	}
	progress, err := s.sftp.Start(spec)
	if err != nil {
		return SftpStartTask400JSONResponse{sftpErr(err)}, nil
	}
	s.audit.Log(ctx, actorFor(id), "sftp."+spec.Kind, sftpResource(source), "success", details)
	out, err := reshape[SftpTask](progress)
	if err != nil {
		return nil, err
	}
	return SftpStartTask200JSONResponse(out), nil
}

func (s *Server) SftpCancelTask(ctx context.Context, req SftpCancelTaskRequestObject) (SftpCancelTaskResponseObject, error) {
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		return nil, ErrUnauthenticated
	}
	if err := s.sftp.CancelTask(id.User.ID, req.Id); err != nil {
		return SftpCancelTask404JSONResponse{notFoundErr("task")}, nil
	}
	return SftpCancelTask204Response{}, nil
}

// ---- streamed bodies --------------------------------------------------------

// sftpRaw is the auth step of the raw routes.
func (s *Server) sftpRaw(w http.ResponseWriter, r *http.Request) (*httpctx.Identity, *sftpbrowser.Session, bool) {
	ctx := r.Context()
	id := httpctx.IdentityFrom(ctx)
	if id == nil {
		http.Error(w, `{"code":"unauthenticated","message":"sign in first"}`, http.StatusUnauthorized)
		return nil, nil, false
	}
	session, err := s.sftpSession(ctx, id, chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, `{"code":"not_found","message":"this connection has ended, connect again"}`, http.StatusNotFound)
		return nil, nil, false
	}
	return id, session, true
}

func writeSFTPError(w http.ResponseWriter, status int, code string, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"code":%q,"message":%q}`, code, sftpbrowser.Friendly(err))
}

// HandleSFTPUpload streams a request body to a remote file. The browser sends
// each file on its own, so a folder drop is a series of these.
func (s *Server) HandleSFTPUpload(w http.ResponseWriter, r *http.Request) {
	id, session, ok := s.sftpRaw(w, r)
	if !ok {
		return
	}
	raw := r.URL.Query().Get("path")
	p, err := session.Clean(raw)
	if err != nil || raw == "" {
		writeSFTPError(w, http.StatusBadRequest, "invalid_path", errors.New("an absolute path is required"))
		return
	}
	release := session.Hold()
	defer release()
	// Chunked bodies report -1, and the size check is skipped for those.
	written, err := session.Upload(r.Context(), p, r.Body, r.ContentLength, r.URL.Query().Get("overwrite") == "1", nil)
	if err != nil {
		if errors.Is(err, sftpbrowser.ErrExists) {
			writeSFTPError(w, http.StatusConflict, "exists", err)
			return
		}
		writeSFTPError(w, http.StatusBadRequest, "sftp_failed", err)
		return
	}
	s.audit.Log(r.Context(), actorFor(id), "sftp.upload", sftpResource(session), "success",
		map[string]any{"path": p, "bytes": written})
	w.WriteHeader(http.StatusNoContent)
}

// attachmentName writes a Content-Disposition any browser reads. A download is
// always an attachment: remote HTML must never render on HomeHub's origin.
func attachmentName(name string) string {
	ascii := strings.Map(func(c rune) rune {
		if c < 0x20 || c > 0x7e || c == '"' || c == '\\' {
			return '_'
		}
		return c
	}, name)
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`, ascii, rfc5987(name))
}

// rfc5987 percent-encodes everything outside RFC 5987's attr-char set.
func rfc5987(name string) string {
	var b strings.Builder
	for _, c := range []byte(name) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte("!#$&+-.^_`|~", c) >= 0:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// HandleSFTPDownload streams one remote file. Range requests work, so a browser
// can resume a large download.
func (s *Server) HandleSFTPDownload(w http.ResponseWriter, r *http.Request) {
	id, session, ok := s.sftpRaw(w, r)
	if !ok {
		return
	}
	raw := r.URL.Query().Get("path")
	p, err := session.Clean(raw)
	if err != nil || raw == "" {
		writeSFTPError(w, http.StatusBadRequest, "invalid_path", errors.New("an absolute path is required"))
		return
	}
	f, err := session.Open(p)
	if err != nil {
		writeSFTPError(w, http.StatusBadRequest, "sftp_failed", err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeSFTPError(w, http.StatusBadRequest, "sftp_failed", err)
		return
	}
	if !info.Mode().IsRegular() {
		writeSFTPError(w, http.StatusBadRequest, "sftp_failed", errors.New("only regular files can be downloaded"))
		return
	}
	release := session.Hold()
	defer release()
	s.audit.Log(r.Context(), actorFor(id), "sftp.download", sftpResource(session), "success",
		map[string]any{"path": p, "bytes": info.Size()})
	w.Header().Set("Content-Disposition", attachmentName(path.Base(p)))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Header.Get("Range") != "" {
		http.ServeContent(w, r, "", info.ModTime(), f)
		return
	}
	w.Header().Set("Accept-Ranges", "bytes")
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	// WriteTo reads in parallel, which is what keeps a slow link usable.
	_, _ = f.WriteTo(w)
}

// HandleSFTPZip streams folders and selections as one zip. Nothing is held in
// memory or on disk. GET serves a drag out to the desktop, POST a selection too
// long for a URL. A failure partway aborts the connection: a zip cut short with
// a clean ending would look complete to whoever opens it.
func (s *Server) HandleSFTPZip(w http.ResponseWriter, r *http.Request) {
	id, session, ok := s.sftpRaw(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		writeSFTPError(w, http.StatusBadRequest, "invalid_path", errors.New("malformed request"))
		return
	}
	var roots []string
	for _, raw := range r.Form["path"] {
		p, err := session.Clean(raw)
		if err != nil || raw == "" {
			writeSFTPError(w, http.StatusBadRequest, "invalid_path", errors.New("paths must be absolute"))
			return
		}
		roots = append(roots, p)
	}
	if len(roots) == 0 {
		writeSFTPError(w, http.StatusBadRequest, "invalid_path", errors.New("nothing selected"))
		return
	}
	name := "selection.zip"
	if len(roots) == 1 && roots[0] != "/" {
		name = path.Base(roots[0]) + ".zip"
	}
	release := session.Hold()
	defer release()
	s.audit.Log(r.Context(), actorFor(id), "sftp.download", sftpResource(session), "success", map[string]any{"paths": roots})
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", attachmentName(name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if err := session.Zip(r.Context(), w, roots); err != nil {
		s.logger.Warn("sftp zip", "error", err)
		panic(http.ErrAbortHandler)
	}
}

// RunSFTP closes idle connections until ctx ends, then closes the rest.
func (s *Server) RunSFTP(ctx context.Context) { s.sftp.Run(ctx) }
