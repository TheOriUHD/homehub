// Still frames of recorded footage under the playhead, for while a scrub is
// moving or the video has not caught up (UniFi Protect's "timeline scrubbing
// previews"). One request in flight at a time, always for the newest moment
// the clock has reached, so a fast scrub costs only what the NVR can serve and
// never queues stale frames. The previous frame stays up until the next loads.
import { useEffect, useRef, useState } from "react";

/** Frames are fetched on a grid: a second when zoomed in, coarser when out. */
export function frameStep(windowMs: number): number {
  return Math.max(1000, Math.round(windowMs / 400 / 1000) * 1000);
}

export function ScrubFrames({
  base,
  ms,
  step,
  active,
}: {
  /** e.g. /api/nvr/<id>/cameras/<cam> */
  base: string;
  ms: number;
  step: number;
  active: boolean;
}) {
  const at = Math.floor(ms / step) * step;
  const [shown, setShown] = useState<{ url: string; ms: number } | null>(null);
  const want = useRef(at);
  want.current = at;
  const busy = useRef(false);
  const activeRef = useRef(active);
  activeRef.current = active;
  const alive = useRef(true);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  useEffect(() => () => {
    if (shown) URL.revokeObjectURL(shown.url);
  }, [shown]);

  useEffect(() => {
    if (!active || busy.current || shown?.ms === at) return;
    const load = async (t: number) => {
      busy.current = true;
      try {
        const r = await fetch(`${base}/frame.jpg?t=${t}`, { credentials: "same-origin" });
        if (r.ok) {
          const url = URL.createObjectURL(await r.blob());
          if (alive.current) setShown({ url, ms: t });
          else URL.revokeObjectURL(url);
        }
      } catch {
        /* a missing frame leaves the last one up */
      } finally {
        busy.current = false;
      }
      if (alive.current && activeRef.current && want.current !== t) void load(want.current);
    };
    void load(at);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [at, active, base]);

  if (!active || !shown) return null;
  return <img src={shown.url} alt="" draggable={false} className="pointer-events-none absolute inset-0 z-10 size-full bg-black object-contain" />;
}
