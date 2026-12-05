// Updates: HomeHub itself and every PatchPilot host's pending updates, in
// the stacked tables of UniFi's Settings > Updates (screenshot 26).
import { useMemo } from "react";
import { Link } from "@tanstack/react-router";
import { useQueries } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Binoculars, Boxes, CircleArrowUp, History, Server, ServerCog } from "lucide-react";
import { api, unwrap, type Integration, type PatchpilotHost, type PatchpilotSchedule } from "@/lib/api";
import { formatDateTime, formatDuration, formatRelative, cn } from "@/lib/utils";
import { PageLoader } from "@/ui/misc";
import { managerLabel, usePatchpilotHostRuns } from "@/pages/patchpilot/shared";
import { Empty, LinkBar, Notice, PageBody, Pill, SidePanel, type Tone } from "../ui";
import { useHealthReport, usePatchpilotFleets, useSystemsOfType } from "./common";
import { Facts, OpenButton, PanelHeader, STATS_TAB_ICON, StatsTab, usePanelId, usePanelTab, useResourceSeries } from "./panel";

export function UpdatesPage() {
  const { t } = useTranslation();
  const health = useHealthReport();
  const { integrations, rows: fleets } = useSystemsOfType("patchpilot");
  const hosts = usePatchpilotFleets(fleets);
  const schedules = useQueries({
    queries: fleets.map((fleet) => ({
      queryKey: ["patchpilot", fleet.id, "schedules"],
      queryFn: async (): Promise<PatchpilotSchedule[]> =>
        unwrap(await api.GET("/patchpilot/{id}/schedules", { params: { path: { id: fleet.id } } })),
      staleTime: 20_000,
    })),
  });

  const [openId, setOpenId] = usePanelId();

  if (integrations.isLoading || (health.allowed && health.isLoading)) return <PageLoader />;

  const nothing = !health.allowed && fleets.length === 0;
  const selected = fleets
    .map((fleet, i) => ({ fleet, host: hosts[i]?.data?.find((h) => h.id === openId), schedules: schedules[i]?.data ?? [] }))
    .find((x) => x.host);

  return (
    <div className="relative flex h-full min-h-0 flex-col">
    <PageBody className="pt-4">
      <div className="max-w-[1120px] space-y-5">
        {nothing && (
          <Empty icon={CircleArrowUp} title={t("console.systems.updates.emptyTitle")}>
            {t("console.systems.updates.emptyBody")}
          </Empty>
        )}

        {health.allowed && health.data && (
          <table className="u-tbl table-fixed">
            <Cols />
            <thead>
              <tr>
                <th>HomeHub</th>
                <th>{t("console.systems.updates.cols.status")}</th>
                <th>{t("console.systems.updates.cols.version")}</th>
                <th colSpan={3}>{t("console.systems.updates.cols.uptime")}</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td className="text-fg/90">
                  <span className="flex items-center gap-2.5">
                    <Boxes className="text-fg-muted size-4" />
                    HomeHub
                  </span>
                </td>
                <td>{t("console.systems.updates.running")}</td>
                <td className="u-num">{health.data.version}</td>
                <td className="u-num" colSpan={3}>
                  {formatDuration(health.data.uptimeSeconds)}
                </td>
              </tr>
            </tbody>
          </table>
        )}

        {fleets.map((fleet, i) => (
          <FleetTable
            key={fleet.id}
            fleet={fleet}
            hosts={hosts[i]?.data}
            error={!!hosts[i]?.isError}
            loading={!!hosts[i]?.isLoading}
            schedules={schedules[i]?.data ?? []}
            openId={openId}
            onOpen={setOpenId}
          />
        ))}
      </div>
    </PageBody>
    {selected?.host && (
      <HostPanel fleet={selected.fleet} host={selected.host} schedules={selected.schedules} onClose={() => setOpenId(undefined)} />
    )}
    </div>
  );
}

