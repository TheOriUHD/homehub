// Shared pieces of the Systems app pages: where a system opens, its address,
// the fleet queries every page reads, and the icon tile UniFi's dashboard
// draws for "Top" and "Most Common".
import { useMemo, useState, type ReactNode } from "react";
import { useQueries, useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronUp, type LucideIcon } from "lucide-react";
import { api, unwrap, type Integration } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { RES } from "@/lib/perms";
import { isMonitorType, monitorPath, useIntegrations } from "@/lib/systems";
import { cn } from "@/lib/utils";
import { Tooltip } from "@/ui/tooltip";

/** modulePath is the page a system opens on, the same one the classic Systems page links to. */
export function modulePath(row: Pick<Integration, "type" | "id">): string | null {
  if (isMonitorType(row.type)) return monitorPath(row);
  switch (row.type) {
    case "proxmox":
      return `/pve/${row.id}`;
    case "docker":
      return `/docker/${row.id}`;
    case "homeassistant":
      return `/ha/${row.id}`;
    case "minecraft":
      return `/mc/${row.id}`;
    case "amp":
      return `/amp/${row.id}`;
    case "tailscale":
      return `/ts/${row.id}`;
    case "caddy":
      return `/caddy/${row.id}`;
    case "aperture":
      return `/nvr/${row.id}`;
    case "moonraker":
      return `/moonraker/${row.id}`;
    case "truenas":
      return `/truenas/${row.id}`;
    case "patchpilot":
      return `/patchpilot/${row.id}`;
    case "mysql":
    case "mongodb":
      return `/db/${row.id}`;
    case "pihole":
    case "adguard":
      return "/dns";
    default:
      return null;
  }
}

/** systemAddress is the host a system is reached at, without scheme or path, or "" when it has none. */
export function systemAddress(row: Pick<Integration, "config" | "webUrl">): string {
  const cfg = (row.config ?? {}) as Record<string, unknown>;
  for (const key of ["host", "address", "baseUrl", "sshHost", "socketPath"]) {
    const v = cfg[key];
    if (typeof v === "string" && v.trim()) {
      const raw = v.trim();
      if (key === "socketPath") return raw;
      const port = key === "sshHost" && typeof cfg.sshPort === "number" && cfg.sshPort !== 22 ? `:${cfg.sshPort}` : "";
      return stripUrl(raw) + port;
    }
  }
  return row.webUrl ? stripUrl(row.webUrl) : "";
}

function stripUrl(raw: string): string {
  try {
    const u = new URL(raw.includes("://") ? raw : `http://${raw}`);
    return u.host;
  } catch {
    return raw;
  }
}

/** The health report, only for people who may read it. */
export function useHealthReport() {
  const { can } = useAuth();
  const allowed = can(RES.health);
  const query = useQuery({
    queryKey: ["health"],
    queryFn: async () => unwrap(await api.GET("/health")),
    enabled: allowed,
    refetchInterval: 30_000,
  });
  return { allowed, ...query };
}

/** Enabled systems of one type, in name order. */
export function useSystemsOfType(type: string) {
  const integrations = useIntegrations();
  const rows = useMemo(
    () =>
      (integrations.data ?? [])
        .filter((row) => row.type === type && row.enabled)
        .sort((a, b) => a.name.localeCompare(b.name)),
    [integrations.data, type],
  );
  return { integrations, rows };
}

/** Every Docker host's containers; cache keys match the Docker module. */
export function useDockerContainers(hosts: Integration[]) {
  return useQueries({
    queries: hosts.map((host) => ({
      queryKey: ["docker", host.id, "containers"],
      queryFn: async () => unwrap(await api.GET("/docker/{id}/containers", { params: { path: { id: host.id } } })),
      refetchInterval: 30_000,
    })),
  });
}

/** Every Proxmox system's guests; cache keys match the Proxmox module. */
export function usePveGuests(systems: Integration[]) {
  return useQueries({
    queries: systems.map((pve) => ({
      queryKey: ["pve", pve.id, "guests"],
      queryFn: async () => unwrap(await api.GET("/proxmox/{id}/guests", { params: { path: { id: pve.id } } })),
      refetchInterval: 30_000,
    })),
  });
}

/** Every Proxmox system's summary (nodes, storage). */
export function usePveSummaries(systems: Integration[]) {
  return useQueries({
    queries: systems.map((pve) => ({
      queryKey: ["pve", pve.id, "summary"],
      queryFn: async () => unwrap(await api.GET("/proxmox/{id}/summary", { params: { path: { id: pve.id } } })),
      refetchInterval: 30_000,
    })),
  });
}

