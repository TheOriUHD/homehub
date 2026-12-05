package aperturesim

// Recorded playback, detections and stills, mirroring the Aperture hand-off
// §5.2–5.5: coverage, segments, the VOD playlist with relative seg/ URIs,
// MPEG-TS segments with Range, events (newest first by seq, cursor in
// X-Next-Cursor, no camera or type filter), thumbnails, live snapshots and
// recorded frames. Scopes can be withheld and 429s injected so the driver's
// error paths are testable.

import (
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type simEvent struct {
	seq      int64
	id       string
	cameraID string
	typ      string
	start    int64
	end      *int64
	score    float64
	label    string
	conf     float64
	thumb    bool
}

type mediaState struct {
	mu         sync.Mutex
	origin     int64 // epoch ms the fake archive is anchored to
	denied     map[string]bool
	throttle   int
	hits       map[string]int
	frameNow   int
	frameMax   int
	frameDelay time.Duration
	events     []simEvent
}

func newMediaState() mediaState {
	return mediaState{denied: map[string]bool{}, hits: map[string]int{}, frameDelay: 30 * time.Millisecond}
}

// DenyScope makes every route needing scope answer 403 forbidden.scope, as
// Aperture does for a token without it.
func (s *Sim) DenyScope(scope string) {
	s.media.mu.Lock()
	defer s.media.mu.Unlock()
	s.media.denied[scope] = true
}

// ThrottleNext answers the next n authenticated media requests with 429
// and Retry-After: 1.
func (s *Sim) ThrottleNext(n int) {
	s.media.mu.Lock()
	defer s.media.mu.Unlock()
	s.media.throttle = n
}

// Hits counts upstream requests per route kind (coverage, segments, hls,
// seg, events, event, thumb, snapshot, frame).
func (s *Sim) Hits(kind string) int {
	s.media.mu.Lock()
	defer s.media.mu.Unlock()
	return s.media.hits[kind]
}

// MaxConcurrentFrames is the most /frame extractions that ever ran at once.
func (s *Sim) MaxConcurrentFrames() int {
	s.media.mu.Lock()
	defer s.media.mu.Unlock()
	return s.media.frameMax
}

// SetRecordMode sets one camera's recordMode ("never" cameras have no
// footage at all).
func (s *Sim) SetRecordMode(cameraID, mode string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cameras {
		if s.cameras[i].id == cameraID {
			s.cameras[i].recordMode = mode
		}
	}
}

// Origin is the epoch ms the fake archive ends at (fixed on first use).
func (s *Sim) Origin() int64 {
	s.media.mu.Lock()
	defer s.media.mu.Unlock()
	s.ensureEventsLocked()
	return s.media.origin
}

// ArchiveGap is the hole in every recording camera's footage, relative to
// Origin: [Origin-60min, Origin-55min).
const (
	archiveSpan  = 2 * time.Hour
	gapFromAgo   = 60 * time.Minute
	gapToAgo     = 55 * time.Minute
	segmentEvery = 10_000
)

func hexOf(parts ...string) string {
	sum := md5.Sum([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(sum[:])
}

func (s *Sim) ensureEventsLocked() {
	if s.media.origin != 0 {
		return
	}
	now := time.Now().UnixMilli()
	s.media.origin = now - now%segmentEvery
	labels := []struct {
		typ, label string
	}{{"motion", "person"}, {"motion", "car"}, {"motion", "dog"}, {"motion", ""}, {"package", "package"}, {"audio", ""}}
	cams := []string{CamZimmer, CamSchlaf, Cam3DPrinter, CamA1Mini}
	for i := 0; i < 30; i++ {
		start := s.media.origin - int64(i+1)*3*60_000
		end := start + 25_000
		l := labels[i%len(labels)]
		ev := simEvent{
			seq: int64(1000 + 30 - i), id: hexOf("event", strconv.Itoa(i)),
			cameraID: cams[i%len(cams)], typ: l.typ, start: start, end: &end,
			score: 0.3 + float64(i%5)/10, label: l.label, conf: 0.8 + float64(i%3)/20,
			thumb: i%7 != 6,
		}
		if i == 0 {
			ev.end = nil // ongoing
		}
		s.media.events = append(s.media.events, ev)
	}
}

type simSegment struct {
	id         string
	start, end int64
}

func (s *Sim) segmentsFor(cameraID string, from, to int64) []simSegment {
	origin := s.media.origin
	var out []simSegment
	for t := origin - archiveSpan.Milliseconds(); t < origin; t += segmentEvery {
		if t >= origin-gapFromAgo.Milliseconds() && t < origin-gapToAgo.Milliseconds() {
			continue
		}
		end := t + segmentEvery - 21
		if end < from || t > to {
			continue
		}
		out = append(out, simSegment{id: hexOf(cameraID, strconv.FormatInt(t, 10)), start: t, end: end})
	}
	return out
}

func parseWindow(r *http.Request, origin int64) (int64, int64, bool) {
	from, to := origin-24*3_600_000, origin
	q := r.URL.Query()
	if v := q.Get("from"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		from = n
	}
	if v := q.Get("to"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		to = n
	}
	return from, to, true
}

var fakeJPEG = []byte{0xff, 0xd8, 0xff, 0xe0, 'S', 'I', 'M', 0xff, 0xd9}

// serveMedia answers the playback routes; false means "not mine".
func (s *Sim) serveMedia(w http.ResponseWriter, r *http.Request, path string) bool {
	kind, scope, cameraID, rest := classify(path)
	if kind == "" {
		return false
	}

	s.mu.Lock()
	var cam *camera
	if cameraID != "" {
		if c := s.byID(cameraID); c != nil {
			copied := *c
			cam = &copied
		}
	}
	s.mu.Unlock()

	s.media.mu.Lock()
	s.ensureEventsLocked()
	s.media.hits[kind]++
	if s.media.throttle > 0 {
		s.media.throttle--
		s.media.mu.Unlock()
		w.Header().Set("Retry-After", "1")
		s.fail(w, http.StatusTooManyRequests, "rate_limited", "rate limit exceeded")
		return true
	}
	if s.media.denied[scope] {
		s.media.mu.Unlock()
		s.fail(w, http.StatusForbidden, "forbidden.scope", "token lacks scope "+scope)
		return true
	}
	origin := s.media.origin
	events := append([]simEvent(nil), s.media.events...)
	s.media.mu.Unlock()

	if cameraID != "" && cam == nil {
		s.fail(w, http.StatusNotFound, "not_found", "camera not found")
		return true
	}
	from, to, ok := parseWindow(r, origin)
	if !ok {
		s.fail(w, http.StatusBadRequest, "validation", "bad from/to")
		return true
	}
	recording := cam != nil && cam.mode() != "never"

	switch kind {
	case "coverage":
		out := []map[string]int64{}
		if recording {
			for _, seg := range s.segmentsFor(cam.id, from, to) {
				if n := len(out); n > 0 && seg.start-out[n-1]["end"] <= 2000 {
					out[n-1]["end"] = seg.end
					continue
				}
				out = append(out, map[string]int64{"start": seg.start, "end": seg.end})
			}
		}
		s.reply(w, http.StatusOK, out)

	case "segments":
		out := []map[string]any{}
		if recording {
			for _, seg := range s.segmentsFor(cam.id, from, to) {
				out = append(out, map[string]any{"id": seg.id, "startTs": seg.start, "endTs": seg.end, "durationMs": seg.end - seg.start, "hasMotion": false})
			}
		}
		s.reply(w, http.StatusOK, out)

	case "hls":
		var b bytes.Buffer
		b.WriteString("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-TARGETDURATION:11\n#EXT-X-MEDIA-SEQUENCE:0\n")
		var segs []simSegment
		if recording {
			segs = s.segmentsFor(cam.id, from, to)
		}
		for i, seg := range segs {
			if i > 0 && seg.start-segs[i-1].end > 2500 {
				b.WriteString("#EXT-X-DISCONTINUITY\n")
			}
			if i == 0 || seg.start-segs[i-1].end > 2500 {
				fmt.Fprintf(&b, "#EXT-X-PROGRAM-DATE-TIME:%s\n", time.UnixMilli(seg.start).UTC().Format("2006-01-02T15:04:05.000Z"))
			}
			fmt.Fprintf(&b, "#EXTINF:%.3f,\nseg/%s.ts\n", float64(seg.end-seg.start)/1000, seg.id)
		}
		b.WriteString("#EXT-X-ENDLIST\n")
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(b.Bytes())

	case "seg":
		segID := strings.TrimSuffix(rest, ".ts")
		found := false
		if recording {
			for _, seg := range s.segmentsFor(cam.id, 0, origin) {
				if seg.id == segID {
					found = true
					break
				}
			}
		}
		if !found {
			s.fail(w, http.StatusNotFound, "not_found", "segment not found")
			return true
		}
		w.Header().Set("Content-Type", "video/mp2t")
		body := bytes.Repeat([]byte("TS"+segID), 64)
		http.ServeContent(w, r, "", time.UnixMilli(origin), bytes.NewReader(body))

	case "snapshot":
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(fakeJPEG)

	case "frame":
		if !recording {
			s.fail(w, http.StatusNotFound, "not_found", "no footage at that time")
			return true
		}
		if _, err := strconv.ParseInt(r.URL.Query().Get("t"), 10, 64); err != nil {
			s.fail(w, http.StatusBadRequest, "validation", "bad t")
			return true
		}
		s.media.mu.Lock()
		s.media.frameNow++
		if s.media.frameNow > s.media.frameMax {
			s.media.frameMax = s.media.frameNow
		}
		delay := s.media.frameDelay
		s.media.mu.Unlock()
		time.Sleep(delay)
		s.media.mu.Lock()
		s.media.frameNow--
		s.media.mu.Unlock()
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "public, max-age=1800")
		_, _ = w.Write(fakeJPEG)

	case "events":
		s.serveEvents(w, r, events, from, to)

	case "event", "thumb":
		var ev *simEvent
		for i := range events {
			if events[i].id == rest {
				ev = &events[i]
			}
		}
		if ev == nil || (kind == "thumb" && !ev.thumb) {
			s.fail(w, http.StatusNotFound, "not_found", "event not found")
			return true
		}
		if kind == "thumb" {
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Cache-Control", "public, max-age=86400")
			_, _ = w.Write(fakeJPEG)
			return true
		}
		s.reply(w, http.StatusOK, eventJSON(*ev))
	}
	return true
}

// classify maps a path to its route kind, scope, camera id and the trailing
// id (segment or event).
func classify(path string) (kind, scope, cameraID, rest string) {
	if path == "/events" {
		return "events", "events:read", "", ""
	}
	if strings.HasPrefix(path, "/events/") {
		tail := strings.TrimPrefix(path, "/events/")
		if id, ok := strings.CutSuffix(tail, "/thumb.jpg"); ok {
			return "thumb", "events:read", "", id
		}
		if !strings.Contains(tail, "/") {
			return "event", "events:read", "", tail
		}
		return "", "", "", ""
	}
	if !strings.HasPrefix(path, "/cameras/") {
		return "", "", "", ""
	}
	parts := strings.SplitN(strings.TrimPrefix(path, "/cameras/"), "/", 3)
	if len(parts) < 2 {
		return "", "", "", ""
	}
	cameraID = parts[0]
	switch {
	case parts[1] == "coverage" && len(parts) == 2:
		return "coverage", "coverage:read", cameraID, ""
	case parts[1] == "segments" && len(parts) == 2:
		return "segments", "segments:read", cameraID, ""
	case parts[1] == "hls" && len(parts) == 2:
		return "hls", "media:read", cameraID, ""
	case parts[1] == "seg" && len(parts) == 3:
		return "seg", "media:read", cameraID, parts[2]
	case parts[1] == "snapshot.jpg" && len(parts) == 2:
		return "snapshot", "media:read", cameraID, ""
	case parts[1] == "frame" && len(parts) == 2:
		return "frame", "media:read", cameraID, ""
	}
	return "", "", "", ""
}

func eventJSON(ev simEvent) map[string]any {
	out := map[string]any{
		"id": ev.id, "seq": ev.seq, "cameraId": ev.cameraID, "type": ev.typ,
		"startTs": ev.start, "endTsMs": ev.end, "ongoing": ev.end == nil,
		"score": ev.score, "reviewed": false, "saved": false,
	}
	if ev.end != nil {
		out["endTs"] = *ev.end
	} else {
		out["endTs"] = time.Now().UnixMilli()
	}
	if ev.thumb {
		out["thumbUrl"] = "/api/v1/events/" + ev.id + "/thumb.jpg"
	}
	if ev.label != "" {
		out["topLabel"] = ev.label
		out["objectSummary"] = ev.label
		out["objects"] = []map[string]any{{"id": ev.seq, "label": ev.label, "confidence": ev.conf, "x": 0.4, "y": 0.1, "w": 0.1, "h": 0.5}}
	}
	return out
}

func (s *Sim) serveEvents(w http.ResponseWriter, r *http.Request, events []simEvent, from, to int64) {
	q := r.URL.Query()
	limit := 200
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			s.fail(w, http.StatusBadRequest, "validation", "bad limit")
			return
		}
		limit = min(n, 1000)
	}
	below := int64(1 << 62)
	if c := q.Get("cursor"); c != "" {
		raw, err := base64.RawURLEncoding.DecodeString(c)
		n, perr := strconv.ParseInt(string(raw), 10, 64)
		if err != nil || perr != nil {
			s.fail(w, http.StatusBadRequest, "validation", "invalid cursor")
			return
		}
		below = n
	}
	sort.Slice(events, func(i, j int) bool { return events[i].seq > events[j].seq })
	out := []map[string]any{}
	var last int64
	for _, ev := range events {
		if ev.seq >= below || ev.start < from || ev.start > to {
			continue
		}
		out = append(out, eventJSON(ev))
		last = ev.seq
		if len(out) == limit {
			break
		}
	}
	if len(out) == limit {
		w.Header().Set("X-Next-Cursor", base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(last, 10))))
	}
	s.reply(w, http.StatusOK, out)
}
