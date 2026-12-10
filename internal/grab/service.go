package grab

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/TheOriUHD/homehub/internal/store"
)

// Retention is how long a grab and its files live after creation.
const Retention = 24 * time.Hour

// Limits.
const (
	Workers          = 3
	MaxActivePerUser = 100
	MaxUserBytes     = int64(20) << 30
	grabTimeout      = 40 * time.Minute
	// MinFreeBytes is the free space below which new downloads are refused.
	MinFreeBytes = uint64(3) << 30
	// MaxWorkBytes caps what one link may write while it is being fetched.
	MaxWorkBytes = int64(12) << 30
)

// PublishFunc delivers a progress event to one user's WebSocket connections.
type PublishFunc func(userID uuid.UUID, event string, data any)

// Service is the downloader: a queue of links, a small pool of workers, the
// engines, the guarded proxy and the on-disk store of finished files.
type Service struct {
	store    *store.Store
	dataDir  string
	root     string // <data>/grab: finished files, kept across restarts
	runner   *Runner
	engines  *Engines
	media    *Media
	proxy    *Proxy
	logger   *slog.Logger
	publish  PublishFunc
	queue    chan uuid.UUID
	startOne sync.Once
	// RedditCookies returns the saved Reddit login, if any (set before Start).
	RedditCookies RedditCookiesFunc
	// XCookies returns the saved X login, if any (set before Start).
	XCookies RedditCookiesFunc
}

// NewService builds the service and starts the guarded proxy. Call Start to
// begin work.
func NewService(st *store.Store, dataDir string, logger *slog.Logger, publish PublishFunc) (*Service, error) {
	runner := NewRunner(logger)
	proxy, err := StartProxy()
	if err != nil {
		return nil, err
	}
	s := &Service{
		store:   st,
		dataDir: dataDir,
		root:    filepath.Join(dataDir, "grab"),
		runner:  runner,
		engines: NewEngines(dataDir, runner),
		media:   NewMedia(runner),
		proxy:   proxy,
		logger:  logger.With("component", "grab"),
		publish: publish,
		queue:   make(chan uuid.UUID, 4096),
	}
	if err := os.MkdirAll(s.root, 0o700); err != nil {
		proxy.Close()
		return nil, err
	}
	return s, nil
}

// Close stops the proxy.
func (s *Service) Close() { s.proxy.Close() }

// HasMedia reports whether ffmpeg is available, without which nothing can be made phone-ready.
func (s *Service) HasMedia() bool { return s.media != nil }

// Engines exposes the engine manager for the status and update endpoints.
func (s *Service) Engines() *Engines { return s.engines }

// Start fails what a restart interrupted, requeues what was waiting, starts
// the workers and the hourly reaper. It returns at once.
func (s *Service) Start(ctx context.Context) {
	s.startOne.Do(func() {
		if n, err := s.store.SweepRunningGrabs(ctx); err != nil {
			s.logger.Warn("sweep running grabs", "error", err)
		} else if n > 0 {
			s.logger.Warn("failed downloads a restart interrupted", "count", n)
		}
		if ids, err := s.store.ListQueuedGrabs(ctx); err == nil {
			for _, id := range ids {
				s.enqueue(id)
			}
		}
		for i := 0; i < Workers; i++ {
			go s.worker(ctx)
		}
		go s.reaper(ctx)
	})
}

func (s *Service) enqueue(id uuid.UUID) {
	select {
	case s.queue <- id:
	default:
		_ = s.store.FailGrab(context.Background(), id, "the download queue is full, try again in a moment")
	}
}

func (s *Service) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case id := <-s.queue:
			s.process(ctx, id)
		}
	}
}

func (s *Service) reaper(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Cleanup(ctx)
		}
	}
}

// Cleanup deletes expired grabs and their files, and stray working directories.
func (s *Service) Cleanup(ctx context.Context) {
	ids, err := s.store.PurgeExpiredGrabs(ctx)
	if err != nil {
		s.logger.Warn("purge expired grabs", "error", err)
		return
	}
	for _, id := range ids {
		s.RemoveFiles(id)
	}
	if len(ids) > 0 {
		s.logger.Info("reaped expired downloads", "count", len(ids))
	}
	// Files whose row is gone (a restore replaced the database, a crash between
	// the two deletes) have no way to be reached again.
	if entries, err := os.ReadDir(s.root); err == nil {
		var onDisk []uuid.UUID
		for _, e := range entries {
			if id, err := uuid.Parse(e.Name()); err == nil && e.IsDir() {
				onDisk = append(onDisk, id)
			}
		}
		if have, err := s.store.GrabExists(ctx, onDisk); err == nil {
			for _, id := range onDisk {
				if !have[id] {
					s.RemoveFiles(id)
				}
			}
		}
	}
	// A working directory outlives its job only if the process died mid-job.
	if entries, err := os.ReadDir(workRoot()); err == nil {
		for _, e := range entries {
			if !e.IsDir() || e.Name() == "bin" || e.Name() == "probe" {
				continue
			}
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 3*time.Hour {
				_ = os.RemoveAll(filepath.Join(workRoot(), e.Name()))
			}
		}
	}
}

