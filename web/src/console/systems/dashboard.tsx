// The Systems dashboard at /overview, after UniFi Network's dashboard
// (screenshot 2): a 310px column of outlined info cards on the left, and on
// the right the large time-series panel, the "Top" icon row, the "Most
// Common" strip and the connectivity bars. Every number is HomeHub's own;
// a widget with nothing real behind it is left out.
import { useMemo, useState, type ReactNode } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQueries, useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Activity, AlertTriangle, Box, Boxes, CheckCircle2, Clock3, Container, HeartPulse, Monitor, Plug, Server } from "lucide-react";
import { api, unwrap, type Integration, type MetricSeriesInfo } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { SYSTEMS_RES, SYSTEM_TYPES, systemTypeIcon, systemTypeLabel, useIntegrations } from "@/lib/systems";
import { cn, formatBytes, formatDuration } from "@/lib/utils";
import { LogoMark } from "@/components/logo";
import { PageLoader } from "@/ui/misc";
import { RANGE_MS, StatusDot, statusTone, type Range } from "../ui";
import { FleetChart, type FleetSeries } from "./fleet-chart";
import {
  IconTile,
  modulePath,
  pct,
  useDockerContainers,
  useHealthReport,
  usePatchpilotFleets,
  usePveGuests,
  usePveSummaries,
} from "./common";

// Console-only addresses, registered at runtime in ../routes.tsx, so the typed route tree does not list them.
const DEVICES: string = "/devices";
const UPDATES: string = "/updates";

const SERIES_COLORS = ["#b48cf2", "#5bc8e6", "#e5c34b", "#4797ff", "#39c66d", "#f472b6", "#eb9608", "#9aa0a6"];

export function ConsoleDashboardPage() {
  const integrations = useIntegrations();
  if (integrations.isLoading) return <PageLoader />;
  return (
    <div className="flex min-h-full flex-col gap-2.5 p-3.5 lg:flex-row lg:items-start">
      <div className="flex w-full shrink-0 flex-col gap-2.5 lg:w-[310px]">
        <HubCard />
        <AttentionCard />
      </div>
      <div className="flex min-w-0 flex-1 flex-col gap-2.5">
        <MetricsPanel />
        <TopPanel />
        <CommonPanel />
        <ConnectivityPanel />
      </div>
    </div>
  );
}

// ---- left column ------------------------------------------------------------

function Card({ children, className }: { children: ReactNode; className?: string }) {
  return <section className={cn("border-line rounded-lg border px-[15px] py-3", className)}>{children}</section>;
}

/** One "Gateway IP ... 172.16.1.1" line: 31px pitch, 14px both sides. */
function Row({ label, children, tone }: { label: ReactNode; children: ReactNode; tone?: "ok" | "bad" | "warn" | "brand" }) {
  return (
    <div className="flex h-[31px] items-center justify-between gap-3 text-sm">
      <span className="text-fg/90 min-w-0 truncate">{label}</span>
      <span
        className={cn(
          "shrink-0 tabular-nums",
          tone === "ok" ? "text-online" : tone === "bad" ? "text-danger" : tone === "warn" ? "text-warn" : tone === "brand" ? "text-brand" : "text-fg/90",
        )}
      >
        {children}
      </span>
    </div>
  );
}

