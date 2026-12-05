// A sensor or metric as a value readout of the moment under the playhead. The
// scrubber is the page's only timeline: no chart, no axis here. The value is
// the last sample at or before the playhead (while recent enough to hold),
// with a short hint of how it got there: the change over five minutes, or how
// long an on/off state has held.
import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import { Loader2, X } from "lucide-react";
import { isApiError } from "@/lib/api";
import { formatMetricValue } from "@/lib/metrics";
import { cn } from "@/lib/utils";
import { StatusDot } from "../ui";
import type { ScrubClock } from "./clock";
import { useMetricAround, type MetricPt } from "./data";

const FIVE_MIN = 5 * 60_000;

function median(xs: number[]): number {
  if (xs.length === 0) return 0;
  const s = [...xs].sort((a, b) => a - b);
  return s[Math.floor(s.length / 2)];
}

/** Index of the last point at or before t, or -1. */
function lastAt(points: MetricPt[], t: number): number {
  let lo = 0;
  let hi = points.length - 1;
  let r = -1;
  while (lo <= hi) {
    const m = (lo + hi) >> 1;
    if (points[m].ts <= t) {
      r = m;
      lo = m + 1;
    } else hi = m - 1;
  }
  return r;
}

export function ReadoutPanel({
  resource,
  metric,
  unit,
  binary,
  title,
  sub,
  clock,
  onRemove,
  grip,
}: {
  grip?: React.ReactNode;
  resource: string;
  metric: string;
  unit: string;
  /** An on/off sensor: reads as words with a status dot. */
  binary: boolean;
  title: string;
  sub: string;
  clock: ScrubClock;
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  const at = clock.following ? clock.nowMs : clock.selectedMs;
  const q = useMetricAround(resource, metric, at, clock.nowMs);
  const points = useMemo(() => q.data ?? [], [q.data]);
  const step = useMemo(() => median(points.slice(1).map((p, i) => p.ts - points[i].ts)), [points]);
  const hold = Math.max(step * 3, 3 * 60_000);

  const dur = (ms: number) => {
    const m = Math.round(ms / 60_000);
    if (m < 1) return t("console.timeline.readout.lessMin");
    if (m < 60) return t("console.timeline.readout.min", { m });
    return t("console.timeline.readout.hour", { h: Math.floor(m / 60), m: m % 60 });
  };

  const i = lastAt(points, at);
  const fresh = i >= 0 && at - points[i].ts <= hold && at <= clock.nowMs + 1000;
  const value = fresh ? points[i].value : null;

  let hint: string | null = null;
  if (value !== null && binary) {
    let j = i;
    while (j > 0 && points[j - 1].value >= 0.5 === value >= 0.5) j--;
    const since = at - points[j].ts;
    hint = j === 0 ? t("console.timeline.readout.forOver", { dur: dur(since) }) : t("console.timeline.readout.for", { dur: dur(since) });
  } else if (value !== null) {
    const k = lastAt(points, at - FIVE_MIN);
    if (k >= 0 && at - FIVE_MIN - points[k].ts <= hold) {
      const d = value - points[k].value;
      const mag = formatMetricValue(unit, Math.abs(d));
      hint =
        Math.abs(d) < 1e-9
          ? t("console.timeline.readout.steady")
          : t(d > 0 ? "console.timeline.readout.up" : "console.timeline.readout.down", { delta: mag });
    }
  }

  let body: React.ReactNode;
  if (q.isError) {
    body = <p className="text-danger truncate text-xs">{isApiError(q.error) ? q.error.message : t("common.unknownError")}</p>;
  } else if (q.isLoading) {
    body = <Loader2 className="text-fg-faint size-4 animate-spin" />;
  } else if (value === null) {
    body = <p className="text-fg-faint text-[13px]">{t("console.timeline.readout.noValue")}</p>;
  } else if (binary) {
    const on = value >= 0.5;
    body = (
      <p className="text-fg flex items-center gap-2 text-[22px] leading-7 font-semibold" data-testid="readout-value">
        <StatusDot tone={on ? "ok" : "off"} />
        {on ? t("console.timeline.readout.on") : t("console.timeline.readout.off")}
      </p>
    );
  } else {
    body = (
      <p className="text-fg text-[22px] leading-7 font-semibold tabular-nums" data-testid="readout-value">
        {formatMetricValue(unit, value)}
      </p>
    );
  }

  return (
    <section className="bg-ink-800 flex min-w-0 flex-col overflow-hidden rounded-lg px-3 pt-2.5 pb-3" data-testid="readout">
      <div className="flex min-w-0 items-start gap-1.5">
        {grip}
        <div className="min-w-0 flex-1">
          <p className="text-fg truncate text-[13px] font-semibold" title={title}>
            {title}
          </p>
          <p className="text-fg-faint truncate text-xs" title={sub}>
            {sub}
          </p>
        </div>
        <button
          type="button"
          className="u-btn-icon -mt-1 -mr-1.5 size-7 shrink-0"
          onClick={onRemove}
          aria-label={t("console.timeline.removePanel")}
          title={t("console.timeline.removePanel")}
        >
          <X className="size-3.5" />
        </button>
      </div>
      <div className="mt-2 flex min-h-7 items-center">{body}</div>
      <p className={cn("text-fg-muted mt-0.5 h-4 truncate text-xs tabular-nums", !hint && "invisible")} data-testid="readout-hint">
        {hint ?? "-"}
      </p>
    </section>
  );
}
