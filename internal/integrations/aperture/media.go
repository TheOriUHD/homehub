package aperture

// Recorded playback, detections and stills (references: the Aperture
// hand-off §5.2–5.5 and §5.7). Aperture has no CORS, so everything here is
// fetched by this backend with the long-lived token and handed to the
// browser from HomeHub's own origin. Live video is NOT here: it stays
// browser→Aperture over the WebSocket.
//
// Every route is read-only. Responses are cached server-side so many
// browsers share one upstream call (the token owner's bucket is burst 40,
// refill 20/s), and /frame is throttled to Aperture's two ffmpeg slots.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Scopes each route needs; named in the error when the token lacks one.
const (
	ScopeMediaRead    = "media:read"
	ScopeCoverageRead = "coverage:read"
	ScopeSegmentsRead = "segments:read"
	ScopeEventsRead   = "events:read"
)

var hexID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// ValidID reports whether s is a raw Aperture ID (camera, event, segment):
// 32 lowercase hex. Everything that reaches an upstream path is checked, so
// no caller-controlled text is ever spliced into an Aperture URL.
func ValidID(s string) bool { return hexID.MatchString(s) }

// ---- shapes handed to the API layer ------------------------------------------

// Range is one merged stretch of recorded footage, epoch ms.
type Range struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

// Segment is one ~10 s recorded file, epoch ms. Its id is also its file
// name under /seg/{id}.ts.
type Segment struct {
	ID    string `json:"id"`
	Start int64  `json:"start"`
	End   int64  `json:"end"`
}

// Event is one detection or motion event, whitelisted and normalised.
type Event struct {
	ID       string
	CameraID string
	// Type is Aperture's own event type: motion, audio or package.
	Type string
	// Category is the smart class for icons and filters: person, vehicle,
	// animal, package, or the raw type when nothing was recognised.
	Category   string
	Labels     []string
	Start      int64
	End        *int64 // nil while ongoing
	Score      *float64
	Confidence *float64 // best recognised object's confidence
	HasThumb   bool
}

// Media is one cached still.
type Media struct {
	Body         []byte
	ContentType  string
	LastModified string
}

// ---- upstream wire shapes -----------------------------------------------------

type wireSegment struct {
	ID      string `json:"id"`
	StartTs int64  `json:"startTs"`
	EndTs   int64  `json:"endTs"`
}

type wireEvent struct {
	ID            string   `json:"id"`
	CameraID      string   `json:"cameraId"`
	Type          string   `json:"type"`
	StartTs       int64    `json:"startTs"`
	EndTsMs       *int64   `json:"endTsMs"`
	Score         *float64 `json:"score"`
	ThumbURL      string   `json:"thumbUrl"`
	TopLabel      string   `json:"topLabel"`
	ObjectSummary string   `json:"objectSummary"`
	Objects       []struct {
		Label      string  `json:"label"`
		Confidence float64 `json:"confidence"`
	} `json:"objects"`
}

// ---- keyed cache with in-flight dedup -----------------------------------------

type keyedEntry[T any] struct {
	value   T
	size    int
	fetched time.Time
}

type flight[T any] struct {
	done  chan struct{}
	value T
	err   error
}

// keyedCache holds recent answers by key, evicting the oldest when it runs
// over its entry or byte budget. Concurrent misses on one key share a
// single upstream call.
type keyedCache[T any] struct {
	ttl      time.Duration
	maxItems int
	maxBytes int
	sizeOf   func(T) int

	mu       sync.Mutex
	entries  map[string]keyedEntry[T]
	bytes    int
	inflight map[string]*flight[T]
}

func newKeyedCache[T any](ttl time.Duration, maxItems, maxBytes int, sizeOf func(T) int) *keyedCache[T] {
	return &keyedCache[T]{
		ttl: ttl, maxItems: maxItems, maxBytes: maxBytes, sizeOf: sizeOf,
		entries: map[string]keyedEntry[T]{}, inflight: map[string]*flight[T]{},
	}
}