function FleetTable({
  fleet,
  hosts,
  error,
  loading,
  schedules,
  openId,
  onOpen,
}: {
  fleet: Integration;
  hosts: PatchpilotHost[] | undefined;
  error: boolean;
  loading: boolean;
  schedules: PatchpilotSchedule[];
  openId: string | undefined;
  onOpen: (id: string) => void;
}) {
  const { t } = useTranslation();
  const sorted = useMemo(
    () =>
      [...(hosts ?? [])].sort(
        (a, b) => Number(b.updatesPending > 0) - Number(a.updatesPending > 0) || a.name.localeCompare(b.name),
      ),
    [hosts],
  );
  const pending = sorted.reduce((n, h) => n + h.updatesPending, 0);

  return (
    <section>
      <table className="u-tbl u-tbl-hover table-fixed">
        <Cols />
        <thead>
          <tr>
            <th className="truncate" title={pending > 0 ? t("console.systems.updates.fleetPending", { count: pending }) : undefined}>
              {fleet.name}
            </th>
            <th>{t("console.systems.updates.cols.status")}</th>
            <th>{t("console.systems.updates.cols.manager")}</th>
            <th>{t("console.systems.updates.cols.os")}</th>
            <th>{t("console.systems.updates.cols.autoUpdate")}</th>
            <th>{t("console.systems.updates.cols.checked")}</th>
          </tr>
        </thead>
        <tbody>
          {loading && (
            <tr className="hover:bg-transparent">
              <td colSpan={6} className="text-fg-faint">
                {t("console.systems.updates.loading")}
              </td>
            </tr>
          )}
          {error && (
            <tr className="hover:bg-transparent">
              <td colSpan={6} className="u-wrap py-2">
                <Notice tone="warn">{t("console.systems.updates.fleetError")}</Notice>
              </td>
            </tr>
          )}
          {!loading && !error && sorted.length === 0 && (
            <tr className="hover:bg-transparent">
              <td colSpan={6} className="text-fg-faint">
                {t("console.systems.updates.noHosts")}
              </td>
            </tr>
          )}
          {sorted.map((host) => {
            const Icon = host.isProxmox ? ServerCog : Server;
            const auto = schedules.filter((s) => s.enabled && s.hostIds.includes(host.id));
            const next = auto
              .map((s) => s.nextRunAt)
              .filter((d): d is string => !!d)
              .sort()[0];
            const open = () => onOpen(host.id);
            return (
              <tr key={host.id} className={cn(!host.enabled && "is-faded", host.id === openId && "is-selected")} onClick={open} tabIndex={0} onKeyDown={(e) => e.key === "Enter" && open()}>
                <td className="text-fg/90 truncate">
                  <span className="flex min-w-0 items-center gap-2.5">
                    <Icon className="text-fg-muted size-4 shrink-0" />
                    <span className="truncate">{host.name}</span>
                  </span>
                </td>
                <td>
                  <span className="flex items-center gap-2">
                    {!host.enabled ? (
                      t("console.systems.updates.disabled")
                    ) : host.updatesPending > 0 ? (
                      <span className="text-brand">{t("console.systems.updates.pending", { count: host.updatesPending })}</span>
                    ) : host.lastCheckedAt ? (
                      t("console.systems.updates.upToDate")
                    ) : (
                      <span className="text-fg-faint">{t("console.systems.updates.notChecked")}</span>
                    )}
                    {host.rebootRequired && <Pill tone="orange">{t("console.systems.updates.reboot")}</Pill>}
                  </span>
                </td>
                <td>{managerLabel(host.packageManager)}</td>
                <td className="truncate" title={host.osPretty}>
                  {host.osPretty || "-"}
                </td>
                <td className="truncate">
                  {auto.length === 0 ? (
                    "-"
                  ) : (
                    <span title={auto.map((s) => s.name).join(", ")}>
                      {auto[0].name}
                      {auto.length > 1 && <span className="text-fg-faint"> +{auto.length - 1}</span>}
                      {next && <span className="text-fg-faint ml-2">{formatNext(next)}</span>}
                    </span>
                  )}
                </td>
                <td title={host.lastCheckedAt ? formatDateTime(host.lastCheckedAt) : undefined}>
                  {host.lastCheckedAt ? formatRelative(host.lastCheckedAt) : "-"}
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
      <div className="mt-3 pl-3">
        <LinkBar>
          <Link to="/patchpilot/$instanceId" params={{ instanceId: fleet.id }} className="u-link">
            {t("console.systems.updates.hosts")}
          </Link>
          <Link to="/patchpilot/$instanceId/schedules" params={{ instanceId: fleet.id }} className="u-link">
            {t("console.systems.updates.schedules")}
          </Link>
          <Link to="/patchpilot/$instanceId/runs" params={{ instanceId: fleet.id }} className="u-link">
            {t("console.systems.updates.runs")}
          </Link>
        </LinkBar>
      </div>
    </section>
  );
}

/** One column grid for every table, so Status and Version line up down the page as in UniFi. */
function Cols() {
  return (
    <colgroup>
      <col className="w-[250px]" />
      <col className="w-[200px]" />
      <col className="w-[150px]" />
      <col className="w-[240px]" />
      <col className="w-[230px]" />
      <col />
    </colgroup>
  );
}

/** "Sun 03:00": the next scheduled run, as short as UniFi's "Weekly 12 AM Sun". */
function formatNext(iso: string): string {
  return new Date(iso).toLocaleString(document.documentElement.lang || undefined, { weekday: "short", hour: "2-digit", minute: "2-digit" });
}

/** The panel a host row opens: its update state, schedules, recent runs and the way to its page. */
function HostPanel({
  fleet,
  host,
  schedules,
  onClose,
}: {
  fleet: Integration;
  host: PatchpilotHost;
  schedules: PatchpilotSchedule[];
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const base = `patchpilot/${fleet.id}/host/${host.id}`;
  const series = useResourceSeries((r) => r === base, true);
  const runs = usePatchpilotHostRuns(fleet.id, host.id);
  const tabs = [
    { id: "overview", icon: Binoculars, label: t("console.systems.panel.overview") },
    { id: "runs", icon: History, label: t("console.systems.panel.runs") },
    ...(series.length > 0 ? [{ id: "stats", icon: STATS_TAB_ICON, label: t("console.systems.panel.stats") }] : []),
  ];
  const [tab, setTab] = usePanelTab(tabs);
  const auto = schedules.filter((s) => s.hostIds.includes(host.id));
  const status = !host.enabled
    ? t("console.systems.updates.disabled")
    : host.updatesPending > 0
      ? t("console.systems.updates.pending", { count: host.updatesPending })
      : host.lastCheckedAt
        ? t("console.systems.updates.upToDate")
        : t("console.systems.updates.notChecked");
  const tone: Tone = !host.enabled || !host.lastCheckedAt ? "off" : host.updatesPending > 0 ? "info" : "ok";
  const runTone = (s: string): Tone | undefined =>
    s === "success" ? "ok" : s === "failed" ? "bad" : s === "partial" || s === "rolled_back" || s === "cancelled" ? "warn" : s === "running" ? "info" : undefined;
  return (
    <SidePanel open onClose={onClose} title={host.name} subtitle={fleet.name} tabs={tabs} tab={tab} onTab={setTab}>
      {tab === "stats" ? (
        <StatsTab series={series} base={base} />
      ) : tab === "runs" ? (
        runs.data && runs.data.length > 0 ? (
          <Facts
            rows={runs.data.slice(0, 15).map((r) => ({
              label: r.startedAt ? formatDateTime(r.startedAt) : t(`patchpilot.status.${r.status}`, { defaultValue: r.status }),
              value:
                r.status === "success"
                  ? t("console.systems.panel.upgraded", { count: r.packagesUpgraded })
                  : t(`patchpilot.status.${r.status}`, { defaultValue: r.status }),
              tone: runTone(r.status),
              title: r.errorSummary || undefined,
            }))}
          />
        ) : (
          <p className="text-fg-muted px-1 py-2 text-sm">{runs.isLoading ? t("console.systems.updates.loading") : t("console.systems.panel.noRuns")}</p>
        )
      ) : (
        <>
          <PanelHeader
            icon={host.isProxmox ? ServerCog : Server}
            name={host.name}
            status={status}
            tone={tone}
            sub={`${host.hostname}${host.sshPort !== 22 ? `:${host.sshPort}` : ""}`}
          >
            <OpenButton to={`/patchpilot/${fleet.id}/host/${host.id}`}>{t("console.systems.panel.openHost")}</OpenButton>
          </PanelHeader>
          <Facts
            rows={[
              { label: t("console.systems.panel.pending"), value: host.updatesPending, tone: host.updatesPending > 0 ? "info" : undefined },
              { label: t("console.systems.updates.reboot"), value: host.rebootRequired ? t("console.systems.panel.yes") : t("console.systems.panel.no"), tone: host.rebootRequired ? "warn" : undefined },
              { label: t("console.systems.updates.cols.checked"), value: host.lastCheckedAt ? formatRelative(host.lastCheckedAt) : "-", title: host.lastCheckedAt ? formatDateTime(host.lastCheckedAt) : undefined },
              !!host.lastRunStatus && {
                label: t("console.systems.panel.lastRun"),
                value: `${t(`patchpilot.status.${host.lastRunStatus}`, { defaultValue: host.lastRunStatus })}${host.lastRunAt ? `, ${formatRelative(host.lastRunAt)}` : ""}`,
                tone: runTone(host.lastRunStatus),
              },
              { label: t("console.systems.updates.cols.os"), value: host.osPretty || "-", title: host.osPretty },
              { label: t("console.systems.updates.cols.manager"), value: managerLabel(host.packageManager) },
              !!host.arch && { label: t("console.systems.panel.arch"), value: host.arch },
              { label: t("console.systems.panel.autoReboot"), value: host.autoReboot ? t("console.systems.panel.yes") : t("console.systems.panel.no") },
              host.critical && { label: t("console.systems.panel.critical"), value: t("console.systems.panel.yes"), tone: "warn" },
            ]}
          />
          <Facts
            title={t("console.systems.updates.cols.autoUpdate")}
            rows={
              auto.length === 0
                ? [{ label: t("console.systems.panel.noSchedule"), value: "-" }]
                : auto.map((s) => ({
                    label: s.name,
                    value: !s.enabled ? t("console.systems.updates.disabled") : s.nextRunAt ? formatDateTime(s.nextRunAt) : "-",
                    tone: s.enabled ? undefined : ("off" as Tone),
                  }))
            }
          />
        </>
      )}
    </SidePanel>
  );
}
