import { useState } from "react";
import { Link, Outlet, useNavigate, useParams, useRouterState } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { AlertTriangle, Bell, X } from "lucide-react";
import { useLiveInvalidate } from "@/lib/live";
import { statusTone } from "@/lib/systems";
import { OpenSystemLink } from "@/components/open-system";
import { cn, formatBytes, formatRelative } from "@/lib/utils";
import { Badge, StatusDot } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Card } from "@/ui/card";
import { PageHeader } from "@/ui/page-header";
import { PageLoader } from "@/ui/misc";
import { Popover, PopoverContent, PopoverTrigger } from "@/ui/popover";
import { EmptyState, ErrorState } from "@/ui/states";
import {
  alertTone,
  useDismissTruenasAlert,
  useTruenasAlerts,
  useTruenasInstances,
  useTruenasOverview,
} from "./shared";

/**
 * TruenasModulePage frames one NAS instance with the tab nav and a header
 * summarising its version, host, pool count, capacity, and memory. Every tab
 * reads the same shared instance/overview queries, so they never disagree.
 */
export function TruenasModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/truenas/$instanceId" });
  const pathname = useRouterState({ select: (s) => s.location.pathname });

  const instances = useTruenasInstances();
  useLiveInvalidate("integrations", [["truenas", "instances"]]);
  // Overview drives the capacity chip and pool count; it is shared with the
  // Overview and Performance tabs (same query key).
  const overview = useTruenasOverview(instanceId);

  if (instances.isLoading) return <PageLoader />;
  if (instances.isError) {
    return (
      <Card>
        <ErrorState error={instances.error} onRetry={() => void instances.refetch()} />
      </Card>
    );
  }
  const instance = instances.data?.find((row) => row.id === instanceId);
  if (!instance) {
    return (
      <Card>
        <EmptyState icon={AlertTriangle} title={t("errors.notFound.title")} body={t("errors.notFound.body")} />
      </Card>
    );
  }

  const info = instance.info;
  const pools = overview.data?.pools;
  const poolCount = pools?.length ?? instance.poolCount ?? 0;
  const totalCapacity = pools?.reduce((sum, p) => sum + p.sizeBytes, 0);

  const base = `/truenas/${instanceId}`;
  const tabs = [
    { to: base, label: t("truenas.tabs.overview"), exact: true },
    { to: `${base}/datasets`, label: t("truenas.tabs.datasets") },
    { to: `${base}/shares`, label: t("truenas.tabs.shares") },
    { to: `${base}/snapshots`, label: t("truenas.tabs.snapshots") },
    { to: `${base}/performance`, label: t("truenas.tabs.performance") },
  ];

  // The upstream version string already embeds the product name
  // ("TrueNAS-SCALE-24.10.2"); show it verbatim, falling back to the label.
  const metaParts = [
    info?.version || "TrueNAS",
    info?.hostname || null,
    t("truenas.chips.pools", { count: poolCount }),
    typeof totalCapacity === "number" ? t("truenas.chips.capacity", { size: formatBytes(totalCapacity) }) : null,
    typeof info?.physicalMemoryBytes === "number"
      ? t("truenas.chips.memory", { size: formatBytes(info.physicalMemoryBytes) })
      : null,
  ].filter(Boolean);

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
        context={metaParts.join(" · ")}
        actions={<OpenSystemLink instanceId={instanceId} />}
      />

      {instance.status !== "connected" && instance.statusMessage && (
        <div className="bg-danger-soft text-danger-soft-fg rounded-lg px-4 py-3 text-sm" role="alert">
          {instance.statusMessage}
        </div>
      )}

      <nav className="border-edge no-scrollbar flex items-center gap-1 overflow-x-auto overflow-y-hidden border-b">
        {tabs.map((tab) => {
          const active = tab.exact ? pathname === tab.to : pathname.startsWith(tab.to);
          return (
            <Link
              key={tab.to}
              to={tab.to}
              className={cn(
                "-mb-px shrink-0 border-b-2 px-3 py-2 text-sm font-medium transition-colors",
                active
                  ? "border-accent text-fg"
                  : "text-fg-muted hover:text-fg border-transparent",
              )}
            >
              {tab.label}
            </Link>
          );
        })}
        <AlertsBell instanceId={instanceId} base={base} active={pathname.startsWith(`${base}/alerts`)} />
      </nav>

      <Outlet />
    </div>
  );
}

