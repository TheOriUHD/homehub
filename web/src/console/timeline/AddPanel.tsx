// The side panel that adds panels: a camera from any Aperture NVR, a Home
// Assistant sensor or any other HomeHub metric with recorded history, or the
// events list.
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Cctv, ChartSpline, Check, House, ListChecks, Loader2, X } from "lucide-react";
import type { Integration, MetricSeriesInfo } from "@/lib/api";
import { isApiError } from "@/lib/api";
import { cn } from "@/lib/utils";
import { SearchField, SidePanel, StatusDot, Toggle } from "../ui";
import { useNvrCameras } from "./data";
import { panelKey, type Panel } from "./panels";

export type PickTab = "camera" | "ha" | "metric" | "events";

export interface SeriesRow {
  info: MetricSeriesInfo;
  title: string;
  sub: string;
  group: string;
}

/** A Home Assistant entity in the picker, with the series HomeHub stores for it (if any). */
export interface HaRow {
  key: string;
  name: string;
  area?: string;
  domain: string;
  used: boolean;
  series?: MetricSeriesInfo;
}

export function AddPanel({
  open,
  onClose,
  tab,
  onTab,
  nvrs,
  haRows,
  metricRows,
  catalogLoading,
  have,
  onToggle,
  signalsHidden,
}: {
  open: boolean;
  onClose: () => void;
  tab: PickTab;
  onTab: (t: PickTab) => void;
  nvrs: Integration[];
  haRows: HaRow[];
  metricRows: SeriesRow[];
  catalogLoading: boolean;
  have: Set<string>;
  onToggle: (p: Panel) => void;
  signalsHidden: boolean;
}) {
  const { t } = useTranslation();
  const [search, setSearch] = useState("");
  const [showAll, setShowAll] = useState(false);
  const tabs = [
    { id: "camera", icon: Cctv, label: t("console.timeline.pick.camera") },
    { id: "ha", icon: House, label: t("console.timeline.pick.ha") },
    { id: "metric", icon: ChartSpline, label: t("console.timeline.pick.metric") },
    { id: "events", icon: ListChecks, label: t("console.timeline.pick.events") },
  ];
  const label = tabs.find((x) => x.id === tab)?.label;

  return (
    <SidePanel
      open={open}
      onClose={onClose}
      title={t("console.timeline.addPanel")}
      subtitle={label}
      tabs={tabs}
      tab={tab}
      onTab={(id) => {
        setSearch("");
        onTab(id as PickTab);
      }}
    >
      {tab === "camera" &&
        (nvrs.length === 0 ? (
          <p className="text-fg-muted px-1 text-sm">{t("console.timeline.pick.noNvr")}</p>
        ) : (
          nvrs.map((n) => <NvrCameras key={n.id} nvr={n} have={have} onToggle={onToggle} />)
        ))}
      {tab === "ha" && (
        <>
          <SearchField value={search} onChange={setSearch} placeholder={t("console.timeline.pick.search")} />
          <label className="text-fg/85 flex items-center justify-between gap-3 px-1 text-sm">
            {t("console.timeline.pick.showAll")}
            <Toggle checked={showAll} onChange={setShowAll} label={t("console.timeline.pick.showAll")} />
          </label>
          <HaList rows={haRows} showAll={showAll} search={search} loading={catalogLoading} have={have} onToggle={onToggle} />
        </>
      )}
      {tab === "metric" && (
        <>
          <SearchField value={search} onChange={setSearch} placeholder={t("console.timeline.pick.search")} />
          <SeriesList rows={metricRows} search={search} loading={catalogLoading} have={have} onToggle={onToggle} />
        </>
      )}
      {tab === "events" && (
        <div className="bg-ink-800 space-y-3 rounded-lg p-4">
          <p className="text-fg/85 text-sm">{t("console.timeline.pick.eventsBody")}</p>
          {signalsHidden && <p className="text-fg-muted text-xs">{t("console.timeline.pick.signalsHidden")}</p>}
          <button type="button" className={have.has("events") ? "u-btn-ghost" : "u-btn-primary"} onClick={() => onToggle({ kind: "events" })}>
            {have.has("events") ? t("console.timeline.pick.removeEvents") : t("console.timeline.pick.addEvents")}
          </button>
        </div>
      )}
    </SidePanel>
  );
}

function Row({
  title,
  sub,
  right,
  added,
  unavailable,
  onClick,
}: {
  title: string;
  sub?: string;
  right?: React.ReactNode;
  added: boolean;
  /** Shown but not addable, with this reason. */
  unavailable?: string;
  onClick: () => void;
}) {
  const { t } = useTranslation();
  return (
    <button
      type="button"
      disabled={!!unavailable}
      onClick={onClick}
      aria-pressed={added}
      title={added ? t("console.timeline.pick.clickToRemove") : undefined}
      className={cn(
        "group flex min-h-[37px] w-full items-center gap-3 rounded-md px-2 py-1.5 text-left text-sm",
        unavailable ? "cursor-default opacity-50" : "cursor-pointer hover:bg-white/[0.04]",
      )}
    >
      <span className="min-w-0 flex-1">
        <span className="text-fg/90 block truncate">{title}</span>
        {sub && <span className="text-fg-faint block truncate text-xs">{sub}</span>}
      </span>
      {unavailable ? <span className="text-fg-faint shrink-0 text-xs">{unavailable}</span> : right}
      {added && (
        <span className="text-brand flex shrink-0 items-center gap-1 text-xs">
          <Check className="size-3.5 group-hover:hidden" />
          <X className="hidden size-3.5 group-hover:block" />
          {t("console.timeline.pick.added")}
        </span>
      )}
    </button>
  );
}

