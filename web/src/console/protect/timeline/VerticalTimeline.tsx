// Aperture's vertical scrubber (components/VerticalTimeline.tsx), lifted for
// the console. The playhead is fixed near the top and the strip moves behind
// it; newer times are at the top. It is a pure view of one number,
// selectedMs: it only emits absolute target times (onScrubTo / onSeekAbs) and
// the parent (useScrubClock) decides everything else. DESIGN.md 4.1 to 4.3.
//
// Changes from Aperture: strings come from i18n; major ticks align to LOCAL
// time, not the UTC epoch (defect D2); the wheel handler reads its callback
// from a ref so it is not rebound on every render (D9).
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { fmtTime, fmtTimeSec } from "./format";

export interface TR {
  start: number;
  end: number;
}

export interface TLEvent {
  id: string;
  start: number;
  end: number;
  thumbUrl?: string | null;
}

const MIN = 60_000;
const NICE = [1, 2, 5, 10, 15, 30, 60, 120, 180, 360, 720].map((m) => m * MIN);

// Smallest "nice" interval that keeps labels at least minPx apart.
function pickInterval(windowMs: number, heightPx: number, minPx: number): number {
  if (heightPx <= 0) return 5 * MIN;
  for (const n of NICE) {
    if ((n / windowMs) * heightPx >= minPx) return n;
  }
  return NICE[NICE.length - 1];
}

// Local-time alignment: a 2 h tick lands on 00:00, 02:00 in the viewer's zone.
const tzShift = (t: number) => new Date(t).getTimezoneOffset() * MIN;
const alignUp = (t: number, step: number) => {
  const shift = tzShift(t);
  return Math.ceil((t - shift) / step) * step + shift;
};

