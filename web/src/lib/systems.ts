// Shared helpers for connected systems (integrations): status presentation,
// per-type icons/labels, and the instance list every systems surface reads.
import { useQuery } from "@tanstack/react-query";
import { Activity, Archive, Bell, Boxes, Cctv, ChartLine, Cloud, Container, Database, EthernetPort, Flame, Gamepad2, GitBranch, HardDrive, House, KeyRound, Network, Pickaxe, Printer, Server, ShieldCheck, ServerCog, Waypoints, type LucideIcon } from "lucide-react";
import { api, unwrap, type Integration } from "./api";

/** RBAC resource guarding add/edit/remove/toggle of systems. */
export const SYSTEMS_RES = "system/integrations";

/** statusTone maps an integration status to a badge/dot tone. */
export const statusTone = {
  pending: "neutral",
  connecting: "info",
  connected: "success",
  degraded: "warning",
  unreachable: "danger",
  disabled: "neutral",
} as const;

/** The read-only monitoring types. Each has one module at /<type>/<id>. */
export const MONITOR_TYPES = ["pbs", "postgresql", "unraid", "forgejo", "prometheus", "grafana", "uptimekuma", "ntfy", "pocketid", "cloudflared"] as const;
export type MonitorType = (typeof MONITOR_TYPES)[number];

export function isMonitorType(type: string): type is MonitorType {
  return (MONITOR_TYPES as readonly string[]).includes(type);
}

/** monitorPath is one instance's page. A plain string: the router cannot check a built path. */
export function monitorPath(row: Pick<Integration, "type" | "id">): string {
  return `/${row.type}/${row.id}`;
}

/**
 * monitorHome is where a type's nav entry goes: straight to a lone instance,
 * else its landing. Tunnel connectors always land together.
 */
export function monitorHome(type: MonitorType, rows: Integration[]): string {
  return rows.length === 1 && type !== "cloudflared" ? monitorPath(rows[0]) : `/${type}`;
}

/** Known system types, in display order. */
export const SYSTEM_TYPES = ["proxmox", "docker", "pihole", "adguard", "homeassistant", "minecraft", "amp", "tailscale", "caddy", "aperture", "moonraker", "mysql", "mongodb", "truenas", "patchpilot", "switchui", ...MONITOR_TYPES] as const;

const typeIcons: Record<string, LucideIcon> = {
  proxmox: Server,
  docker: Container,
  pihole: ShieldCheck,
  adguard: ShieldCheck,
  homeassistant: House,
  minecraft: Pickaxe,
  amp: Gamepad2,
  tailscale: Network,
  caddy: Waypoints,
  aperture: Cctv,
  moonraker: Printer,
  mysql: Database,
  mongodb: Database,
  truenas: HardDrive,
  patchpilot: ServerCog,
  switchui: EthernetPort,
  pbs: Archive,
  postgresql: Database,
  unraid: HardDrive,
  forgejo: GitBranch,
  prometheus: Flame,
  grafana: ChartLine,
  uptimekuma: Activity,
  ntfy: Bell,
  pocketid: KeyRound,
  cloudflared: Cloud,
};

export function systemTypeIcon(type: string): LucideIcon {
  return typeIcons[type] ?? Boxes;
}

/** Product names are not translated ("Proxmox VE", "Docker", …). */
export function systemTypeLabel(t: (key: string) => string, type: string): string {
  return (SYSTEM_TYPES as readonly string[]).includes(type) ? t(`systems.types.${type}`) : type;
}

/**
 * worstStatus aggregates instance statuses for a type's nav entry:
 * unreachable > degraded/connecting/pending > connected.
 */
export function worstStatus(rows: Integration[]): "connected" | "degraded" | "unreachable" {
  if (rows.some((r) => r.status === "unreachable")) return "unreachable";
  if (rows.some((r) => r.status === "degraded" || r.status === "connecting" || r.status === "pending")) {
    return "degraded";
  }
  return "connected";
}

/**
 * useIntegrations is the shared systems list — the server filters it to what
 * the caller may see, so no client-side grant check gates visibility.
 */
export function useIntegrations(enabled = true) {
  return useQuery({
    queryKey: ["integrations"],
    queryFn: async () => unwrap(await api.GET("/integrations")),
    staleTime: 30_000,
    enabled,
  });
}
