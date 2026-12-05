import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Archive, HardDrive, ListChecks, Tag } from "lucide-react";
import { MiniStat } from "@/components/mini-stat";
import { formatBytes, formatDateTime, formatRelative } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { EmptyState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { usePbsOverview } from "./queries";
import { Figures, MonitorPage, Panel, Usage, bytesOf, percent } from "./shared";

function taskTone(task: { status: string; failed: boolean }) {
  if (task.failed) return "danger" as const;
  if (!task.status) return "info" as const;
  return task.status.startsWith("WARNINGS") ? ("warning" as const) : ("success" as const);
}

export function PbsModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/pbs/$instanceId" });
  const query = usePbsOverview(instanceId);

  return (
    <MonitorPage type="pbs" instanceId={instanceId} query={query}>
      {(o) => {
        const used = o.datastores.reduce((sum, d) => sum + d.usedBytes, 0);
        const total = o.datastores.reduce((sum, d) => sum + d.totalBytes, 0);
        return (
          <>
            <Figures>
              <MiniStat icon={HardDrive} label={t("monitors.pbs.used")} value={total > 0 ? percent(used / total) : "—"} sub={total > 0 ? formatBytes(total) : undefined} />
              <MiniStat icon={Archive} label={t("monitors.pbs.groups")} value={o.groups.length} />
              <MiniStat
                icon={ListChecks}
                label={t("monitors.pbs.failedTasks")}
                value={o.failedTasks}
                tone={o.failedTasks > 0 ? "danger" : undefined}
              />
              <MiniStat icon={Tag} label={t("monitors.common.version")} value={o.version} />
            </Figures>

            <Panel title={t("monitors.pbs.datastores")} count={o.datastores.length}>
              {o.datastores.length === 0 ? (
                <EmptyState title={t("monitors.pbs.noDatastores")} />
              ) : (
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("common.name")}</TH>
                      <TH>{t("monitors.common.used")}</TH>
                      <TH>{t("monitors.common.total")}</TH>
                      <TH>{t("monitors.pbs.estimatedFull")}</TH>
                      <TH>{t("monitors.pbs.lastGc")}</TH>
                      <TH>{t("monitors.pbs.groups")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {o.datastores.map((d) => (
                      <TR key={d.name}>
                        <TD className="text-fg font-medium">{d.name}</TD>
                        <TD>
                          {d.error ? <StatusText tone="danger">{d.error}</StatusText> : <Usage used={d.usedBytes} total={d.totalBytes} />}
                        </TD>
                        <TD className="text-fg-muted">{bytesOf(d.totalBytes)}</TD>
                        <TD className="text-fg-muted whitespace-nowrap">
                          {d.estimatedFull ? formatDateTime(d.estimatedFull) : t("monitors.pbs.noForecast")}
                        </TD>
                        <TD className="text-fg-muted whitespace-nowrap">{formatRelative(d.lastGc)}</TD>
                        <TD className="text-fg-muted">{d.groupCount}</TD>
                      </TR>
                    ))}
                  </TBody>
                </Table>
              )}
            </Panel>

            <Panel title={t("monitors.pbs.backupGroups")} count={o.groups.length}>
              {o.groups.length === 0 ? (
                <EmptyState title={t("monitors.pbs.noGroups")} />
              ) : (
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("monitors.pbs.group")}</TH>
                      <TH>{t("monitors.pbs.datastore")}</TH>
                      <TH>{t("monitors.pbs.snapshots")}</TH>
                      <TH>{t("monitors.pbs.lastSnapshot")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {o.groups.map((g) => (
                      <TR key={`${g.datastore}/${g.type}/${g.id}`}>
                        <TD className="text-fg font-mono text-xs font-medium">{`${g.type}/${g.id}`}</TD>
                        <TD className="text-fg-muted">{g.datastore}</TD>
                        <TD className="text-fg-muted">{g.snapshots}</TD>
                        <TD className="text-fg-muted whitespace-nowrap" title={formatDateTime(g.lastBackup)}>
                          {formatRelative(g.lastBackup)}
                        </TD>
                      </TR>
                    ))}
                  </TBody>
                </Table>
              )}
            </Panel>

            {o.tasks.length > 0 && (
              <Panel title={t("monitors.pbs.tasks")} count={o.tasks.length}>
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("monitors.pbs.task")}</TH>
                      <TH>{t("monitors.pbs.target")}</TH>
                      <TH>{t("monitors.pbs.started")}</TH>
                      <TH>{t("monitors.pbs.result")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {o.tasks.map((task) => (
                      <TR key={task.id}>
                        <TD className="text-fg font-medium">{task.type}</TD>
                        <TD className="text-fg-muted font-mono text-xs">{task.target || "—"}</TD>
                        <TD className="text-fg-muted whitespace-nowrap">{formatDateTime(task.startedAt)}</TD>
                        <TD>
                          <StatusText tone={taskTone(task)}>{task.status || t("monitors.pbs.running")}</StatusText>
                        </TD>
                      </TR>
                    ))}
                  </TBody>
                </Table>
              </Panel>
            )}
          </>
        );
      }}
    </MonitorPage>
  );
}
