import { Link, Navigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { useAuth } from "@/lib/auth";
import { useLiveInvalidate } from "@/lib/live";
import {
  SYSTEMS_RES,
  isMonitorType,
  monitorPath,
  statusTone,
  systemTypeIcon,
  systemTypeLabel,
  useIntegrations,
  type MonitorType,
} from "@/lib/systems";
import type { Integration } from "@/lib/api";
import { Card } from "@/ui/card";
import { StatusText } from "@/ui/badge";
import { PageLoader } from "@/ui/misc";
import { PageHeader } from "@/ui/page-header";
import { EmptyState, ErrorState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";

type LandingType = "proxmox" | "homeassistant" | "minecraft" | "amp" | "tailscale" | "caddy" | "aperture" | "moonraker" | "truenas" | "patchpilot" | MonitorType;

/** InstanceLink wraps a name in the typed route for its module. */
function InstanceLink({ row, children }: { row: Integration; children: React.ReactNode }) {
  const className = "text-fg font-medium whitespace-nowrap hover:underline";
  if (isMonitorType(row.type)) {
    return (
      <Link to={monitorPath(row)} className={className}>
        {children}
      </Link>
    );
  }
  if (row.type === "proxmox") {
    return (
      <Link to="/pve/$instanceId" params={{ instanceId: row.id }} className={className}>
        {children}
      </Link>
    );
  }
  if (row.type === "minecraft") {
    return (
      <Link to="/mc/$instanceId" params={{ instanceId: row.id }} className={className}>
        {children}
      </Link>
    );
  }
  if (row.type === "amp") {
    return (
      <Link to="/amp/$instanceId" params={{ instanceId: row.id }} className={className}>
        {children}
      </Link>
    );
  }
  if (row.type === "tailscale") {
    return (
      <Link to="/ts/$instanceId" params={{ instanceId: row.id }} className={className}>
        {children}
      </Link>
    );
  }
  if (row.type === "caddy") {
    return (
      <Link to="/caddy/$instanceId" params={{ instanceId: row.id }} className={className}>
        {children}
      </Link>
    );
  }
  if (row.type === "aperture") {
    return (
      <Link to="/nvr/$instanceId" params={{ instanceId: row.id }} className={className}>
        {children}
      </Link>
    );
  }
  if (row.type === "patchpilot") {
    return (
      <Link to="/patchpilot/$instanceId" params={{ instanceId: row.id }} className={className}>
        {children}
      </Link>
    );
  }
  if (row.type === "truenas") {
    return (
      <Link to="/truenas/$instanceId" params={{ instanceId: row.id }} className={className}>
        {children}
      </Link>
    );
  }
  return (
    <Link to="/ha/$instanceId" params={{ instanceId: row.id }} className={className}>
      {children}
    </Link>
  );
}

/**
 * SystemTypeLanding is the minimal landing for types without a bespoke landing
 * (Proxmox, Home Assistant, Minecraft, TrueNAS): one card per instance linking
 * into its module. With exactly one instance it forwards straight to it.
 */
export function SystemTypeLanding({ type }: { type: LandingType }) {
  const { t } = useTranslation();
  const { can } = useAuth();

  const integrations = useIntegrations();
  useLiveInvalidate("integrations", [["integrations"]]);

  if (integrations.isLoading) return <PageLoader />;
  if (integrations.isError) {
    return (
      <Card>
        <ErrorState error={integrations.error} onRetry={() => void integrations.refetch()} />
      </Card>
    );
  }

  const rows = (integrations.data ?? []).filter((row) => row.type === type && row.enabled);
  const Icon = systemTypeIcon(type);

  if (rows.length === 0) {
    return (
      <Card>
        <EmptyState
          icon={Icon}
          title={t("systems.landing.empty.title", { type: systemTypeLabel(t, type) })}
          action={
            can(SYSTEMS_RES, "configure") ? (
              <Link to="/systems" className="text-accent text-sm font-medium hover:underline">
                {t("systems.landing.manage")}
              </Link>
            ) : undefined
          }
        />
      </Card>
    );
  }

  if (rows.length === 1) {
    const only = rows[0];
    if (isMonitorType(only.type)) {
      return <Navigate to={monitorPath(only)} replace />;
    }
    if (only.type === "proxmox") {
      return <Navigate to="/pve/$instanceId" params={{ instanceId: only.id }} replace />;
    }
    if (only.type === "minecraft") {
      return <Navigate to="/mc/$instanceId" params={{ instanceId: only.id }} replace />;
    }
    if (only.type === "truenas") {
      return <Navigate to="/truenas/$instanceId" params={{ instanceId: only.id }} replace />;
    }
    if (only.type === "patchpilot") {
      return <Navigate to="/patchpilot/$instanceId" params={{ instanceId: only.id }} replace />;
    }
    if (only.type === "amp") {
      return <Navigate to="/amp/$instanceId" params={{ instanceId: only.id }} replace />;
    }
    if (only.type === "tailscale") {
      return <Navigate to="/ts/$instanceId" params={{ instanceId: only.id }} replace />;
    }
    if (only.type === "caddy") {
      return <Navigate to="/caddy/$instanceId" params={{ instanceId: only.id }} replace />;
    }
    if (only.type === "aperture") {
      return <Navigate to="/nvr/$instanceId" params={{ instanceId: only.id }} replace />;
    }
    return <Navigate to="/ha/$instanceId" params={{ instanceId: only.id }} replace />;
  }

  return (
    <div>
      <PageHeader title={systemTypeLabel(t, type)} context={t("systems.landing.pickInstance")} />
      <Card className="overflow-hidden">
        <Table>
          <THead>
            <TR>
              <TH>{t("common.name")}</TH>
              <TH>{t("systems.col.status")}</TH>
              <TH className="w-full">{t("systems.col.message")}</TH>
            </TR>
          </THead>
          <TBody>
            {rows.map((row) => (
              <TR key={row.id}>
                <TD>
                  <InstanceLink row={row}>{row.name}</InstanceLink>
                </TD>
                <TD>
                  <StatusText tone={statusTone[row.status]}>{t(`integrations.status.${row.status}`)}</StatusText>
                </TD>
                <TD className="text-danger-soft-fg text-xs">{row.statusMessage}</TD>
              </TR>
            ))}
          </TBody>
        </Table>
      </Card>
    </div>
  );
}
