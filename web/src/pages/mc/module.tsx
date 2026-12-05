import { Link, Outlet, useNavigate, useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { AlertTriangle, MoreHorizontal, Wrench } from "lucide-react";
import { Button } from "@/ui/button";
import { Dropdown, DropdownContent, DropdownItem, DropdownTrigger } from "@/ui/dropdown";
import { useAuth } from "@/lib/auth";
import { useLiveInvalidate } from "@/lib/live";
import { statusTone, useIntegrations } from "@/lib/systems";
import { StatusText } from "@/ui/badge";
import { Card } from "@/ui/card";
import { PageLoader } from "@/ui/misc";
import { PageHeader } from "@/ui/page-header";
import { EmptyState, ErrorState } from "@/ui/states";
import { mcResource, networkPlayers, useMcLive, useMcOverview } from "./shared";

/**
 * McModulePage is the NETWORK shell: one Minecraft integration is a whole
 * network (proxy + subservers), and this frame carries its name, status
 * and setup entry while the index route shows the server grid and nested
 * routes show one server each.
 */
export function McModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/mc/$instanceId" });
  const navigate = useNavigate();
  const { can } = useAuth();

  const integrations = useIntegrations();
  useLiveInvalidate("integrations", [["integrations"]]);
  const overview = useMcOverview(instanceId);
  // One subscription for the whole module: status/players patch the overview
  // cache in place; companion connects/disconnects invalidate it.
  useMcLive(instanceId);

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

  const canConfigure = can(mcResource(instanceId), "configure");
  const servers = overview.data?.servers ?? [];
  const connected = servers.filter((s) => s.connected).length;
  const players = networkPlayers(servers).online;

  return (
    <div className="space-y-4">
      <PageHeader
        title={
          <>
            <Link to="/mc/$instanceId" params={{ instanceId }} className="hover:underline">
              {instance.name}
            </Link>
            <StatusText tone={statusTone[instance.status]} className="text-sm font-normal">
              {t(`integrations.status.${instance.status}`)}
            </StatusText>
          </>
        }
        context={t("mc.networkSubtitle", { connected, total: servers.length, players })}
        actions={
          canConfigure && (
            <Dropdown>
              <DropdownTrigger asChild>
                <Button size="icon" variant="ghost" aria-label={t("common.actions")}>
                  <MoreHorizontal />
                </Button>
              </DropdownTrigger>
              <DropdownContent align="end">
                <DropdownItem
                  onSelect={() => void navigate({ to: "/mc/$instanceId/setup", params: { instanceId } })}
                >
                  <Wrench className="size-4" />
                  {t("mc.tabs.setup")}
                </DropdownItem>
              </DropdownContent>
            </Dropdown>
          )
        }
      />

      <Outlet />
    </div>
  );
}
