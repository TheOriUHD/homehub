import { Link, useParams } from "@tanstack/react-router";
import { useQueries } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { ArrowDownUp, Cable, Tag, TriangleAlert } from "lucide-react";
import { MiniStat } from "@/components/mini-stat";
import { useLiveInvalidate } from "@/lib/live";
import { statusTone, useIntegrations } from "@/lib/systems";
import { Badge, StatusDot } from "@/ui/badge";
import { Card } from "@/ui/card";
import { PageLoader } from "@/ui/misc";
import { PageHeader } from "@/ui/page-header";
import { EmptyState, ErrorState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { cloudflaredOverviewQuery, useCloudflaredOverview } from "./queries";
import { Figures, MonitorPage, Trend } from "./shared";

export function CloudflaredModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/cloudflared/$instanceId" });
  const query = useCloudflaredOverview(instanceId);
  const resource = `cloudflared/${instanceId}`;

  return (
    <MonitorPage type="cloudflared" instanceId={instanceId} query={query}>
      {(o) => (
        <>
          <Figures>
            <MiniStat icon={Cable} label={t("monitors.cloudflared.connections")} value={o.connections} tone={o.connections === 0 ? "danger" : undefined} />
            <MiniStat icon={ArrowDownUp} label={t("monitors.cloudflared.requests")} value={o.requests.toLocaleString()} />
            <MiniStat icon={TriangleAlert} label={t("monitors.cloudflared.errors")} value={o.errors.toLocaleString()} />
            <MiniStat icon={Tag} label={t("monitors.common.version")} value={o.version || "—"} />
          </Figures>
          <Trend title={t("monitors.cloudflared.requestRate")} resource={resource} metric="requests_per_min" />
        </>
      )}
    </MonitorPage>
  );
}

/** Every connector on one page: they are one tunnel seen from several hosts. */
export function CloudflaredLandingPage() {
  const { t } = useTranslation();
  const integrations = useIntegrations();
  useLiveInvalidate("integrations", [["integrations"]]);
  const rows = (integrations.data ?? []).filter((row) => row.type === "cloudflared" && row.enabled);
  const readings = useQueries({ queries: rows.map((row) => cloudflaredOverviewQuery(row.id)) });

  if (integrations.isLoading) return <PageLoader />;
  if (integrations.isError) {
    return (
      <Card>
        <ErrorState error={integrations.error} onRetry={() => void integrations.refetch()} />
      </Card>
    );
  }
  if (rows.length === 0) {
    return (
      <Card>
        <EmptyState title={t("systems.landing.empty.title", { type: t("systems.types.cloudflared") })} />
      </Card>
    );
  }
  const connections = readings.reduce((sum, r) => sum + (r.data?.connections ?? 0), 0);
  const requests = readings.reduce((sum, r) => sum + (r.data?.requests ?? 0), 0);
  const errors = readings.reduce((sum, r) => sum + (r.data?.errors ?? 0), 0);

  return (
    <div className="space-y-4">
      <PageHeader title={t("systems.types.cloudflared")} context={t("monitors.cloudflared.connectorCount", { count: rows.length })} />
      <Figures>
        <MiniStat icon={Cable} label={t("monitors.cloudflared.connections")} value={connections} />
        <MiniStat icon={ArrowDownUp} label={t("monitors.cloudflared.requests")} value={requests.toLocaleString()} />
        <MiniStat icon={TriangleAlert} label={t("monitors.cloudflared.errors")} value={errors.toLocaleString()} />
      </Figures>
      <Card className="overflow-hidden">
        <Table>
          <THead>
            <TR>
              <TH>{t("common.name")}</TH>
              <TH>{t("systems.col.status")}</TH>
              <TH>{t("monitors.cloudflared.connections")}</TH>
              <TH>{t("monitors.cloudflared.requests")}</TH>
              <TH>{t("monitors.cloudflared.errors")}</TH>
              <TH>{t("monitors.common.version")}</TH>
            </TR>
          </THead>
          <TBody>
            {rows.map((row, i) => {
              const o = readings[i]?.data;
              return (
                <TR key={row.id}>
                  <TD>
                    <Link to="/cloudflared/$instanceId" params={{ instanceId: row.id }} className="text-fg font-medium whitespace-nowrap hover:underline">
                      {row.name}
                    </Link>
                  </TD>
                  <TD>
                    <Badge tone={statusTone[row.status]}>
                      <StatusDot tone={statusTone[row.status]} />
                      {t(`integrations.status.${row.status}`)}
                    </Badge>
                  </TD>
                  <TD className="text-fg-muted">{o?.connections ?? "—"}</TD>
                  <TD className="text-fg-muted">{o?.requests.toLocaleString() ?? "—"}</TD>
                  <TD className="text-fg-muted">{o?.errors.toLocaleString() ?? "—"}</TD>
                  <TD className="text-fg-muted whitespace-nowrap">{o?.version || "—"}</TD>
                </TR>
              );
            })}
          </TBody>
        </Table>
      </Card>
    </div>
  );
}