// RemoveFiles deletes a grab's finished files.
func (s *Service) RemoveFiles(id uuid.UUID) {
	if err := os.RemoveAll(s.dir(id)); err != nil {
		s.logger.Warn("remove download files", "grab", id, "error", err)
	}
}

func (s *Service) dir(id uuid.UUID) string { return filepath.Join(s.root, id.String()) }

// FilePath is where a finished file is stored. The name's extension is the
// file's real extension; nothing else from the name reaches the path.
func (s *Service) FilePath(grabID uuid.UUID, f store.GrabFile) string {
	return filepath.Join(s.dir(grabID), f.ID.String()+strings.ToLower(filepath.Ext(f.Name)))
}

// ThumbPath is where a file's thumbnail is stored.
func (s *Service) ThumbPath(grabID, fileID uuid.UUID) string {
	return filepath.Join(s.dir(grabID), fileID.String()+".thumb.jpg")
}

// AddResult is the outcome for one pasted link.
type AddResult struct {
	URL      string
	ID       uuid.UUID
	Error    string
	Existing bool
}

// ErrBusy and ErrOverQuota are reasons Add refuses a whole paste.
var (
	ErrBusy      = errors.New("too many downloads are already running; wait for some to finish")
	ErrOverQuota = errors.New("your downloads hold more than 20 GiB; delete some first")
)

// Add queues every valid link in urls. Links that are not valid come back
// with an Error and the rest still go ahead. A link the user already has
// (queued, running or done, not failed) is returned as Existing, not queued twice.
func (s *Service) Add(ctx context.Context, userID uuid.UUID, urls []string) ([]AddResult, error) {
	active, err := s.store.CountActiveGrabs(ctx, userID)
	if err != nil {
		return nil, err
	}
	if active >= MaxActivePerUser {
		return nil, ErrBusy
	}
	if used, err := s.store.UserGrabBytes(ctx, userID); err == nil && used > MaxUserBytes {
		return nil, ErrOverQuota
	}
	have, err := s.store.ListGrabs(ctx, userID)
	if err != nil {
		return nil, err
	}
	known := map[string]uuid.UUID{}
	for _, g := range have {
		if g.Status != "failed" {
			known[g.URL] = g.ID
		}
	}
	var out []AddResult
	for _, raw := range urls {
		clean, err := CleanURL(raw)
		if err != nil {
			out = append(out, AddResult{URL: raw, Error: err.Error()})
			continue
		}
		if id, ok := known[clean]; ok {
			out = append(out, AddResult{URL: clean, ID: id, Existing: true})
			continue
		}
		if active >= MaxActivePerUser {
			out = append(out, AddResult{URL: clean, Error: ErrBusy.Error()})
			continue
		}
		g := &store.Grab{ID: uuid.New(), UserID: userID, URL: clean, ExpiresAt: time.Now().Add(Retention)}
		if err := s.store.CreateGrab(ctx, g); err != nil {
			return nil, err
		}
		known[clean] = g.ID
		active++
		out = append(out, AddResult{URL: clean, ID: g.ID})
		s.enqueue(g.ID)
	}
	return out, nil
}

// Retry queues a failed grab again.
func (s *Service) Retry(ctx context.Context, userID, id uuid.UUID) (bool, error) {
	ok, err := s.store.RequeueGrab(ctx, userID, id, time.Now().Add(Retention))
	if err != nil || !ok {
		return ok, err
	}
	s.RemoveFiles(id)
	s.enqueue(id)
	return true, nil
}

func (s *Service) emit(userID, id uuid.UUID, status string) {
	if s.publish != nil {
		s.publish(userID, "grab", map[string]any{"event": "grab", "grabId": id.String(), "status": status})
	}
}

// ---- processing ------------------------------------------------------------

