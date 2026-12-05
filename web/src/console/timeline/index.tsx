// The Timeline: one clock for everything. The UniFi scrubber on the left
// drives a single playhead; every panel on the right (cameras, Home Assistant
// sensors, HomeHub metrics, the events list) shows the moment under it, so an
// incident can be followed across systems side by side.
import { useCallback, useEffect, useMemo, useState } from "react";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Clock3, Link2, Pause, Play, Plus, RotateCcw, RotateCw } from "lucide-react";
import { isApiError, type ApertureCamera, type MetricSeriesInfo } from "@/lib/api";
import { useIntegrations } from "@/lib/systems";
import { cn } from "@/lib/utils";
import { useToast } from "@/ui/toast";
import { Empty, useDesktop } from "../ui";
import { AddPanel, type HaRow, type PickTab, type SeriesRow } from "./AddPanel";
import { CameraPanel } from "./CameraPanel";
import { PanelGrid } from "./PanelGrid";
import { ReadoutPanel } from "./ReadoutPanel";
import { metricLabel } from "./labels";
import { useTimelineClock, type ScrubClock } from "./clock";
import {
  useCoverage,
  useDetections,
  useHaDirectory,
  useMetricCatalog,
  useNvrCameras,
  useNvrInstances,
  useTimelineSignals,
  type NvrRange,
} from "./data";
import { EventsPanel, type TimelineItem } from "./EventsPanel";
import { fmtDate, fmtTimeSec, startOfDay, VerticalTimeline, ZOOM_DEFAULT, ZOOMS, type TLEvent } from "../protect/timeline";
import { encodePanels, loadPanels, panelKey, savePanels, type Panel } from "./panels";
import { PLAYHEAD_FRAC, signalMarks, type TLMark } from "./marks";

const ZOOM_STORE = "hh.timeline.zoom";
const sevTone = { critical: "bad", warning: "warn", info: "info", recovered: "ok" } as const;

function loadZoom(): number {
  try {
    const v = Number(localStorage.getItem(ZOOM_STORE));
    return Number.isInteger(v) && v >= 0 && v < ZOOMS.length && localStorage.getItem(ZOOM_STORE) !== null ? v : ZOOM_DEFAULT;
  } catch {
    return ZOOM_DEFAULT;
  }
}

