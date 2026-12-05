import { useState, type ReactNode } from "react";
import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import type {
  TruenasDisk,
  TruenasMemory,
  TruenasPool,
  TruenasSystemInfo,
} from "@/lib/api";
import { cn, formatBytes, formatDuration } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { Card, CardBody, CardHeader } from "@/ui/card";
import { PageLoader } from "@/ui/misc";
import { EmptyState, ErrorState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { TrafficCard } from "./traffic-chart";
import {
  capacityBarClass,
  capacityTone,
  diskTempWarn,
  poolHealthTone,
  useTruenasOverview,
  useTruenasStats,
} from "./shared";

/**
 * TruenasOverviewPage is the module's default tab, laid out as a dashboard:
 * a top row of System / Memory / Storage summary cards (the memory card is
 * the TrueNAS-style RAM dial), then adapter traffic, the pools and the disks.
 */
export function TruenasOverviewPage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/truenas/$instanceId" });

  const overview = useTruenasOverview(instanceId);
  const stats = useTruenasStats(instanceId);

  if (overview.isLoading) return <PageLoader />;
  if (overview.isError) {
    return (
      <Card>
        <ErrorState error={overview.error} onRetry={() => void overview.refetch()} />
      </Card>
    );
  }

  const { info, memory, pools, disks } = overview.data!;
  const interfaces = stats.data?.interfaces ?? [];

  return (
    <div className="space-y-4">
      {/* Two wide bars (System, Storage) stacked beside the memory dial —
          the dial is naturally tall, the other two naturally wide. */}
      <div className="grid items-stretch gap-3 lg:grid-cols-3">
        <div className="flex min-w-0 flex-col gap-3 lg:col-span-2">
          <SystemCard info={info} />
          <StorageSummaryCard pools={pools} className="flex-1" />
        </div>
        <MemoryCard memory={memory} />
      </div>

      {/* Adapter traffic, same card as the performance tab — the network
          picture belongs on the landing view too. */}
      {interfaces.map((ifc) => (
        <TrafficCard key={ifc.name} iface={ifc} />
      ))}

      <Card className="overflow-hidden">
        <CardHeader title={t("truenas.overview.pools")} />
        {pools.length === 0 ? (
          <EmptyState title={t("truenas.overview.noPools.title")} body={t("truenas.overview.noPools.body")} />
        ) : (
          <Table>
            <THead>
              <TR>
                <TH>{t("truenas.overview.poolColumns.name")}</TH>
                <TH>{t("truenas.overview.poolColumns.health")}</TH>
                <TH>{t("truenas.overview.poolColumns.status")}</TH>
                <TH className="text-right">{t("truenas.overview.poolColumns.used")}</TH>
                <TH className="text-right">{t("truenas.overview.poolColumns.capacity")}</TH>
                <TH className="text-right">{t("truenas.overview.poolColumns.free")}</TH>
                <TH className="text-right">{t("truenas.overview.poolColumns.fragmentation")}</TH>
              </TR>
            </THead>
            <TBody>
              {pools.map((pool) => (
                <PoolRow key={pool.name} pool={pool} />
              ))}
            </TBody>
          </Table>
        )}
      </Card>

      <Card className="overflow-hidden">
        <CardHeader title={t("truenas.overview.disks")} />
        {disks.length === 0 ? (
          <EmptyState title={t("truenas.overview.noDisks")} />
        ) : (
          <Table>
            <THead>
              <TR>
                <TH>{t("truenas.overview.diskColumns.name")}</TH>
                <TH>{t("truenas.overview.diskColumns.model")}</TH>
                <TH>{t("truenas.overview.diskColumns.serial")}</TH>
                <TH>{t("truenas.overview.diskColumns.type")}</TH>
                <TH className="text-right">{t("truenas.overview.diskColumns.size")}</TH>
                <TH className="text-right">{t("truenas.overview.diskColumns.temperature")}</TH>
                <TH>{t("truenas.overview.diskColumns.pool")}</TH>
              </TR>
            </THead>
            <TBody>
              {disks.map((disk) => (
                <DiskRow key={disk.name} disk={disk} />
              ))}
            </TBody>
          </Table>
        )}
      </Card>
    </div>
  );
}

/** Muted inline note for a summary card whose data source is absent. */
function CardNote({ children }: { children: ReactNode }) {
  return <p className="text-fg-muted py-4 text-center text-sm">{children}</p>;
}

/* ---- system card ---------------------------------------------------------- */

