package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Grab is one pasted link of the downloader, with the files it produced. All
// access is per-user (scoped by user_id); there is no RBAC resource.
type Grab struct {
	ID         uuid.UUID  `db:"id"`
	UserID     uuid.UUID  `db:"user_id"`
	URL        string     `db:"url"`
	Status     string     `db:"status"`
	Stage      string     `db:"stage"`
	Progress   float32    `db:"progress"`
	Item       int        `db:"item"`
	Items      int        `db:"items"`
	Platform   string     `db:"platform"`
	Title      string     `db:"title"`
	Uploader   string     `db:"uploader"`
	Error      string     `db:"error"`
	CreatedAt  time.Time  `db:"created_at"`
	FinishedAt *time.Time `db:"finished_at"`
	ExpiresAt  time.Time  `db:"expires_at"`
	Files      []GrabFile
}

// GrabFile is one finished file of a grab.
type GrabFile struct {
	ID         uuid.UUID `db:"id"`
	GrabID     uuid.UUID `db:"grab_id"`
	Position   int       `db:"position"`
	Kind       string    `db:"kind"`
	Name       string    `db:"name"`
	Mime       string    `db:"mime"`
	Bytes      int64     `db:"bytes"`
	Width      int       `db:"width"`
	Height     int       `db:"height"`
	DurationMs int64     `db:"duration_ms"`
	HasAudio   bool      `db:"has_audio"`
	HasThumb   bool      `db:"has_thumb"`
	Note       string    `db:"note"`
}

const (
	grabCols = `id, user_id, url, status, stage, progress, item, items, platform, title, uploader, error,
		created_at, finished_at, expires_at`
	grabFileCols = `id, grab_id, position, kind, name, mime, bytes, width, height, duration_ms,
		has_audio, has_thumb, note`
)

// CreateGrab inserts a queued grab.
func (s *Store) CreateGrab(ctx context.Context, g *Grab) error {
	_, err := s.pool.Exec(ctx, `
		insert into grabs (id, user_id, url, status, expires_at)
		values ($1, $2, $3, 'queued', $4)`, g.ID, g.UserID, g.URL, g.ExpiresAt)
	return err
}

func (s *Store) loadGrabFiles(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]GrabFile, error) {
	out := map[uuid.UUID][]GrabFile{}
	if len(ids) == 0 {
		return out, nil
	}
	files, err := scanMany[GrabFile](s.pool.Query(ctx,
		`select `+grabFileCols+` from grab_files where grab_id = any($1) order by grab_id, position`, ids))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		out[f.GrabID] = append(out[f.GrabID], f)
	}
	return out, nil
}

// ListGrabs returns the user's unexpired grabs with their files, newest first.
func (s *Store) ListGrabs(ctx context.Context, userID uuid.UUID) ([]Grab, error) {
	gs, err := scanMany[Grab](s.pool.Query(ctx,
		`select `+grabCols+` from grabs where user_id = $1 and expires_at > now()
		 order by created_at desc, id`, userID))
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(gs))
	for i := range gs {
		ids[i] = gs[i].ID
	}
	files, err := s.loadGrabFiles(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range gs {
		gs[i].Files = files[gs[i].ID]
		if gs[i].Files == nil {
			gs[i].Files = []GrabFile{}
		}
	}
	return gs, nil
}

// GetGrab loads one grab with its files, scoped to the owner.
func (s *Store) GetGrab(ctx context.Context, userID, id uuid.UUID) (*Grab, error) {
	g, err := scanOne[Grab](s.pool.Query(ctx,
		`select `+grabCols+` from grabs where id = $1 and user_id = $2`, id, userID))
	if err != nil {
		return nil, err
	}
	return s.withGrabFiles(ctx, g)
}

// GetGrabByID loads one grab without user scoping, for the job worker.
func (s *Store) GetGrabByID(ctx context.Context, id uuid.UUID) (*Grab, error) {
	g, err := scanOne[Grab](s.pool.Query(ctx, `select `+grabCols+` from grabs where id = $1`, id))
	if err != nil {
		return nil, err
	}
	return s.withGrabFiles(ctx, g)
}

func (s *Store) withGrabFiles(ctx context.Context, g *Grab) (*Grab, error) {
	files, err := s.loadGrabFiles(ctx, []uuid.UUID{g.ID})
	if err != nil {
		return nil, err
	}
	g.Files = files[g.ID]
	if g.Files == nil {
		g.Files = []GrabFile{}
	}
	return g, nil
}

