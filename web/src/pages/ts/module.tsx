import { useQuery } from "@tanstack/react-query";
import { Link, Outlet, useParams, useRouterState } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { AlertTriangle } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useLiveInvalidate } from "@/lib/live";
import { cn } from "@/lib/utils";
import { Badge, StatusDot } from "@/ui/badge";
import { PageLoader } from "@/ui/misc";
import { EmptyState, ErrorState } from "@/ui/states";
import { Card } from "@/ui/card";
import { PageHeader } from "@/ui/page-header";
import { statusTone } from "@/lib/systems";
import { OpenSystemLink } from "@/components/open-system";

export function TsModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/ts/$instanceId" });
  const pathname = useRouterState({ select: (s) => s.location.pathname });

  const integrations = useQuery({
    queryKey: ["integrations"],
    queryFn: async () => unwrap(await api.GET("/integrations")),
  });
  useLiveInvalidate(`integration:tailscale/${instanceId}`, [["integrations"]]);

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

  const base = `/ts/${instanceId}`;
  const tabs = [
    { to: base, label: t("ts.tabs.devices"), exact: true },
    { to: `${base}/keys`, label: t("ts.tabs.keys") },
    { to: `${base}/dns`, label: t("ts.tabs.dns") },
  ];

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
        context="Tailscale"
        actions={<OpenSystemLink instanceId={instanceId} />}
      />

      {(instance.status === "unreachable" || instance.status === "degraded") && (
        <div
          className="bg-danger-soft text-danger-soft-fg flex items-start gap-2 rounded-lg px-4 py-3 text-sm"
          role="alert"
        >
          <AlertTriangle className="mt-0.5 size-4 shrink-0" />
          {t("ts.unreachableBanner", { message: instance.statusMessage })}
        </div>
      )}

      <nav className="border-edge no-scrollbar flex gap-1 overflow-x-auto overflow-y-hidden border-b">
        {tabs.map((tab) => {
          const active = tab.exact ? pathname === tab.to : pathname.startsWith(tab.to);
          return (
            <Link
              key={tab.to}
              to={tab.to}
              className={cn(
                "-mb-px shrink-0 border-b-2 px-3 py-2 text-sm font-medium transition-colors",
                active ? "border-accent text-fg" : "text-fg-muted hover:text-fg border-transparent",
              )}
            >
              {tab.label}
            </Link>
          );
        })}
      </nav>

      <Outlet />
    </div>
  );
}