/** Every PatchPilot fleet's hosts; cache keys match the PatchPilot module. */
export function usePatchpilotFleets(fleets: Integration[]) {
  return useQueries({
    queries: fleets.map((fleet) => ({
      queryKey: ["patchpilot", fleet.id, "hosts"],
      queryFn: async () => unwrap(await api.GET("/patchpilot/{id}/hosts", { params: { path: { id: fleet.id } } })),
      refetchInterval: 30_000,
    })),
  });
}

/** Formats a 0..1 load as UniFi prints it: "34%", "0.4%". */
export function pct(fraction: number): string {
  const v = fraction * 100;
  return `${v > 0 && v < 1 ? v.toFixed(1) : Math.round(v)}%`;
}

// ---- sortable table head ------------------------------------------------------

export type SortState<K extends string> = { key: K; dir: 1 | -1 };

export function useSort<K extends string>(initial: K) {
  const [sort, setSort] = useState<SortState<K>>({ key: initial, dir: 1 });
  const toggle = (key: K) => setSort((s) => (s.key === key ? { key, dir: s.dir === 1 ? -1 : 1 } : { key, dir: 1 }));
  return { sort, toggle };
}

/** A header cell that sorts its column; the sorted one is blue, as in UniFi. */
export function SortTh<K extends string>({
  k,
  sort,
  onSort,
  children,
  className,
}: {
  k: K;
  sort: SortState<K>;
  onSort: (k: K) => void;
  children: ReactNode;
  className?: string;
}) {
  const active = sort.key === k;
  const Icon = sort.dir === 1 ? ChevronUp : ChevronDown;
  return (
    <th className={className} aria-sort={active ? (sort.dir === 1 ? "ascending" : "descending") : undefined}>
      <button
        type="button"
        onClick={() => onSort(k)}
        className={cn("group inline-flex cursor-pointer items-center gap-1 font-semibold", active ? "text-brand" : "hover:text-fg text-fg")}
      >
        {children}
        <Icon className="size-3.5 opacity-0 group-hover:opacity-60" />
      </button>
    </th>
  );
}

export function compare(a: string | number, b: string | number): number {
  if (typeof a === "number" && typeof b === "number") return a - b;
  return String(a).localeCompare(String(b), undefined, { numeric: true, sensitivity: "base" });
}

// ---- the dashboard's icon tile -----------------------------------------------

/**
 * IconTile is the 46px square UniFi's dashboard lines up under "Top Clients"
 * and "Most Common Devices": a filled tile with the thing's icon, a caption
 * cut to the tile's pitch, and either a blue ring that fills with a share
 * (top lists) or a count chip on the top edge (most common).
 */
export function IconTile({
  icon: Icon,
  caption,
  tooltip,
  share,
  count,
  onClick,
}: {
  icon: LucideIcon;
  caption: string;
  tooltip: ReactNode;
  /** 0..1: draws the blue ring, filled clockwise from the top. */
  share?: number;
  count?: number;
  onClick?: () => void;
}) {
  const ring = share !== undefined;
  const deg = Math.max(0, Math.min(1, share ?? 0)) * 360;
  const tile = (
    <span
      className={cn(
        "relative grid size-[46px] place-items-center rounded-lg",
        ring ? "p-[2px]" : "bg-ink-700 border border-[#33373b]",
      )}
      style={
        ring
          ? { background: `conic-gradient(#4797ff 0deg ${deg}deg, #12355f ${deg}deg 360deg)` }
          : undefined
      }
    >
      {ring ? (
        <span className="bg-ink-700 text-fg-muted grid size-full place-items-center rounded-md">
          <Icon className="size-5" />
        </span>
      ) : (
        <Icon className="text-fg-muted size-5" />
      )}
      {count !== undefined && (
        <span className="bg-ink-900 text-fg-muted absolute -top-[9px] left-1/2 -translate-x-1/2 rounded px-1 text-[11px] leading-[14px] tabular-nums">
          {count}
        </span>
      )}
    </span>
  );
  const body = (
    <>
      {tile}
      <span className="text-fg-muted mt-[9px] block w-full truncate text-center text-[11px] leading-[14px]">{caption}</span>
    </>
  );
  return (
    <Tooltip label={tooltip}>
      <button type="button" onClick={onClick} className="flex w-[56px] shrink-0 cursor-pointer flex-col items-center">
        {body}
      </button>
    </Tooltip>
  );
}
