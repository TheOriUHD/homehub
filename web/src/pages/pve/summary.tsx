import { useCallback, useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import type { ReactNode } from "react";
import { api, unwrap, type PveNode } from "@/lib/api";
import { capacityBarClass } from "@/lib/capacity";
import { useMetricSeries } from "@/lib/metrics";
import { cn, formatBytes, formatDuration } from "@/lib/utils";
import { Card, CardHeader } from "@/ui/card";
import { StatusDot, StatusText } from "@/ui/badge";
import { ErrorState } from "@/ui/states";
import { Skeleton } from "@/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { MultiSeriesChart, type ChartSeries } from "@/components/multi-series-chart";
import { nodeAnchor, useHashFocus } from "./util";

/**
 * PveSummaryPage is the instance dashboard: an aggregate stat row (cluster
 * identity, nodes, guests, fleet CPU/memory computed from the node list),
 * a node table with capacity-toned CPU/memory bars, and per-node history
 * charts fed by the metrics engine. Storage and tasks live on their
 * own tabs and are deliberately not repeated here.
 */
export function PveSummaryPage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/pve/$instanceId/" });

  const summary = useQuery({
    queryKey: ["pve", instanceId, "summary"],
    queryFn: async () =>
      unwrap(await api.GET("/proxmox/{id}/summary", { params: { path: { id: instanceId } } })),
    refetchInterval: 30_000,
  });
  const guests = useQuery({
    queryKey: ["pve", instanceId, "guests"],
    queryFn: async () =>
      unwrap(await api.GET("/proxmox/{id}/guests", { params: { path: { id: instanceId } } })),
    refetchInterval: 30_000,
  });

  if (summary.isLoading) return <SummarySkeleton />;
  if (summary.isError) {
    return (
      <Card>
        <ErrorState error={summary.error} onRetry={() => void summary.refetch()} />
      </Card>
    );
  }

  const data = summary.data!;
  const online = data.nodes.filter((n) => n.status === "online");

  // Fleet aggregates over online nodes. A node's cpu is a 0..1 fraction of
  // all its cores, so the cluster percentage weights each node by core count.
  const cores = online.reduce((sum, n) => sum + n.maxCpu, 0);
  const cpuPct = cores > 0 ? (online.reduce((sum, n) => sum + n.cpu * n.maxCpu, 0) / cores) * 100 : 0;
  const memUsed = online.reduce((sum, n) => sum + n.memBytes, 0);
  const memTotal = online.reduce((sum, n) => sum + n.maxMemBytes, 0);
  const memPct = memTotal > 0 ? (memUsed / memTotal) * 100 : 0;

  const running = guests.data?.filter((g) => g.status === "running").length ?? 0;

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-3 xl:grid-cols-5">
        <StatTile
          label={data.clusterName ? t("pve.summary.cluster") : t("pve.summary.standalone")}
          value={data.clusterName || data.nodes[0]?.name || "—"}
          extra={
            data.quorate != null ? (
              <StatusText tone={data.quorate ? "success" : "danger"} className="text-xs">
                {data.quorate ? t("pve.summary.quorate") : t("pve.summary.noQuorum")}
              </StatusText>
            ) : undefined
          }
        />
        <StatTile
          label={t("pve.summary.nodesLabel")}
          value={
            <span className="flex items-center gap-1.5">
              {online.length}/{data.nodes.length}
              <StatusDot
                tone={online.length === data.nodes.length ? "success" : online.length > 0 ? "warning" : "danger"}
              />
            </span>
          }
        />
        <StatTile
          label={t("pve.summary.guestsLabel")}
          value={
            guests.data ? (
              <span>
                {running}
                <span className="text-fg-muted font-normal">/{guests.data.length}</span>
              </span>
            ) : (
              "—"
            )
          }
        />
        <StatTile
          label={t("pve.summary.cpuChart")}
          value={
            cores > 0 ? (
              <span>
                {cpuPct.toFixed(cpuPct < 10 ? 1 : 0)}%
                <span className="text-fg-muted text-xs font-normal"> · {t("pve.summary.cores", { count: cores })}</span>
              </span>
            ) : (
              "—"
            )
          }
          meterPct={cores > 0 ? cpuPct : undefined}
        />
        <StatTile
          label={t("pve.summary.memChart")}
          value={
            memTotal > 0 ? (
              <span>
                {formatBytes(memUsed)}
                <span className="text-fg-muted text-xs font-normal"> / {formatBytes(memTotal)}</span>
              </span>
            ) : (
              "—"
            )
          }
          meterPct={memTotal > 0 ? memPct : undefined}
        />
      </div>

      <Card className="overflow-hidden">
        <CardHeader title={t("pve.summary.nodes")} />
        <Table>
          <THead>
            <tr>
              <TH>{t("pve.guests.columns.node")}</TH>
              <TH>{t("pve.guests.columns.status")}</TH>
              <TH className="hidden md:table-cell">{t("pve.summary.version")}</TH>
              <TH className="hidden text-right md:table-cell">{t("pve.guests.columns.uptime")}</TH>
              <TH className="text-right">{t("pve.summary.cpuChart")}</TH>
              <TH className="text-right">{t("pve.summary.memChart")}</TH>
            </tr>
          </THead>
          <TBody>
            {data.nodes.map((node) => (
              <NodeRow key={node.name} node={node} />
            ))}
          </TBody>
        </Table>
      </Card>

      {data.nodes.length > 0 && <ClusterCharts instanceId={instanceId} nodes={data.nodes} />}
    </div>
  );
}