func (k *keyedCache[T]) get(ctx context.Context, key string, fetch func(ctx context.Context) (T, error)) (T, error) {
	k.mu.Lock()
	if e, ok := k.entries[key]; ok && time.Since(e.fetched) < k.ttl {
		k.mu.Unlock()
		return e.value, nil
	}
	if f, ok := k.inflight[key]; ok {
		k.mu.Unlock()
		select {
		case <-f.done:
			return f.value, f.err
		case <-ctx.Done():
			var zero T
			return zero, ctx.Err()
		}
	}
	f := &flight[T]{done: make(chan struct{})}
	k.inflight[key] = f
	k.mu.Unlock()

	// The fetch outlives one impatient browser: others may be waiting on it.
	fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
	f.value, f.err = fetch(fctx)
	cancel()

	k.mu.Lock()
	delete(k.inflight, key)
	if f.err == nil {
		k.store(key, f.value)
	}
	k.mu.Unlock()
	close(f.done)
	return f.value, f.err
}

func (k *keyedCache[T]) store(key string, value T) {
	if old, ok := k.entries[key]; ok {
		k.bytes -= old.size
		delete(k.entries, key)
	}
	size := 0
	if k.sizeOf != nil {
		size = k.sizeOf(value)
	}
	if k.maxBytes > 0 && size > k.maxBytes {
		return
	}
	for len(k.entries) > 0 && (len(k.entries) >= k.maxItems || (k.maxBytes > 0 && k.bytes+size > k.maxBytes)) {
		var oldestKey string
		var oldest time.Time
		for ek, e := range k.entries {
			if oldestKey == "" || e.fetched.Before(oldest) {
				oldestKey, oldest = ek, e.fetched
			}
		}
		k.bytes -= k.entries[oldestKey].size
		delete(k.entries, oldestKey)
	}
	k.entries[key] = keyedEntry[T]{value: value, size: size, fetched: time.Now()}
	k.bytes += size
}

func mediaSize(m Media) int { return len(m.Body) }

// mediaCaches is the per-connection set of playback caches.
type mediaCaches struct {
	coverage  *keyedCache[[]Range]
	segments  *keyedCache[[]Segment]
	playlists *keyedCache[string]
	events    *keyedCache[eventPage]
	thumbs    *keyedCache[Media]
	frames    *keyedCache[Media]
	snapshots *keyedCache[Media]
	eventCams *keyedCache[string] // event id → camera id

	// frameSlots caps HomeHub at Aperture's own limit of two concurrent
	// ffmpeg extractions, however many browsers scrub at once.
	frameSlots chan struct{}
}

func newMediaCaches() *mediaCaches {
	return &mediaCaches{
		coverage:   newKeyedCache[[]Range](30*time.Second, 256, 0, nil),
		segments:   newKeyedCache[[]Segment](10*time.Second, 64, 0, nil),
		playlists:  newKeyedCache[string](10*time.Second, 64, 0, nil),
		events:     newKeyedCache[eventPage](10*time.Second, 128, 0, nil),
		thumbs:     newKeyedCache(time.Hour, 512, 48<<20, mediaSize),
		frames:     newKeyedCache(30*time.Minute, 4096, 24<<20, mediaSize),
		snapshots:  newKeyedCache(10*time.Second, 64, 16<<20, mediaSize),
		eventCams:  newKeyedCache[string](24*time.Hour, 8192, 0, nil),
		frameSlots: make(chan struct{}, 2),
	}
}

func windowQuery(from, to int64) string {
	q := url.Values{}
	if from > 0 {
		q.Set("from", strconv.FormatInt(from, 10))
	}
	if to > 0 {
		q.Set("to", strconv.FormatInt(to, 10))
	}
	if len(q) == 0 {
		return ""
	}
	return "?" + q.Encode()
}

// ErrBadID is an id that is not 32 lowercase hex.
var ErrBadID = errors.New("not a valid Aperture id")

// ---- coverage, segments, playlist ---------------------------------------------

// Coverage is the merged recorded ranges of one camera over [from,to]. A
// live-only camera (recordMode never) always answers empty.
func (c *Conn) Coverage(ctx context.Context, cameraID string, from, to int64) ([]Range, error) {
	if !ValidID(cameraID) {
		return nil, ErrBadID
	}
	path := "/cameras/" + cameraID + "/coverage" + windowQuery(from, to)
	return c.media.coverage.get(ctx, path, func(ctx context.Context) ([]Range, error) {
		out := []Range{}
		if _, err := c.client.getScoped(ctx, path, ScopeCoverageRead, &out); err != nil {
			return nil, err
		}
		return out, nil
	})
}