function SystemCard({ info }: { info: TruenasSystemInfo | null | undefined }) {
  const { t } = useTranslation();

  const rows: Array<{ key: string; value: string }> = [];
  if (info) {
    // The hostname leads; the version becomes its subtitle. If the hostname
    // is missing the version takes the lead slot instead of repeating below.
    if (info.model) rows.push({ key: "model", value: info.model });
    if (typeof info.cores === "number") rows.push({ key: "cores", value: String(info.cores) });
    // Prefer the numeric uptime — the raw string is "3:21:54.413328".
    if (typeof info.uptimeSeconds === "number" && info.uptimeSeconds > 0) {
      rows.push({ key: "uptime", value: formatDuration(info.uptimeSeconds) });
    } else if (info.uptime) {
      rows.push({ key: "uptime", value: info.uptime });
    }
  }
  const lead = info?.hostname || info?.version;

  return (
    <Card>
      <CardHeader title={t("truenas.overview.system.title")} />
      <CardBody>
        {!info || !lead ? (
          <CardNote>{t("truenas.overview.system.unavailable")}</CardNote>
        ) : (
          <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
            <div className="min-w-0">
              <p className="text-fg truncate text-base font-semibold">{lead}</p>
              {info.hostname && info.version && <p className="text-fg-muted truncate text-sm">{info.version}</p>}
            </div>
            {rows.length > 0 && (
              <dl className="flex min-w-0 flex-wrap items-center gap-x-6 gap-y-2 text-sm">
                {rows.map((row) => (
                  <div key={row.key} className="min-w-0">
                    <dt className="text-fg-muted text-xs">{t(`truenas.overview.system.${row.key}`)}</dt>
                    <dd className="text-fg truncate font-medium">{row.value}</dd>
                  </div>
                ))}
              </dl>
            )}
          </div>
        )}
      </CardBody>
    </Card>
  );
}

/* ---- memory card (the RAM dial) ------------------------------------------- */

/**
 * Dial geometry. Segment identity lives in the legend and per-segment
 * <title>s, never in color alone. Hues: ZFS Cache takes the first categorical
 * slot, Services the second, and Free the edge tone: a deliberate neutral for
 * the unallocated remainder, with the legend carrying its value.
 */
const DIAL_SIZE = 160;
const DIAL_CENTER = DIAL_SIZE / 2;
const DIAL_RADIUS = 64;
const DIAL_STROKE = 10;
/** A 2px surface gap between segments, expressed as degrees at the radius. */
const DIAL_GAP_DEG = (2 / DIAL_RADIUS) * (180 / Math.PI);

const MEMORY_SEGMENTS = [
  { key: "zfsCache", color: "var(--hh-series-1)", pick: (m: TruenasMemory) => m.arcBytes },
  { key: "services", color: "var(--hh-series-2)", pick: (m: TruenasMemory) => m.servicesBytes },
  { key: "free", color: "var(--hh-edge-strong)", pick: (m: TruenasMemory) => m.freeBytes },
] as const;

function dialPoint(deg: number): { x: number; y: number } {
  const rad = ((deg - 90) * Math.PI) / 180; // 0° at 12 o'clock, clockwise
  return {
    x: DIAL_CENTER + DIAL_RADIUS * Math.cos(rad),
    y: DIAL_CENTER + DIAL_RADIUS * Math.sin(rad),
  };
}

function dialArcPath(startDeg: number, endDeg: number): string {
  const s = dialPoint(startDeg);
  const e = dialPoint(endDeg);
  const large = endDeg - startDeg > 180 ? 1 : 0;
  return `M ${s.x.toFixed(2)} ${s.y.toFixed(2)} A ${DIAL_RADIUS} ${DIAL_RADIUS} 0 ${large} 1 ${e.x.toFixed(2)} ${e.y.toFixed(2)}`;
}