function NvrCameras({ nvr, have, onToggle }: { nvr: Integration; have: Set<string>; onToggle: (p: Panel) => void }) {
  const { t } = useTranslation();
  const cams = useNvrCameras(nvr.id);
  return (
    <section className="bg-ink-800 rounded-lg px-2 pt-3 pb-2">
      <h3 className="text-fg mb-1 px-2 text-[13px] font-semibold">{nvr.name}</h3>
      {cams.isLoading && <Loader2 className="text-fg-faint mx-2 my-2 size-4 animate-spin" />}
      {cams.isError && <p className="text-warn px-2 pb-2 text-xs">{isApiError(cams.error) ? cams.error.message : t("common.unknownError")}</p>}
      {(cams.data ?? []).map((c) => {
        const p: Panel = { kind: "camera", nvr: nvr.id, camera: c.id };
        return (
          <Row
            key={c.id}
            title={c.name}
            sub={c.recordingExpected ? undefined : t("console.timeline.pick.liveOnly")}
            right={<StatusDot tone={c.liveOk ? "ok" : "bad"} />}
            added={have.has(panelKey(p))}
            onClick={() => onToggle(p)}
          />
        );
      })}
    </section>
  );
}

function SeriesList({
  rows,
  search,
  loading,
  have,
  onToggle,
}: {
  rows: SeriesRow[];
  search: string;
  loading: boolean;
  have: Set<string>;
  onToggle: (p: Panel) => void;
}) {
  const { t } = useTranslation();
  const q = search.trim().toLowerCase();
  const groups = useMemo(() => {
    const hit = q ? rows.filter((r) => `${r.title} ${r.sub} ${r.group}`.toLowerCase().includes(q)) : rows;
    return groupBy(hit, (r) => r.group);
  }, [rows, q]);

  if (loading) return <Loader2 className="text-fg-faint mx-auto my-6 size-4 animate-spin" />;
  if (rows.length === 0) return <p className="text-fg-muted px-1 text-sm">{t("console.timeline.pick.noMetric")}</p>;
  if (groups.length === 0) return <p className="text-fg-muted px-1 text-sm">{t("console.timeline.pick.noMatch")}</p>;
  return (
    <>
      {groups.map(([group, list]) => (
        <Group key={group} title={group}>
          {list.slice(0, 300).map((r) => {
            const p: Panel = { kind: "metric", resource: r.info.resource, metric: r.info.metric };
            return (
              <Row
                key={panelKey(p)}
                title={r.title}
                sub={r.sub}
                right={shownUnit(r.info.unit) ? <span className="text-fg-faint shrink-0 text-xs">{shownUnit(r.info.unit)}</span> : undefined}
                added={have.has(panelKey(p))}
                onClick={() => onToggle(p)}
              />
            );
          })}
        </Group>
      ))}
    </>
  );
}

function HaList({
  rows,
  showAll,
  search,
  loading,
  have,
  onToggle,
}: {
  rows: HaRow[];
  showAll: boolean;
  search: string;
  loading: boolean;
  have: Set<string>;
  onToggle: (p: Panel) => void;
}) {
  const { t } = useTranslation();
  const noArea = t("console.timeline.pick.noArea");
  const q = search.trim().toLowerCase();
  const groups = useMemo(() => {
    let hit = showAll ? rows : rows.filter((r) => r.used);
    if (q) hit = hit.filter((r) => `${r.name} ${r.area ?? ""} ${r.key}`.toLowerCase().includes(q));
    hit = [...hit].sort((a, b) => Number(!a.series) - Number(!b.series) || a.name.localeCompare(b.name));
    const g = groupBy(hit, (r) => r.area ?? noArea);
    // Entities without an area go last.
    return [...g.filter(([k]) => k !== noArea), ...g.filter(([k]) => k === noArea)];
  }, [rows, showAll, q, noArea]);

  if (loading) return <Loader2 className="text-fg-faint mx-auto my-6 size-4 animate-spin" />;
  if (groups.length === 0)
    return <p className="text-fg-muted px-1 text-sm">{q ? t("console.timeline.pick.noMatch") : showAll ? t("console.timeline.pick.noHa") : t("console.timeline.pick.noUsed")}</p>;
  return (
    <>
      {groups.map(([group, list]) => (
        <Group key={group} title={group}>
          {list.slice(0, 300).map((r) => {
            const p: Panel | null = r.series ? { kind: "ha", resource: r.series.resource, metric: r.series.metric } : null;
            return (
              <Row
                key={r.key}
                title={r.name}
                sub={r.domain}
                right={r.series && shownUnit(r.series.unit) ? <span className="text-fg-faint shrink-0 text-xs">{shownUnit(r.series.unit)}</span> : undefined}
                unavailable={p ? undefined : t("console.timeline.pick.noHistory")}
                added={!!p && have.has(panelKey(p))}
                onClick={() => p && onToggle(p)}
              />
            );
          })}
        </Group>
      ))}
    </>
  );
}

/** Units worth showing as a hint; fraction, bool and count say nothing to a person. */
const shownUnit = (u: string) => (u && !["fraction", "bool", "count", "per_min"].includes(u) ? u : undefined);

function Group({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <section className="bg-ink-800 rounded-lg px-2 pt-3 pb-2">
      <h3 className="text-fg mb-1 px-2 text-[13px] font-semibold">{title}</h3>
      {children}
    </section>
  );
}

function groupBy<T>(list: T[], key: (x: T) => string): [string, T[]][] {
  const m = new Map<string, T[]>();
  for (const x of list) {
    const k = key(x);
    if (!m.has(k)) m.set(k, []);
    m.get(k)!.push(x);
  }
  return [...m.entries()].sort((a, b) => a[0].localeCompare(b[0]));
}
