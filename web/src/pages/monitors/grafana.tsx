import { Fragment } from "react";
import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { ChartLine, Database, FolderOpen, Tag } from "lucide-react";
import { MiniStat } from "@/components/mini-stat";
import { EmptyState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useGrafanaOverview } from "./queries";
import { Figures, MonitorPage, Panel } from "./shared";

export function GrafanaModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/grafana/$instanceId" });
  const query = useGrafanaOverview(instanceId);

  return (
    <MonitorPage type="grafana" instanceId={instanceId} query={query}>
      {(o, instance) => {
        const base = instance.webUrl?.replace(/\/$/, "");
        const folders = [...new Set(o.dashboards.map((d) => d.folder))];
        return (
          <>
            <Figures>
              <MiniStat icon={Tag} label={t("monitors.common.version")} value={o.version} />
              <MiniStat icon={Database} label={t("monitors.grafana.database")} value={o.database} tone={o.database === "ok" ? undefined : "danger"} />
              <MiniStat icon={ChartLine} label={t("monitors.grafana.dashboards")} value={o.dashboards.length} />
              <MiniStat icon={FolderOpen} label={t("monitors.grafana.folders")} value={folders.length} />
            </Figures>
            <Panel title={t("monitors.grafana.dashboards")} count={o.dashboards.length}>
              {o.dashboards.length === 0 ? (
                <EmptyState title={t("monitors.grafana.noDashboards")} />
              ) : (
                <Table>
                  <TBody>
                    {folders.map((folder) => (
                      <Fragment key={folder}>
                        <TR>
                          <TD className="bg-surface-hover text-fg-muted text-xs font-medium">{folder || t("monitors.grafana.noFolder")}</TD>
                        </TR>
                        {o.dashboards
                          .filter((d) => d.folder === folder)
                          .map((d) => (
                            <TR key={d.uid}>
                              <TD className="font-medium">
                                {base ? (
                                  <a href={`${base}${d.path}`} target="_blank" rel="noopener noreferrer" className="text-fg hover:underline">
                                    {d.title}
                                  </a>
                                ) : (
                                  <span className="text-fg">{d.title}</span>
                                )}
                              </TD>
                            </TR>
                          ))}
                      </Fragment>
                    ))}
                  </TBody>
                </Table>
              )}
            </Panel>
            {o.dataSources && (
              <Panel title={t("monitors.grafana.dataSources")} count={o.dataSources.length}>
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("common.name")}</TH>
                      <TH>{t("monitors.grafana.sourceType")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {o.dataSources.map((d) => (
                      <TR key={d.name}>
                        <TD className="text-fg font-medium">
                          {d.name}
                          {d.default && <span className="text-fg-muted ml-2 text-xs font-normal">{t("monitors.grafana.default")}</span>}
                        </TD>
                        <TD className="text-fg-muted">{d.type}</TD>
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
