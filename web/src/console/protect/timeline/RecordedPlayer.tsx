// The recorded player: hls.js against HomeHub's same-origin playlist proxy,
// driven by a ScrubClock. Lifted from Aperture's Playback screen (PB:352-533
// and renderPlayer, DESIGN.md 4.4): the start position goes in as hls.js
// startPosition (rule 5), a loadedmetadata correction and a seek-intent
// watchdog confirm seeks, and the gap tolerances stay as tuned (rule 13).
//
// The parent passes the /segments list fetched with EXACTLY this player's
// from/to; the playlist URL is built from the same pair (rule 9 of 5.7).
import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from "react";
import type HlsType from "hls.js";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";
import { FragMap, hlsUrl, offsetToWall, wallToOffset, type Seg } from "./playlist";
import type { ScrubClock } from "./useScrubClock";

export interface RecordedPlayerHandle {
  /** Seek the mounted player to a wall-clock time (ms). */
  applySeek: (wallMs: number) => void;
  togglePlay: () => void;
  video: () => HTMLVideoElement | null;
  /** Wall time (ms) of the frame on screen, or null before media loads. */
  currentWall: () => number | null;
}

export interface RecordedPlayerProps {
  nvr: string;
  cameraId: string;
  /** The playlist window, identical to the one segments was fetched with. */
  from: number;
  to: number;
  segments: Seg[];
  clock: ScrubClock;
  muted?: boolean;
  playbackRate?: number;
  fit?: "contain" | "cover";
  className?: string;
  /** One of several players on one clock: never write to the clock; seek
   * itself when it drifts more than 2 s from it, and follow its pause. */
  follow?: boolean;
}

