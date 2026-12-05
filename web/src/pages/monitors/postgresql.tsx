import { useState } from "react";
import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Database, Gauge, HardDrive, Tag, Users } from "lucide-react";
import { MiniStat } from "@/components/mini-stat";
import { cn, formatBytes } from "@/lib/utils";
import { EmptyState, ErrorState } from "@/ui/states";
import { SkeletonRows } from "@/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { usePostgresqlOverview, usePostgresqlTables } from "./queries";
import { Figures, MonitorPage, Panel, percent } from "./shared";

function Tables({ instanceId, database }: { instanceId: string; database: string }) {
  const { t } = useTranslation();
  const tables = usePostgresqlTables(instanceId, database);
  if (tables.isLoading) return <SkeletonRows rows={4} />;
  if (tables.isError) return <ErrorState error={tables.error} onRetry={() => void tables.refetch()} />;
  const rows = tables.data ?? [];
  if (rows.length === 0) return <EmptyState title={t("monitors.postgresql.noTables")} />;
  return (
    <Table>
      <THead>
        <TR>
          <TH>{t("monitors.postgresql.schema")}</TH>
          <TH>{t("common.name")}</TH>
          <TH>{t("monitors.common.size")}</TH>
          <TH>{t("monitors.postgresql.rows")}</TH>
        </TR>
      </THead>
      <TBody>
        {rows.map((row) => (
          <TR key={`${row.schema}.${row.name}`}>
            <TD className="text-fg-muted">{row.schema}</TD>
            <TD className="text-fg font-medium">{row.name}</TD>
            <TD className="text-fg-muted">{formatBytes(row.sizeBytes)}</TD>
            <TD className="text-fg-muted">{`~${row.rows.toLocaleString()}`}</TD>
          </TR>
        ))}
      </TBody>
    </Table>
  );
}

export function PostgresqlModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/postgresql/$instanceId" });
  const query = usePostgresqlOverview(instanceId);
  const [picked, setPicked] = useState<string>();

  return (
    <MonitorPage type="postgresql" instanceId={instanceId} query={query}>
      {(o) => {
        const selected = o.databases.find((d) => d.name === picked)?.name ?? o.databases[0]?.name;
        const share = o.maxConnections > 0 ? o.connections / o.maxConnections : 0;
        return (
          <>
            <Figures>
              <MiniStat icon={Users} label={t("monitors.postgresql.connections")} value={`${o.connections} / ${o.maxConnections}`} tone={share > 0.85 ? "warning" : undefined} />
              <MiniStat icon={Database} label={t("monitors.postgresql.databases")} value={o.databases.length} sub={formatBytes(o.totalBytes)} />
              <MiniStat icon={Gauge} label={t("monitors.postgresql.cacheHit")} value={percent(o.cacheHitRatio)} />
              <MiniStat icon={Tag} label={t("monitors.common.version")} value={o.version.split(" ").slice(0, 2).join(" ")} />
            </Figures>

            <Panel title={t("monitors.postgresql.databases")} count={o.databases.length}>
              {o.databases.length === 0 ? (
                <EmptyState icon={HardDrive} title={t("monitors.postgresql.noDatabases")} />
              ) : (
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("common.name")}</TH>
                      <TH>{t("monitors.common.size")}</TH>
                      <TH>{t("monitors.postgresql.connections")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {o.databases.map((d) => (
                      <TR key={d.name} interactive onClick={() => setPicked(d.name)} className={cn(d.name === selected && "bg-surface-hover")}>
                        <TD className="text-fg font-medium">
                          <button type="button" className="hover:underline" aria-pressed={d.name === selected}>
                            {d.name}
                          </button>
                        </TD>
                        <TD className="text-fg-muted">{d.sizeBytes == null ? t("monitors.postgresql.noAccess") : formatBytes(d.sizeBytes)}</TD>
                        <TD className="text-fg-muted">{d.connections}</TD>
                      </TR>
                    ))}
                  </TBody>
                </Table>
              )}
            </Panel>

            {selected && (
              <Panel title={t("monitors.postgresql.tablesOf", { database: selected })}>
                <Tables instanceId={instanceId} database={selected} />
              </Panel>
            )}

            <Panel title={t("monitors.postgresql.activity")}>
              {o.activity.length === 0 ? (
                <EmptyState title={t("monitors.postgresql.noActivity")} />
              ) : (
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("monitors.postgresql.state")}</TH>
                      <TH>{t("monitors.postgresql.sessions")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {o.activity.map((a) => (
                      <TR key={a.state}>
                        <TD className="text-fg font-medium">{t(`monitors.postgresql.states.${a.state}`, { defaultValue: a.state })}</TD>
                        <TD className="text-fg-muted">{a.count}</TD>
                      </TR>
                    ))}
                  </TBody>
                </Table>
              )}
            </Panel>
          </>
        );
      }}
    </MonitorPage>
  );
}
