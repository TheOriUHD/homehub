// Camera detections and HomeHub signals in one list, newest first. The row
// under the playhead is highlighted and kept in view while the clock moves; a
// click jumps every panel to that moment.
import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Cctv, ListChecks } from "lucide-react";
import { cn } from "@/lib/utils";
import { Segmented, StatusDot, type Tone } from "../ui";
import type { ScrubClock } from "./clock";
import { fmtTimeSec } from "../protect/timeline";
import { PanelFrame } from "./PanelFrame";

export interface TimelineItem {
  id: string;
  kind: "detection" | "signal";
  start: number;
  title: string;
  source: string;
  tone?: Tone;
  thumbUrl?: string;
}

type Filter = "all" | "detection" | "signal";

export function EventsPanel({
  items,
  clock,
  signalsHidden,
  problems,
  onRemove,
  grip,
}: {
  grip?: React.ReactNode;
  items: TimelineItem[];
  clock: ScrubClock;
  signalsHidden: boolean;
  problems: string[];
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  const [filter, setFilter] = useState<Filter>("all");
  const rows = useMemo(
    () => items.filter((i) => filter === "all" || i.kind === filter).sort((a, b) => b.start - a.start),
    [items, filter],
  );
  // The newest item that started at or before the playhead.
  const current = rows.find((r) => r.start <= clock.selectedMs)?.id;
  const listRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!current || !listRef.current) return;
    // Scroll the list only; scrollIntoView would also scroll the page around it.
    const list = listRef.current;
    const el = list.querySelector<HTMLElement>(`[data-id="${CSS.escape(current)}"]`);
    if (!el) return;
    const top = el.offsetTop - list.offsetTop;
    if (top < list.scrollTop) list.scrollTop = top;
    else if (top + el.offsetHeight > list.scrollTop + list.clientHeight) list.scrollTop = top + el.offsetHeight - list.clientHeight;
  }, [current]);

  return (
    <PanelFrame
      grip={grip}
      icon={ListChecks}
      title={t("console.timeline.events.title")}
      sub={t("console.timeline.events.count", { count: rows.length })}
      onRemove={onRemove}
      right={
        !signalsHidden && (
          <Segmented<Filter>
            className="h-7 text-[13px]"
            value={filter}
            onChange={setFilter}
            options={[
              { value: "all", label: t("console.timeline.events.all") },
              { value: "detection", label: t("console.timeline.events.cameras") },
              { value: "signal", label: t("console.timeline.events.signals") },
            ]}
          />
        )
      }
    >
      {problems.map((p, i) => (
        <p key={i} className="text-warn px-3 pb-2 text-xs">
          {p}
        </p>
      ))}
      <div ref={listRef} className="border-line max-h-[264px] min-h-[74px] overflow-y-auto border-t sm:max-h-none sm:min-h-0 sm:flex-1">
        {rows.length === 0 ? (
          <p className="text-fg-faint px-3 py-6 text-center text-sm">{t("console.timeline.events.none")}</p>
        ) : (
          rows.map((r) => (
            <button
              type="button"
              key={r.id}
              data-id={r.id}
              onClick={() => clock.seekToTime(r.start)}
              className={cn(
                "border-line flex h-[37px] w-full cursor-pointer items-center gap-3 border-b px-3 text-left text-sm last:border-b-0",
                r.id === current ? "bg-brand-ink" : "hover:bg-white/[0.03]",
              )}
              aria-current={r.id === current ? "true" : undefined}
            >
              <span className="text-fg-muted w-16 shrink-0 text-xs tabular-nums">{fmtTimeSec(r.start)}</span>
              {r.kind === "detection" ? (
                <span className="bg-ink-700 grid h-[22px] w-[38px] shrink-0 place-items-center overflow-hidden rounded-sm">
                  {r.thumbUrl ? <img src={r.thumbUrl} alt="" className="size-full object-cover" loading="lazy" /> : <Cctv className="text-fg-faint size-3.5" />}
                </span>
              ) : (
                <span className="grid w-[38px] shrink-0 place-items-center">
                  <StatusDot tone={r.tone ?? "info"} />
                </span>
              )}
              <span className="text-fg/90 min-w-0 flex-1 truncate">{r.title}</span>
              <span className="text-fg-faint max-w-[40%] shrink-0 truncate text-xs">{r.source}</span>
            </button>
          ))
        )}
      </div>
    </PanelFrame>
  );
}