func (s *Service) process(parent context.Context, id uuid.UUID) {
	g, err := s.store.GetGrabByID(parent, id)
	if err != nil || g.Status != "queued" {
		return // deleted or already handled
	}
	ctx, cancel := context.WithTimeout(parent, grabTimeout)
	defer cancel()
	if err := s.store.SetGrabRunning(ctx, id); err != nil {
		s.logger.Warn("mark grab running", "grab", id, "error", err)
		return
	}
	s.emit(g.UserID, id, "running")

	files, meta, err := s.run(ctx, g)
	if err != nil {
		msg := Friendly(err.Error())
		if errors.Is(err, errNotMedia) || errors.Is(err, errUnsupported) {
			msg = s.noEngineMessage(ctx)
		}
		s.logger.Info("download failed", "grab", id, "error", oneLine(err.Error()))
		s.RemoveFiles(id)
		if ferr := s.store.FailGrab(parent, id, msg); ferr != nil {
			s.logger.Warn("mark grab failed", "grab", id, "error", ferr)
		}
		s.emit(g.UserID, id, "failed")
		return
	}
	if err := s.store.SetGrabMeta(parent, id, meta.Platform, meta.Title, meta.Uploader); err != nil {
		s.logger.Warn("store grab meta", "grab", id, "error", err)
	}
	if err := s.store.CompleteGrab(parent, id, files); err != nil {
		s.logger.Warn("complete grab", "grab", id, "error", err)
		s.RemoveFiles(id)
		_ = s.store.FailGrab(parent, id, "could not save the result")
		s.emit(g.UserID, id, "failed")
		return
	}
	s.emit(g.UserID, id, "done")
}

// noEngineMessage explains a "nothing found" outcome: when no engine is
// installed that is the real reason, otherwise the link just holds nothing
// downloadable.
func (s *Service) noEngineMessage(ctx context.Context) string {
	if !s.engines.Info(ctx, EngineYtDlp).Installed && !s.engines.Info(ctx, EngineGalleryDl).Installed {
		return "No download engine is installed on this server. An admin can install yt-dlp from the downloader page"
	}
	return "Nothing downloadable was found at this link"
}

// progressSink throttles progress writes to one a second.
type progressSink struct {
	s     *Service
	g     *store.Grab
	mu    sync.Mutex
	last  time.Time
	stage string
	item  int
	items int
	frac  float32
}

// setItem records which of several items is downloading (1-based); the next
// set carries it. A new item is always written at once.
func (p *progressSink) setItem(item, items int) {
	p.mu.Lock()
	changed := item != p.item || items != p.items
	p.item, p.items = item, items
	p.mu.Unlock()
	if changed {
		p.set("downloading", p.lastFrac(), true)
	}
}

// ytdlp adapts the sink to yt-dlp's progress.
func (p *progressSink) ytdlp() progressFunc {
	return func(f float32, item, items int) {
		if items > 1 {
			p.setItem(item, items)
		}
		p.set("downloading", f, false)
	}
}

func (p *progressSink) lastFrac() float32 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.frac
}

func (p *progressSink) set(stage string, frac float32, force bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !force && stage == p.stage && time.Since(p.last) < time.Second {
		p.frac = frac
		return
	}
	p.stage, p.last, p.frac = stage, time.Now(), frac
	item, items := p.item, p.items
	if items < 2 {
		item, items = 0, 0
	}
	if p.s.store != nil {
		_ = p.s.store.SetGrabProgress(context.Background(), p.g.ID, stage, frac, item, items)
	}
	p.s.emit(p.g.UserID, p.g.ID, "running")
}

