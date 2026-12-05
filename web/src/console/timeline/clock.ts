// The one clock every panel on the Timeline follows: Protect's useScrubClock
// with selfAdvance (recorded mode runs at 1x by itself, since no single video
// owns time on this page) and onSettle (writes ?t=). Recorded cameras are
// followers and never write to it.
import { useRef } from "react";
import { useScrubClock, type ScrubClock } from "../protect/timeline";

export type { ScrubClock };

export function useTimelineClock(opts: { windowMs: number; initialT?: number; onRest?: (ms: number | null) => void }): ScrubClock {
  const rest = useRef(opts.onRest);
  rest.current = opts.onRest;
  const clock = useScrubClock({
    windowMs: opts.windowMs,
    initialT: opts.initialT,
    selfAdvance: true,
    // Followers seek themselves on drift; nothing to do here.
    onSeekRecorded: () => undefined,
    onSettle: (ms) => rest.current?.(ms === null ? null : Math.round(ms)),
  });
  return {
    ...clock,
    paused: !clock.following && clock.paused,
    setPaused: (p: boolean) => {
      // Pausing live holds this moment: drop to recorded, paused.
      if (p && clock.following) clock.seekToTime(Date.now() - 3000);
      clock.setPaused(p);
    },
  };
}