export function TimelinePage() {
  const { t } = useTranslation();
  const toast = useToast();
  const desktop = useDesktop();
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as Record<string, unknown>;
  const initialT = Number(search.t);

  const [zoomIdx, setZoomIdxState] = useState(loadZoom);
  const setZoomIdx = (fn: (i: number) => number) =>
    setZoomIdxState((i) => {
      const n = Math.max(0, Math.min(ZOOMS.length - 1, fn(i)));
      try {
        localStorage.setItem(ZOOM_STORE, String(n));
      } catch {
        /* private mode */
      }
      return n;
    });
  const windowMs = ZOOMS[zoomIdx];

  // Panels: a shared link's set (?p=) is shown as-is and only saved once the
  // receiver changes it, so opening a link never overwrites their own set-up.
  const [panels, setPanelsState] = useState<Panel[]>(() => loadPanels(typeof search.p === "string" ? search.p : undefined));
  const setSearch = useCallback(
    (patch: Record<string, string | number | undefined>) =>
      void navigate({
        to: "/protect/timeline",
        search: (prev: Record<string, unknown>) => {
          const next: Record<string, unknown> = { ...prev, ...patch };
          for (const k of Object.keys(patch)) if (patch[k] === undefined) delete next[k];
          return next;
        },
        replace: true,
      } as never),
    [navigate],
  );
  const setPanels = (fn: (p: Panel[]) => Panel[]) => {
    setPanelsState((prev) => {
      const next = fn(prev);
      savePanels(next);
      return next;
    });
    // An edit makes the set the receiver's own; the link's copy goes.
    if (typeof search.p === "string") setSearch({ p: undefined });
  };

  const clock = useTimelineClock({
    windowMs,
    initialT: initialT > 0 ? initialT : undefined,
    onRest: (ms) => setSearch({ t: ms ?? undefined }),
  });

  const dayStart = startOfDay(clock.selectedMs);
  const today = dayStart === startOfDay(clock.nowMs);

  // ---- sources -------------------------------------------------------------
  const nvrs = useNvrInstances();
  const nvrName = (id: string) => nvrs.list.find((n) => n.id === id)?.name ?? id;
  const cameraPanels = panels.filter((p): p is Extract<Panel, { kind: "camera" }> => p.kind === "camera");
  const byNvr = useMemo(() => {
    const m = new Map<string, string[]>();
    for (const p of cameraPanels) {
      if (!m.has(p.nvr)) m.set(p.nvr, []);
      if (!m.get(p.nvr)!.includes(p.camera)) m.get(p.nvr)!.push(p.camera);
    }
    for (const v of m.values()) v.sort();
    return m;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [cameraPanels.map(panelKey).join(",")]);

  const detections = useDetections(byNvr, dayStart, today);
  const signals = useTimelineSignals();
  const catalog = useMetricCatalog();
  const integrations = useIntegrations();
  const haInstances = useMemo(
    () => (integrations.data ?? []).filter((i) => i.type === "homeassistant").map((i) => i.id),
    [integrations.data],
  );
  const ha = useHaDirectory(haInstances);
  const integrationName = (id: string) => integrations.data?.find((n) => n.id === id)?.name;

  // Coverage per camera panel, reported up so the rail can draw them all.
  const [coverage, setCoverage] = useState<Record<string, NvrRange[]>>({});
  const reportCoverage = useCallback((key: string, ranges: NvrRange[] | undefined) => {
    setCoverage((c) => {
      if (!ranges) {
        if (!(key in c)) return c;
        const n = { ...c };
        delete n[key];
        return n;
      }
      return c[key] === ranges ? c : { ...c, [key]: ranges };
    });
  }, []);
  const railSegments = useMemo(
    () => cameraPanels.flatMap((p) => coverage[panelKey(p)] ?? []),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [coverage, cameraPanels.map(panelKey).join(",")],
  );

  // ---- events --------------------------------------------------------------
  const [camNames, setCamNames] = useState<Record<string, string>>({});
  const reportName = useCallback((key: string, name: string) => setCamNames((m) => (m[key] === name ? m : { ...m, [key]: name })), []);
  const showSignals = !signals.hidden;

  const { railEvents, items, problems } = useMemo(() => {
    const railEvents: TLEvent[] = [];
    const items: TimelineItem[] = [];
    const problems: string[] = [];
    detections.forEach((q, i) => {
      const nvr = [...byNvr.keys()][i];
      if (q.isError) problems.push(`${nvrName(nvr)}: ${isApiError(q.error) || q.error instanceof Error ? q.error.message : t("common.unknownError")}`);
      if (!q.data || q.data.nvr !== nvr) return;
      for (const e of q.data.events) {
        const end = e.end ?? clock.nowMs;
        const thumbUrl = e.thumbUrl ?? undefined;
        railEvents.push({ id: `${nvr}/${e.id}`, start: e.start, end, thumbUrl });
        const labels = (e.labels ?? []).filter(Boolean);
        items.push({
          id: `d:${nvr}/${e.id}`,
          kind: "detection",
          start: e.start,
          title: labels.length ? labels.join(", ") : e.category || e.type,
          source: camNames[`camera:${nvr}/${e.cameraId}`] ?? e.cameraId,
          thumbUrl,
        });
      }
    });
    if (showSignals) {
      if (signals.isError) problems.push(isApiError(signals.error) ? signals.error.message : t("common.unknownError"));
      for (const s of signals.items) {
        items.push({
          id: `s:${s.id}`,
          kind: "signal",
          start: new Date(s.firstSeen).getTime(),
          title: s.title,
          source: s.sourceName,
          tone: sevTone[s.severity],
        });
      }
    }
    return { railEvents, items, problems };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [detections, byNvr, signals.items, signals.isError, showSignals, camNames, today]);

  const marks: TLMark[] = useMemo(
    () =>
      showSignals
        ? signals.items.map((s) => ({ id: `s${s.id}`, t: new Date(s.firstSeen).getTime(), tone: sevTone[s.severity], title: s.title }))
        : [],
    [signals.items, showSignals],
  );

  // ---- what each series is called -----------------------------------------
  // HA stores an entity under homeassistant/<instance>/<domain>/<object_id>
  // (sensors as their device class or "value", binary sensors as "state",
  // climate as current/target temperature); everything else is a system's
  // own resource path.
  const { haRows, metricRows, describe } = useMemo(() => {
    const seriesByEntity = new Map<string, MetricSeriesInfo>();
    const metricRows: SeriesRow[] = [];
    const describe = new Map<string, { title: string; sub: string; unit: string; binary: boolean }>();
    for (const info of (catalog.data ?? []) as MetricSeriesInfo[]) {
      const parts = info.resource.split("/");
      const [type, inst] = parts;
      const rest = parts.slice(2).join("/");
      const system = integrationName(inst) ?? type;
      if (type === "homeassistant" && parts.length >= 4) {
        const entityId = `${parts[2]}.${parts.slice(3).join("/")}`;
        const key = `${inst}/${entityId}`;
        const prev = seriesByEntity.get(key);
        // One panel per entity: a thermostat reads its current temperature.
        if (!prev || info.metric === "current_temperature") seriesByEntity.set(key, info);
        const e = ha.map.get(key);
        describe.set(`${info.resource}|${info.metric}`, {
          title: e?.name ?? entityId,
          sub: [parts[2] === "climate" ? metricLabel(t, info.metric) : undefined, e?.area, system].filter(Boolean).join(" · "),
          unit: info.unit,
          binary: parts[2] === "binary_sensor",
        });
      } else {
        const title = metricLabel(t, info.metric);
        const sub = rest ? `${system} · ${rest.split("/").pop()}` : system;
        metricRows.push({ info, title, sub: rest ? rest.split("/").pop()! : "", group: system });
        describe.set(`${info.resource}|${info.metric}`, { title, sub, unit: info.unit, binary: info.unit === "bool" });
      }
    }
    const haRows: HaRow[] = [...ha.map.entries()].map(([key, e]) => ({
      key,
      name: e.name,
      area: e.area,
      domain: e.domain,
      used: e.used,
      series: seriesByEntity.get(key),
    }));
    return { haRows, metricRows, describe };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [catalog.data, ha.map, integrations.data, t]);

  const panelLabel = (p: Panel) =>
    p.kind === "camera"
      ? (camNames[panelKey(p)] ?? p.camera)
      : p.kind === "events"
        ? t("console.timeline.events.title")
        : (describe.get(`${p.resource}|${p.metric}`)?.title ?? metricLabel(t, p.metric));

  // ---- add / remove ----------------------------------------------------------
  const [picker, setPicker] = useState<PickTab | null>(null);
  const have = useMemo(() => new Set(panels.map(panelKey)), [panels]);
  const toggle = (p: Panel) =>
    setPanels((ps) => (ps.some((x) => panelKey(x) === panelKey(p)) ? ps.filter((x) => panelKey(x) !== panelKey(p)) : [...ps, p]));
  const remove = (key: string) => setPanels((ps) => ps.filter((p) => panelKey(p) !== key));

  // ---- keyboard --------------------------------------------------------------
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (picker || e.metaKey || e.ctrlKey || e.altKey) return;
      if (el && (el.isContentEditable || /^(INPUT|TEXTAREA|SELECT|BUTTON)$/.test(el.tagName))) return;
      if (e.key === " ") {
        e.preventDefault();
        clock.setPaused(!clock.paused);
      } else if (e.key === "ArrowLeft") {
        e.preventDefault();
        clock.seekToTime(clock.selectedRef.current - 10_000);
      } else if (e.key === "ArrowRight" && !clock.following) {
        e.preventDefault();
        clock.seekToTime(clock.selectedRef.current + 10_000);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [picker, clock]);

  const copyLink = async () => {
    const at = Math.round(clock.following ? clock.nowMs : clock.selectedMs);
    const url = `${location.origin}/protect/timeline?t=${at}&p=${encodeURIComponent(encodePanels(panels))}`;
    try {
      await navigator.clipboard.writeText(url);
      toast("success", t("console.timeline.linkCopied"));
    } catch {
      toast("error", t("console.timeline.copyFailed"), url);
    }
  };

  const scrubber = (
    <aside className="u-frame flex w-[136px] shrink-0 flex-col sm:w-[168px]">
      <div className="shrink-0 px-2.5 pt-3">
        <span className="text-fg-muted block text-[13px] leading-[18px] tabular-nums">{fmtDate(clock.selectedMs)}</span>
      </div>
      <ZoomPill zoomIdx={zoomIdx} setZoomIdx={setZoomIdx} />
      <div className="min-h-0 flex-1 pt-3 pb-2">
        <div className="relative h-full" data-testid="scrubber">
          <VerticalTimeline
            selectedMs={clock.selectedMs}
            windowMs={windowMs}
            nowMs={clock.nowMs}
            segments={railSegments}
            events={railEvents}
            live={clock.atLiveEdge}
            following={clock.following}
            playheadFrac={PLAYHEAD_FRAC}
            onScrubTo={clock.scrubToTime}
            onScrubEnd={clock.endScrub}
            onSeekAbs={clock.seekToTime}
            onEventClick={clock.seekToTime}
            overlay={(pct) => signalMarks(marks, pct, clock.seekToTime)}
          />
        </div>
      </div>
    </aside>
  );

  return (
    <div className="relative flex h-full min-h-[560px] gap-2 p-2 sm:gap-3 sm:p-3.5">
      {scrubber}
      <section className="flex min-w-0 flex-1 flex-col gap-2 sm:gap-3">
        <Transport clock={clock} onAdd={() => setPicker("camera")} onCopy={() => void copyLink()} compact={!desktop} />
        <div className="min-h-0 flex-1 overflow-y-auto">
          {panels.length === 0 ? (
            <div className="u-frame">
              <Empty icon={Clock3} title={t("console.timeline.empty.title")}>
                <p>{t("console.timeline.empty.body")}</p>
                <button type="button" className="u-btn-primary mt-4" onClick={() => setPicker("camera")}>
                  <Plus className="size-4" />
                  {t("console.timeline.addPanel")}
                </button>
              </Empty>
            </div>
          ) : (
            <PanelGrid
              panels={panels}
              onChange={(next) => setPanels(() => next)}
              label={panelLabel}
              render={(p, grip) => {
                const key = panelKey(p);
                if (p.kind === "camera")
                  return (
                    <CameraSlot
                      panel={p}
                      grip={grip}
                      nvrName={nvrName(p.nvr)}
                      dayStart={dayStart}
                      today={today}
                      clock={clock}
                      reportCoverage={reportCoverage}
                      reportName={reportName}
                      onRemove={() => remove(key)}
                    />
                  );
                if (p.kind === "events")
                  return (
                    <EventsPanel
                      grip={grip}
                      items={items}
                      clock={clock}
                      signalsHidden={signals.hidden}
                      problems={problems}
                      onRemove={() => remove(key)}
                    />
                  );
                const d = describe.get(`${p.resource}|${p.metric}`);
                return (
                  <ReadoutPanel
                    grip={grip}
                    resource={p.resource}
                    metric={p.metric}
                    unit={d?.unit ?? ""}
                    binary={d?.binary ?? p.metric === "state"}
                    title={d?.title ?? p.resource.split("/").pop() ?? p.resource}
                    sub={d?.sub ?? metricLabel(t, p.metric)}
                    clock={clock}
                    onRemove={() => remove(key)}
                  />
                );
              }}
            />
          )}
        </div>
      </section>
      <AddPanel
        open={picker !== null}
        onClose={() => setPicker(null)}
        tab={picker ?? "camera"}
        onTab={setPicker}
        nvrs={nvrs.list}
        haRows={haRows}
        metricRows={metricRows}
        catalogLoading={catalog.isLoading || ha.loading}
        have={have}
        onToggle={toggle}
        signalsHidden={signals.hidden}
      />
    </div>
  );
}

/** A camera panel with its own camera list and coverage queries. */
function CameraSlot({
  panel,
  grip,
  nvrName,
  dayStart,
  today,
  clock,
  reportCoverage,
  reportName,
  onRemove,
}: {
  panel: Extract<Panel, { kind: "camera" }>;
  grip: React.ReactNode;
  nvrName: string;
  dayStart: number;
  today: boolean;
  clock: ScrubClock;
  reportCoverage: (key: string, ranges: NvrRange[] | undefined) => void;
  reportName: (key: string, name: string) => void;
  onRemove: () => void;
}) {
  const key = panelKey(panel);
  const cams = useNvrCameras(panel.nvr);
  const camera: ApertureCamera | undefined = cams.data?.find((c) => c.id === panel.camera);
  const records = camera?.recordingExpected === true;
  const cov = useCoverage(panel.nvr, panel.camera, dayStart, records, today);
  useEffect(() => {
    reportCoverage(key, records ? cov.data : undefined);
  }, [key, records, cov.data, reportCoverage]);
  useEffect(() => () => reportCoverage(key, undefined), [key, reportCoverage]);
  useEffect(() => {
    if (camera) reportName(key, camera.name);
  }, [key, camera, reportName]);
  return (
    <CameraPanel
      grip={grip}
      nvr={panel.nvr}
      nvrName={nvrName}
      cameraId={panel.camera}
      camera={camera}
      camerasLoading={cams.isLoading}
      camerasError={cams.error}
      coverage={cov.data}
      coverageError={cov.error}
      clock={clock}
      dayStart={dayStart}
      today={today}
      onRemove={onRemove}
    />
  );
}

/** The −/slider/+ pill under the date (screenshot 38: 28px tall, 10px inset). */
function ZoomPill({ zoomIdx, setZoomIdx }: { zoomIdx: number; setZoomIdx: (fn: (i: number) => number) => void }) {
  const { t } = useTranslation();
  return (
    <div className="mx-2.5 mt-2 flex h-7 shrink-0 items-center gap-2 rounded-full bg-white/[0.05] px-2.5">
      <button
        type="button"
        onClick={() => setZoomIdx((i) => i - 1)}
        className="text-fg-muted hover:text-fg grid h-5 w-4 cursor-pointer place-items-center text-sm leading-none"
        aria-label={t("console.timeline.zoomOut")}
        title={t("console.timeline.zoomOut")}
      >
        −
      </button>
      <input
        type="range"
        min={0}
        max={ZOOMS.length - 1}
        step={1}
        value={zoomIdx}
        onChange={(e) => {
          const v = Number(e.target.value);
          setZoomIdx(() => v);
        }}
        className="protect-zoom min-w-0 flex-1"
        aria-label={t("console.timeline.zoom")}
      />
      <button
        type="button"
        onClick={() => setZoomIdx((i) => i + 1)}
        className="text-fg-muted hover:text-fg grid h-5 w-4 cursor-pointer place-items-center text-sm leading-none"
        aria-label={t("console.timeline.zoomIn")}
        title={t("console.timeline.zoomIn")}
      >
        +
      </button>
    </div>
  );
}

/** Time of the playhead, the transport and the page actions. */
function Transport({ clock, onAdd, onCopy, compact }: { clock: ScrubClock; onAdd: () => void; onCopy: () => void; compact: boolean }) {
  const { t } = useTranslation();
  const at = clock.following ? clock.nowMs : clock.selectedMs;
  const playing = !clock.following && !clock.paused;
  return (
    <div className="u-frame flex h-12 shrink-0 items-center gap-1 px-2 sm:gap-2 sm:px-3">
      <div className="flex min-w-0 items-baseline gap-2">
        <span className="text-fg text-[13px] font-semibold tabular-nums sm:text-[15px]" data-testid="clock-time">
          {fmtTimeSec(at)}
        </span>
        {!compact && <span className="text-fg-muted truncate text-[13px]">{fmtDate(at)}</span>}
      </div>
      <div className="mx-auto flex items-center gap-1">
        <button
          type="button"
          className="u-btn-icon max-sm:hidden"
          onClick={() => clock.seekToTime(clock.selectedRef.current - 10_000)}
          aria-label={t("console.timeline.back10")}
          title={t("console.timeline.back10")}
        >
          <RotateCcw className="size-4" />
        </button>
        <button
          type="button"
          className="u-btn-icon text-fg"
          onClick={() => clock.setPaused(playing || clock.following)}
          aria-label={playing || clock.following ? t("console.timeline.pause") : t("console.timeline.play")}
          title={playing || clock.following ? t("console.timeline.pause") : t("console.timeline.play")}
        >
          {playing || clock.following ? <Pause className="size-[18px] fill-current" /> : <Play className="size-[18px] fill-current" />}
        </button>
        {!clock.following && (
          <button
            type="button"
            className="u-btn-icon max-sm:hidden"
            onClick={() => clock.seekToTime(clock.selectedRef.current + 10_000)}
            aria-label={t("console.timeline.forward10")}
            title={t("console.timeline.forward10")}
          >
            <RotateCw className="size-4" />
          </button>
        )}
        <button
          type="button"
          onClick={clock.goLive}
          aria-pressed={clock.following}
          className={cn(
            "inline-flex h-7 cursor-pointer sm:ml-1 items-center gap-1.5 rounded-md px-2.5 text-[12px] font-semibold tracking-wide",
            clock.following ? "bg-brand-solid text-white" : "text-fg-muted hover:text-fg bg-white/[0.06]",
          )}
        >
          <span className={cn("size-1.5 rounded-full", clock.following ? "u-rec-pulse bg-white" : "bg-rec")} />
          {t("console.timeline.live")}
        </button>
      </div>
      <button type="button" className="u-btn-icon max-sm:hidden" onClick={onCopy} aria-label={t("console.timeline.copyLink")} title={t("console.timeline.copyLink")}>
        <Link2 className="size-4" />
      </button>
      <button type="button" className="u-btn-primary h-8 px-2 sm:px-3" onClick={onAdd} aria-label={t("console.timeline.addPanel")}>
        <Plus className="size-4" />
        {!compact && t("console.timeline.addPanel")}
      </button>
    </div>
  );
}
