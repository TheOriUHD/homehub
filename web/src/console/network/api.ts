// Data for the Network app: the core switch ("switchui" integration) as
// HomeHub's backend relays it. The browser never talks to the switch (no
// CORS there, and its key stays on the server); these four endpoints pass
// the switch's own answers through, with port numbers 1..6 added.
//
// The envelopes are the generated API types (schema.d.ts, SwitchOverview and
// friends). The switch's own objects inside them are typed loosely there
// (SwitchObject), so their shapes are spelled out below from the hand-off
// (DESIGN.md §4.2) and model.ts normalises them once.
import { useMemo } from "react";
import { useInfiniteQuery, useQuery } from "@tanstack/react-query";
import { api, unwrap, type ApiSchemas, type Integration } from "@/lib/api";
import { useIntegrations } from "@/lib/systems";

// ---- raw shapes ------------------------------------------------------------

export interface SwStatus {
  hostname?: string;
  description?: string;
  model?: string;
  release?: {
    distribution?: string;
    version?: string;
    revision?: string;
    description?: string;
  };
  kernel?: string;
  mac?: string;
  uptime?: number;
  cpu?: number;
  memory?: number;
  temperatures?: { name: string; celsius: number; max?: number | null }[];
  fans?: { name: string; rpm: number }[];
  management?: {
    interface?: string;
    device?: string;
    vlan?: number | null;
    mode?: string;
    ip?: string;
    prefix?: number;
    gateway?: string;
    dns?: string[];
  } | null;
  time?: number;
}

export interface SwPortRaw {
  name: string;
  number?: number;
  /** Added by HomeHub: the port toward the gateway, devices not gone, link up since (unix s). */
  isUplink?: boolean;
  clients?: number;
  linkSince?: number | null;
  media?: "rj45" | "sfp";
  enabled?: boolean;
  up?: boolean;
  speed?: number | null;
  duplex?: string | null;
  mtu?: number;
  description?: string;
  stats?: Record<string, number>;
}

export interface SwNeighbor {
  localPort: string;
  localPortNumber?: number;
  port?: number;
  chassisId: string;
  name?: string;
  description?: string;
  portId?: string;
  portDescription?: string;
  ttl?: number;
}

export interface SwVlanMember {
  id: number;
  tagged: boolean;
  pvid: boolean;
}

export interface SwVlans {
  bridge?: string;
  vlans: { id: number; name?: string; section?: string; local?: boolean }[];
  ports: Record<string, SwVlanMember[]>;
}

export interface SwStpPort {
  port: string | number;
  state:
    "disabled" | "listening" | "learning" | "forwarding" | "blocking" | string;
  cost?: number;
  designatedRoot?: string;
  designatedBridge?: string;
}

export interface SwStp {
  bridge?: string;
  enabled?: boolean;
  bridgeId?: string;
  rootId?: string;
  rootPort?: number | string | null;
  rootCost?: number;
  topologyChanges?: number;
  priority?: number;
  forwardDelay?: number;
  helloTime?: number;
  maxAge?: number;
  ports?: SwStpPort[];
}

export interface SwFan {
  present?: boolean;
  config?: { mode?: string; profile?: string };
  state?: {
    at?: number;
    duty?: number;
    celsius?: number;
    limit?: number;
    reason?: string;
    fans?: { n: number; rpm: number }[];
    ok?: boolean;
  } | null;
}

export interface SwHealth {
  health?: {
    at?: number;
    items?: {
      id: string;
      title: string;
      state: "ok" | "fixed" | "problem" | string;
      detail?: string;
    }[];
  };
  repairs?: { at: number; what: string }[];
}

export interface SwOptic {
  port: string | number;
  present?: boolean;
  identifier?: string;
  vendor?: string;
  part?: string;
  serial?: string;
  connector?: string;
  wavelength?: string;
  temperature?: string;
  voltage?: string;
  bias?: string;
  txPower?: string;
  rxPower?: string;
}

type Gen = ApiSchemas;

export type SwOverview = Omit<
  Gen["SwitchOverview"],
  "status" | "ports" | "lldp" | "vlans" | "stp" | "fan" | "health" | "optics"
> & {
  status: SwStatus | null;
  ports: SwPortRaw[];
  lldp: { available?: boolean; neighbors?: SwNeighbor[] } | null;
  vlans: SwVlans | null;
  stp: SwStp | null;
  fan: SwFan | null;
  health: SwHealth | null;
  optics: { modules?: SwOptic[] } | null;
};