func (s *Service) run(ctx context.Context, g *store.Grab) ([]store.GrabFile, Meta, error) {
	if s.media == nil {
		return nil, Meta{}, errors.New("ffmpeg is not installed on this server")
	}
	if free, ok := freeBytes(workRoot()); ok && free < MinFreeBytes {
		return nil, Meta{}, errors.New("the server is low on disk space, try again later")
	}
	work := filepath.Join(workRoot(), g.ID.String())
	if err := os.RemoveAll(work); err != nil {
		return nil, Meta{}, err
	}
	// The parent stays root's, traversable by all; only each job's own
	// directory is handed to the unprivileged user.
	if err := os.MkdirAll(filepath.Dir(work), 0o755); err != nil {
		return nil, Meta{}, err
	}
	for _, d := range []string{work, filepath.Join(work, "dl"), filepath.Join(work, "out")} {
		if err := s.runner.Prepare(d); err != nil {
			return nil, Meta{}, err
		}
	}
	defer os.RemoveAll(work)

	// One link may not fill the disk: stop it when its working files pass the cap.
	var cancelRun context.CancelCauseFunc
	ctx, cancelRun = context.WithCancelCause(ctx)
	defer cancelRun(nil)
	go watchSize(ctx, work, MaxWorkBytes, func() { cancelRun(errTooBig) })

	sink := &progressSink{s: s, g: g}
	sink.set("resolving", 0, true)
	raws, err := s.fetch(ctx, g.URL, work, sink)
	if err != nil {
		if errors.Is(context.Cause(ctx), errTooBig) {
			return nil, Meta{}, errTooBig
		}
		return nil, Meta{}, err
	}

	if err := os.MkdirAll(s.dir(g.ID), 0o700); err != nil {
		return nil, Meta{}, err
	}
	meta := Meta{}
	for _, r := range raws {
		if meta.Title == "" {
			meta = r.meta
		}
	}
	if meta.Platform == "" {
		meta.Platform = hostLabel(g.URL)
	}
	var out []store.GrabFile
	var firstErr error
	for i, r := range raws {
		sink.set("optimizing", float32(i)/float32(len(raws)), true)
		fid := uuid.New()
		base := filepath.Join(work, "out", fid.String())
		res, err := s.media.Normalize(ctx, r.path, base)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			s.logger.Info("skip file", "grab", g.ID, "error", oneLine(err.Error()))
			continue
		}
		f := store.GrabFile{
			ID: fid, GrabID: g.ID, Position: len(out), Kind: res.Kind, Mime: res.Mime, Bytes: res.Bytes,
			Width: res.Width, Height: res.Height, DurationMs: res.DurationMs, HasAudio: res.HasAudio, HasThumb: res.HasThumb, Note: res.Note,
		}
		f.Name = fileName(meta, r.meta, g.URL, i, len(raws), res.Ext)
		if err := moveFile(base+"."+res.Ext, s.FilePath(g.ID, f)); err != nil {
			return nil, Meta{}, err
		}
		if res.HasThumb {
			if err := moveFile(base+".thumb.jpg", s.ThumbPath(g.ID, fid)); err != nil {
				f.HasThumb = false
			}
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil, Meta{}, firstErr
	}
	return out, meta, nil
}

// fetch tries the engines in order until one produces files: a direct media
// link is taken as it is; otherwise yt-dlp, then gallery-dl for picture posts,
// then a last direct attempt for pages that are in fact a bare file.
func (s *Service) fetch(ctx context.Context, link, work string, sink *progressSink) ([]raw, error) {
	dl := filepath.Join(work, "dl")
	client := directClient()
	direct := func() ([]raw, error) {
		sink.set("downloading", 0, true)
		p, err := fetchDirect(ctx, client, link, dl, func(done, total int64) {
			if total > 0 {
				sink.set("downloading", float32(done)/float32(total), false)
			}
		})
		if err != nil {
			return nil, err
		}
		return []raw{{path: p}}, nil
	}

	if looksDirect(link) {
		if files, err := direct(); err == nil {
			return files, nil
		} else if !errors.Is(err, errNotMedia) {
			return nil, err
		}
	}

	if isReddit(link) {
		return s.fetchReddit(ctx, client, link, work, sink)
	}

	var lastErr error = errUnsupported
	// X shows sensitive posts' media only to signed-in accounts.
	var ytExtra []string
	xLogin := false
	if isTwitter(link) && s.XCookies != nil {
		if lines := xCookieLines(s.XCookies(ctx)); len(lines) > 0 {
			p, err := s.writeCookieFile(work, lines)
			if err != nil {
				return nil, err
			}
			defer os.Remove(p)
			ytExtra = []string{"--cookies", p}
			xLogin = true
		}
	}
	if bin, err := s.engines.Exec(ctx, EngineYtDlp); err == nil {
		sink.set("resolving", 0, true)
		files, err := s.runYtDlp(ctx, bin, work, link, sink.ytdlp(), ytExtra...)
		if err == nil {
			return files, nil
		}
		if !errors.Is(err, errUnsupported) {
			// A definite answer (private, deleted, blocked): another engine will
			// not do better, except for picture posts, which yt-dlp reports as
			// failures on some sites. Try gallery-dl only when it is installed.
			lastErr = err
		}
		s.clearDir(dl)
	}
	if bin, err := s.engines.Exec(ctx, EngineGalleryDl); err == nil {
		sink.set("downloading", 0, true)
		files, err := s.runGalleryDl(ctx, bin, work, link)
		if err == nil {
			return files, nil
		}
		if !errors.Is(err, errUnsupported) && errors.Is(lastErr, errUnsupported) {
			lastErr = err
		}
		s.clearDir(dl)
	}
	if isTwitter(link) {
		sink.set("resolving", 0, true)
		files, err := s.fetchTwitter(ctx, client, link, dl, func(f float32) { sink.set("downloading", f, false) })
		if err == nil {
			return files, nil
		}
		s.clearDir(dl)
		// yt-dlp found the post but no media, and the public mirror does not
		// have it: X is hiding it from this (anonymous or not) account.
		if errors.Is(lastErr, errUnsupported) && (errors.Is(err, errUnsupported) || errors.Is(err, errXNotFound)) {
			if xLogin {
				return nil, errors.New("X did not show this post's media to the saved login. It may be deleted, or the account needs sensitive media turned on in X's settings")
			}
			return nil, errors.New("X shows this post's media only to signed-in accounts (it is likely marked sensitive). Save an X login in the downloader to fetch it")
		}
		if !errors.Is(err, errUnsupported) {
			lastErr = err
		}
	}
	if !looksDirect(link) {
		files, err := direct()
		if err == nil {
			return files, nil
		}
		if !errors.Is(err, errNotMedia) && errors.Is(lastErr, errUnsupported) {
			lastErr = err
		}
	}
	return nil, lastErr
}