// Segments lists every recorded segment overlapping [from,to], ascending.
// Call it with exactly the playlist's window: the offset math that maps
// wall-clock time to playlist time depends on it.
func (c *Conn) Segments(ctx context.Context, cameraID string, from, to int64) ([]Segment, error) {
	if !ValidID(cameraID) {
		return nil, ErrBadID
	}
	path := "/cameras/" + cameraID + "/segments" + windowQuery(from, to)
	return c.media.segments.get(ctx, path, func(ctx context.Context) ([]Segment, error) {
		var wire []wireSegment
		if _, err := c.client.getScoped(ctx, path, ScopeSegmentsRead, &wire); err != nil {
			return nil, err
		}
		out := make([]Segment, 0, len(wire))
		for _, s := range wire {
			if !ValidID(s.ID) {
				continue
			}
			out = append(out, Segment{ID: s.ID, Start: s.StartTs, End: s.EndTs})
		}
		return out, nil
	})
}

// Playlist is the camera's VOD m3u8 over [from,to], with every segment URI
// pointed at segBase + "<segId>.ts" (HomeHub's own proxy route).
func (c *Conn) Playlist(ctx context.Context, cameraID string, from, to int64, segBase string) (string, error) {
	if !ValidID(cameraID) {
		return "", ErrBadID
	}
	path := "/cameras/" + cameraID + "/hls" + windowQuery(from, to)
	raw, err := c.media.playlists.get(ctx, path, func(ctx context.Context) (string, error) {
		resp, err := c.client.do(ctx, c.client.http, path, ScopeMediaRead, nil)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			return "", err
		}
		return string(body), nil
	})
	if err != nil {
		return "", err
	}
	return RewritePlaylist(raw, segBase)
}

// RewritePlaylist points each segment line of an Aperture playlist at
// segBase. Aperture writes them relative ("seg/<id>.ts"); anything else is
// refused rather than passed to the browser, so a playlist can never send
// it to another host.
func RewritePlaylist(raw, segBase string) (string, error) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		name := trimmed
		if j := strings.LastIndex(name, "/seg/"); j >= 0 {
			name = name[j+len("/seg/"):]
		} else {
			name = strings.TrimPrefix(name, "seg/")
		}
		id := strings.TrimSuffix(name, ".ts")
		if id == name || !ValidID(id) {
			return "", fmt.Errorf("Aperture's playlist has an unexpected entry %q", trimmed)
		}
		lines[i] = segBase + id + ".ts"
	}
	return strings.Join(lines, "\n"), nil
}

// OpenSegment streams one MPEG-TS segment. Range is forwarded; the caller
// copies the body and closes it. Segments are immutable and ~2 MB, so they
// are not held in memory: the browser's private cache keeps them instead.
func (c *Conn) OpenSegment(ctx context.Context, cameraID, segID string, rangeHeader string) (*http.Response, error) {
	if !ValidID(cameraID) || !ValidID(segID) {
		return nil, ErrBadID
	}
	header := http.Header{}
	if rangeHeader != "" {
		header.Set("Range", rangeHeader)
	}
	return c.client.do(ctx, c.client.media, "/cameras/"+cameraID+"/seg/"+segID+".ts", ScopeMediaRead, header)
}

// ---- stills -------------------------------------------------------------------

