// The side panel a row opens, as UniFi Network's device panel (screenshot 53):
// a header card (icon, name, status pill, "Connected To"), one blue outlined
// button to the full page, then filled cards of label/value rows on a 35.5px
// pitch. Measured there: cards 16px in from the panel edge, 16px apart,
// 18px padding, 8px radius on #1d1f20.
import { useState, type ReactNode } from "react";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useQueries, useQuery } from "@tanstack/react-query";
import { ChartColumn, type LucideIcon } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { formatMetricValue } from "@/lib/metrics";
import { cn } from "@/lib/utils";
import { Pill, RANGE_MS, Segmented, type PanelTab, type Range, type Tone } from "../ui";
import { FleetChart } from "./fleet-chart";

/**
 * usePanelId keeps the open panel in the address (?id=), so a panel can be
 * linked and the back button closes it. Replace, not push, while switching rows.
 */
export function usePanelId(): [string | undefined, (id: string | undefined) => void] {
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as { id?: string };
  const set = (id: string | undefined) =>
    void navigate({
      search: ((prev: Record<string, unknown>) => ({ ...prev, id })) as never,
      replace: search.id !== undefined && id !== undefined,
    });
  return [search.id, set];
}

/** The panel's open tab; it falls back to the first tab when the row changes to one without it. */
export function usePanelTab(tabs: PanelTab[]): [string, (id: string) => void] {
  const [tab, setTab] = useState("overview");
  return [tabs.some((x) => x.id === tab) ? tab : (tabs[0]?.id ?? "overview"), setTab];
}

export function PanelCard({ children, className }: { children: ReactNode; className?: string }) {
  return <section className={cn("rounded-lg bg-[#1d1f20] p-[18px]", className)}>{children}</section>;
}

/** The header card: icon, name, status pill, and the line under it. */
export function PanelHeader({
  icon: Icon,
  name,
  status,
  tone,
  sub,
  children,
}: {
  icon: LucideIcon;
  name: string;
  status: string;
  tone: Tone;
  sub?: ReactNode;
  children?: ReactNode;
}) {
  const pill = tone === "ok" ? "green" : tone === "warn" ? "orange" : tone === "bad" ? "red" : tone === "info" ? "blue" : "gray";
  return (
    <PanelCard>
      <div className="flex items-center gap-3.5">
        <span className="bg-ink-700 text-fg-muted grid size-10 shrink-0 place-items-center rounded-lg">
          <Icon className="size-5" />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <span className="text-fg truncate text-sm font-semibold">{name}</span>
            <Pill tone={pill} className="shrink-0">
              {status}
            </Pill>
          </div>
          {sub && <div className="text-fg-muted mt-0.5 truncate text-sm">{sub}</div>}
        </div>
      </div>
      {children}
    </PanelCard>
  );
}

/** The blue outlined button to the full page ("AirView" in UniFi). */
export function OpenButton({ to, children }: { to: string; children: ReactNode }) {
  return (
    <Link to={to} className="u-btn-outline mt-[18px] h-9 w-full font-normal">
      {children}
    </Link>
  );
}

export type Fact = { label: ReactNode; value: ReactNode; tone?: Tone; title?: string };

const toneCls: Record<Tone, string> = {
  ok: "text-online",
  warn: "text-warn",
  bad: "text-danger",
  off: "text-fg-faint",
  info: "text-brand",
};

/** Label/value rows on UniFi's 35.5px pitch, in a filled card. */
export function Facts({ rows, title }: { rows: (Fact | false | null | undefined | "")[]; title?: ReactNode }) {
  const list = rows.filter((r): r is Fact => !!r);
  if (list.length === 0) return null;
  return (
    <PanelCard className="py-[9px]">
      {title && <h3 className="text-fg flex h-[35.5px] items-center text-sm font-semibold">{title}</h3>}
      <dl>
        {list.map((r, i) => (
          <div key={i} className="flex h-[35.5px] items-center justify-between gap-4 text-sm">
            <dt className="text-fg/85 shrink-0">{r.label}</dt>
            <dd className={cn("min-w-0 truncate text-right tabular-nums", r.tone ? toneCls[r.tone] : "text-fg/85")} title={r.title}>
              {r.value}
            </dd>
          </div>
        ))}
      </dl>
    </PanelCard>
  );
}