function SummarySkeleton() {
  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-3 xl:grid-cols-5">
        {Array.from({ length: 5 }, (_, i) => (
          <Card key={i} className="p-3">
            <Skeleton className="h-3 w-24" />
            <Skeleton className="mt-2 h-5 w-20" />
          </Card>
        ))}
      </div>
      <Card className="p-4">
        <Skeleton className="h-5 w-40" />
        <Skeleton className="mt-4 h-4 w-full" />
        <Skeleton className="mt-3 h-4 w-full" />
      </Card>
    </div>
  );
}

function StatTile({
  label,
  value,
  extra,
  meterPct,
}: {
  label: string;
  value: ReactNode;
  /** Optional second row (e.g. the quorum state) under the value. */
  extra?: ReactNode;
  meterPct?: number;
}) {
  const clamped = meterPct === undefined ? undefined : Math.min(Math.max(meterPct, 0), 100);
  return (
    <Card className="p-3">
      <p className="text-fg-muted truncate text-xs">{label}</p>
      <div className="text-fg mt-1 truncate text-base font-semibold tabular-nums">{value}</div>
      {extra !== undefined && <div className="mt-1">{extra}</div>}
      {clamped !== undefined && <Bar pct={clamped} className="mt-2 w-full" />}
    </Card>
  );
}

function Bar({ pct, className }: { pct: number; className?: string }) {
  const clamped = Math.min(Math.max(pct, 0), 100);
  return (
    <span className={cn("bg-bg-subtle block h-1 overflow-hidden rounded-sm", className)}>
      <span
        className={cn("block h-full rounded-sm transition-[width]", capacityBarClass(clamped))}
        style={{ width: `${clamped}%` }}
      />
    </span>
  );
}

/**
 * Proxmox reports versions like "pve-manager/9.2.10/43df2e01f27a1a19"; the
 * build hash after the second slash is noise at table scale.
 */
function shortPveVersion(version: string | undefined): string {
  if (!version) return "Proxmox VE";
  return version.split("/").slice(0, 2).join("/");
}

/**
 * One node's live state. Offline nodes stay on the board without bars: their
 * last-reported numbers would only mislead.
 */
function NodeRow({ node }: { node: PveNode }) {
  const { t } = useTranslation();
  // Clicking a node in the resource tree lands here rather than at the top.
  const focused = useHashFocus(nodeAnchor(node.name));
  const online = node.status === "online";
  const cpuPct = node.cpu * 100;
  const memPct = node.maxMemBytes > 0 ? (node.memBytes / node.maxMemBytes) * 100 : 0;

  return (
    <TR
      id={nodeAnchor(node.name)}
      className={cn("scroll-mt-6 transition-colors duration-300", focused && "bg-accent-soft/40")}
    >
      <TD className="text-fg font-medium whitespace-nowrap">{node.name}</TD>
      <TD>
        <StatusText tone={online ? "success" : "danger"}>
          {online ? t("pve.summary.nodeOnline") : node.status === "offline" ? t("pve.summary.nodeOffline") : node.status}
        </StatusText>
      </TD>
      <TD className="text-fg-muted hidden font-mono text-xs md:table-cell">
        {online ? shortPveVersion(node.pveVersion) : "—"}
      </TD>
      <TD className="text-fg-muted hidden text-right whitespace-nowrap md:table-cell">
        {online ? formatDuration(node.uptimeSeconds) : "—"}
      </TD>
      <TD className="text-fg-muted text-right whitespace-nowrap">
        {online ? (
          <span className="inline-flex items-center justify-end gap-2">
            <Bar pct={cpuPct} className="w-16" />
            {t("pve.summary.nodeCpu", { pct: cpuPct.toFixed(cpuPct < 10 ? 1 : 0), count: node.maxCpu })}
          </span>
        ) : (
          "—"
        )}
      </TD>
      <TD className="text-fg-muted text-right whitespace-nowrap">
        {online ? (
          <span className="inline-flex items-center justify-end gap-2">
            <Bar pct={memPct} className="w-16" />
            {t("pve.summary.memValue", {
              used: formatBytes(node.memBytes),
              total: formatBytes(node.maxMemBytes),
              pct: Math.round(memPct),
            })}
          </span>
        ) : (
          "—"
        )}
      </TD>
    </TR>
  );
}