// fetchReddit downloads a Reddit post: the media its page names (RedGifs or
// Reddit's stream with audio), else yt-dlp on the post, with the saved login.
func (s *Service) fetchReddit(ctx context.Context, client *http.Client, link, work string, sink *progressSink) ([]raw, error) {
	bin, err := s.engines.Exec(ctx, EngineYtDlp)
	if err != nil {
		return nil, err
	}
	var lines []string
	if s.RedditCookies != nil {
		lines = cookieLines(s.RedditCookies(ctx))
	}
	header := cookieHeader(lines)
	sink.set("resolving", 0, true)
	progress := sink.ytdlp()
	post, perr := resolveReddit(ctx, client, link, header)
	var firstErr error
	if perr == nil && post.media != "" {
		files, err := s.runYtDlp(ctx, bin, work, post.media, progress)
		if err == nil {
			for i := range files {
				if files[i].meta.Platform == "" {
					files[i].meta.Platform = post.platform
				}
			}
			return files, nil
		}
		s.logger.Info("reddit: the post's own media did not download, reading the post", "error", err)
		firstErr = err
		s.clearDir(filepath.Join(work, "dl"))
	}
	target := link
	if perr == nil && post.canonical != "" && isReddit(post.canonical) {
		target = post.canonical // a share link resolved to the post itself
	}

	// The post's JSON lists every gallery item and Reddit's own copy of an
	// external clip. Reddit answers it to a signed-in session.
	if p, err := fetchPostJSON(ctx, client, target, header); err == nil {
		items, fallback := postMedia(p)
		if len(items) > 0 {
			files, err := s.downloadRedditItems(ctx, bin, client, work, items, sink)
			if err == nil {
				return files, nil
			}
			s.logger.Info("reddit: the post's media did not download", "error", err)
			if firstErr == nil {
				firstErr = err
			}
			if len(fallback) > 0 {
				s.logger.Info("reddit: the linked clip is gone, taking Reddit's soundless copy")
				if files, ferr := s.downloadRedditItems(ctx, bin, client, work, fallback, sink); ferr == nil {
					return files, nil
				}
			}
			return nil, redditErr(firstErr)
		}
	} else {
		s.logger.Info("reddit: post json unavailable", "error", err, "login", len(lines) > 0)
	}
	if firstErr != nil {
		return nil, redditErr(firstErr)
	}

	var extra []string
	if len(lines) > 0 {
		p, err := s.writeCookieFile(work, lines)
		if err != nil {
			return nil, err
		}
		defer os.Remove(p)
		extra = []string{"--cookies", p}
	}
	files, err := s.runYtDlp(ctx, bin, work, target, progress, extra...)
	switch {
	case err == nil:
		return files, nil
	case errors.Is(err, errRedditBlocked) && len(lines) > 0:
		return nil, errors.New("Reddit refused the saved login. The cookies may have expired, save fresh ones in the downloader")
	case errors.Is(err, errRedditBlocked):
		return nil, errors.New("Reddit blocks anonymous downloads from this server. Save a Reddit login in the downloader to fetch this post")
	case errors.Is(err, errUnsupported):
		return nil, errors.New("This Reddit post has no video or picture HomeHub can download")
	}
	return nil, err
}

