// Wall clock ↔ HLS playlist offset, lifted from Aperture (lib/playlist.ts).
// The playlist lists the window's segments back to back and leaves the gaps
// out, so playlist time is the sum of segment durations, not wall time.
// Feed these ONLY the /segments list fetched with exactly the playlist's
// from/to (DESIGN.md 5.7 rule 9); never coverage ranges, which merge gaps.

/** One recorded segment as HomeHub's /segments returns it (epoch ms). */
export interface Seg {
  /** Aperture's segment id; ties a segment to its playlist fragment. */
  id?: string;
  start: number;
  end: number;
}

/** Playlist offset (seconds) for a wall-clock time; a time in a gap maps to
 * the start of the next footage, a time past the end to the end. */
export function wallToOffset(segs: Seg[], wallMs: number): number {
  let acc = 0;
  for (const s of segs) {
    if (wallMs < s.start) return acc;
    if (wallMs < s.end) return acc + (wallMs - s.start) / 1000;
    acc += (s.end - s.start) / 1000;
  }
  return acc;
}

/** Wall-clock time (ms) for a playlist offset (seconds); null without segments. */
export function offsetToWall(segs: Seg[], offsetSec: number): number | null {
  let acc = 0;
  for (const s of segs) {
    const d = (s.end - s.start) / 1000;
    if (offsetSec < acc + d) return s.start + (offsetSec - acc) * 1000;
    acc += d;
  }
  return segs.length ? segs[segs.length - 1].end : null;
}

export const DAY_MS = 86_400_000;

/** Local midnight of the day holding ms (the browser's time zone). */
export function startOfDay(ms: number): number {
  const d = new Date(ms);
  d.setHours(0, 0, 0, 0);
  return d.getTime();
}

/** Zoom levels: the time span of the whole timeline height, 12 h to 5 min. */
export const ZOOMS = [720, 360, 240, 180, 120, 90, 60, 45, 30, 20, 15, 10, 5].map((m) => m * 60_000);
/** Index of 30 minutes, Aperture's default. */
export const ZOOM_DEFAULT = 8;

/** HomeHub's same-origin playlist for one camera and window. */
export function hlsUrl(nvr: string, cameraId: string, from: number, to: number): string {
  return `/api/nvr/${encodeURIComponent(nvr)}/cameras/${encodeURIComponent(cameraId)}/hls?from=${from}&to=${to}`;
}

/**
 * A fragment as hls.js holds it: its playlist url and its place on the media
 * timeline. Once hls.js has parsed a fragment (and its neighbours through it),
 * `start` is the fragment's real presentation time, not the EXTINF sum.
 */
export interface MediaFrag {
  readonly start: number;
  readonly duration: number;
  readonly relurl?: string;
  readonly url: string;
}

/**
 * Aperture stamps a segment with the second its file was opened; the first
 * frame in it was taken about a second earlier (RTSP buffering). Measured on
 * Zimmer PH against a clock in the picture, 2026-11-14: 1 s in four samples
 * of five, 2 s in one.
 */
export const SEGMENT_LEAD_MS = 1000;

const SEG_ID = /seg\/([0-9a-f]+)\.ts/;

/**
 * Maps between wall time and the media timeline through the fragments
 * hls.js actually places, matched to Aperture's segments by id.
 *
 * Why not the segment list alone: Aperture's segments overlap by about 60 ms
 * (each one's EXTINF runs past the next one's start), and hls.js lays the
 * media out by the streams' own timestamps, which leave the overlap out. The
 * sum of durations then drifts from the media timeline by a minute every
 * hour or so, about three minutes by the afternoon (measured 2026-11-14).
 * Within one fragment the error is only Aperture's whole-second start.
 */
export class FragMap {
  private byId = new Map<string, Seg>();
  constructor(
    private frags: MediaFrag[],
    private segs: Seg[],
  ) {
    for (const s of segs) if (s.id) this.byId.set(s.id, s);
  }

  private segOf(f: MediaFrag): Seg | undefined {
    const m = SEG_ID.exec(f.relurl ?? f.url);
    return m ? this.byId.get(m[1]) : undefined;
  }

  /** Wall time (ms) at a media time (s), or null when no fragment holds it. */
  toWall(t: number): number | null {
    const fs = this.frags;
    let lo = 0;
    let hi = fs.length - 1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      const f = fs[mid];
      if (t < f.start) hi = mid - 1;
      else if (t >= f.start + f.duration) lo = mid + 1;
      else {
        const s = this.segOf(f);
        if (!s) return null;
        return Math.min(s.start - SEGMENT_LEAD_MS + (t - f.start) * 1000, s.end);
      }
    }
    return null;
  }

  /** Media time (s) for a wall time (ms): inside a gap, the next footage. */
  toOffset(wallMs: number): number | null {
    const segs = this.segs;
    const w = wallMs + SEGMENT_LEAD_MS;
    let k = segs.findIndex((s) => w < s.end);
    if (k < 0) k = segs.length - 1;
    if (k < 0) return null;
    const seg = segs[k];
    const id = seg.id;
    if (!id) return null;
    const f = this.frags.find((x) => (x.relurl ?? x.url).includes(`seg/${id}.ts`));
    if (!f) return null;
    const into = Math.max(0, w - seg.start) / 1000;
    return f.start + Math.min(into, Math.max(0, f.duration - 0.05));
  }
}
