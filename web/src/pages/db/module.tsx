import { Link, Outlet, useParams, useRouterState } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { AlertTriangle } from "lucide-react";
import { useAuth } from "@/lib/auth";
import { SHELL } from "@/lib/perms";
import { useLiveInvalidate } from "@/lib/live";
import { statusTone } from "@/lib/systems";
import { cn } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { Card } from "@/ui/card";
import { PageLoader } from "@/ui/misc";
import { PageHeader } from "@/ui/page-header";
import { EmptyState, ErrorState } from "@/ui/states";
import { dbResource, engineLabel, useDbInstances } from "./shared";

/**
 * DbModulePage frames one instance — either engine — with the tab nav. The
 * console tab exists only for SQL engines and only with a shell grant on
 * the instance (the perms mirror; the server still re-checks every run).
 */
export function DbModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/db/$instanceId" });
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const { can } = useAuth();

  const instances = useDbInstances();
  useLiveInvalidate("integrations", [["db", "instances"]]);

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

  const consoleVisible =
    instance.engine === "mysql" && can(dbResource(instance), SHELL);
  const base = `/db/${instanceId}`;
  const tabs = [
    { to: base, label: t("db.tabs.databases"), exact: true },
    ...(consoleVisible ? [{ to: `${base}/console`, label: t("db.tabs.console") }] : []),
    // Live statements of every client — an operator's view, as on the server.
    ...(can(dbResource(instance), "control") ? [{ to: `${base}/sessions`, label: t("db.tabs.sessions") }] : []),
    { to: `${base}/performance`, label: t("db.tabs.performance") },
  ];

  const stats = instance.stats;

  return (
    <div className="space-y-4">
      <PageHeader
        title={
          <>
            {instance.name}
            <StatusText tone={statusTone[instance.status]} className="text-sm font-normal">
              {t(`integrations.status.${instance.status}`)}
            </StatusText>
          </>
        }
        context={`${stats?.flavor || engineLabel[instance.engine]}${stats?.version ? ` ${stats.version}` : ""}`}
        actions={
          stats && (
            <span className="text-fg-muted flex flex-wrap items-center gap-x-3 text-xs tabular-nums">
              {typeof stats.connectionsCurrent === "number" && typeof stats.connectionsMax === "number" && (
                <span>
                  {t("db.chips.connections", {
                    current: stats.connectionsCurrent.toLocaleString(),
                    max: stats.connectionsMax.toLocaleString(),
                  })}
                </span>
              )}
              {typeof stats.opsPerSec === "number" && (
                <span>{t("db.chips.ops", { ops: stats.opsPerSec.toFixed(1) })}</span>
              )}
            </span>
          )
        }
      />

      <nav className="border-edge no-scrollbar flex gap-1 overflow-x-auto overflow-y-hidden border-b">
        {tabs.map((tab) => {
          // The browse page is a child of the databases tab, so the exact
          // match also claims /browse/… paths.
          const active = tab.exact
            ? pathname === tab.to || pathname.startsWith(`${tab.to}/browse/`)
            : pathname.startsWith(tab.to);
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
      </nav>

      <Outlet />
    </div>
  );
}