// redditErr names the common dead ends in words.
func redditErr(err error) error {
	if reGone.MatchString(err.Error()) {
		return errors.New("The linked clip was deleted where it was hosted, and Reddit kept no copy")
	}
	return err
}

var reGone = regexp.MustCompile(`(?i)http error 410|\b410: gone|http 410|http error 404|http 404`)

// downloadRedditItems fetches the post's items one after another, each in its
// own directory. Items that fail are skipped; it fails only when none worked.
func (s *Service) downloadRedditItems(ctx context.Context, bin string, client *http.Client, work string, items []redditMedia, sink *progressSink) ([]raw, error) {
	n := float32(len(items))
	var out []raw
	var firstErr error
	for i, it := range items {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if i > 0 {
			time.Sleep(250 * time.Millisecond) // one at a time, gently
		}
		dir := filepath.Join(work, "items", fmt.Sprintf("%02d", i+1))
		for _, d := range []string{filepath.Dir(dir), dir, filepath.Join(dir, "dl")} {
			if err := s.runner.Prepare(d); err != nil {
				return nil, err
			}
		}
		base := float32(i)
		sink.setItem(i+1, len(items))
		sink.set("downloading", base/n, false)
		var files []raw
		var err error
		if it.stream {
			files, err = s.runYtDlp(ctx, bin, dir, it.url, func(f float32, _, _ int) { sink.set("downloading", (base+f)/n, false) })
		} else {
			var p string
			p, err = fetchDirect(ctx, client, it.url, filepath.Join(dir, "dl"), func(done, total int64) {
				if total > 0 {
					sink.set("downloading", (base+float32(done)/float32(total))/n, false)
				}
			})
			files = []raw{{path: p}}
		}
		if err != nil {
			s.logger.Info("reddit: an item did not download", "item", i+1, "of", len(items), "error", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		for k := range files {
			if files[k].meta.Platform == "" {
				files[k].meta.Platform = "Reddit"
			}
		}
		out = append(out, files...)
	}
	if len(out) == 0 {
		if firstErr == nil {
			firstErr = errUnsupported
		}
		return nil, firstErr
	}
	return out, nil
}

func (s *Service) clearDir(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(dir, e.Name()))
	}
}

func hostLabel(link string) string {
	h := strings.TrimPrefix(strings.ToLower(hostOf(link)), "www.")
	return h
}

func hostOf(link string) string {
	i := strings.Index(link, "://")
	if i < 0 {
		return ""
	}
	h := link[i+3:]
	if j := strings.IndexAny(h, "/?#"); j >= 0 {
		h = h[:j]
	}
	if j := strings.LastIndex(h, "@"); j >= 0 {
		h = h[j+1:]
	}
	if j := strings.LastIndex(h, ":"); j >= 0 {
		h = h[:j]
	}
	return h
}

// fileName is the name a person sees and saves: the post's title (or the
// uploader and platform when there is none), numbered when a link yields
// several files, with the file's real extension.
func fileName(group, own Meta, link string, i, n int, ext string) string {
	stem := SafeName(firstNonEmpty(own.Title, group.Title), 80)
	if stem == "" {
		stem = SafeName(firstNonEmpty(own.Uploader, group.Uploader), 40)
		if p := firstNonEmpty(own.Platform, group.Platform); p != "" {
			stem = strings.TrimSpace(SafeName(p, 20) + " " + stem)
		}
	}
	if stem == "" {
		stem = SafeName(hostLabel(link), 40)
	}
	if stem == "" {
		stem = "download"
	}
	if n > 1 {
		stem = fmt.Sprintf("%s (%d)", stem, i+1)
	}
	return stem + "." + ext
}

// moveFile renames across or within filesystems.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Remove(src)
}

var errTooBig = errors.New("this link is too large to download here")

// watchSize polls a directory's size and calls stop once it passes max.
func watchSize(ctx context.Context, dir string, max int64, stop func()) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			var n int64
			_ = filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					if info, err := d.Info(); err == nil {
						n += info.Size()
					}
				}
				return nil
			})
			if n > max {
				stop()
				return
			}
		}
	}
}