/** The gateway card: HomeHub itself, what it reaches, and its own vital signs. */
function HubCard() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const health = useHealthReport();
  const integrations = useIntegrations();
  const rows = integrations.data ?? [];
  const enabled = rows.filter((r) => r.enabled);
  const online = enabled.filter((r) => r.status === "connected").length;
  const unreachable = enabled.filter((r) => r.status === "unreachable").length;

  const pve = enabled.filter((r) => r.type === "proxmox");
  const docker = enabled.filter((r) => r.type === "docker");
  const fleets = enabled.filter((r) => r.type === "patchpilot");
  const summaries = usePveSummaries(pve);
  const guests = usePveGuests(pve);
  const containers = useDockerContainers(docker);
  const hosts = usePatchpilotFleets(fleets);

  const nodeCount = summaries.reduce((n, q) => n + (q.data?.nodes.length ?? 0), 0);
  const guestCount = guests.reduce((n, q) => n + (q.data?.filter((g) => !g.template).length ?? 0), 0);
  const containerCount = containers.reduce((n, q) => n + (q.data?.length ?? 0), 0);
  const pending = hosts.reduce((n, q) => n + (q.data ?? []).reduce((m, h) => m + h.updatesPending, 0), 0);
  const reboots = hosts.reduce((n, q) => n + (q.data ?? []).filter((h) => h.rebootRequired).length, 0);
  const hostsLoaded = fleets.length > 0 && hosts.every((q) => q.data);

  const chain: { icon: typeof Boxes; n: number; label: string }[] = [
    { icon: Boxes, n: rows.length, label: t("console.systems.dash.chain.systems") },
    ...(nodeCount ? [{ icon: Server, n: nodeCount, label: t("console.systems.dash.chain.nodes") }] : []),
    ...(guestCount ? [{ icon: Monitor, n: guestCount, label: t("console.systems.dash.chain.guests") }] : []),
    ...(containerCount ? [{ icon: Container, n: containerCount, label: t("console.systems.dash.chain.containers") }] : []),
  ];

  const h = health.data;
  return (
    <Card className="pb-[15px]">
      <div className="flex h-[30px] items-center gap-3">
        <LogoMark className="size-5 shrink-0" />
        <span className="text-fg min-w-0 flex-1 truncate text-[15px]">HomeHub</span>
        {health.allowed && (
          <Link to="/health" aria-label={t("console.systems.dash.health")} className="u-btn-icon -mr-1.5 size-7">
            <HeartPulse className="size-4" />
          </Link>
        )}
      </div>
      <div className="mt-[3px] flex h-[31px] items-center text-sm">
        {chain.map((c, i) => (
          <span key={c.label} className="flex min-w-0 items-center" title={c.label}>
            {i > 0 && (
              <span className={cn("mx-1.5 h-0 w-3 border-t", i === 1 ? "border-fg-muted" : "border-fg-faint border-dotted")} />
            )}
            <c.icon className="text-brand size-[17px] shrink-0" />
            <span className="text-fg ml-1.5 tabular-nums">{c.n}</span>
          </span>
        ))}
      </div>

      {h && <Row label={t("console.systems.dash.version")}>{h.version}</Row>}
      {h && <Row label={t("console.systems.dash.uptime")}>{formatDuration(h.uptimeSeconds)}</Row>}
      <Row label={t("console.systems.dash.systems")} tone={unreachable ? "bad" : undefined}>
        {unreachable
          ? t("console.systems.dash.unreachableCount", { count: unreachable })
          : t("console.systems.dash.onlineOf", { online, total: enabled.length })}
      </Row>
      {hostsLoaded && (
        <Row label={t("console.systems.dash.updates")} tone={pending ? "brand" : undefined}>
          {pending ? (
            <Link to={UPDATES} className="u-link">
              {t("console.systems.dash.pendingCount", { count: pending })}
            </Link>
          ) : (
            t("console.systems.dash.upToDate")
          )}
        </Row>
      )}
      {hostsLoaded && reboots > 0 && (
        <Row label={t("console.systems.dash.reboots")} tone="warn">
          {reboots}
        </Row>
      )}

      {h && (
        <>
          <div className="border-line my-[7px] border-t" />
          <div className="flex h-[31px] items-center justify-between text-sm">
            <span className="text-brand flex items-center gap-2">
              <DatabaseGlyph />
              {t("console.systems.dash.database")}
            </span>
            <span className={h.database.reachable ? "text-online" : "text-danger"}>
              {h.database.reachable ? t("console.systems.dash.healthy") : t("console.systems.dash.unreachable")}
            </span>
          </div>
          <Row label={t("console.systems.dash.dbLatency")}>{`${h.database.latencyMs.toFixed(h.database.latencyMs < 10 ? 1 : 0)} ms`}</Row>
          <Row label={t("console.systems.dash.dbSize")}>{formatBytes(h.database.sizeBytes)}</Row>
          <Row label={t("console.systems.dash.liveClients")}>{h.websocketClients}</Row>
          <Row label={t("console.systems.dash.jobs")}>
            {t("console.systems.dash.workers", { count: h.jobs.workers })}
          </Row>
          <div className="mt-[9px] grid grid-cols-3 gap-[5px]">
            <Chip icon={Activity} label={t("console.systems.dash.running")} value={h.jobs.running} />
            <Chip icon={Clock3} label={t("console.systems.dash.queued")} value={h.jobs.pending} />
            <Chip
              icon={AlertTriangle}
              label={t("console.systems.dash.failed")}
              value={h.jobs.failedRecent}
              tone={h.jobs.failedRecent > 0 ? "bad" : undefined}
            />
          </div>
        </>
      )}

      {(health.allowed || can(SYSTEMS_RES, "configure")) && (
        <div className="mt-[15px] flex flex-col gap-[9px]">
          {health.allowed && (
            <Link to="/health" className="u-btn-outline h-9 w-full text-[15px] font-normal">
              <HeartPulse className="size-4" />
              {t("console.systems.dash.health")}
            </Link>
          )}
          {can(SYSTEMS_RES, "configure") && (
            <Link to="/systems" className="u-btn-outline h-9 w-full text-[15px] font-normal">
              <Plug className="size-4" />
              {t("console.systems.dash.integrations")}
            </Link>
          )}
        </div>
      )}
    </Card>
  );
}