export function VerticalTimeline({
  selectedMs,
  windowMs,
  nowMs,
  segments,
  events,
  live,
  following = false,
  playheadFrac = 0.2,
  onScrubTo,
  onScrubEnd,
  onSeekAbs,
  onEventClick,
  overlay,
}: {
  selectedMs: number;
  /** Time span of the whole height, ms. */
  windowMs: number;
  nowMs: number;
  /** Recorded ranges (pass /coverage ranges here, never raw segments). */
  segments: TR[];
  events: TLEvent[];
  /** The playhead is at the live edge (selectedMs >= nowMs - 1000). */
  live: boolean;
  /** Genuinely live-following; gates the smooth glide. */
  following?: boolean;
  playheadFrac?: number;
  onScrubTo: (ms: number) => void;
  onScrubEnd?: () => void;
  onSeekAbs: (ms: number) => void;
  onEventClick: (startMs: number) => void;
  /** Extra marks drawn inside the scrolling strip (they glide with live).
   * pct maps a time to its top offset in % of the height. */
  overlay?: (pct: (t: number) => number) => React.ReactNode;
}) {
  const { t } = useTranslation();
  const ref = useRef<HTMLDivElement>(null);
  const selRef = useRef(selectedMs);
  selRef.current = selectedMs;
  const nowRef = useRef(nowMs);
  nowRef.current = nowMs;
  const liveRef = useRef(live);
  liveRef.current = live;
  const scrubRef = useRef(onScrubTo);
  scrubRef.current = onScrubTo;
  const drag = useRef<{ anchorY: number; anchorSel: number; moved: boolean } | null>(null);
  const [height, setHeight] = useState(0);
  const scrollRef = useRef<HTMLDivElement>(null);
  const liveBaseRef = useRef({ ms: selectedMs, at: 0 });

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setHeight(el.clientHeight));
    ro.observe(el);
    setHeight(el.clientHeight);
    return () => ro.disconnect();
  }, []);

  const topTime = selectedMs + playheadFrac * windowMs;
  const bottomTime = topTime - windowMs;
  const pct = (ms: number) => ((topTime - ms) / windowMs) * 100;
  const topTick = Math.min(topTime, nowMs);
  const atLive = live || selectedMs >= nowMs;
  const visible = (r: TR) => r.end > bottomTime && r.start < topTime;
  const railX = 80;
  const TICK_END = railX - 9;
  const RAIL_W = 8;

  // Native, non-passive wheel so scrubbing never scrolls the page (rule 8).
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const lines = e.deltaMode === 1 ? 40 : e.deltaMode === 2 ? el.clientHeight : 1;
      const raw = selRef.current - ((e.deltaY * lines) / el.clientHeight) * windowMs * 0.6;
      if (liveRef.current && raw >= nowRef.current) return;
      const capped = Math.min(raw, nowRef.current + windowMs * 0.6);
      selRef.current = capped;
      scrubRef.current(capped);
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    return () => el.removeEventListener("wheel", onWheel);
  }, [windowMs]);

  // Reset the glide baseline in the same commit as the content jump (rule 2).
  useLayoutEffect(() => {
    liveBaseRef.current = { ms: selectedMs, at: performance.now() };
    if (following && scrollRef.current) scrollRef.current.style.transform = "translateY(0px)";
  }, [selectedMs, following]);

  // While live, glide the strip between the 1 Hz ticks with a GPU transform.
  useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    if (!following) {
      el.style.transform = "";
      return;
    }
    let raf = 0;
    const tick = () => {
      const elapsed = Math.min(performance.now() - liveBaseRef.current.at, 2000);
      el.style.transform = `translateY(${(elapsed / windowMs) * (el.clientHeight || height)}px)`;
      raf = requestAnimationFrame(tick);
    };
    raf = requestAnimationFrame(tick);
    return () => {
      cancelAnimationFrame(raf);
      el.style.transform = "";
    };
  }, [following, windowMs, height]);

  const interval = pickInterval(windowMs, height, 46);
  const majors: number[] = [];
  for (let ms = alignUp(bottomTime, interval); ms <= topTick; ms += interval) majors.push(ms);
  const minorStep = interval / 4;
  const minors: number[] = [];
  if ((minorStep / windowMs) * height >= 7) {
    const majorSet = new Set(majors);
    for (let ms = alignUp(bottomTime, minorStep); ms <= topTick; ms += minorStep) {
      if (!majorSet.has(ms)) minors.push(ms);
    }
  }

  // Events merged into continuous bands (1.2 % of the window joins them).
  const visEvents = events.filter((e) => e.end > bottomTime && e.start < topTime).sort((a, b) => a.start - b.start);
  const mergeGap = windowMs * 0.012;
  const bands: { id: string; start: number; end: number; thumbUrl?: string | null }[] = [];
  for (const e of visEvents) {
    const last = bands[bands.length - 1];
    if (last && e.start <= last.end + mergeGap) {
      last.end = Math.max(last.end, e.end);
      if (!last.thumbUrl) last.thumbUrl = e.thumbUrl;
    } else {
      bands.push({ id: e.id, start: e.start, end: e.end, thumbUrl: e.thumbUrl });
    }
  }
  const thumbIds = new Set<string>();
  {
    let last = -100;
    for (const b of bands) {
      const c = pct((b.start + b.end) / 2);
      if (Math.abs(c - last) >= 4.5) {
        thumbIds.add(b.id);
        last = c;
      }
    }
  }

  function onPointerDown(e: React.PointerEvent<HTMLDivElement>) {
    drag.current = { anchorY: e.clientY, anchorSel: selRef.current, moved: false };
    e.currentTarget.setPointerCapture(e.pointerId);
  }
  function onPointerMove(e: React.PointerEvent<HTMLDivElement>) {
    const d = drag.current;
    if (d && ref.current) {
      const dy = e.clientY - d.anchorY;
      if (Math.abs(dy) > 2) d.moved = true;
      onScrubTo(d.anchorSel + (dy / ref.current.clientHeight) * windowMs);
    }
  }
  function onPointerUp(e: React.PointerEvent<HTMLDivElement>) {
    const d = drag.current;
    drag.current = null;
    try {
      e.currentTarget.releasePointerCapture(e.pointerId);
    } catch {
      /* already released */
    }
    if (d && !d.moved && ref.current) {
      const rect = ref.current.getBoundingClientRect();
      onSeekAbs(topTime - ((e.clientY - rect.top) / rect.height) * windowMs);
    } else if (d && d.moved) {
      onScrubEnd?.();
    }
  }
  function onPointerCancel() {
    const d = drag.current;
    drag.current = null;
    if (d?.moved) onScrubEnd?.();
  }

  return (
    <div
      ref={ref}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={onPointerCancel}
      className="relative h-full w-full cursor-grab touch-none overflow-hidden select-none active:cursor-grabbing"
    >
      <div ref={scrollRef} className="absolute inset-0">
        {minors.map((ms) => (
          <div key={`mi${ms}`} className="bg-line-strong absolute h-px w-1.5" style={{ left: TICK_END - 6, top: `${pct(ms)}%` }} />
        ))}
        {majors.map((ms) => (
          <div key={`ma${ms}`} className="absolute flex items-center gap-1.5" style={{ left: TICK_END - 12 - 6 - 40, top: `${pct(ms)}%` }}>
            <span className="text-fg-faint w-10 -translate-y-1/2 text-right text-[11px] whitespace-nowrap tabular-nums">{fmtTime(ms)}</span>
            <div className="bg-fg-faint/60 h-px w-3 -translate-y-1/2" />
          </div>
        ))}

        <div className="absolute top-0 bottom-0 rounded-full bg-[#292b2f]" style={{ left: railX, width: RAIL_W }} />

        {segments.filter(visible).map((s, i) => (
          <div
            key={`s${i}`}
            className="bg-rail-rec absolute rounded-full"
            style={{ left: railX, width: RAIL_W, top: `${pct(s.end)}%`, height: `${Math.max(pct(s.start) - pct(s.end), 0.2)}%` }}
          />
        ))}
        {bands.map((e) => {
          const cy = pct((e.start + e.end) / 2);
          return (
            <div key={e.id}>
              <div
                className="bg-rail-event absolute rounded-full"
                style={{ left: railX, width: RAIL_W, top: `${pct(e.end)}%`, height: `${Math.max(pct(e.start) - pct(e.end), 0.55)}%` }}
              />
              {thumbIds.has(e.id) && (
                <button
                  type="button"
                  onPointerDown={(ev) => ev.stopPropagation()}
                  onClick={(ev) => {
                    ev.stopPropagation();
                    onEventClick(e.start);
                  }}
                  className="border-rail-event/70 hover:border-rail-event bg-ink-800 absolute cursor-pointer overflow-hidden rounded-sm border shadow"
                  style={{ left: railX + RAIL_W + 9, top: `${cy}%`, transform: "translateY(-50%)", width: 38, height: 26 }}
                  aria-label={t("console.protect.timeline.jumpToEvent")}
                >
                  {e.thumbUrl ? <img src={e.thumbUrl} alt="" className="h-full w-full object-cover" /> : <div className="bg-ink-700 h-full w-full" />}
                </button>
              )}
            </div>
          );
        })}

        {overlay?.(pct)}

        {!live && nowMs <= topTime && nowMs >= bottomTime && (
          <div className="bg-brand/60 absolute z-[5] h-px" style={{ left: railX - 5, right: 0, top: `${pct(nowMs)}%` }} />
        )}
      </div>

      <div className="absolute right-0 left-0 z-10 flex -translate-y-1/2 items-center" style={{ top: `${playheadFrac * 100}%` }}>
        <div className="bg-brand absolute inset-x-0 top-1/2 h-0.5 -translate-y-1/2" />
        <div
          className={`bg-brand relative ml-3 flex h-8 items-center justify-center rounded-md px-2 leading-none font-semibold text-white tabular-nums shadow-[0_1px_2px_rgba(0,0,0,0.4)] ${
            atLive ? "text-[16px]" : "text-[13px]"
          }`}
          style={{ minWidth: 56 }}
        >
          {atLive ? t("console.protect.live") : fmtTimeSec(selectedMs)}
        </div>
      </div>
    </div>
  );
}
