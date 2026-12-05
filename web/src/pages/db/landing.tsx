import { useQueries, useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import {
  Activity,
  AlertTriangle,
  Boxes,
  Cable,
  Clock,
  Database,
  HardDrive,
  Layers,
  MemoryStick,
  SquareTerminal,
  Timer,
  Users,
} from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { api, unwrap, type DbInstance } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { SHELL } from "@/lib/perms";
import { useLiveInvalidate } from "@/lib/live";
import { useMetricSeries } from "@/lib/metrics";
import { statusTone } from "@/lib/systems";
import { formatBytes, formatDuration } from "@/lib/utils";
import { MiniStat } from "@/components/mini-stat";
import { Card, CardHeader } from "@/ui/card";
import { StatusDot, StatusText } from "@/ui/badge";
import { PageHeader } from "@/ui/page-header";
import { Skeleton } from "@/ui/skeleton";
import { Sparkline } from "@/ui/sparkline";
import { EmptyState, ErrorState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { TimeSeriesChart } from "@/components/time-series-chart";
import { dbResource, engineBadgeLabel, useDbInstances } from "./shared";

/** Secondary-button look for a link, since Button renders a button element. */
const linkButton =
  "border-edge bg-surface hover:bg-surface-hover hover:border-edge-strong text-fg inline-flex h-8 items-center gap-1.5 rounded-md border px-3 text-sm font-medium transition-colors";

/**
 * DbLandingPage is the fleet dashboard for every database instance the user
 * may see: aggregate tiles up top (health, combined throughput, database
 * count, engines) and one table row per instance with a live ops/s sparkline,
 * key stats, and quick links into the module.
 */
export function DbLandingPage() {
  const { t } = useTranslation();
  const { can } = useAuth();

  const instances = useDbInstances();
  useLiveInvalidate("integrations", [["db", "instances"]]);

  const list = instances.data ?? [];
  const connected = list.filter((i) => i.status === "connected");

  // One databases query per connected instance — the same keys the module's
  // tabs use, so whatever was fetched there is reused here and vice versa.
  const databaseCounts = useQueries({
    queries: connected.map((instance) => ({
      queryKey: ["db", instance.id, "databases"],
      queryFn: async () =>
        unwrap(await api.GET("/db/{id}/databases", { params: { path: { id: instance.id } } })),
      staleTime: 30_000,
    })),
  });

  if (instances.isLoading) return <LandingSkeleton />;
  if (instances.isError) {
    return (
      <Card>
        <ErrorState error={instances.error} onRetry={() => void instances.refetch()} />
      </Card>
    );
  }

  if (list.length === 0) {
    return (
      <Card>
        <EmptyState
          icon={Database}
          title={t("db.empty.title")}
          action={
            can("system/integrations", "configure") ? (
              <Link to="/systems" className="text-accent text-sm hover:underline">
                {t("db.empty.action")}
              </Link>
            ) : undefined
          }
        />
      </Card>
    );
  }

  // A single instance gets the whole page — deep stats, live charts, database
  // and session leaderboards — instead of fleet tiles plus one row.
  if (list.length === 1) {
    return (
      <SingleDbDashboard
        instance={list[0]}
        consoleVisible={list[0].engine === "mysql" && can(dbResource(list[0]), SHELL)}
      />
    );
  }

  const online = connected.length;
  const totalOps = connected.reduce((sum, i) => sum + (i.stats?.opsPerSec ?? 0), 0);

  // Sum settles once every per-instance list has answered; partial sums flicker.
  const countsSettled = databaseCounts.every((q) => !q.isPending);
  const totalDatabases = databaseCounts.reduce((sum, q) => sum + (q.data?.length ?? 0), 0);

  // Distinct engine products across the fleet; each row carries the version.
  const engines = [...new Set(list.map((i) => engineBadgeLabel(i).split(" ")[0]))];

  return (
    <div className="space-y-4">
      <PageHeader title={t("db.title")} context={t("db.instancesSummary", { online, total: list.length })} />

      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <MiniStat
          icon={Database}
          label={t("db.dashboard.instancesOnline")}
          value={`${online}/${list.length}`}
          tone={online === list.length ? "success" : online > 0 ? "warning" : "danger"}
        />
        <MiniStat
          icon={Activity}
          label={t("db.dashboard.throughput")}
          value={t("db.dashboard.throughputValue", { ops: totalOps.toFixed(1) })}
        />
        <MiniStat
          icon={Boxes}
          label={t("db.dashboard.databases")}
          value={countsSettled ? totalDatabases.toLocaleString() : "—"}
        />
        <div className="col-span-2 lg:col-span-1">
          <MiniStat icon={Layers} label={t("db.dashboard.engines")} value={engines.join(", ")} />
        </div>
      </div>

      <Card className="overflow-hidden">
        <Table>
          <THead>
            <TR>
              <TH>{t("db.dashboard.instance")}</TH>
              <TH className="hidden md:table-cell">{t("db.dashboard.host")}</TH>
              <TH className="hidden lg:table-cell">{t("db.dashboard.opsSpark")}</TH>
              <TH className="text-right">{t("db.dashboard.opsNow")}</TH>
              <TH className="hidden text-right sm:table-cell">{t("db.dashboard.connections")}</TH>
              <TH className="hidden text-right md:table-cell">{t("db.dashboard.uptime")}</TH>
              <TH className="hidden text-right xl:table-cell">{t("db.dashboard.slowQueries")}</TH>
              <TH className="hidden text-right xl:table-cell">{t("db.dashboard.memResident")}</TH>
              <TH aria-label={t("common.actions")} className="hidden lg:table-cell" />
            </TR>
          </THead>
          <TBody>
            {list.map((instance) => (
              <InstanceRow
                key={instance.id}
                instance={instance}
                consoleVisible={instance.engine === "mysql" && can(dbResource(instance), SHELL)}
              />
            ))}
          </TBody>
        </Table>
      </Card>
    </div>
  );
}

// ---- single-instance dashboard ------------------------------------------------

function SingleDbDashboard({ instance, consoleVisible }: { instance: DbInstance; consoleVisible: boolean }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { can } = useAuth();
  const canSeeSessions = can(dbResource(instance), "control");
  const isMongo = instance.engine === "mongodb";
  const offline = instance.status !== "connected";
  const stats = instance.stats;

  const resource = dbResource(instance);
  const ops = useMetricSeries(`metrics:${resource}`, resource, isMongo ? "ops_per_sec" : "qps");
  const conns = useMetricSeries(
    `metrics:${resource}`,
    resource,
    isMongo ? "connections_current" : "threads_connected",
  );

  const databases = useQuery({
    queryKey: ["db", instance.id, "databases"],
    queryFn: async () =>
      unwrap(await api.GET("/db/{id}/databases", { params: { path: { id: instance.id } } })),
    staleTime: 30_000,
    enabled: !offline,
  });
  const sessions = useQuery({
    queryKey: ["db", instance.id, "sessions"],
    queryFn: async () =>
      unwrap(await api.GET("/db/{id}/sessions", { params: { path: { id: instance.id } } })),
    refetchInterval: 10_000,
    enabled: !offline && canSeeSessions,
  });

  const dbs = [...(databases.data ?? [])].sort((a, b) => b.sizeBytes - a.sizeBytes);
  const totalSize = dbs.reduce((sum, d) => sum + d.sizeBytes, 0);
  const activeSessions = [...(sessions.data ?? [])]
    .filter((s) => (s.command ?? "").toLowerCase() !== "sleep")
    .sort((a, b) => b.timeSec - a.timeSec);

  return (
    <div className="space-y-4">
      <PageHeader
        title={
          <>
            {instance.name}
            <StatusText tone={statusTone[instance.status]} className="text-sm font-normal">
              {t(`integrations.status.${instance.status}`)}
            </StatusText>
          </>
        }
        context={
          <>
            {engineBadgeLabel(instance)}
            {instance.host && (
              <>
                {" · "}
                <span className="font-mono text-xs">{instance.host}</span>
              </>
            )}
            {instance.connectionUser && ` · ${t("db.dashboard.asUser", { user: instance.connectionUser })}`}
          </>
        }
        actions={
          <>
            <QuickLink to="/db/$instanceId" params={{ instanceId: instance.id }} icon={Boxes} label={t("db.tabs.databases")} />
            {consoleVisible && (
              <QuickLink to="/db/$instanceId/console" params={{ instanceId: instance.id }} icon={SquareTerminal} label={t("db.tabs.console")} />
            )}
            {canSeeSessions && (
              <QuickLink to="/db/$instanceId/sessions" params={{ instanceId: instance.id }} icon={Users} label={t("db.tabs.sessions")} />
            )}
            <QuickLink to="/db/$instanceId/performance" params={{ instanceId: instance.id }} icon={Activity} label={t("db.tabs.performance")} />
          </>
        }
      />

      {offline && (
        <div className="bg-danger-soft text-danger-soft-fg flex items-start gap-2 rounded-lg px-4 py-3 text-sm" role="alert">
          <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden />
          <span>
            {t(`integrations.status.${instance.status}`)}
            {instance.statusMessage && `: ${instance.statusMessage}`}
          </span>
        </div>
      )}

      <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 xl:grid-cols-6">
        <MiniStat
          icon={Activity}
          label={t("db.dashboard.throughput")}
          value={stats?.opsPerSec != null ? t("db.dashboard.throughputValue", { ops: stats.opsPerSec.toFixed(1) }) : "—"}
        />
        <MiniStat
          icon={Cable}
          label={t("db.dashboard.connections")}
          value={
            stats?.connectionsCurrent != null
              ? `${stats.connectionsCurrent}${stats.connectionsMax ? ` / ${stats.connectionsMax}` : ""}`
              : "—"
          }
        />
        <MiniStat
          icon={Clock}
          label={t("db.dashboard.uptime")}
          value={stats?.uptimeSeconds != null ? formatDuration(stats.uptimeSeconds) : "—"}
        />
        <MiniStat icon={Boxes} label={t("db.dashboard.databases")} value={databases.data ? String(dbs.length) : "—"} />
        <MiniStat icon={HardDrive} label={t("db.dashboard.totalSize")} value={databases.data ? formatBytes(totalSize) : "—"} />
        {isMongo ? (
          <MiniStat
            icon={MemoryStick}
            label={t("db.dashboard.memResident")}
            value={stats?.memResidentMb != null ? formatBytes(stats.memResidentMb * 1024 * 1024) : "—"}
          />
        ) : (
          <MiniStat
            icon={Timer}
            label={t("db.dashboard.slowQueries")}
            value={stats?.slowQueriesTotal != null ? stats.slowQueriesTotal.toLocaleString() : "—"}
          />
        )}
      </div>

      <div className="grid items-start gap-3 lg:grid-cols-2">
        <Card className="p-3">
          <p className="text-fg-muted mb-1 text-xs">{t("db.dashboard.opsSpark")}</p>
          <TimeSeriesChart points={ops} kind="count" height={130} />
        </Card>
        <Card className="p-3">
          <p className="text-fg-muted mb-1 text-xs">{t("db.dashboard.connections")}</p>
          <TimeSeriesChart points={conns} kind="count" height={130} />
        </Card>
      </div>

      <div className="grid items-start gap-3 lg:grid-cols-2">
        <Card className="overflow-hidden">
          <CardHeader title={t("db.dashboard.largestDatabases")} />
          {dbs.length === 0 ? (
            <p className="text-fg-muted px-4 py-6 text-center text-sm">{t("db.dashboard.noData")}</p>
          ) : (
            <Table>
              <THead>
                <TR>
                  <TH className="pl-4">{t("db.databases.columns.name")}</TH>
                  <TH className="text-right">{t("db.databases.columns.size")}</TH>
                  <TH className="text-right">{t("db.databases.columns.objects")}</TH>
                </TR>
              </THead>
              <TBody>
                {dbs.slice(0, 8).map((d) => (
                  <TR
                    key={d.name}
                    interactive
                    onClick={() => void navigate({ to: "/db/$instanceId", params: { instanceId: instance.id } })}
                  >
                    <TD className="max-w-0 w-full pl-4">
                      <Link
                        to="/db/$instanceId"
                        params={{ instanceId: instance.id }}
                        onClick={(e) => e.stopPropagation()}
                        className="text-fg block truncate font-mono text-xs"
                      >
                        {d.name}
                      </Link>
                    </TD>
                    <TD className="text-fg-muted text-right whitespace-nowrap">{formatBytes(d.sizeBytes)}</TD>
                    <TD className="text-fg-muted text-right">{d.objectCount.toLocaleString()}</TD>
                  </TR>
                ))}
              </TBody>
            </Table>
          )}
        </Card>

        <Card className="overflow-hidden">
          <CardHeader
            title={t("db.dashboard.activeSessions")}
            actions={
              <Link
                to="/db/$instanceId/sessions"
                params={{ instanceId: instance.id }}
                className="text-accent text-xs hover:underline"
              >
                {t("db.dashboard.allSessions")}
              </Link>
            }
          />
          {activeSessions.length === 0 ? (
            <p className="text-fg-muted px-4 py-6 text-center text-sm">{t("db.dashboard.noActiveSessions")}</p>
          ) : (
            <Table>
              <TBody>
                {activeSessions.slice(0, 8).map((s) => (
                  <TR key={s.id}>
                    <TD className="max-w-0 w-full pl-4">
                      <span className="text-fg block truncate font-mono text-xs" title={s.query || s.command}>
                        {s.query || s.command}
                      </span>
                      <span className="text-fg-muted block truncate text-xs">
                        {[s.user, s.database, s.client].filter(Boolean).join(" · ")}
                      </span>
                    </TD>
                    <TD className="text-fg-muted text-right whitespace-nowrap">
                      {s.timeSec < 60 ? `${s.timeSec}s` : formatDuration(s.timeSec)}
                    </TD>
                  </TR>
                ))}
              </TBody>
            </Table>
          )}
        </Card>
      </div>
    </div>
  );
}

function QuickLink({
  to,
  params,
  icon: Icon,
  label,
}: {
  to: string;
  params: Record<string, string>;
  icon: LucideIcon;
  label: string;
}) {
  return (
    <Link
      // The four targets are static module tabs; the generic prop defeats the
      // router's literal-type inference, so cast the pair together.
      // eslint-disable-next-line @typescript-eslint/no-explicit-any
      {...({ to, params } as any)}
      className={linkButton}
    >
      <Icon className="size-4" aria-hidden />
      {label}
    </Link>
  );
}

function LandingSkeleton() {
  return (
    <div className="space-y-4">
      <div className="space-y-2">
        <Skeleton className="h-5 w-36" />
        <Skeleton className="h-4 w-48" />
      </div>
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        {Array.from({ length: 4 }, (_, i) => (
          <Card key={i} className="p-3">
            <Skeleton className="h-4 w-24" />
            <Skeleton className="mt-2 h-6 w-16" />
          </Card>
        ))}
      </div>
      <Card className="space-y-2 p-3">
        <Skeleton className="h-8 w-full" />
        <Skeleton className="h-8 w-full" />
      </Card>
    </div>
  );
}

/**
 * One instance's row: name and status, an ops/s sparkline over the last hour,
 * the key stats, and quick links. Unreachable instances stay in the table with
 * the reported error in place of their numbers.
 */
function InstanceRow({ instance, consoleVisible }: { instance: DbInstance; consoleVisible: boolean }) {
  const { t } = useTranslation();
  const isMongo = instance.engine === "mongodb";
  const offline = instance.status !== "connected";
  const stats = instance.stats;

  // Same series the Performance tab charts, shrunk to a sparkline.
  const resource = dbResource(instance);
  const ops = useMetricSeries(`metrics:${resource}`, resource, isMongo ? "ops_per_sec" : "qps");

  const linkClass = "text-fg-muted hover:text-fg text-xs whitespace-nowrap transition-colors";

  return (
    <TR>
      <TD className="max-w-64">
        <span className="flex min-w-0 items-center gap-2">
          <StatusDot tone={statusTone[instance.status]} />
          <Link
            to="/db/$instanceId"
            params={{ instanceId: instance.id }}
            className="text-fg hover:text-accent truncate font-medium transition-colors"
          >
            {instance.name}
          </Link>
        </span>
        <span className="text-fg-muted block truncate pl-4 text-xs">{engineBadgeLabel(instance)}</span>
        {offline && (
          <span className="text-danger block pl-4 text-xs md:hidden">
            {t(`integrations.status.${instance.status}`)}
            {instance.statusMessage && `: ${instance.statusMessage}`}
          </span>
        )}
      </TD>
      <TD className="text-fg-muted hidden max-w-48 truncate font-mono text-xs md:table-cell">{instance.host || "—"}</TD>
      {offline ? (
        <TD colSpan={6} className="text-danger hidden text-xs md:table-cell">
          {t(`integrations.status.${instance.status}`)}
          {instance.statusMessage && `: ${instance.statusMessage}`}
        </TD>
      ) : (
        <>
          <TD className="hidden w-40 lg:table-cell">
            {ops.length > 1 ? (
              <Sparkline points={ops} height={24} />
            ) : (
              <span className="text-fg-subtle text-xs">{t("db.dashboard.noSamples")}</span>
            )}
          </TD>
          <TD className="text-right whitespace-nowrap">
            {typeof stats?.opsPerSec === "number" ? t("db.chips.ops", { ops: stats.opsPerSec.toFixed(1) }) : "—"}
          </TD>
          <TD className="text-fg-muted hidden text-right whitespace-nowrap sm:table-cell">
            {typeof stats?.connectionsCurrent === "number" && typeof stats?.connectionsMax === "number"
              ? `${stats.connectionsCurrent.toLocaleString()}/${stats.connectionsMax.toLocaleString()}`
              : "—"}
          </TD>
          <TD className="text-fg-muted hidden text-right whitespace-nowrap md:table-cell">
            {typeof stats?.uptimeSeconds === "number" ? formatDuration(stats.uptimeSeconds) : "—"}
          </TD>
          <TD className="text-fg-muted hidden text-right xl:table-cell">
            {!isMongo && typeof stats?.slowQueriesTotal === "number" ? stats.slowQueriesTotal.toLocaleString() : "—"}
          </TD>
          <TD className="text-fg-muted hidden text-right whitespace-nowrap xl:table-cell">
            {isMongo && typeof stats?.memResidentMb === "number"
              ? t("db.dashboard.memResidentValue", { mb: stats.memResidentMb.toLocaleString() })
              : "—"}
          </TD>
        </>
      )}
      <TD className="hidden lg:table-cell">
        {!offline && (
          <span className="flex items-center justify-end gap-3">
            {consoleVisible && (
              <Link to="/db/$instanceId/console" params={{ instanceId: instance.id }} className={linkClass}>
                {t("db.tabs.console")}
              </Link>
            )}
            <Link to="/db/$instanceId/sessions" params={{ instanceId: instance.id }} className={linkClass}>
              {t("db.tabs.sessions")}
            </Link>
          </span>
        )}
      </TD>
    </TR>
  );
}