/** A long value that wraps under its label instead of being cut (error messages). */
export function Note({ label, children, tone }: { label: ReactNode; children: ReactNode; tone?: Tone }) {
  return (
    <PanelCard>
      <p className="text-fg/85 text-sm">{label}</p>
      <p className={cn("mt-1.5 text-sm break-words", tone ? toneCls[tone] : "text-fg-muted")}>{children}</p>
    </PanelCard>
  );
}

// ---- stats tab --------------------------------------------------------------

export const STATS_TAB_ICON = ChartColumn;

/** The series recorded for a resource and what sits under it, as the matcher picks them. */
export function useResourceSeries(match: (resource: string) => boolean, enabled: boolean) {
  const catalog = useQuery({
    queryKey: ["metrics", "series"],
    queryFn: async () => unwrap(await api.GET("/metrics/series")),
    staleTime: 5 * 60_000,
    enabled,
  });
  return (catalog.data ?? []).filter((s) => s.metric !== "mem_total" && match(s.resource)).slice(0, 12);
}

/** One small chart card per series, with the range control on top. */
export function StatsTab({ series, base }: { series: { resource: string; metric: string; unit: string }[]; base: string }) {
  const [range, setRange] = useState<Range>("1d");
  const [now] = useState(() => Math.floor(Date.now() / 60_000) * 60_000);
  const from = now - RANGE_MS[range];
  const results = useQueries({
    queries: series.map((s) => ({
      queryKey: ["metrics", s.resource, s.metric, range, from],
      queryFn: async () =>
        unwrap(
          await api.GET("/metrics/query", {
            params: { query: { resource: s.resource, metric: s.metric, from: new Date(from).toISOString(), to: new Date(now).toISOString() } },
          }),
        ),
      staleTime: 60_000,
    })),
  });
  return (
    <>
      <Segmented
        full
        value={range}
        onChange={setRange}
        options={(["1h", "1d", "1w", "1m"] as Range[]).map((r) => ({ value: r, label: { "1h": "1h", "1d": "1D", "1w": "1W", "1m": "1M" }[r] }))}
      />
      {series.map((s, i) => {
        const pts = (results[i]?.data?.points ?? []).map((p) => ({ ts: Date.parse(p.ts), value: p.avg }));
        const last = pts[pts.length - 1];
        const sub = s.resource.length > base.length ? decodeURIComponent(s.resource.slice(base.length + 1)).replace(/\//g, " / ") : "";
        const fmt = (v: number) => formatMetricValue(s.unit, v);
        return (
          <PanelCard key={`${s.resource}|${s.metric}`} className="pb-2">
            <div className="flex items-center justify-between gap-3 text-sm">
              <span className="text-fg min-w-0 truncate font-semibold">
                {s.metric}
                {sub && <span className="text-fg-muted ml-2 font-normal">{sub}</span>}
              </span>
              <span className="text-fg/85 shrink-0 tabular-nums">{last ? fmt(last.value) : "-"}</span>
            </div>
            <div className="mt-2 -mr-2 -ml-3">
              <FleetChart
                series={[{ key: s.metric, label: s.metric, color: "#4797ff", points: pts }]}
                from={from}
                to={now}
                unit=""
                height={132}
                max={s.unit === "fraction" ? 1 : undefined}
                format={s.unit === "fraction" ? (v) => `${Math.round(v * 100)}` : compactAxis(s.unit)}
                formatTip={fmt}
              />
            </div>
          </PanelCard>
        );
      })}
    </>
  );
}

function compactAxis(unit: string) {
  return (v: number) => {
    if (unit === "bytes") {
      // Axis room is 34px: "9.3G", not "9.3 GB".
      const steps = ["", "K", "M", "G", "T"];
      let n = v;
      let i = 0;
      while (n >= 1024 && i < steps.length - 1) {
        n /= 1024;
        i++;
      }
      return `${+n.toFixed(n < 10 && n > 0 ? 1 : 0)}${steps[i]}`;
    }
    if (Math.abs(v) >= 1000) return `${+(v / 1000).toFixed(1)}k`;
    return String(+v.toFixed(Math.abs(v) < 10 ? 1 : 0));
  };
}
