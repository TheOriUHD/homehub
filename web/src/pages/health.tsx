import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Radio } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { Card, CardBody, CardHeader } from "@/ui/card";
import { StatusText } from "@/ui/badge";
import { PageHeader } from "@/ui/page-header";
import { EmptyState, ErrorState } from "@/ui/states";
import { Skeleton } from "@/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { formatBytes, formatDuration } from "@/lib/utils";

export function HealthPage() {
  const { t } = useTranslation();

  const health = useQuery({
    queryKey: ["health"],
    queryFn: async () => unwrap(await api.GET("/health")),
    refetchInterval: 15_000,
  });

  return (
    <div className="space-y-4">
      <PageHeader title={t("health.title")} context={t("health.subtitle")} />

      {health.isLoading ? (
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
          {Array.from({ length: 4 }, (_, i) => (
            <Card key={i} className="p-3">
              <Skeleton className="h-4 w-20" />
              <Skeleton className="mt-2 h-5 w-24" />
            </Card>
          ))}
        </div>
      ) : health.isError ? (
        <Card>
          <ErrorState error={health.error} onRetry={() => void health.refetch()} />
        </Card>
      ) : health.data ? (
        <>
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <StatCard label={t("health.version")} value={`v${health.data.version}`} />
            <StatCard label={t("health.uptime")} value={formatDuration(health.data.uptimeSeconds)} />
            <StatCard label={t("health.databaseSize")} value={formatBytes(health.data.database.sizeBytes)} />
            <StatCard label={t("health.wsClients")} value={String(health.data.websocketClients)} />
          </div>

          <div className="grid gap-3 lg:grid-cols-2">
            <Card>
              <CardHeader
                title={t("health.database")}
                actions={
                  health.data.database.reachable ? (
                    <StatusText tone="success">{t("health.reachable")}</StatusText>
                  ) : (
                    <StatusText tone="danger">{t("health.unreachable")}</StatusText>
                  )
                }
              />
              <CardBody>
                <dl className="text-fg-muted space-y-1 text-sm">
                  <Row label={t("health.databaseSize")} value={formatBytes(health.data.database.sizeBytes)} />
                  <Row label={t("health.databaseLatency")} value={`${health.data.database.latencyMs.toFixed(1)} ms`} />
                </dl>
              </CardBody>
            </Card>

            <Card>
              <CardHeader
                title={t("health.jobs")}
                actions={
                  health.data.jobs.failedRecent > 0 ? (
                    <StatusText tone="warning">{t("health.jobsFailedCount", { count: health.data.jobs.failedRecent })}</StatusText>
                  ) : undefined
                }
              />
              <CardBody>
                <dl className="text-fg-muted space-y-1 text-sm">
                  <Row label={t("health.jobsWorkers")} value={String(health.data.jobs.workers)} />
                  <Row label={t("health.jobsPending")} value={String(health.data.jobs.pending)} />
                  <Row label={t("health.jobsRunning")} value={String(health.data.jobs.running)} />
                  <Row label={t("health.jobsFailed")} value={String(health.data.jobs.failedRecent)} />
                </dl>
              </CardBody>
            </Card>
          </div>

          <Card className="overflow-hidden">
            <CardHeader title={t("health.integrations")} />
            {(health.data.integrations ?? []).length === 0 ? (
              <EmptyState icon={Radio} title={t("health.noIntegrations.title")} />
            ) : (
              <Table>
                <THead>
                  <TR>
                    <TH>{t("common.name")}</TH>
                    <TH>{t("health.col.type")}</TH>
                    <TH>{t("health.col.status")}</TH>
                    <TH>{t("health.col.lastError")}</TH>
                  </TR>
                </THead>
                <TBody>
                  {(health.data.integrations ?? []).map((integration) => (
                    <TR key={integration.id}>
                      <TD className="text-fg font-medium whitespace-nowrap">{integration.name}</TD>
                      <TD className="text-fg-muted whitespace-nowrap">{integration.type}</TD>
                      <TD>
                        <StatusText
                          tone={
                            integration.status === "connected"
                              ? "success"
                              : integration.status === "degraded"
                                ? "warning"
                                : "danger"
                          }
                        >
                          {t(`integrations.status.${integration.status}`, { defaultValue: integration.status })}
                        </StatusText>
                      </TD>
                      <TD className="text-danger text-xs">{integration.lastError || ""}</TD>
                    </TR>
                  ))}
                </TBody>
              </Table>
            )}
          </Card>
        </>
      ) : null}
    </div>
  );
}

function StatCard({ label, value }: { label: string; value: string }) {
  return (
    <Card className="px-4 py-3">
      <p className="text-fg-muted text-xs">{label}</p>
      <p className="text-fg text-base font-semibold tabular-nums">{value}</p>
    </Card>
  );
}

function Row({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex justify-between">
      <dt>{label}</dt>
      <dd className="text-fg tabular-nums">{value}</dd>
    </div>
  );
}