function DatabaseGlyph() {
  return (
    <svg viewBox="0 0 16 16" className="size-4" fill="none" stroke="currentColor" strokeWidth={1.4} aria-hidden>
      <ellipse cx="8" cy="3.5" rx="5.5" ry="2" />
      <path d="M2.5 3.5v9c0 1.1 2.5 2 5.5 2s5.5-.9 5.5-2v-9M2.5 8c0 1.1 2.5 2 5.5 2s5.5-.9 5.5-2" />
    </svg>
  );
}

/** The three filled chips under the throughput graph ("10ms 12ms 10ms"). */
function Chip({ icon: Icon, label, value, tone }: { icon: typeof Activity; label: string; value: number; tone?: "bad" }) {
  return (
    <span title={label} className="bg-ink-800 flex h-[34px] items-center justify-center gap-2 rounded-md text-sm">
      <Icon className={cn("size-4", tone === "bad" ? "text-danger" : "text-fg-muted")} />
      <span className={cn("tabular-nums", tone === "bad" ? "text-danger" : "text-fg/90")}>{value}</span>
    </span>
  );
}

/** Systems that are not connected, the way UniFi lists what needs a look. */
function AttentionCard() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const integrations = useIntegrations();
  const rows = (integrations.data ?? []).filter((r) => r.enabled && r.status !== "connected");
  return (
    <Card>
      <div className="flex h-[30px] items-center justify-between gap-3">
        <h2 className="text-fg text-[15px]">{t("console.systems.dash.attention")}</h2>
        <Link to={DEVICES} className="u-link text-[15px]">
          {t("console.systems.dash.viewAll")}
        </Link>
      </div>
      {rows.length === 0 ? (
        <p className="text-fg/90 flex h-[31px] items-center gap-2 text-sm">
          <CheckCircle2 className="text-online size-4" />
          {t("console.systems.dash.allConnected")}
        </p>
      ) : (
        <ul className="mt-0.5">
          {rows.slice(0, 8).map((r) => {
            const to = modulePath(r);
            return (
              <li key={r.id}>
                <button
                  type="button"
                  disabled={!to}
                  onClick={() => to && void navigate({ to })}
                  className="-mx-1.5 flex h-[31px] w-[calc(100%+12px)] cursor-pointer items-center gap-2 rounded-md px-1.5 text-sm hover:bg-white/[0.03] disabled:cursor-default"
                  title={r.statusMessage || undefined}
                >
                  <StatusDot tone={statusTone(r.status)} />
                  <span className="text-fg/90 min-w-0 flex-1 truncate text-left">{r.name}</span>
                  <span className={cn("shrink-0", r.status === "unreachable" ? "text-danger" : "text-warn")}>
                    {t(`integrations.status.${r.status}`)}
                  </span>
                </button>
              </li>
            );
          })}
          {rows.length > 8 && (
            <li className="text-fg-faint h-[31px] text-sm leading-[31px]">{t("console.systems.dash.more", { count: rows.length - 8 })}</li>
          )}
        </ul>
      )}
    </Card>
  );
}

// ---- main column ------------------------------------------------------------

function Panel({ children, className }: { children: ReactNode; className?: string }) {
  return <section className={cn("border-line rounded-lg border px-3.5", className)}>{children}</section>;
}

type MetricTab = "cpu" | "memory";

/**
 * The chart picks the fleet's hosts: Proxmox nodes when there are any, else
 * whatever records CPU load (containers, guests, game servers).
 */