func (c *Conn) fetchMedia(ctx context.Context, path, scope string) (Media, error) {
	resp, err := c.client.do(ctx, c.client.http, path, scope, nil)
	if err != nil {
		return Media{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return Media{}, err
	}
	ct := resp.Header.Get("Content-Type")
	if !strings.HasPrefix(ct, "image/") {
		ct = "image/jpeg"
	}
	return Media{Body: body, ContentType: ct, LastModified: resp.Header.Get("Last-Modified")}, nil
}

// Snapshot is the camera's current full-resolution still (Aperture keeps it
// at most 20 s old; HomeHub reuses one for 10 s).
func (c *Conn) Snapshot(ctx context.Context, cameraID string) (Media, error) {
	if !ValidID(cameraID) {
		return Media{}, ErrBadID
	}
	path := "/cameras/" + cameraID + "/snapshot.jpg"
	return c.media.snapshots.get(ctx, path, func(ctx context.Context) (Media, error) {
		return c.fetchMedia(ctx, path, ScopeMediaRead)
	})
}

// FrameQuantum is the resolution of recorded frames: requests inside one
// second share one extraction (Aperture quantises the same way).
const FrameQuantum = time.Second

// QuantiseFrame floors t (epoch ms) to the frame quantum.
func QuantiseFrame(t int64) int64 {
	q := FrameQuantum.Milliseconds()
	return t - t%q
}

// Frame is the recorded 320 px still at t (epoch ms, quantised to a
// second). At most two extractions run at once across every browser.
func (c *Conn) Frame(ctx context.Context, cameraID string, t int64) (Media, error) {
	if !ValidID(cameraID) {
		return Media{}, ErrBadID
	}
	t = QuantiseFrame(t)
	path := "/cameras/" + cameraID + "/frame?t=" + strconv.FormatInt(t, 10)
	return c.media.frames.get(ctx, path, func(ctx context.Context) (Media, error) {
		select {
		case c.media.frameSlots <- struct{}{}:
		case <-ctx.Done():
			return Media{}, ctx.Err()
		}
		defer func() { <-c.media.frameSlots }()
		return c.fetchMedia(ctx, path, ScopeMediaRead)
	})
}

// EventCamera is the camera an event belongs to (for the per-camera
// permission check on its thumbnail): from the events already listed, or
// one lookup.
func (c *Conn) EventCamera(ctx context.Context, eventID string) (string, error) {
	if !ValidID(eventID) {
		return "", ErrBadID
	}
	return c.media.eventCams.get(ctx, eventID, func(ctx context.Context) (string, error) {
		var ev wireEvent
		if _, err := c.client.getScoped(ctx, "/events/"+eventID, ScopeEventsRead, &ev); err != nil {
			return "", err
		}
		return ev.CameraID, nil
	})
}

// Thumb is an event's stored thumbnail.
func (c *Conn) Thumb(ctx context.Context, eventID string) (Media, error) {
	if !ValidID(eventID) {
		return Media{}, ErrBadID
	}
	path := "/events/" + eventID + "/thumb.jpg"
	return c.media.thumbs.get(ctx, path, func(ctx context.Context) (Media, error) {
		return c.fetchMedia(ctx, path, ScopeEventsRead)
	})
}

// ---- events -------------------------------------------------------------------

// EventQuery filters /events. Aperture filters only by time window, so
// cameras, types and the caller's camera permissions are applied here.
type EventQuery struct {
	From, To int64
	Cameras  map[string]bool // nil: every camera
	Types    map[string]bool // raw types, categories or labels; nil: all
	Allowed  func(cameraID string) bool
	Limit    int
	Cursor   string
}

// eventPageSize is the fixed upstream page: a stable size keeps HomeHub's
// cursor (upstream cursor + rows consumed) valid across calls.
const eventPageSize = 200

// eventScanPages bounds how many upstream pages one filtered call reads;
// past it the caller gets a cursor and fewer rows.
const eventScanPages = 5

type eventPage struct {
	rows []wireEvent
	next string
}

type eventCursor struct {
	C string `json:"c,omitempty"` // Aperture's cursor for the page
	S int    `json:"s,omitempty"` // rows of that page already consumed
}

func encodeCursor(cur eventCursor) string {
	raw, _ := json.Marshal(cur)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(s string) (eventCursor, error) {
	var cur eventCursor
	if s == "" {
		return cur, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(raw, &cur) != nil || cur.S < 0 || cur.S >= eventPageSize {
		return eventCursor{}, ErrBadCursor
	}
	return cur, nil
}

// ErrBadCursor is a cursor HomeHub did not issue.
var ErrBadCursor = errors.New("invalid cursor")

func (c *Conn) eventPage(ctx context.Context, from, to int64, cursor string) (eventPage, error) {
	q := url.Values{}
	if from > 0 {
		q.Set("from", strconv.FormatInt(from, 10))
	}
	if to > 0 {
		q.Set("to", strconv.FormatInt(to, 10))
	}
	q.Set("limit", strconv.Itoa(eventPageSize))
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	path := "/events?" + q.Encode()
	return c.media.events.get(ctx, path, func(ctx context.Context) (eventPage, error) {
		var rows []wireEvent
		header, err := c.client.getScoped(ctx, path, ScopeEventsRead, &rows)
		if err != nil {
			return eventPage{}, err
		}
		next := ""
		if header != nil {
			next = header.Get("X-Next-Cursor")
		}
		return eventPage{rows: rows, next: next}, nil
	})
}

// Events lists events newest first, filtered, with an opaque cursor for
// the next page ("" at the end). Pass the cursor back with the same window.
func (c *Conn) Events(ctx context.Context, q EventQuery) ([]Event, string, error) {
	cur, err := decodeCursor(q.Cursor)
	if err != nil {
		return nil, "", err
	}
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	out := []Event{}
	for pages := 0; pages < eventScanPages; pages++ {
		page, err := c.eventPage(ctx, q.From, q.To, cur.C)
		if err != nil {
			return nil, "", err
		}
		for i := cur.S; i < len(page.rows); i++ {
			row := page.rows[i]
			if !ValidID(row.ID) || !ValidID(row.CameraID) {
				continue
			}
			c.media.eventCams.mu.Lock()
			c.media.eventCams.store(row.ID, row.CameraID)
			c.media.eventCams.mu.Unlock()
			if q.Cameras != nil && !q.Cameras[row.CameraID] {
				continue
			}
			if q.Allowed != nil && !q.Allowed(row.CameraID) {
				continue
			}
			ev := normaliseEvent(row)
			if !eventMatches(ev, q.Types) {
				continue
			}
			out = append(out, ev)
			if len(out) == limit {
				switch {
				case i+1 < len(page.rows):
					return out, encodeCursor(eventCursor{C: cur.C, S: i + 1}), nil
				case page.next != "":
					return out, encodeCursor(eventCursor{C: page.next}), nil
				default:
					return out, "", nil
				}
			}
		}
		if page.next == "" || len(page.rows) == 0 {
			return out, "", nil
		}
		cur = eventCursor{C: page.next}
	}
	return out, encodeCursor(cur), nil
}

var labelCategory = map[string]string{
	"person": "person",
	"car":    "vehicle", "truck": "vehicle", "bus": "vehicle", "motorcycle": "vehicle",
	"bicycle": "vehicle", "boat": "vehicle", "train": "vehicle", "airplane": "vehicle",
	"bird": "animal", "cat": "animal", "dog": "animal", "horse": "animal", "sheep": "animal",
	"cow": "animal", "elephant": "animal", "bear": "animal", "zebra": "animal", "giraffe": "animal",
	"package": "package",
}

func normaliseEvent(row wireEvent) Event {
	type scored struct {
		label string
		conf  float64
	}
	best := map[string]float64{}
	for _, o := range row.Objects {
		l := strings.ToLower(strings.TrimSpace(o.Label))
		if l == "" {
			continue
		}
		if o.Confidence > best[l] {
			best[l] = o.Confidence
		} else if _, ok := best[l]; !ok {
			best[l] = o.Confidence
		}
	}
	if l := strings.ToLower(strings.TrimSpace(row.TopLabel)); l != "" {
		if _, ok := best[l]; !ok {
			best[l] = 0
		}
	}
	list := make([]scored, 0, len(best))
	for l, conf := range best {
		list = append(list, scored{l, conf})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].conf != list[j].conf {
			return list[i].conf > list[j].conf
		}
		return list[i].label < list[j].label
	})
	labels := make([]string, 0, len(list))
	for _, s := range list {
		labels = append(labels, s.label)
	}

	var confidence *float64
	if len(row.Objects) > 0 && len(list) > 0 {
		v := list[0].conf
		confidence = &v
	}

	category := row.Type
	if row.Type == "package" || best["package"] > 0 || strings.Contains(row.ObjectSummary, "package") {
		category = "package"
	} else {
		for _, want := range []string{"person", "vehicle", "animal"} {
			found := false
			for _, l := range labels {
				if labelCategory[l] == want {
					found = true
					break
				}
			}
			if found {
				category = want
				break
			}
		}
	}

	return Event{
		ID:         row.ID,
		CameraID:   row.CameraID,
		Type:       row.Type,
		Category:   category,
		Labels:     labels,
		Start:      row.StartTs,
		End:        row.EndTsMs,
		Score:      row.Score,
		Confidence: confidence,
		HasThumb:   row.ThumbURL != "",
	}
}

func eventMatches(ev Event, types map[string]bool) bool {
	if types == nil {
		return true
	}
	if types[ev.Type] || types[ev.Category] {
		return true
	}
	for _, l := range ev.Labels {
		if types[l] || types[labelCategory[l]] {
			return true
		}
	}
	return false
}