function MemoryCard({ memory }: { memory: TruenasMemory | null | undefined }) {
  const { t } = useTranslation();
  // Hovering a segment swaps the dial's center readout to that segment —
  // the legend list this replaces. Native <title>s stay for non-pointer use.
  const [hovered, setHovered] = useState<string | null>(null);

  const segments = memory
    ? MEMORY_SEGMENTS.map((s) => ({ key: s.key, color: s.color, bytes: s.pick(memory) })).filter(
        (s) => s.bytes > 0,
      )
    : [];
  const sum = segments.reduce((acc, s) => acc + s.bytes, 0);

  if (!memory || sum <= 0) {
    return (
      <Card>
        <CardHeader title={t("truenas.overview.memory.title")} />
        <CardBody>
          <CardNote>{t("truenas.overview.memory.unavailable")}</CardNote>
        </CardBody>
      </Card>
    );
  }

  let angle = 0;
  const arcs = segments.map((s) => {
    const start = angle;
    const sweep = (s.bytes / sum) * 360;
    angle += sweep;
    return { ...s, start, sweep, pct: Math.round((s.bytes / sum) * 100) };
  });

  const total = memory.totalBytes > 0 ? memory.totalBytes : sum;
  const segmentLabel = (a: (typeof arcs)[number]) =>
    t("truenas.overview.memory.segment", {
      name: t(`truenas.overview.memory.${a.key}`),
      size: formatBytes(a.bytes),
      pct: a.pct,
    });
  const dialLabel = t("truenas.overview.memory.dial", {
    total: formatBytes(total),
    segments: arcs.map(segmentLabel).join(", "),
  });

  const hoveredArc = arcs.find((a) => a.key === hovered) ?? null;

  return (
    <Card className="flex flex-col">
      <CardHeader title={t("truenas.overview.memory.title")} />
      <CardBody className="flex flex-1 items-center justify-center">
        <div className="relative aspect-square w-full max-w-44">
          <svg
            viewBox={`0 0 ${DIAL_SIZE} ${DIAL_SIZE}`}
            className="size-full"
            role="img"
            aria-label={dialLabel}
            onMouseLeave={() => setHovered(null)}
          >
            {arcs.length === 1 ? (
              <circle
                cx={DIAL_CENTER}
                cy={DIAL_CENTER}
                r={DIAL_RADIUS}
                fill="none"
                stroke={arcs[0].color}
                strokeWidth={hovered === arcs[0].key ? DIAL_STROKE + 3 : DIAL_STROKE}
                className="transition-all duration-150"
                onMouseEnter={() => setHovered(arcs[0].key)}
              >
                <title>{segmentLabel(arcs[0])}</title>
              </circle>
            ) : (
              arcs.map((a) => {
                // Trim half the surface gap from each end; slivers keep a
                // minimal visible sweep instead of inverting.
                const half = DIAL_GAP_DEG / 2;
                const a0 = a.start + half;
                const a1 = Math.max(a.start + a.sweep - half, a0 + 0.5);
                const active = hovered === a.key;
                return (
                  <path
                    key={a.key}
                    d={dialArcPath(a0, a1)}
                    fill="none"
                    stroke={a.color}
                    strokeWidth={active ? DIAL_STROKE + 3 : DIAL_STROKE}
                    strokeLinecap="butt"
                    opacity={hovered !== null && !active ? 0.35 : 1}
                    className="cursor-pointer transition-all duration-150"
                    onMouseEnter={() => setHovered(a.key)}
                  >
                    <title>{segmentLabel(a)}</title>
                  </path>
                );
              })
            )}
          </svg>
          <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center px-8 text-center">
            {hoveredArc ? (
              <>
                <span className="flex items-center gap-1.5">
                  <span
                    aria-hidden
                    className="size-2 shrink-0 rounded-sm"
                    style={{ background: hoveredArc.color }}
                  />
                  <span className="text-fg-muted text-xs">{t(`truenas.overview.memory.${hoveredArc.key}`)}</span>
                </span>
                <span className="text-fg text-base font-semibold tabular-nums">{formatBytes(hoveredArc.bytes)}</span>
                <span className="text-fg-muted text-xs tabular-nums">{hoveredArc.pct}%</span>
              </>
            ) : (
              <>
                <span className="text-fg text-base font-semibold tabular-nums">{formatBytes(total)}</span>
                <span className="text-fg-muted text-xs">{t("truenas.overview.memory.total")}</span>
              </>
            )}
          </div>
        </div>
      </CardBody>
    </Card>
  );
}

/* ---- storage summary card -------------------------------------------------- */