function pickSeries(all: MetricSeriesInfo[], rows: Integration[]): { resource: string; label: string }[] {
  const names = new Map(rows.map((r) => [r.id, r.name]));
  const pveCount = rows.filter((r) => r.type === "proxmox").length;
  const cpu = all.filter((s) => s.metric === "cpu" && s.unit === "fraction");
  const nodes = cpu.filter((s) => /^proxmox\/[^/]+\/node\/[^/]+$/.test(s.resource));
  const chosen = nodes.length > 0 ? nodes : [...cpu].sort((a, b) => (b.lastSeen ?? "").localeCompare(a.lastSeen ?? ""));
  return chosen.slice(0, SERIES_COLORS.length).map((s) => {
    const parts = s.resource.split("/");
    const leaf = decodeURIComponent(parts[parts.length - 1]);
    const system = names.get(parts[1]);
    const label = nodes.length > 0 && pveCount > 1 && system ? `${system} / ${leaf}` : nodes.length > 0 ? leaf : `${system ?? parts[0]} / ${leaf}`;
    return { resource: s.resource, label };
  });
}

function MetricsPanel() {
  const { t } = useTranslation();
  const integrations = useIntegrations();
  const [tab, setTab] = useState<MetricTab>("cpu");
  const [range, setRange] = useState<Range>("1d");
  const [hidden, setHidden] = useState<Set<string>>(new Set());

  const catalog = useQuery({
    queryKey: ["metrics", "series"],
    queryFn: async () => unwrap(await api.GET("/metrics/series")),
    staleTime: 5 * 60_000,
  });
  const picked = useMemo(() => pickSeries(catalog.data ?? [], integrations.data ?? []), [catalog.data, integrations.data]);
  const hasMem = useMemo(() => {
    const set = new Set((catalog.data ?? []).filter((s) => s.metric === "mem_used").map((s) => s.resource));
    return picked.length > 0 && picked.every((p) => set.has(p.resource));
  }, [catalog.data, picked]);
  const metric = tab === "memory" && hasMem ? "memory" : "cpu";

  // The window snaps to the minute so the query keys stay put between renders.
  const [now] = useState(() => Math.floor(Date.now() / 60_000) * 60_000);
  const to = now;
  const from = to - RANGE_MS[range];
  const wanted = picked.flatMap((p) => (metric === "cpu" ? [{ ...p, m: "cpu" }] : [{ ...p, m: "mem_used" }, { ...p, m: "mem_total" }]));
  const results = useQueries({
    queries: wanted.map((w) => ({
      queryKey: ["metrics", w.resource, w.m, range, from],
      queryFn: async () =>
        unwrap(
          await api.GET("/metrics/query", {
            params: { query: { resource: w.resource, metric: w.m, from: new Date(from).toISOString(), to: new Date(to).toISOString() } },
          }),
        ),
      staleTime: 60_000,
    })),
  });

  const series: FleetSeries[] = picked.map((p, i) => {
    const color = SERIES_COLORS[i % SERIES_COLORS.length];
    if (metric === "cpu") {
      const pts = results[i]?.data?.points ?? [];
      return { key: p.resource, label: p.label, color, points: pts.map((x) => ({ ts: Date.parse(x.ts), value: x.avg })) };
    }
    const used = results[i * 2]?.data?.points ?? [];
    const total = new Map((results[i * 2 + 1]?.data?.points ?? []).map((x) => [x.ts, x.avg]));
    const points = used.flatMap((x) => {
      const tot = total.get(x.ts);
      return tot ? [{ ts: Date.parse(x.ts), value: x.avg / tot }] : [];
    });
    return { key: p.resource, label: p.label, color, points };
  });

  if (catalog.isLoading || picked.length === 0) return null;

  const shown = series.filter((s) => !hidden.has(s.key));
  const tabs: { id: MetricTab; label: string; off?: boolean }[] = [
    { id: "cpu", label: t("console.systems.dash.cpu") },
    ...(hasMem ? [{ id: "memory" as const, label: t("console.systems.dash.memory") }] : []),
  ];

  return (
    <Panel className="pt-3.5 pb-2">
      <div className="flex flex-wrap items-center gap-2">
        <div className="border-line-strong/60 flex h-[34px] items-center rounded-md border px-2.5 text-[15px]">
          {tabs.map((x, i) => (
            <span key={x.id} className="flex items-center">
              {i > 0 && <span className="bg-line-strong mx-2 h-3.5 w-px" />}
              <button
                type="button"
                aria-pressed={metric === x.id}
                onClick={() => setTab(x.id)}
                className={cn("cursor-pointer", metric === x.id ? "text-brand" : "text-fg-muted hover:text-fg")}
              >
                {x.label}
              </button>
            </span>
          ))}
        </div>
        <span className="text-fg-muted ml-1 text-sm">
          {/^proxmox\//.test(picked[0].resource) && /\/node\//.test(picked[0].resource)
            ? t("console.systems.dash.allNodes", { count: picked.length })
            : t("console.systems.dash.busiest", { count: picked.length })}
        </span>
        <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
          {series.length > 1 &&
            series.map((s) => {
              const on = !hidden.has(s.key);
              return (
                <label key={s.key} className="bg-ink-850 flex h-[34px] cursor-pointer items-center gap-2 rounded-md px-2.5 text-[15px]">
                  <input
                    type="checkbox"
                    className="size-4"
                    checked={on}
                    onChange={() =>
                      setHidden((prev) => {
                        const next = new Set(prev);
                        if (!next.delete(s.key)) next.add(s.key);
                        return next;
                      })
                    }
                  />
                  <span className="h-0.5 w-2.5" style={{ background: s.color }} />
                  <span className={cn("max-w-[220px] truncate", on ? "text-fg/90" : "text-fg-faint")}>{s.label}</span>
                </label>
              );
            })}
          <div className="flex h-[34px] items-center text-[15px]">
            {(["1h", "1d", "1w", "1m"] as Range[]).map((r, i) => (
              <span key={r} className="flex items-center">
                {i > 0 && <span className="bg-line-strong mx-2.5 h-3.5 w-px" />}
                <button
                  type="button"
                  aria-pressed={range === r}
                  onClick={() => setRange(r)}
                  className={cn("cursor-pointer", range === r ? "text-brand" : "text-fg-muted hover:text-fg")}
                >
                  {{ "1h": "1h", "1d": "1D", "1w": "1W", "1m": "1M" }[r]}
                </button>
              </span>
            ))}
          </div>
        </div>
      </div>
      <div className="mt-3">
        <FleetChart series={shown} from={from} to={to} unit="%" max={1} format={(v) => String(Math.round(v * 100))} formatTip={pct} />
      </div>
    </Panel>
  );
}