// CountActiveGrabs is how many of the user's grabs are queued or running.
func (s *Store) CountActiveGrabs(ctx context.Context, userID uuid.UUID) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx,
		`select count(*) from grabs where user_id = $1 and status in ('queued', 'running')`, userID).Scan(&n)
	return n, err
}

// DeleteGrab removes a grab (cascading its files), scoped to the owner.
func (s *Store) DeleteGrab(ctx context.Context, userID, id uuid.UUID) (bool, error) {
	tag, err := s.pool.Exec(ctx, `delete from grabs where id = $1 and user_id = $2`, id, userID)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// DeleteFinishedGrabs removes the user's done and failed grabs and returns the
// ids, so the caller can remove their working directories.
func (s *Store) DeleteFinishedGrabs(ctx context.Context, userID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx,
		`delete from grabs where user_id = $1 and status in ('done', 'failed') returning id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RequeueGrab resets a failed grab for another attempt, scoped to the owner.
func (s *Store) RequeueGrab(ctx context.Context, userID, id uuid.UUID, expires time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `
		update grabs set status = 'queued', stage = '', progress = 0, item = 0, items = 0, error = '',
			finished_at = null, expires_at = $3
		where id = $1 and user_id = $2 and status = 'failed'`, id, userID, expires)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// SetGrabRunning marks a grab in flight.
func (s *Store) SetGrabRunning(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx,
		`update grabs set status = 'running', stage = 'resolving', progress = 0, item = 0, items = 0 where id = $1`, id)
	return err
}

// SetGrabProgress records the stage and progress (0..1) of a running grab, and
// whatever the extractor has learned about the link so far.
func (s *Store) SetGrabProgress(ctx context.Context, id uuid.UUID, stage string, progress float32, item, items int) error {
	_, err := s.pool.Exec(ctx, `update grabs set stage = $2, progress = $3, item = $4, items = $5 where id = $1`,
		id, stage, progress, item, items)
	return err
}

// SetGrabMeta stores the platform, title and uploader the extractor reported.
func (s *Store) SetGrabMeta(ctx context.Context, id uuid.UUID, platform, title, uploader string) error {
	_, err := s.pool.Exec(ctx,
		`update grabs set platform = $2, title = $3, uploader = $4 where id = $1`, id, platform, title, uploader)
	return err
}

// CompleteGrab stores the finished files and marks the grab done.
func (s *Store) CompleteGrab(ctx context.Context, id uuid.UUID, files []GrabFile) error {
	return s.WithTx(ctx, func(tx pgx.Tx) error {
		for i := range files {
			f := &files[i]
			if _, err := tx.Exec(ctx, `
				insert into grab_files (`+grabFileCols+`)
				values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
				f.ID, id, f.Position, f.Kind, f.Name, f.Mime, f.Bytes, f.Width, f.Height,
				f.DurationMs, f.HasAudio, f.HasThumb, f.Note); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `
			update grabs set status = 'done', stage = '', progress = 1, error = '', finished_at = now()
			where id = $1`, id)
		return err
	})
}

// FailGrab marks a grab failed with a one-line reason.
func (s *Store) FailGrab(ctx context.Context, id uuid.UUID, msg string) error {
	_, err := s.pool.Exec(ctx, `
		update grabs set status = 'failed', stage = '', error = $2, finished_at = now() where id = $1`, id, msg)
	return err
}

// SweepRunningGrabs fails grabs a restart interrupted.
func (s *Store) SweepRunningGrabs(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `
		update grabs set status = 'failed', stage = '', error = 'interrupted by a restart', finished_at = now()
		where status = 'running'`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// PurgeExpiredGrabs deletes expired grabs and returns their ids.
func (s *Store) PurgeExpiredGrabs(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `delete from grabs where expires_at < now() returning id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ListQueuedGrabs returns every queued grab id, oldest first, so the service
// can pick the queue back up after a restart.
func (s *Store) ListQueuedGrabs(ctx context.Context) ([]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `select id from grabs where status = 'queued' order by created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// UserGrabBytes is how much finished-file storage the user's unexpired grabs hold.
func (s *Store) UserGrabBytes(ctx context.Context, userID uuid.UUID) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `
		select coalesce(sum(f.bytes), 0) from grab_files f join grabs g on g.id = f.grab_id
		where g.user_id = $1 and g.expires_at > now()`, userID).Scan(&n)
	return n, err
}

// GrabExists reports which of ids still have a row.
func (s *Store) GrabExists(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	out := map[uuid.UUID]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `select id from grabs where id = any($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}