/** What a device announced about itself (DHCP, mDNS, ARP), heard by the switch. */
export interface SwAnnounced {
  mac: string;
  ip?: string;
  hostname?: string;
  fqdn?: string;
  vendorClass?: string;
  mdnsHost?: string;
  friendly?: string;
  model?: string;
  services?: string[];
  seen?: number;
}

/** One row of switchui-stats devices, plus HomeHub's portNumber, vendor and identity. */
export interface SwDevice {
  mac: string;
  vlan: number | null;
  port: string;
  portNumber?: number | null;
  first: number;
  last: number;
  gone?: boolean;
  /** The maker from the switch's OUI registry, or null. */
  vendor?: string | null;
  /** What the device announced, or null. */
  identity?: SwAnnounced | null;
  /** The owner's name for it, set on the switch. */
  alias?: string | null;
}

export type SwClients = Omit<Gen["SwitchClients"], "devices"> & {
  devices: SwDevice[];
};

/** One log or event entry: the switch's own fields (DESIGN §4.3.2) with HomeHub's row id. */
export interface SwLogEntry {
  t: number;
  type: string;
  id?: string | number;
  stream?: "log" | "events";
  port?: string | number | null;
  portNumber?: number | null;
  from?: string | number;
  [key: string]: unknown;
}

export interface SwEvents {
  entries: SwLogEntry[];
  nextCursor: string | null;
}

export type TrafficRange = "15m" | "1h" | "1d";
export type SwTraffic = Gen["SwitchTraffic"];

// ---- fetching ---------------------------------------------------------------

/** The switch the Network app shows: the first switchui integration. */
export function useSwitchInstance(): {
  sw: Integration | undefined;
  isLoading: boolean;
} {
  const integrations = useIntegrations();
  const sw = useMemo(
    () => (integrations.data ?? []).find((i) => i.type === "switchui"),
    [integrations.data],
  );
  return { sw, isLoading: integrations.isLoading };
}

export function useOverview(id: string | undefined) {
  return useQuery({
    queryKey: ["switch", id, "overview"],
    queryFn: async () =>
      unwrap(
        await api.GET("/switch/{id}/overview", {
          params: { path: { id: id! } },
        }),
      ) as unknown as SwOverview,
    enabled: !!id,
    refetchInterval: 15_000,
  });
}

export function useClients(id: string | undefined) {
  return useQuery({
    queryKey: ["switch", id, "clients"],
    queryFn: async () =>
      unwrap(
        await api.GET("/switch/{id}/clients", {
          params: { path: { id: id! } },
        }),
      ) as unknown as SwClients,
    enabled: !!id,
    refetchInterval: 30_000,
  });
}

const TRAFFIC_POLL: Record<TrafficRange, number> = {
  "15m": 10_000,
  "1h": 30_000,
  "1d": 120_000,
};

export function useTraffic(
  id: string | undefined,
  range: TrafficRange,
  port: number | "all" = "all",
) {
  return useQuery({
    queryKey: ["switch", id, "traffic", range, port],
    queryFn: async () =>
      unwrap(
        await api.GET("/switch/{id}/traffic", {
          params: { path: { id: id! }, query: { range, port: String(port) } },
        }),
      ),
    enabled: !!id,
    refetchInterval: TRAFFIC_POLL[range],
  });
}

/** The newest entries since a moment (unix seconds), one page at a time, flattened to the switch's own shape. */
export function useEvents(
  id: string | undefined,
  since: number,
  opts: { limit?: number; refetchMs?: number } = {},
) {
  const limit = opts.limit ?? 300;
  return useInfiniteQuery({
    queryKey: ["switch", id, "events", since, limit],
    queryFn: async ({ pageParam }): Promise<SwEvents> => {
      const page = unwrap(
        await api.GET("/switch/{id}/events", {
          params: {
            path: { id: id! },
            query: { since, limit, cursor: pageParam ?? undefined },
          },
        }),
      );
      return {
        nextCursor: page.nextCursor,
        entries: page.entries.map((e) => ({
          ...(e.entry as Record<string, unknown>),
          t: e.t,
          type: e.type,
          portNumber: e.portNumber,
          id: e.seq,
          stream: e.stream,
        })),
      };
    },
    initialPageParam: null as string | null,
    getNextPageParam: (last) => last.nextCursor ?? null,
    enabled: !!id,
    refetchInterval: opts.refetchMs ?? 30_000,
  });
}