/** "Top APs | Top Clients | Top Apps": the busiest nodes, guests and Docker hosts. */
function TopPanel() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const integrations = useIntegrations();
  const enabled = (integrations.data ?? []).filter((r) => r.enabled);
  const pve = enabled.filter((r) => r.type === "proxmox");
  const docker = enabled.filter((r) => r.type === "docker");
  const summaries = usePveSummaries(pve);
  const guests = usePveGuests(pve);
  const containers = useDockerContainers(docker);

  const nodes = pve
    .flatMap((sys, i) => (summaries[i]?.data?.nodes ?? []).map((n) => ({ sys, n })))
    .filter(({ n }) => n.status === "online")
    .sort((a, b) => b.n.cpu - a.n.cpu)
    .slice(0, 4);
  const topGuests = pve
    .flatMap((sys, i) => (guests[i]?.data ?? []).map((g) => ({ sys, g })))
    .filter(({ g }) => g.status === "running" && !g.template)
    .sort((a, b) => b.g.cpu - a.g.cpu)
    .slice(0, 11);
  const hosts = docker
    .map((sys, i) => {
      const list = containers[i]?.data;
      return list ? { sys, running: list.filter((c) => c.state === "running").length, total: list.length } : null;
    })
    .filter((x): x is { sys: Integration; running: number; total: number } => x !== null && x.total > 0)
    .sort((a, b) => b.running - a.running)
    .slice(0, 6);

  if (nodes.length + topGuests.length + hosts.length === 0) return null;

  return (
    <Panel className="pt-[13px] pb-[14px]">
      <div className="flex flex-wrap gap-x-10 gap-y-4">
        {nodes.length > 0 && (
          <TileGroup title={t("console.systems.dash.topNodes")}>
            {nodes.map(({ sys, n }) => (
              <IconTile
                key={`${sys.id}/${n.name}`}
                icon={Server}
                caption={n.name}
                share={n.cpu}
                tooltip={t("console.systems.dash.cpuTip", { name: n.name, value: pct(n.cpu) })}
                onClick={() => void navigate({ to: `/pve/${sys.id}` })}
              />
            ))}
          </TileGroup>
        )}
        {topGuests.length > 0 && (
          <TileGroup title={t("console.systems.dash.topGuests")}>
            {topGuests.map(({ sys, g }) => (
              <IconTile
                key={`${sys.id}/${g.vmid}`}
                icon={g.kind === "lxc" ? Box : Monitor}
                caption={g.name || String(g.vmid)}
                share={g.cpu}
                tooltip={t("console.systems.dash.cpuTip", { name: g.name || g.vmid, value: pct(g.cpu) })}
                onClick={() => void navigate({ to: `/pve/${sys.id}/guests/${g.vmid}` })}
              />
            ))}
          </TileGroup>
        )}
        {hosts.length > 0 && (
          <TileGroup title={t("console.systems.dash.topDocker")}>
            {hosts.map(({ sys, running, total }) => (
              <IconTile
                key={sys.id}
                icon={Container}
                caption={sys.name}
                share={running / total}
                tooltip={t("console.systems.dash.runningTip", { name: sys.name, running, total })}
                onClick={() => void navigate({ to: `/docker/${sys.id}` })}
              />
            ))}
          </TileGroup>
        )}
      </div>
    </Panel>
  );
}

