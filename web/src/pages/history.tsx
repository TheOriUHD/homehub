import { useCallback, useMemo, useState } from "react";
import { useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import {
  AlertTriangle,
  BellPlus,
  ChartSpline,
  ChevronDown,
  ChevronRight,
  Eye,
  EyeOff,
  Plus,
  Search,
  Sparkles,
  X,
} from "lucide-react";
import { api, unwrap, isApiError, type MetricSeriesInfo } from "@/lib/api";
import type { components } from "@/lib/schema";
import { useAuth } from "@/lib/auth";
import { formatMetricValue } from "@/lib/metrics";
import { cn } from "@/lib/utils";
import {
  MultiSeriesChart,
  type ChartSeries,
  type EventMarker,
  type MultiSeriesPoint,
} from "@/components/multi-series-chart";
import { AlertRuleEditor } from "@/pages/alerts";
import { Card, CardBody, CardHeader } from "@/ui/card";
import { Button } from "@/ui/button";
import { Input } from "@/ui/input";
import { PageHeader } from "@/ui/page-header";
import { EmptyState, ErrorState } from "@/ui/states";
import { Skeleton, SkeletonRows } from "@/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { Tooltip } from "@/ui/tooltip";
import { useToast } from "@/ui/toast";

type MetricPreset = components["schemas"]["MetricPreset"];

const MAX_SERIES = 6;

const TIMEFRAMES = ["1h", "6h", "24h", "7d", "30d"] as const;
type Timeframe = (typeof TIMEFRAMES)[number];

const SPAN_MS: Record<Timeframe, number> = {
  "1h": 3_600_000,
  "6h": 6 * 3_600_000,
  "24h": 24 * 3_600_000,
  "7d": 7 * 86_400_000,
  "30d": 30 * 86_400_000,
};

/** A series counts as live when it recorded within this window. */
const LIVE_MS = 6 * 3_600_000;

type SelectedSeries = {
  resource: string;
  metric: string;
  unit: string;
  /** Palette slot 1..6, assigned in pick order, kept until removed. */
  colorIdx: number;
};

const seriesKey = (resource: string, metric: string) => `${resource}|${metric}`;

/** Series group = first two resource path segments, e.g. "proxmox/<id>". */
function groupPrefix(resource: string): string {
  return resource.split("/").slice(0, 2).join("/");
}

/** The metric's label in the UI language, the server's English label as fallback. */
function metricName(
  t: TFunction,
  info: Pick<MetricSeriesInfo, "metric" | "metricLabel">,
): string {
  return t(`history.metrics.${info.metric}`, {
    defaultValue: info.metricLabel ?? info.metric.replaceAll("_", " "),
  });
}

/** "web-01 · CPU", or "Switch · Temperature" for a metric of the system itself. */
function seriesLabel(
  t: TFunction,
  info: MetricSeriesInfo | undefined,
  sel: SelectedSeries,
): string {
  const metric = metricName(t, info ?? { metric: sel.metric });
  const owner = info?.itemName ?? info?.systemName ?? groupPrefix(sel.resource);
  return `${owner} · ${metric}`;
}

function isLive(info: MetricSeriesInfo): boolean {
  return (
    !!info.lastSeen && Date.now() - new Date(info.lastSeen).getTime() < LIVE_MS
  );
}

export function HistoryPage() {
  const { t } = useTranslation();
  const toast = useToast();
  const { can } = useAuth();
  const queryClient = useQueryClient();

  const catalog = useQuery({
    queryKey: ["metrics", "series"],
    queryFn: async () => unwrap(await api.GET("/metrics/series")),
    staleTime: 60_000,
  });
  const presets = useQuery({
    queryKey: ["metrics", "presets"],
    queryFn: async () => unwrap(await api.GET("/metrics/presets")),
    staleTime: 60_000,
  });

  const [selected, setSelected] = useState<SelectedSeries[]>([]);
  const [hidden, setHidden] = useState<ReadonlySet<string>>(new Set());
  const [timeframe, setTimeframe] = useState<Timeframe>("24h");
  const [pickerOpen, setPickerOpen] = useState(false);
  const [scrub, setScrub] = useState<{ ts: number; pinned: boolean } | null>(
    null,
  );
  const [alertPrefill, setAlertPrefill] = useState<{
    resource: string;
    metric: string;
  } | null>(null);

  const range = useMemo(() => {
    const to = Date.now();
    return {
      from: new Date(to - SPAN_MS[timeframe]).toISOString(),
      to: new Date(to).toISOString(),
    };
  }, [timeframe]);

  const infoByKey = useMemo(
    () =>
      new Map(
        (catalog.data ?? []).map((i) => [seriesKey(i.resource, i.metric), i]),
      ),
    [catalog.data],
  );

  const seriesResults = useQueries({
    queries: selected.map((sel) => ({
      queryKey: [
        "metrics",
        "history",
        sel.resource,
        sel.metric,
        range.from,
        range.to,
      ],
      queryFn: async () =>
        unwrap(
          await api.GET("/metrics/query", {
            params: {
              query: {
                resource: sel.resource,
                metric: sel.metric,
                from: range.from,
                to: range.to,
              },
            },
          }),
        ),
      staleTime: 60_000,
    })),
    combine: (results) => ({
      points: results.map((r) => r.data?.points ?? null),
      loading: results.map((r) => r.isLoading),
      failed: results.map((r) => r.isError),
    }),
  });

  // Audit entries under the selected series' systems become event markers.
  // Users without audit access simply see no markers.
  const prefixes = useMemo(
    () => [...new Set(selected.map((s) => groupPrefix(s.resource)))],
    [selected],
  );
  const auditResults = useQueries({
    queries: prefixes.map((prefix) => ({
      queryKey: ["history", "audit", prefix, range.from, range.to],
      queryFn: async () => {
        try {
          const res = unwrap(
            await api.GET("/audit", {
              params: {
                query: {
                  resource: prefix,
                  from: range.from,
                  to: range.to,
                  limit: 100,
                },
              },
            }),
          );
          return res.entries;
        } catch (err) {
          if (isApiError(err) && err.status === 403) return [];
          throw err;
        }
      },
      retry: false,
      staleTime: 60_000,
    })),
    combine: (results) => results.map((r) => r.data ?? null),
  });

  const eventMarkers = useMemo((): EventMarker[] => {
    const markers = auditResults
      .flatMap((entries) => entries ?? [])
      .map((e) => ({
        ts: new Date(e.ts).getTime(),
        label: e.actorName ? `${e.action} · ${e.actorName}` : e.action,
      }))
      .sort((a, b) => a.ts - b.ts);
    return markers.slice(-100);
  }, [auditResults]);

  const allSeries = useMemo(
    (): ChartSeries[] =>
      selected.map((sel, i) => ({
        key: seriesKey(sel.resource, sel.metric),
        label: seriesLabel(
          t,
          infoByKey.get(seriesKey(sel.resource, sel.metric)),
          sel,
        ),
        unit: sel.unit,
        color: `--hh-series-${sel.colorIdx}`,
        points: (seriesResults.points[i] ?? []).map((p) => ({
          ts: new Date(p.ts).getTime(),
          value: p.avg,
        })),
      })),
    [selected, seriesResults, infoByKey, t],
  );
  const stats = useMemo(
    (): (Stats | null)[] =>
      seriesResults.points.map((pts) => {
        if (!pts || pts.length === 0) return null;
        let min = Infinity;
        let max = -Infinity;
        let sum = 0;
        for (const p of pts) {
          min = Math.min(min, p.min);
          max = Math.max(max, p.max);
          sum += p.avg;
        }
        return {
          min,
          max,
          avg: sum / pts.length,
          latest: pts[pts.length - 1].avg,
        };
      }),
    [seriesResults.points],
  );
  const chartSeries = useMemo(
    () => allSeries.filter((s) => !hidden.has(s.key)),
    [allSeries, hidden],
  );

  const addSeries = (info: {
    resource: string;
    metric: string;
    unit: string;
  }) => {
    const key = seriesKey(info.resource, info.metric);
    if (selected.some((s) => seriesKey(s.resource, s.metric) === key)) return;
    if (selected.length >= MAX_SERIES) {
      toast(
        "info",
        t("history.maxSeriesTitle"),
        t("history.maxSeriesBody", { max: MAX_SERIES }),
      );
      return;
    }
    setSelected((prev) => {
      const used = new Set(prev.map((s) => s.colorIdx));
      let colorIdx = 1;
      while (used.has(colorIdx)) colorIdx++;
      return [
        ...prev,
        {
          resource: info.resource,
          metric: info.metric,
          unit: info.unit,
          colorIdx,
        },
      ];
    });
  };

  const removeSeries = (key: string) => {
    setSelected((prev) =>
      prev.filter((s) => seriesKey(s.resource, s.metric) !== key),
    );
    setHidden((prev) => {
      const next = new Set(prev);
      next.delete(key);
      return next;
    });
  };

  const toggleSeries = (info: MetricSeriesInfo) => {
    const key = seriesKey(info.resource, info.metric);
    if (selected.some((s) => seriesKey(s.resource, s.metric) === key))
      removeSeries(key);
    else addSeries(info);
  };

  const toggleHidden = (key: string) =>
    setHidden((prev) => {
      const next = new Set(prev);
      if (!next.delete(key)) next.add(key);
      return next;
    });

  /** A preset replaces the chart; series the catalog no longer has are skipped. */
  const applyPreset = (preset: MetricPreset) => {
    const next: SelectedSeries[] = [];
    for (const ref of preset.series) {
      const info = infoByKey.get(seriesKey(ref.resource, ref.metric));
      if (!info || next.length >= MAX_SERIES) continue;
      next.push({
        resource: info.resource,
        metric: info.metric,
        unit: info.unit,
        colorIdx: next.length + 1,
      });
    }
    setSelected(next);
    setHidden(new Set());
    setScrub(null);
  };

  const handleScrub = useCallback((ts: number | null) => {
    setScrub((prev) => {
      if (prev?.pinned) return prev;
      if (ts == null) return prev == null ? prev : null;
      return prev?.ts === ts ? prev : { ts, pinned: false };
    });
  }, []);

  const handlePin = useCallback((ts: number) => {
    setScrub((prev) =>
      prev?.pinned && prev.ts === ts
        ? { ts, pinned: false }
        : { ts, pinned: true },
    );
  }, []);

  const anyLoading = seriesResults.loading.some(Boolean);
  const anyFailed = seriesResults.failed.some(Boolean);
  const anyData = chartSeries.some((s) => s.points.length > 0);
  const presetList = presets.data ?? [];

  const timeframes = (
    <div className="border-edge bg-surface inline-flex rounded-md border p-0.5">
      {TIMEFRAMES.map((tf) => (
        <button
          key={tf}
          type="button"
          aria-pressed={timeframe === tf}
          onClick={() => setTimeframe(tf)}
          className={cn(
            "cursor-pointer rounded-sm px-2 py-1 text-sm font-medium tabular-nums transition-colors",
            timeframe === tf
              ? "bg-accent-soft text-accent-soft-fg"
              : "text-fg-muted hover:text-fg",
          )}
        >
          {t(`history.timeframe.${tf}`)}
        </button>
      ))}
    </div>
  );

  return (
    <div>
      <PageHeader
        title={t("history.title")}
        context={t("history.subtitle")}
        actions={timeframes}
      />

      {catalog.isLoading ? (
        <Card>
          <SkeletonRows rows={5} className="p-4" />
        </Card>
      ) : catalog.isError ? (
        <Card>
          <ErrorState
            error={catalog.error}
            onRetry={() => void catalog.refetch()}
          />
        </Card>
      ) : (catalog.data ?? []).length === 0 ? (
        <Card>
          <EmptyState
            icon={ChartSpline}
            title={t("history.emptyCatalog.title")}
          />
        </Card>
      ) : (
        <div className="flex flex-col gap-4 lg:flex-row lg:items-start">
          <div className="min-w-0 flex-1 space-y-4">
            {anyFailed && (
              <div
                className="bg-danger-soft text-danger-soft-fg flex items-center gap-2 rounded-lg px-3 py-2 text-sm"
                role="alert"
              >
                <AlertTriangle className="size-4 shrink-0" />
                <span className="flex-1">{t("history.partialError")}</span>
                <Button
                  size="sm"
                  variant="secondary"
                  onClick={() =>
                    void queryClient.invalidateQueries({
                      queryKey: ["metrics", "history"],
                    })
                  }
                >
                  {t("common.retry")}
                </Button>
              </div>
            )}

            <Card>
              <CardBody>
                {selected.length === 0 ? (
                  <StarterState
                    presets={presetList}
                    onApply={applyPreset}
                    onBrowse={() => setPickerOpen(true)}
                  />
                ) : anyLoading && !anyData ? (
                  <Skeleton style={{ height: 300 }} />
                ) : !anyData ? (
                  <EmptyState
                    icon={ChartSpline}
                    title={
                      chartSeries.length === 0
                        ? t("history.allHidden")
                        : t("history.noData.title")
                    }
                  />
                ) : (
                  <MultiSeriesChart
                    series={chartSeries}
                    eventMarkers={eventMarkers}
                    range={{
                      from: new Date(range.from).getTime(),
                      to: new Date(range.to).getTime(),
                    }}
                    height={320}
                    onScrub={handleScrub}
                    onScrubPin={handlePin}
                  />
                )}
              </CardBody>
            </Card>

            {selected.length > 0 && (
              <CompareTable
                scrub={scrub}
                timeframe={timeframe}
                series={allSeries}
                stats={stats}
                selected={selected}
                hidden={hidden}
                infoByKey={infoByKey}
                canConfigure={(resource) => can(resource, "configure")}
                onUnpin={() => setScrub(null)}
                onToggleHidden={toggleHidden}
                onRemove={removeSeries}
                onAddAlert={(resource, metric) =>
                  setAlertPrefill({ resource, metric })
                }
              />
            )}
          </div>

          <div className="space-y-3 lg:w-80 lg:shrink-0">
            <div className="lg:hidden">
              <Button
                variant="secondary"
                className="w-full justify-between"
                aria-expanded={pickerOpen}
                onClick={() => setPickerOpen((v) => !v)}
              >
                {t("history.picker.toggle", {
                  count: selected.length,
                  max: MAX_SERIES,
                })}
                <ChevronDown
                  className={cn(
                    "size-4 transition-transform",
                    pickerOpen && "rotate-180",
                  )}
                />
              </Button>
            </div>
            <MetricBrowser
              className={cn(!pickerOpen && "hidden lg:block")}
              catalog={catalog.data ?? []}
              presets={presetList}
              selected={selected}
              onToggle={toggleSeries}
              onPreset={applyPreset}
            />
          </div>
        </div>
      )}

      <AlertRuleEditor
        open={alertPrefill !== null}
        onOpenChange={(open) => !open && setAlertPrefill(null)}
        rule={null}
        prefill={alertPrefill ?? undefined}
        catalog={catalog.data ?? []}
      />
    </div>
  );
}

function presetName(t: TFunction, p: MetricPreset): string {
  const label = t(`history.presets.${p.key}`, { defaultValue: p.label });
  return p.systemName ? `${p.systemName} · ${label}` : label;
}

/** The empty chart: one-click starter plus the other ready-made sets. */
function StarterState({
  presets,
  onApply,
  onBrowse,
}: {
  presets: MetricPreset[];
  onApply: (p: MetricPreset) => void;
  onBrowse: () => void;
}) {
  const { t } = useTranslation();
  const starter = presets.find((p) => p.starter);
  const others = presets.filter((p) => !p.starter).slice(0, 8);
  return (
    <div className="flex flex-col items-center gap-4 px-4 py-10 text-center">
      <ChartSpline className="text-fg-subtle size-8" />
      <div className="space-y-1">
        <p className="text-fg text-sm font-medium">
          {t("history.start.title")}
        </p>
        <p className="text-fg-muted text-sm">
          {t("history.start.hint", { max: MAX_SERIES })}
        </p>
      </div>
      <div className="flex flex-wrap justify-center gap-2">
        {starter && (
          <Button onClick={() => onApply(starter)}>
            <Sparkles className="size-4" />
            {t("history.start.starter")}
          </Button>
        )}
        <div className="lg:hidden">
          <Button variant="secondary" onClick={onBrowse}>
            <Plus className="size-4" />
            {t("history.picker.title")}
          </Button>
        </div>
      </div>
      {others.length > 0 && (
        <div className="flex max-w-2xl flex-wrap justify-center gap-1.5">
          {others.map((p) => (
            <PresetChip key={p.id} preset={p} onApply={onApply} />
          ))}
        </div>
      )}
    </div>
  );
}

function PresetChip({
  preset,
  onApply,
}: {
  preset: MetricPreset;
  onApply: (p: MetricPreset) => void;
}) {
  const { t } = useTranslation();
  return (
    <button
      type="button"
      onClick={() => onApply(preset)}
      className="border-edge text-fg-muted hover:text-fg hover:bg-surface-hover cursor-pointer rounded-md border px-2.5 py-1 text-xs transition-colors"
    >
      {presetName(t, preset)}
    </button>
  );
}

type BrowserItem = {
  key: string;
  name: string;
  system: boolean;
  live: boolean;
  entries: MetricSeriesInfo[];
};
type BrowserGroup = {
  key: string;
  name: string;
  live: number;
  items: BrowserItem[];
};

/** Always-open metric browser: search, ready-made sets, systems › items › metrics. */
function MetricBrowser({
  className,
  catalog,
  presets,
  selected,
  onToggle,
  onPreset,
}: {
  className?: string;
  catalog: MetricSeriesInfo[];
  presets: MetricPreset[];
  selected: SelectedSeries[];
  onToggle: (info: MetricSeriesInfo) => void;
  onPreset: (p: MetricPreset) => void;
}) {
  const { t } = useTranslation();
  const [q, setQ] = useState("");
  const [showInactive, setShowInactive] = useState(false);
  const [open, setOpen] = useState<ReadonlySet<string>>(new Set());

  const needle = q.trim().toLowerCase();
  const inactiveCount = useMemo(
    () => catalog.filter((i) => !isLive(i)).length,
    [catalog],
  );

  const groups = useMemo((): BrowserGroup[] => {
    const byGroup = new Map<string, BrowserGroup>();
    for (const info of catalog) {
      const live = isLive(info);
      if (!live && !showInactive && !needle) continue;
      const system = info.systemName ?? groupPrefix(info.resource);
      const item = info.itemName ?? t("history.picker.systemItem");
      const metric = metricName(t, info);
      if (
        needle &&
        ![system, item, metric, info.metric].some((s) =>
          s.toLowerCase().includes(needle),
        )
      )
        continue;
      const gKey = groupPrefix(info.resource);
      let g = byGroup.get(gKey);
      if (!g)
        byGroup.set(
          gKey,
          (g = { key: gKey, name: system, live: 0, items: [] }),
        );
      const iKey = info.itemName ? info.resource : gKey;
      let it = g.items.find((x) => x.key === iKey);
      if (!it)
        g.items.push(
          (it = {
            key: iKey,
            name: item,
            system: !info.itemName,
            live: false,
            entries: [],
          }),
        );
      it.entries.push(info);
      if (live) {
        it.live = true;
        g.live++;
      }
    }
    const groups = [...byGroup.values()];
    for (const g of groups) {
      g.items.sort(
        (a, b) =>
          Number(b.system) - Number(a.system) ||
          Number(b.live) - Number(a.live) ||
          a.name.localeCompare(b.name, undefined, { numeric: true }),
      );
    }
    return groups.sort(
      (a, b) =>
        Number(b.live > 0) - Number(a.live > 0) || a.name.localeCompare(b.name),
    );
  }, [catalog, needle, showInactive, t]);

  const selectedColor = (info: MetricSeriesInfo) =>
    selected.find(
      (s) => s.resource === info.resource && s.metric === info.metric,
    )?.colorIdx;

  const others = presets.filter((p) => !p.starter);

  return (
    <Card className={className}>
      <CardHeader
        title={t("history.picker.title")}
        description={t("history.picker.hint", {
          count: selected.length,
          max: MAX_SERIES,
        })}
      />
      <div className="border-edge space-y-2 border-b px-3 pb-3">
        <div className="relative">
          <Search className="text-fg-subtle absolute top-1/2 left-2 size-4 -translate-y-1/2" />
          <Input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder={t("history.picker.search")}
            aria-label={t("history.picker.search")}
            className="h-8 pl-7"
          />
        </div>
        {!needle && others.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {others.slice(0, 6).map((p) => (
              <PresetChip key={p.id} preset={p} onApply={onPreset} />
            ))}
          </div>
        )}
      </div>
      <CardBody className="max-h-[32rem] space-y-1 overflow-y-auto px-2 py-2 lg:max-h-[62vh]">
        {groups.length === 0 && (
          <p className="text-fg-muted px-2 py-4 text-center text-sm">
            {t("history.picker.noMatch")}
          </p>
        )}
        {groups.map((g) => {
          // Searching opens everything; otherwise small systems start open.
          const isOpen =
            needle !== "" || open.has(g.key) !== g.items.length <= 4;
          const Chevron = isOpen ? ChevronDown : ChevronRight;
          return (
            <div key={g.key}>
              <button
                type="button"
                className="text-fg hover:bg-surface-hover flex w-full cursor-pointer items-center gap-1 rounded-md px-2 py-1.5 text-sm font-medium transition-colors"
                aria-expanded={isOpen}
                onClick={() =>
                  setOpen((prev) => {
                    const next = new Set(prev);
                    if (!next.delete(g.key)) next.add(g.key);
                    return next;
                  })
                }
              >
                <Chevron className="text-fg-subtle size-4 shrink-0" />
                <span className="min-w-0 flex-1 truncate text-left">
                  {g.name}
                </span>
                <span className="text-fg-subtle text-xs tabular-nums">
                  {g.items.length}
                </span>
              </button>
              {isOpen && (
                <ul className="space-y-1.5 py-1 pr-1 pl-7">
                  {g.items.map((it) => (
                    <li key={it.key}>
                      <div
                        className={cn(
                          "truncate text-xs",
                          it.live ? "text-fg-muted" : "text-fg-subtle",
                        )}
                      >
                        {it.name}
                        {!it.live && (
                          <span className="ml-1">
                            · {t("history.picker.inactive")}
                          </span>
                        )}
                      </div>
                      <div className="mt-1 flex flex-wrap gap-1">
                        {it.entries.map((info) => {
                          const color = selectedColor(info);
                          return (
                            <button
                              key={info.metric}
                              type="button"
                              aria-pressed={color !== undefined}
                              onClick={() => onToggle(info)}
                              className={cn(
                                "inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2 py-0.5 text-xs transition-colors",
                                color !== undefined
                                  ? "border-accent bg-accent-soft text-accent-soft-fg"
                                  : "border-edge text-fg hover:bg-surface-hover",
                              )}
                            >
                              {color !== undefined ? (
                                <span
                                  aria-hidden
                                  className="size-2 rounded-sm"
                                  style={{
                                    background: `var(--hh-series-${color})`,
                                  }}
                                />
                              ) : (
                                <Plus
                                  aria-hidden
                                  className="text-fg-subtle size-3"
                                />
                              )}
                              {metricName(t, info)}
                            </button>
                          );
                        })}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          );
        })}
        {!needle && inactiveCount > 0 && (
          <button
            type="button"
            onClick={() => setShowInactive((v) => !v)}
            className="text-fg-muted hover:text-fg w-full cursor-pointer px-2 py-2 text-left text-xs"
          >
            {showInactive
              ? t("history.picker.hideInactive")
              : t("history.picker.showInactive", { count: inactiveCount })}
          </button>
        )}
      </CardBody>
    </Card>
  );
}

/** Latest sample at or before the scrub time — never a future value. */
function valueAt(points: MultiSeriesPoint[], ts: number): number | null {
  let best: number | null = null;
  for (const p of points) {
    if (p.ts > ts) break;
    best = p.value;
  }
  return best;
}

type Stats = { min: number; avg: number; max: number; latest: number };

/**
 * CompareTable is one row per picked series: the latest value (or the value
 * at the hovered or pinned moment), min, average and max over the timeframe,
 * plus hide, alert and remove.
 */
function CompareTable({
  scrub,
  timeframe,
  series,
  stats,
  selected,
  hidden,
  infoByKey,
  canConfigure,
  onUnpin,
  onToggleHidden,
  onRemove,
  onAddAlert,
}: {
  scrub: { ts: number; pinned: boolean } | null;
  timeframe: Timeframe;
  series: ChartSeries[];
  stats: (Stats | null)[];
  selected: SelectedSeries[];
  hidden: ReadonlySet<string>;
  infoByKey: Map<string, MetricSeriesInfo>;
  canConfigure: (resource: string) => boolean;
  onUnpin: () => void;
  onToggleHidden: (key: string) => void;
  onRemove: (key: string) => void;
  onAddAlert: (resource: string, metric: string) => void;
}) {
  const { t } = useTranslation();

  const time = scrub
    ? new Date(scrub.ts).toLocaleString(
        undefined,
        SPAN_MS[timeframe] > 86_400_000
          ? { dateStyle: "medium", timeStyle: "short" }
          : { timeStyle: "short" },
      )
    : null;
  const fmt = (unit: string, v: number | null | undefined) =>
    v == null ? "-" : formatMetricValue(unit, v);

  return (
    <Card>
      <CardHeader
        title={t("history.compare.title")}
        description={time ? undefined : t("history.scrub.hint")}
        actions={
          scrub?.pinned ? (
            <Button size="sm" variant="ghost" onClick={onUnpin}>
              <X className="size-4" />
              {t("history.scrub.unpin")}
            </Button>
          ) : undefined
        }
      />
      <CardBody className="overflow-x-auto px-0 py-0">
        <Table>
          <THead>
            <TR>
              <TH>{t("history.compare.series")}</TH>
              <TH className="text-right">
                {time
                  ? t("history.compare.at", { time })
                  : t("history.compare.latest")}
              </TH>
              <TH className="text-right">{t("history.compare.min")}</TH>
              <TH className="text-right">{t("history.compare.avg")}</TH>
              <TH className="text-right">{t("history.compare.max")}</TH>
              <TH className="w-0" />
            </TR>
          </THead>
          <TBody>
            {series.map((s, i) => {
              const sel = selected[i];
              const info = infoByKey.get(s.key);
              const st = stats[i];
              const off = hidden.has(s.key);
              const now = scrub ? valueAt(s.points, scrub.ts) : st?.latest;
              return (
                <TR key={s.key} className={cn(off && "opacity-50")}>
                  <TD>
                    <div className="flex min-w-0 items-center gap-2">
                      <span
                        aria-hidden
                        className="size-2.5 shrink-0 rounded-sm"
                        style={{ background: `var(${s.color})` }}
                      />
                      <div className="min-w-0">
                        <div className="text-fg truncate text-sm">
                          {s.label}
                        </div>
                        {info?.systemName && info.itemName && (
                          <div className="text-fg-subtle truncate text-xs">
                            {info.systemName}
                          </div>
                        )}
                      </div>
                    </div>
                  </TD>
                  <TD className="text-fg text-right text-sm font-medium tabular-nums">
                    {fmt(s.unit, now)}
                  </TD>
                  <TD className="text-fg-muted text-right text-sm tabular-nums">
                    {fmt(s.unit, st?.min)}
                  </TD>
                  <TD className="text-fg-muted text-right text-sm tabular-nums">
                    {fmt(s.unit, st?.avg)}
                  </TD>
                  <TD className="text-fg-muted text-right text-sm tabular-nums">
                    {fmt(s.unit, st?.max)}
                  </TD>
                  <TD>
                    <div className="flex justify-end">
                      <Tooltip
                        label={
                          off
                            ? t("history.compare.show")
                            : t("history.compare.hide")
                        }
                      >
                        <Button
                          size="sm"
                          variant="ghost"
                          aria-label={
                            off
                              ? t("history.compare.show")
                              : t("history.compare.hide")
                          }
                          onClick={() => onToggleHidden(s.key)}
                        >
                          {off ? (
                            <EyeOff className="size-4" />
                          ) : (
                            <Eye className="size-4" />
                          )}
                        </Button>
                      </Tooltip>
                      {canConfigure(sel.resource) && (
                        <Tooltip label={t("history.scrub.addAlert")}>
                          <Button
                            size="sm"
                            variant="ghost"
                            aria-label={t("history.scrub.addAlert")}
                            onClick={() => onAddAlert(sel.resource, sel.metric)}
                          >
                            <BellPlus className="size-4" />
                          </Button>
                        </Tooltip>
                      )}
                      <Tooltip label={t("history.compare.remove")}>
                        <Button
                          size="sm"
                          variant="ghost"
                          aria-label={t("history.compare.remove")}
                          onClick={() => onRemove(s.key)}
                        >
                          <X className="size-4" />
                        </Button>
                      </Tooltip>
                    </div>
                  </TD>
                </TR>
              );
            })}
          </TBody>
        </Table>
      </CardBody>
    </Card>
  );
}