export const RecordedPlayer = forwardRef<RecordedPlayerHandle, RecordedPlayerProps>(function RecordedPlayer(
  { nvr, cameraId, from, to, segments, clock, muted = true, playbackRate = 1, fit = "contain", className, follow = false },
  ref,
) {
  const { t } = useTranslation();
  const videoRef = useRef<HTMLVideoElement>(null);
  const hlsRef = useRef<HlsType | null>(null);
  const segmentsRef = useRef(segments);
  segmentsRef.current = segments;
  const clockRef = useRef(clock);
  clockRef.current = clock;
  const seekIntent = useRef<number | null>(null);
  const seekFixes = useRef(0);
  // The media pipeline died on footage the browser cannot decode; the next
  // seek rebuilds the player at the new position.
  const dead = useRef(false);
  const deadAt = useRef<number | null>(null);
  const lastFollowSeek = useRef(0);
  const revive = () => {
    if (!dead.current) return false;
    dead.current = false;
    setError(null);
    setNonce((n) => n + 1);
    return true;
  };
  const [nonce, setNonce] = useState(0);
  const [error, setError] = useState<string | null>(null);
  const hasSegments = segments.length > 0;

  // Wall <-> media time through the fragments hls.js placed (see FragMap);
  // the segment-sum math is only the first guess before media is parsed.
  const mapCache = useRef<{ frags: unknown; segs: Seg[]; map: FragMap } | null>(null);
  const fragMap = (): FragMap | null => {
    const hls = hlsRef.current;
    if (!hls) return null;
    const lvl = hls.levels?.[hls.currentLevel >= 0 ? hls.currentLevel : 0];
    const frags = lvl?.details?.fragments;
    if (!frags?.length) return null;
    const c = mapCache.current;
    if (c && c.frags === frags && c.segs === segmentsRef.current) return c.map;
    const map = new FragMap(frags, segmentsRef.current);
    mapCache.current = { frags, segs: segmentsRef.current, map };
    return map;
  };
  const toOffset = (wallMs: number): number => fragMap()?.toOffset(wallMs) ?? wallToOffset(segmentsRef.current, wallMs);
  const toWall = (t: number): number | null => {
    const m = fragMap();
    return (m ? m.toWall(t) : null) ?? offsetToWall(segmentsRef.current, t);
  };
  const mapRef = useRef({ toOffset, toWall });
  mapRef.current = { toOffset, toWall };

  // Build hls.js per camera, window and rebuild nonce; a same-window seek
  // does not rebuild.
  useEffect(() => {
    const video = videoRef.current;
    if (!video || !hasSegments) return;
    const url = hlsUrl(nvr, cameraId, from, to);
    let cancelled = false;
    let cleanup = () => {};
    void import("hls.js").then(({ default: Hls }) => {
      if (cancelled) return;
      if (!Hls.isSupported()) {
        if (video.canPlayType("application/vnd.apple.mpegurl")) {
          video.src = url;
          const start = () => {
            video.currentTime = wallToOffset(segmentsRef.current, clockRef.current.selectedRef.current);
          };
          video.addEventListener("loadedmetadata", start, { once: true });
          cleanup = () => video.removeEventListener("loadedmetadata", start);
        } else {
          setError(t("console.protect.player.noHls"));
        }
        return;
      }
      const hls = new Hls({
        // Aperture's segments run to 16 MB (7680x2160 footage), so a seek
        // fetches only what it plays soon, and old buffer is let go.
        maxBufferLength: 12,
        maxMaxBufferLength: 30,
        backBufferLength: 30,
        enableWorker: true,
        startPosition: wallToOffset(segmentsRef.current, clockRef.current.selectedRef.current),
        maxBufferHole: 0.5,
        nudgeOffset: 0.2,
        nudgeMaxRetry: 10,
        maxFragLookUpTolerance: 0.5,
        highBufferWatchdogPeriod: 1,
      });
      hlsRef.current = hls;
      setError(null);
      let netRetries = 0;
      let mediaRetries = 0;
      hls.on(Hls.Events.ERROR, (_evt, data) => {
        if (!data.fatal) return;
        if (data.type === Hls.ErrorTypes.NETWORK_ERROR && netRetries < 3) {
          netRetries++;
          hls.startLoad();
          return;
        }
        // Footage the browser refuses outright (Zimmer PH records 7680x2160
        // at H.264 level 15.0 in daytime): retrying cannot help. Say so,
        // and rebuild on the next seek elsewhere, so the rest still plays.
        if (data.details === Hls.ErrorDetails.BUFFER_ADD_CODEC_ERROR || data.details === Hls.ErrorDetails.MANIFEST_INCOMPATIBLE_CODECS_ERROR) {
          dead.current = true;
          deadAt.current = clockRef.current.selectedRef.current;
          const codec = (data as { mimeType?: string }).mimeType ?? data.details;
          setError(t("console.protect.player.unplayable", { codec }));
          return;
        }
        if (data.type === Hls.ErrorTypes.MEDIA_ERROR && mediaRetries < 2) {
          mediaRetries++;
          hls.recoverMediaError();
          return;
        }
        const status = (data.response as { code?: number } | undefined)?.code;
        setError(
          status === 403
            ? t("console.protect.player.forbidden")
            : t("console.protect.player.failed", { detail: `${data.type}/${data.details}` }),
        );
      });
      hls.on(Hls.Events.MANIFEST_PARSED, () => {
        void video.play().catch(() => undefined);
      });
      hls.on(Hls.Events.FRAG_BUFFERED, () => {
        netRetries = 0;
        mediaRetries = 0;
      });
      // A seek lands by the first guess; once the fragment there is parsed
      // the real timestamps are known, so check the frame on screen against
      // the intent and correct (a few rounds at most).
      hls.on(Hls.Events.FRAG_PARSED, () => {
        const intent = seekIntent.current;
        if (intent === null || seekFixes.current >= 4) return;
        const wall = mapRef.current.toWall(video.currentTime);
        if (wall === null || Math.abs(wall - intent) <= 1500) return;
        seekFixes.current++;
        const want = mapRef.current.toOffset(intent);
        if (Number.isFinite(want)) video.currentTime = want;
      });
      const settlePosition = () => {
        const want = mapRef.current.toOffset(clockRef.current.selectedRef.current);
        if (Number.isFinite(want) && Math.abs(video.currentTime - want) > 1) video.currentTime = want;
      };
      video.addEventListener("loadedmetadata", settlePosition);
      // The start is a first guess too; confirm it like any seek.
      seekIntent.current = clockRef.current.selectedRef.current;
      seekFixes.current = 0;
      hls.loadSource(url);
      hls.attachMedia(video);
      cleanup = () => {
        video.removeEventListener("loadedmetadata", settlePosition);
        hls.destroy();
        hlsRef.current = null;
      };
    });
    return () => {
      cancelled = true;
      cleanup();
    };
  }, [nvr, cameraId, from, to, hasSegments, nonce, t]);

  // The rate resets when the media reloads (defect D5), so re-apply it on
  // every rebuild as well as on change.
  useEffect(() => {
    if (videoRef.current) videoRef.current.playbackRate = playbackRate;
  }, [playbackRate, nonce, from, cameraId]);

  // Watchdog: confirm seek intents, then escalate a stall.
  useEffect(() => {
    let lastTime = -1;
    let stalled = 0;
    const id = window.setInterval(() => {
      const v = videoRef.current;
      if (!v || v.paused || clockRef.current.scrubbing.current) {
        stalled = 0;
        return;
      }
      const intent = seekIntent.current;
      if (intent !== null) {
        const want = mapRef.current.toOffset(intent);
        if (Number.isFinite(want) && Math.abs(v.currentTime - want) > 2 && v.readyState > 0) {
          v.currentTime = want;
          void v.play().catch(() => undefined);
          return;
        }
        if (v.readyState > 0) seekIntent.current = null;
      }
      if (v.currentTime === lastTime) {
        stalled++;
        if (stalled === 2) {
          v.currentTime = v.currentTime + 0.25;
          void v.play().catch(() => undefined);
        } else if (stalled === 4) {
          hlsRef.current?.startLoad();
        } else if (stalled >= 6) {
          stalled = 0;
          setNonce((n) => n + 1);
        }
      } else {
        stalled = 0;
        setError((e) => (e === null ? e : null));
      }
      lastTime = v.currentTime;
    }, 2500);
    return () => window.clearInterval(id);
  }, [cameraId, nonce]);

  // A tab that comes back from the background may hold a dead player.
  useEffect(() => {
    const onVisible = () => {
      if (document.hidden) return;
      const v = videoRef.current;
      if (!v || v.paused) return;
      void v.play().catch(() => undefined);
      window.setTimeout(() => {
        const el = videoRef.current;
        if (el && !el.paused && el.readyState < 3) setNonce((n) => n + 1);
      }, 700);
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, []);

  // A follower seeks itself when the shared clock drifts away from it.
  useEffect(() => {
    if (!follow) return;
    const v = videoRef.current;
    if (!v || clock.scrubbing.current) return;
    if (dead.current) {
      const at = deadAt.current;
      if (at === null || Math.abs(clock.selectedMs - at) > 30_000) revive();
      return;
    }
    if (v.readyState === 0) return;
    if (clock.paused !== v.paused) {
      if (clock.paused) v.pause();
      else void v.play().catch(() => undefined);
    }
    // A seek still loading is left alone: re-seeking it every tick of the
    // clock restarted it before any footage arrived, so it never landed.
    if (v.seeking) return;
    // Small drift is left alone (a seek costs a stall, which makes more
    // drift); a big one, or a jump of the clock, is corrected at most every 3 s.
    const wall = mapRef.current.toWall(v.currentTime);
    if (wall !== null && Math.abs(wall - clock.selectedMs) > 3000 && performance.now() - lastFollowSeek.current > 3000) {
      lastFollowSeek.current = performance.now();
      const want = mapRef.current.toOffset(clock.selectedMs);
      if (Number.isFinite(want) && Math.abs(want - v.currentTime) > 0.5) v.currentTime = want;
    }
  }, [follow, clock.selectedMs, clock.paused, clock.scrubbing]);

  useImperativeHandle(ref, () => ({
    applySeek(wallMs: number) {
      const v = videoRef.current;
      if (!v) return;
      seekIntent.current = wallMs;
      seekFixes.current = 0;
      if (revive()) return;
      const want = mapRef.current.toOffset(wallMs);
      if (!Number.isFinite(want)) return;
      v.currentTime = want;
      void v.play().catch(() => undefined);
    },
    togglePlay() {
      const v = videoRef.current;
      if (!v) return;
      if (v.paused) void v.play().catch(() => undefined);
      else v.pause();
    },
    video: () => videoRef.current,
    currentWall: () => {
      const v = videoRef.current;
      return v && v.readyState > 0 ? mapRef.current.toWall(v.currentTime) : null;
    },
  }));

  return (
    <>
      <video
        ref={videoRef}
        playsInline
        muted={muted}
        className={cn("absolute inset-0 h-full w-full bg-black", fit === "contain" ? "object-contain" : "object-cover", className)}
        onTimeUpdate={(e) => {
          if (follow || clockRef.current.scrubbing.current) return;
          // Not filtered against the loaded window (rule 6).
          const wall = mapRef.current.toWall(e.currentTarget.currentTime);
          if (wall !== null) clockRef.current.reportPlayback(wall);
        }}
        onError={(e) => {
          const err = e.currentTarget.error;
          if (err) setError(t("console.protect.player.failed", { detail: `video ${err.code}` }));
        }}
        onPlay={() => !follow && clockRef.current.setPaused(false)}
        onPause={() => !follow && clockRef.current.setPaused(true)}
      />
      {error && (
        <div className="text-danger pointer-events-none absolute inset-x-0 bottom-0 z-30 bg-black/70 px-3 py-2 text-center text-xs">{error}</div>
      )}
    </>
  );
});