function TileGroup({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <h3 className="text-fg/90 mb-[9px] text-[13px] leading-[18px]">{title}</h3>
      <div className="flex gap-[6px]">{children}</div>
    </div>
  );
}

const typeOrder = (type: string) => {
  const i = (SYSTEM_TYPES as readonly string[]).indexOf(type);
  return i < 0 ? 999 : i;
};

/** "Most Common Devices": the system types, most numerous first. */
function CommonPanel() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const integrations = useIntegrations();
  const counts = new Map<string, number>();
  for (const r of integrations.data ?? []) counts.set(r.type, (counts.get(r.type) ?? 0) + 1);
  const types = [...counts.entries()].sort((a, b) => b[1] - a[1] || typeOrder(a[0]) - typeOrder(b[0]));
  if (types.length === 0) return null;
  return (
    <Panel className="pt-[13px] pb-[14px]">
      <h3 className="text-fg/90 mb-[18px] text-[13px] leading-[18px]">{t("console.systems.dash.mostCommon")}</h3>
      <div className="flex flex-wrap gap-x-[6px] gap-y-5">
        {types.map(([type, n]) => (
          <IconTile
            key={type}
            icon={systemTypeIcon(type)}
            caption={systemTypeLabel(t, type)}
            count={n}
            tooltip={`${systemTypeLabel(t, type)} (${n})`}
            onClick={() => void navigate({ to: DEVICES, search: { type } as never })}
          />
        ))}
      </div>
    </Panel>
  );
}

/** "WiFi Connectivity": the share of each type's systems that are connected. */
function ConnectivityPanel() {
  const { t } = useTranslation();
  const integrations = useIntegrations();
  const enabled = (integrations.data ?? []).filter((r) => r.enabled);
  if (enabled.length === 0) return null;
  const byType = new Map<string, { ok: number; total: number }>();
  for (const r of enabled) {
    const e = byType.get(r.type) ?? { ok: 0, total: 0 };
    e.total++;
    if (r.status === "connected") e.ok++;
    byType.set(r.type, e);
  }
  const ok = enabled.filter((r) => r.status === "connected").length;
  const share = ok / enabled.length;
  const groups = [...byType.entries()].sort((a, b) => typeOrder(a[0]) - typeOrder(b[0]));
  return (
    <Panel className="pt-[13px] pb-3">
      <div className="flex items-center gap-2.5 text-[13px] leading-[18px]">
        <span className="text-fg/90">{t("console.systems.dash.connectivity")}</span>
        <span className="text-fg-muted">
          {t("console.systems.dash.connected")} <span className={share === 1 ? "text-online" : share >= 0.75 ? "text-warn" : "text-danger"}>{pct(share)}</span>
        </span>
      </div>
      <div className="mt-[9px] grid gap-[5px]" style={{ gridTemplateColumns: `repeat(auto-fill, minmax(120px, 1fr))` }}>
        {groups.map(([type, e]) => {
          const s = e.ok / e.total;
          const tone = s === 1 ? "ok" : s > 0 ? "warn" : "bad";
          return (
            <div key={type} className="min-w-0">
              <div
                className={cn(
                  "flex h-[18px] items-center truncate rounded-[3px] px-[5px] text-xs text-white",
                  tone === "ok" ? "bg-[#33a051]" : tone === "warn" ? "bg-[#b97508]" : "bg-[#c4373c]",
                )}
                title={`${systemTypeLabel(t, type)}: ${e.ok} / ${e.total}`}
              >
                <span className="truncate">{systemTypeLabel(t, type)}</span>
              </div>
              <p className={cn("mt-[5px] text-[11px] tabular-nums", tone === "ok" ? "text-online" : tone === "warn" ? "text-warn" : "text-danger")}>
                {pct(s)}
              </p>
            </div>
          );
        })}
      </div>
    </Panel>
  );
}
