// The playback clock from Aperture's Playback screen (DESIGN.md 4.3, 4.4 and
// the hook in 4.7): one number, selectedMs, plus the small state machine
// around it. `following` is the player mode (live vs recorded); scrubbing
// never flips it, only a settle or an explicit seek does (rule 1). A wheel
// gesture settles after 160 ms of quiet (rule 9); settling near the live
// edge springs back to live with a critically damped spring.
import { useEffect, useRef, useState } from "react";

const MONTH_MS = 30 * 24 * 60 * 60 * 1000;
const clamp = (x: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, x));

export interface ScrubClockOptions {
  windowMs: number;
  /** A ?t= deep link; seeds the state synchronously (rule 4). */
  initialT?: number;
  /** The player is already recorded: seek it to this wall time. */
  onSeekRecorded: (wallMs: number) => void;
  /** Going live, e.g. to reset the playback rate. */
  onGoLive?: () => void;
  /** False for a camera with nothing recorded: every seek stays live. */
  canRecord?: boolean;
  /** Advance at 1x in recorded mode while no player reports a position
   * (e.g. a page of charts with no video on it). */
  selfAdvance?: boolean;
  /** The clock came to rest: a wall time in recorded mode, null on live. */
  onSettle?: (ms: number | null) => void;
}

export interface ScrubClock {
  nowMs: number;
  selectedMs: number;
  selectedRef: React.MutableRefObject<number>;
  /** Live-following (the live player is mounted). */
  following: boolean;
  paused: boolean;
  setPaused: (p: boolean) => void;
  /** True while a gesture or the spring owns selectedMs. */
  scrubbing: React.MutableRefObject<boolean>;
  /** The playhead is at the live edge. */
  atLiveEdge: boolean;
  scrubToTime: (ms: number) => void;
  endScrub: () => void;
  seekToTime: (ms: number) => void;
  goLive: () => void;
  /** Feed from the recorded player's timeupdate (ignored while scrubbing, rule 7). */
  reportPlayback: (wallMs: number) => void;
}

export function useScrubClock(opts: ScrubClockOptions): ScrubClock {
  const { windowMs } = opts;
  const canRecord = opts.canRecord ?? true;
  const hasDeepLink = (opts.initialT ?? 0) > 0 && canRecord;
  const [nowMs, setNowMs] = useState(() => Date.now());
  const [following, setFollowing] = useState(!hasDeepLink);
  const [selectedMs, setSelected] = useState(() => (hasDeepLink ? opts.initialT! : Date.now()));
  const [paused, setPaused] = useState(false);

  const selectedRef = useRef(selectedMs);
  selectedRef.current = selectedMs;
  const nowRef = useRef(nowMs);
  nowRef.current = nowMs;
  const followingRef = useRef(following);
  followingRef.current = following;
  const scrubbing = useRef(false);
  const snapAnim = useRef(0);
  const allowSnap = useRef(true);
  const seekTimer = useRef<number | undefined>(undefined);
  const cb = useRef(opts);
  cb.current = opts;
  const canRecordRef = useRef(canRecord);
  canRecordRef.current = canRecord;
  const put = (ms: number) => {
    setSelected(ms);
    selectedRef.current = ms;
  };

  useEffect(() => {
    const i = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(i);
  }, []);
  // Pin to live while following.
  useEffect(() => {
    if (following && !scrubbing.current) put(nowMs);
  }, [following, nowMs]);
  // Self-advance: 4 Hz, only when nothing has reported for a second.
  const lastReport = useRef(0);
  const pausedRef = useRef(paused);
  pausedRef.current = paused;
  useEffect(() => {
    if (!opts.selfAdvance || following) return;
    let prev = performance.now();
    const i = window.setInterval(() => {
      const t = performance.now();
      const dt = t - prev;
      prev = t;
      if (pausedRef.current || scrubbing.current || Date.now() - lastReport.current < 1000) return;
      const next = selectedRef.current + dt;
      if (next >= Date.now() - 1000) {
        animateToLive();
        return;
      }
      put(next);
    }, 250);
    return () => window.clearInterval(i);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [opts.selfAdvance, following]);
  useEffect(
    () => () => {
      cancelAnimationFrame(snapAnim.current);
      window.clearTimeout(seekTimer.current);
    },
    [],
  );

  function animateToLive() {
    cancelAnimationFrame(snapAnim.current);
    scrubbing.current = true;
    let disp = selectedRef.current - Date.now();
    let vel = 0;
    const omega = 20;
    const k = omega * omega;
    const c = 2 * omega;
    const fixed = 1 / 240;
    let prev = performance.now();
    let acc = 0;
    const step = (ts: number) => {
      let frame = (ts - prev) / 1000;
      prev = ts;
      if (frame > 0.05) frame = 0.05;
      acc += frame;
      while (acc >= fixed) {
        const a = -k * disp - c * vel;
        vel += a * fixed;
        disp += vel * fixed;
        acc -= fixed;
      }
      put(Date.now() + disp);
      if (Math.abs(disp) < 25 && Math.abs(vel) < 800) {
        const now = Date.now();
        put(now);
        scrubbing.current = false;
        setNowMs(now);
        setFollowing(true);
        setPaused(false);
        cb.current.onSettle?.(null);
        return;
      }
      snapAnim.current = requestAnimationFrame(step);
    };
    snapAnim.current = requestAnimationFrame(step);
  }

  function settleNow() {
    window.clearTimeout(seekTimer.current);
    const snapMs = clamp(windowMs * 0.05, 5000, 90_000);
    if (!canRecordRef.current || (allowSnap.current && selectedRef.current >= nowRef.current - snapMs)) {
      animateToLive();
      return;
    }
    scrubbing.current = false;
    if (followingRef.current) setFollowing(false);
    else cb.current.onSeekRecorded(selectedRef.current);
    cb.current.onSettle?.(selectedRef.current);
  }

  function applyScrub(ms: number, snap: boolean) {
    cancelAnimationFrame(snapAnim.current);
    allowSnap.current = snap;
    const now = nowRef.current;
    const a = windowMs * 0.17;
    const c = ms > now ? now + a * Math.log1p((ms - now) / a) : Math.max(ms, now - MONTH_MS);
    scrubbing.current = true;
    put(c);
    window.clearTimeout(seekTimer.current);
    seekTimer.current = window.setTimeout(settleNow, 160);
  }

  function goLive() {
    cb.current.onGoLive?.();
    if (!followingRef.current || selectedRef.current < nowRef.current - 1000) animateToLive();
  }

  function seekToTime(ms: number) {
    if (!canRecordRef.current || ms >= nowRef.current - 1500) {
      goLive();
      return;
    }
    cancelAnimationFrame(snapAnim.current);
    window.clearTimeout(seekTimer.current);
    scrubbing.current = false;
    allowSnap.current = false;
    const c = Math.max(ms, nowRef.current - MONTH_MS);
    const was = followingRef.current;
    setFollowing(false);
    put(c);
    if (!was) cb.current.onSeekRecorded(c);
    cb.current.onSettle?.(c);
  }

  return {
    nowMs,
    selectedMs,
    selectedRef,
    following,
    paused,
    setPaused,
    scrubbing,
    atLiveEdge: selectedMs >= nowMs - 1000,
    scrubToTime: (ms: number) => applyScrub(ms, true),
    endScrub: settleNow,
    seekToTime,
    goLive,
    reportPlayback: (wallMs: number) => {
      lastReport.current = Date.now();
      if (!scrubbing.current) put(wallMs);
    },
  };
}