function StorageSummaryCard({ pools, className }: { pools: TruenasPool[]; className?: string }) {
  const { t } = useTranslation();

  const totalSize = pools.reduce((acc, p) => acc + p.sizeBytes, 0);
  const totalUsed = pools.reduce((acc, p) => acc + p.allocatedBytes, 0);
  const overallPct = totalSize > 0 ? (totalUsed / totalSize) * 100 : 0;

  return (
    <Card className={className}>
      <CardHeader
        title={t("truenas.overview.storage.title")}
        actions={<span className="text-fg-muted text-xs">{t("truenas.chips.pools", { count: pools.length })}</span>}
      />
      <CardBody>
        {pools.length === 0 || totalSize <= 0 ? (
          <CardNote>{t("truenas.overview.storage.unavailable")}</CardNote>
        ) : (
          <div className="space-y-3">
            <div>
              <div className="flex flex-wrap items-baseline justify-between gap-x-3 gap-y-0.5">
                <p className="text-fg text-base font-semibold tabular-nums">
                  {t("truenas.overview.usedOfTotal", {
                    used: formatBytes(totalUsed),
                    total: formatBytes(totalSize),
                  })}
                </p>
                <span className={cn("text-sm font-medium", capacityTextClass[capacityTone(overallPct)])}>
                  {t("truenas.overview.percentFull", { pct: Math.round(overallPct) })}
                </span>
              </div>
              <div className="bg-bg-subtle mt-2 h-1.5 w-full overflow-hidden rounded-sm">
                <div
                  className={cn("h-full rounded-sm transition-[width]", capacityBarClass(overallPct))}
                  style={{ width: `${Math.min(Math.max(overallPct, 0), 100)}%` }}
                />
              </div>
            </div>

            <ul className="space-y-1.5">
              {pools.map((pool) => {
                const pct = Math.min(Math.max(pool.usedPct, 0), 100);
                return (
                  <li
                    key={pool.name}
                    className="grid grid-cols-[minmax(3.5rem,1fr)_2fr_2.75rem] items-center gap-2 text-sm"
                  >
                    <span className="text-fg truncate font-medium">{pool.name}</span>
                    <span className="bg-bg-subtle h-1.5 overflow-hidden rounded-sm">
                      <span
                        className={cn("block h-full rounded-sm", capacityBarClass(pool.usedPct))}
                        style={{ width: `${pct}%` }}
                      />
                    </span>
                    <span className="text-fg-muted text-right text-xs tabular-nums">
                      {t("truenas.overview.pct", { pct: Math.round(pool.usedPct) })}
                    </span>
                  </li>
                );
              })}
            </ul>
          </div>
        )}
      </CardBody>
    </Card>
  );
}

/* ---- pools ----------------------------------------------------------------- */

const capacityTextClass: Record<ReturnType<typeof capacityTone>, string> = {
  success: "text-success-soft-fg",
  warning: "text-warning-soft-fg",
  danger: "text-danger-soft-fg",
};

function PoolRow({ pool }: { pool: TruenasPool }) {
  const { t } = useTranslation();
  const pct = Math.min(Math.max(pool.usedPct, 0), 100);

  return (
    <TR>
      <TD className="text-fg font-medium whitespace-nowrap">{pool.name}</TD>
      <TD>
        <StatusText tone={pool.healthy ? "success" : poolHealthTone(pool)}>
          {pool.healthy ? t("truenas.overview.healthy") : t("truenas.overview.unhealthy")}
        </StatusText>
      </TD>
      <TD className="text-fg-muted">{pool.status}</TD>
      <TD className="text-right whitespace-nowrap">
        <span className="inline-flex items-center justify-end gap-2">
          <span className="bg-bg-subtle block h-1 w-16 overflow-hidden rounded-sm">
            <span className={cn("block h-full rounded-sm", capacityBarClass(pool.usedPct))} style={{ width: `${pct}%` }} />
          </span>
          <span className={capacityTextClass[capacityTone(pool.usedPct)]}>
            {t("truenas.overview.pct", { pct: Math.round(pool.usedPct) })}
          </span>
        </span>
      </TD>
      <TD className="text-fg-muted text-right whitespace-nowrap">
        {t("truenas.overview.usedOfTotal", {
          used: formatBytes(pool.allocatedBytes),
          total: formatBytes(pool.sizeBytes),
        })}
      </TD>
      <TD className="text-fg-muted text-right whitespace-nowrap">{formatBytes(pool.freeBytes)}</TD>
      <TD className="text-fg-muted text-right">
        {pool.fragmentation !== undefined ? t("truenas.overview.pct", { pct: pool.fragmentation }) : "—"}
      </TD>
    </TR>
  );
}

/* ---- disks --------------------------------------------------------- */

function DiskRow({ disk }: { disk: TruenasDisk }) {
  const { t } = useTranslation();
  return (
    <TR>
      <TD className="text-fg font-mono text-xs">{disk.name}</TD>
      <TD className="text-fg-muted">{disk.model || "—"}</TD>
      <TD className="text-fg-muted font-mono text-xs">{disk.serial || "—"}</TD>
      <TD className="text-fg-muted">{disk.type}</TD>
      <TD className="text-fg-muted text-right tabular-nums">{formatBytes(disk.size)}</TD>
      <TD className="text-right tabular-nums">
        {typeof disk.temperature === "number" ? (
          <span className={diskTempWarn(disk.temperature) ? "text-warning-soft-fg font-medium" : "text-fg-muted"}>
            {t("truenas.overview.celsius", { value: disk.temperature })}
          </span>
        ) : (
          <span className="text-fg-muted">—</span>
        )}
      </TD>
      <TD className="text-fg-muted">{disk.pool || "—"}</TD>
    </TR>
  );
}

