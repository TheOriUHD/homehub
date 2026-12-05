import { Fragment } from "react";
import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { BellRing, Crosshair, ListTree, Workflow } from "lucide-react";
import { MiniStat } from "@/components/mini-stat";
import { formatDateTime, formatRelative } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { EmptyState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { usePrometheusOverview } from "./queries";
import { Figures, MonitorPage, Panel } from "./shared";

const SEVERITY_TONE: Record<string, "danger" | "warning" | "neutral"> = { critical: "danger", warning: "warning" };

export function PrometheusModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/prometheus/$instanceId" });
  const query = usePrometheusOverview(instanceId);

  return (
    <MonitorPage type="prometheus" instanceId={instanceId} query={query}>
      {(o) => {
        const up = o.targets.filter((target) => target.health === "up").length;
        const jobs = [...new Set(o.targets.map((target) => target.job))];
        return (
          <>
            <Figures>
              <MiniStat icon={BellRing} label={t("monitors.prometheus.firing")} value={o.alerts.length} tone={o.alerts.length > 0 ? "warning" : undefined} />
              <MiniStat icon={Crosshair} label={t("monitors.prometheus.targetsUp")} value={`${up} / ${o.targets.length}`} tone={up < o.targets.length ? "warning" : undefined} />
              <MiniStat icon={Workflow} label={t("monitors.prometheus.jobs")} value={jobs.length} />
              <MiniStat icon={ListTree} label={t("monitors.prometheus.ruleGroups")} value={o.ruleGroups.length} />
            </Figures>

            {o.alertmanagerError && (
              <p className="text-warning-soft-fg text-sm">{t("monitors.prometheus.alertmanagerDown", { message: o.alertmanagerError })}</p>
            )}

            <Panel title={t("monitors.prometheus.alerts")} count={o.alerts.length}>
              {o.alerts.length === 0 ? (
                <EmptyState title={t("monitors.prometheus.noAlerts")} />
              ) : (
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("monitors.prometheus.alert")}</TH>
                      <TH>{t("monitors.prometheus.severity")}</TH>
                      <TH>{t("monitors.prometheus.since")}</TH>
                      <TH className="w-full">{t("monitors.prometheus.summary")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {o.alerts.map((a, i) => (
                      <TR key={`${a.name}-${i}`}>
                        <TD className="text-fg font-medium whitespace-nowrap">{a.name}</TD>
                        <TD>
                          <StatusText tone={SEVERITY_TONE[a.severity] ?? "neutral"}>{a.severity || "—"}</StatusText>
                        </TD>
                        <TD className="text-fg-muted whitespace-nowrap" title={formatDateTime(a.since)}>
                          {formatRelative(a.since)}
                        </TD>
                        <TD className="text-fg-muted">{a.summary || "—"}</TD>
                      </TR>
                    ))}
                  </TBody>
                </Table>
              )}
            </Panel>

            <Panel title={t("monitors.prometheus.targets")} count={o.targets.length}>
              {o.targets.length === 0 ? (
                <EmptyState title={t("monitors.prometheus.noTargets")} />
              ) : (
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("monitors.prometheus.instance")}</TH>
                      <TH>{t("monitors.prometheus.state")}</TH>
                      <TH>{t("monitors.prometheus.lastScrape")}</TH>
                      <TH className="w-full">{t("monitors.prometheus.lastError")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {jobs.map((job) => (
                      <Fragment key={job}>
                        <TR>
                          <TD colSpan={4} className="bg-surface-hover text-fg-muted text-xs font-medium">
                            {job}
                          </TD>
                        </TR>
                        {o.targets
                          .filter((target) => target.job === job)
                          .map((target) => (
                            <TR key={`${job}/${target.instance}`}>
                              <TD className="text-fg font-mono text-xs whitespace-nowrap">{target.instance}</TD>
                              <TD>
                                <StatusText tone={target.health === "up" ? "success" : target.health === "down" ? "danger" : "neutral"}>
                                  {t(`monitors.prometheus.health.${target.health}`, { defaultValue: target.health })}
                                </StatusText>
                              </TD>
                              <TD className="text-fg-muted whitespace-nowrap">{formatRelative(target.lastScrape)}</TD>
                              <TD className="text-fg-muted">{target.lastError || "—"}</TD>
                            </TR>
                          ))}
                      </Fragment>
                    ))}
                  </TBody>
                </Table>
              )}
            </Panel>

            {o.ruleGroups.length > 0 && (
              <Panel title={t("monitors.prometheus.ruleGroups")} count={o.ruleGroups.length}>
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("common.name")}</TH>
                      <TH>{t("monitors.prometheus.state")}</TH>
                      <TH>{t("monitors.prometheus.rules")}</TH>
                      <TH className="w-full">{t("monitors.prometheus.file")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {o.ruleGroups.map((g) => (
                      <TR key={`${g.file}/${g.name}`}>
                        <TD className="text-fg font-medium whitespace-nowrap">{g.name}</TD>
                        <TD>
                          <StatusText tone={g.bad > 0 ? "danger" : g.firing > 0 ? "warning" : "success"}>
                            {g.bad > 0
                              ? t("monitors.prometheus.groupBad", { count: g.bad })
                              : g.firing > 0
                                ? t("monitors.prometheus.groupFiring", { count: g.firing })
                                : t("monitors.prometheus.groupOk")}
                          </StatusText>
                        </TD>
                        <TD className="text-fg-muted">{g.rules}</TD>
                        <TD className="text-fg-muted font-mono text-xs">{g.file}</TD>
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