/* ---- history charts --------------------------------------------------------- */

type NodeSeries = { cpu: ChartSeries; mem: ChartSeries };

/**
 * ClusterCharts plots the last hour of every node's CPU and memory from the
 * metrics engine — one line per node in the fixed categorical order, so the
 * same node wears the same color in both charts. Node timestamps are not
 * bucket-aligned across nodes; MultiSeriesChart null-joins them instead of
 * pretending they sum.
 */
function ClusterCharts({ instanceId, nodes }: { instanceId: string; nodes: PveNode[] }) {
  const { t } = useTranslation();
  const [series, setSeries] = useState<Record<string, NodeSeries>>({});

  const handleSeries = useCallback((node: string, s: NodeSeries) => {
    setSeries((prev) => ({ ...prev, [node]: s }));
  }, []);

  // Order by node index so colors stay stable across renders.
  const loaded = nodes.map((n) => series[n.name]).filter((s): s is NodeSeries => Boolean(s));
  const cpuSeries = loaded.map((s) => s.cpu);
  const memSeries = loaded.map((s) => s.mem);
  const hasCpu = cpuSeries.some((s) => s.points.length > 0);
  const hasMem = memSeries.some((s) => s.points.length > 0);

  return (
    <>
      {nodes.map((node, i) => (
        <NodeSeriesLoader
          key={node.name}
          instanceId={instanceId}
          node={node.name}
          color={`--hh-series-${(i % 6) + 1}`}
          onSeries={handleSeries}
        />
      ))}
      <div className="grid items-start gap-3 lg:grid-cols-2">
        <Card className="p-4">
          <p className="text-fg mb-2 text-base font-semibold">
            {t("pve.summary.chartCpu")}
          </p>
          {hasCpu ? <MultiSeriesChart series={cpuSeries} height={180} /> : <ChartCollecting />}
        </Card>
        <Card className="p-4">
          <p className="text-fg mb-2 text-base font-semibold">
            {t("pve.summary.chartMem")}
          </p>
          {hasMem ? <MultiSeriesChart series={memSeries} height={180} /> : <ChartCollecting />}
        </Card>
      </div>
    </>
  );
}

/**
 * NodeSeriesLoader loads one node's cpu + mem_used series and lifts them to
 * the parent — one metrics hook pair per mounted loader, so the hook count
 * stays constant (Rules of Hooks) while the combined charts plot them all.
 */
function NodeSeriesLoader({
  instanceId,
  node,
  color,
  onSeries,
}: {
  instanceId: string;
  node: string;
  color: string;
  onSeries: (node: string, series: NodeSeries) => void;
}) {
  const topic = `metrics:proxmox/${instanceId}`;
  const resource = `proxmox/${instanceId}/node/${node}`;
  const cpu = useMetricSeries(topic, resource, "cpu");
  const mem = useMetricSeries(topic, resource, "mem_used");

  useEffect(() => {
    onSeries(node, {
      cpu: { key: `${resource}|cpu`, label: node, unit: "fraction", points: cpu, color },
      mem: { key: `${resource}|mem_used`, label: node, unit: "bytes", points: mem, color },
    });
  }, [node, resource, color, cpu, mem, onSeries]);

  return null;
}

function ChartCollecting() {
  const { t } = useTranslation();
  return (
    <div className="text-fg-muted flex h-[180px] items-center justify-center text-sm">
      {t("pve.summary.collecting")}
    </div>
  );
}