/**
 * AlertsBell sits at the far right of the tab bar. The bell takes the colour
 * of the worst active alert; clicking opens a popover with the worst alerts,
 * per-row dismiss, clear-all, and a link to the full alert page.
 */
function AlertsBell({ instanceId, base, active }: { instanceId: string; base: string; active: boolean }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const [open, setOpen] = useState(false);

  const alerts = useTruenasAlerts(instanceId);
  const dismiss = useDismissTruenasAlert(instanceId);

  const rank = { danger: 0, warning: 1, info: 2, neutral: 3 } as const;
  const activeAlerts = [...(alerts.data ?? [])]
    .filter((a) => !a.dismissed)
    .sort((a, b) => rank[alertTone(a.level)] - rank[alertTone(b.level)]);
  const worst = alertTone(activeAlerts[0]?.level ?? "");
  const bad = worst === "danger" || worst === "warning";

  const goToAll = () => {
    setOpen(false);
    void navigate({ to: `${base}/alerts` });
  };

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button
          type="button"
          aria-label={t("truenas.alerts.bell")}
          className={cn(
            "-mb-px ml-auto flex shrink-0 items-center gap-1.5 border-b-2 px-3 py-2 text-sm font-medium transition-colors",
            active ? "border-accent text-fg" : "text-fg-muted hover:text-fg border-transparent",
          )}
        >
          <Bell className={cn("size-4", bad && (worst === "danger" ? "text-danger" : "text-warning"))} />
          {activeAlerts.length > 0 && <span className="tabular-nums">{activeAlerts.length}</span>}
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" className="w-88 p-0">
        <div className="flex items-center gap-2 px-3 py-2">
          <span className="text-fg text-sm font-semibold">
            {t("truenas.alerts.activeCount", { count: activeAlerts.length })}
          </span>
          {activeAlerts.some((a) => a.uuid) && (
            <Button
              variant="ghost"
              size="sm"
              className="ml-auto"
              disabled={dismiss.isPending}
              onClick={() => dismiss.mutate({ all: true })}
            >
              {t("truenas.alerts.clearAll")}
            </Button>
          )}
        </div>
        <div className="border-edge/70 max-h-80 overflow-y-auto border-t">
          {activeAlerts.length === 0 && (
            <p className="text-fg-muted px-3 py-4 text-sm">{t("truenas.alerts.noneActive")}</p>
          )}
          {activeAlerts.slice(0, 6).map((alert, i) => {
            const tone = alertTone(alert.level);
            return (
              <div
                key={alert.uuid ?? i}
                className="border-edge/70 flex items-start gap-2 border-b px-3 py-2 text-sm last:border-b-0"
              >
                <span className="mt-1.5 flex">
                  <StatusDot tone={tone === "neutral" ? "info" : tone} />
                </span>
                <div className="min-w-0 flex-1">
                  <p className="text-fg line-clamp-2">{alert.message}</p>
                  {alert.createdAt && (
                    <p className="text-fg-muted text-xs">{formatRelative(alert.createdAt)}</p>
                  )}
                </div>
                {alert.uuid && (
                  <button
                    type="button"
                    className="text-fg-subtle hover:text-fg mt-0.5 shrink-0"
                    aria-label={t("truenas.alerts.dismiss")}
                    disabled={dismiss.isPending}
                    onClick={() => dismiss.mutate({ uuid: alert.uuid })}
                  >
                    <X className="size-4" />
                  </button>
                )}
              </div>
            );
          })}
        </div>
        <div className="border-edge/70 border-t p-1">
          <Button variant="ghost" size="sm" className="w-full" onClick={goToAll}>
            {t("truenas.alerts.viewAll")}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}
