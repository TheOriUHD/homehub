// The frame every read-only monitoring module shares: instance header, the
// reason it is not healthy, loading and error states, and the small pieces the
// tables repeat.
import type { ReactNode } from "react";
import type { UseQueryResult } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { AlertTriangle } from "lucide-react";
import { useLiveInvalidate } from "@/lib/live";
import { useMetricHistory } from "@/lib/metrics";
import { capacityBarClass } from "@/lib/capacity";
import { formatBytes, cn } from "@/lib/utils";
import { statusTone, systemTypeLabel, useIntegrations, type MonitorType } from "@/lib/systems";
import type { Integration } from "@/lib/api";
import { OpenSystemLink } from "@/components/open-system";
import { Badge, StatusDot } from "@/ui/badge";
import { Card } from "@/ui/card";
import { PageLoader } from "@/ui/misc";
import { PageHeader } from "@/ui/page-header";
import { Sparkline } from "@/ui/sparkline";
import { EmptyState, ErrorState } from "@/ui/states";

/** MonitorPage renders one instance's module around its reading. */
export function MonitorPage<T>({
  type,
  instanceId,
  query,
  children,
}: {
  type: MonitorType;
  instanceId: string;
  query: UseQueryResult<T>;
  children: (data: T, instance: Integration) => ReactNode;
}) {
  const { t } = useTranslation();
  const integrations = useIntegrations();
  useLiveInvalidate(`integration:${type}/${instanceId}`, [["integrations"]]);

  if (integrations.isLoading) return <PageLoader />;
  if (integrations.isError) {
    return (
      <Card>
        <ErrorState error={integrations.error} onRetry={() => void integrations.refetch()} />
      </Card>
    );
  }
  const instance = integrations.data?.find((row) => row.id === instanceId);
  if (!instance) {
    return (
      <Card>
        <EmptyState icon={AlertTriangle} title={t("errors.notFound.title")} body={t("errors.notFound.body")} />
      </Card>
    );
  }

  const trouble = instance.status === "unreachable" || instance.status === "degraded";
  return (
    <div className="space-y-4">
      <PageHeader
        title={
          <>
            {instance.name}
            <Badge tone={statusTone[instance.status]}>
              <StatusDot tone={statusTone[instance.status]} />
              {t(`integrations.status.${instance.status}`)}
            </Badge>
          </>
        }
        context={systemTypeLabel(t, type)}
        actions={<OpenSystemLink instanceId={instanceId} />}
      />
      {trouble && instance.statusMessage && (
        <div
          className={cn(
            "flex items-start gap-2 rounded-lg px-4 py-3 text-sm",
            instance.status === "degraded" ? "bg-warning-soft text-warning-soft-fg" : "bg-danger-soft text-danger-soft-fg",
          )}
          role="alert"
        >
          <AlertTriangle className="mt-0.5 size-4 shrink-0" aria-hidden />
          <span className="min-w-0 break-words">{instance.statusMessage}</span>
        </div>
      )}
      {query.isLoading ? (
        <PageLoader />
      ) : query.isError && !query.data ? (
        <Card>
          <ErrorState error={query.error} onRetry={() => void query.refetch()} />
        </Card>
      ) : query.data ? (
        children(query.data, instance)
      ) : null}
    </div>
  );
}

/** Figures is the row of tiles at the top of a module. */
export function Figures({ children }: { children: ReactNode }) {
  return <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">{children}</div>;
}

/** Panel is a titled card around a table. */
export function Panel({ title, count, children }: { title: string; count?: number; children: ReactNode }) {
  return (
    <section>
      <h2 className="text-fg-muted mb-1.5 text-xs font-medium">
        {title}
        {count != null && <span className="text-fg-subtle ml-1.5 tabular-nums">{count}</span>}
      </h2>
      <Card className="overflow-hidden">{children}</Card>
    </section>
  );
}

/** Trend is a metric's last day as a card with a line. */
export function Trend({ title, resource, metric }: { title: string; resource: string; metric: string }) {
  const { t } = useTranslation();
  const points = useMetricHistory(resource, metric, 24 * 60 * 60 * 1000);
  return (
    <Card className="p-3">
      <p className="text-fg-muted mb-2 text-xs">{title}</p>
      {points.length > 1 ? <Sparkline points={points} height={72} /> : <p className="text-fg-subtle py-6 text-center text-xs">{t("monitors.common.noHistory")}</p>}
    </Card>
  );
}

/** Usage is a fill bar with the share beside it. */
export function Usage({ used, total }: { used: number; total: number }) {
  if (total <= 0) return <span className="text-fg-subtle">—</span>;
  const pct = Math.min(100, (used / total) * 100);
  return (
    <span className="flex min-w-32 items-center gap-2">
      <span className="bg-edge h-1.5 min-w-16 flex-1 overflow-hidden rounded-[1px]" aria-hidden>
        <span className={cn("block h-full", capacityBarClass(pct))} style={{ width: `${pct}%` }} />
      </span>
      <span className="text-fg-muted w-10 shrink-0 text-right text-xs tabular-nums">{Math.round(pct)} %</span>
    </span>
  );
}

export function bytesOf(total: number) {
  return total > 0 ? formatBytes(total) : "—";
}

/** percent writes a 0..1 share for reading. */
export function percent(share: number | null | undefined): string {
  if (share == null) return "—";
  const value = share * 100;
  const text = (value >= 99.95 ? 100 : value).toLocaleString(document.documentElement.lang || undefined, { maximumFractionDigits: 1 });
  return `${text} %`;
}
