// HomeHub signals as dots beside Protect's scrubber, right of the event
// thumbnails. Rendered through the scrubber's `overlay` slot, inside its
// scrolling strip, so they glide with live like the rail does.
import { cn } from "@/lib/utils";
import { fmtTimeSec } from "../protect/timeline";

/** Where the playhead sits: 8% below the top, measured off screenshot 38. */
export const PLAYHEAD_FRAC = 0.08;

/** Right of Protect's thumbnails (rail 80 + 8, gap 9, thumbnail 38, gap 9). */
const MARK_X = 80 + 8 + 9 + 38 + 9;

export interface TLMark {
  id: string;
  t: number;
  tone: "bad" | "warn" | "info" | "ok";
  title: string;
}

const toneBg: Record<TLMark["tone"], string> = {
  bad: "bg-danger",
  warn: "bg-warn",
  info: "bg-brand",
  ok: "bg-online",
};

/** The dots for the visible window; `pct` is the scrubber's own time → y% mapping. */
export function signalMarks(marks: TLMark[], pct: (t: number) => number, onClick: (t: number) => void) {
  return marks
    .filter((m) => {
      const y = pct(m.t);
      return y > 0 && y < 100;
    })
    .map((m) => (
      <button
        type="button"
        key={m.id}
        onPointerDown={(e) => e.stopPropagation()}
        onClick={(e) => {
          e.stopPropagation();
          onClick(m.t);
        }}
        title={`${fmtTimeSec(m.t)} ${m.title}`}
        aria-label={m.title}
        className="absolute z-[6] grid size-4 -translate-y-1/2 cursor-pointer place-items-center"
        style={{ left: MARK_X - 4, top: `${pct(m.t)}%` }}
      >
        <span className={cn("ring-ink-800 size-[7px] rounded-full ring-2", toneBg[m.tone])} />
      </button>
    ));
}
