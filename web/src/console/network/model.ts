// The switch, as the Network app's pages see it: one merged record per
// front-panel port, the clients behind them, and who each MAC address is.
// Ported from the switch UI's store (src/store/ports.ts, identity.ts) and
// its OpenWrt adapter (src/api/openwrt.ts), fed by HomeHub's relay instead
// of the switch's own polling.
import { useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  useClients,
  useOverview,
  useSwitchInstance,
  useTraffic,
  type SwAnnounced,
  type SwClients,
  type SwNeighbor,
  type SwOptic,
  type SwOverview,
  type SwPortRaw,
  type SwStatus,
  type SwStp,
  type SwTraffic,
  type SwVlanMember,
} from "./api";
import {
  categoryFromAnnounced,
  categoryFromName,
  categoryFromVendor,
  macTail,
  shortVendor,
  type Category,
} from "./vendors";

export const MODEL = "SL510S-4T2XS";
export const PORT_COUNT = 6;

// ---- small helpers ----------------------------------------------------------

/** Unix seconds or milliseconds, whichever arrived, as milliseconds. */
export const toMs = (
  t: number | string | undefined | null,
): number | undefined => {
  if (t == null || t === "") return undefined;
  if (typeof t === "string") {
    const n = Number(t);
    if (Number.isFinite(n)) return toMs(n);
    const d = Date.parse(t);
    return Number.isFinite(d) ? d : undefined;
  }
  return t < 1e11 ? t * 1000 : t;
};

/** "lan3", "TE3", 3 or "3" → 3. */
export function portNumberOf(
  p: string | number | null | undefined,
): number | undefined {
  if (p == null) return undefined;
  if (typeof p === "number") return p;
  const m = /(\d+)$/.exec(p);
  return m ? Number(m[1]) : undefined;
}

export function unwrapList<T>(v: unknown, key: string): T[] {
  if (Array.isArray(v)) return v as T[];
  if (
    v &&
    typeof v === "object" &&
    Array.isArray((v as Record<string, unknown>)[key])
  )
    return (v as Record<string, T[]>)[key];
  return [];
}

export function useNow(ms: number) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const id = setInterval(() => setNow(Date.now()), ms);
    return () => clearInterval(id);
  }, [ms]);
  return now;
}

/** Locally administered MACs are what phones and laptops use for privacy. */
export function isRandomMac(mac: string): boolean {
  const second = mac
    .replace(/[^0-9a-f]/gi, "")
    .charAt(1)
    .toLowerCase();
  return ["2", "6", "a", "e"].includes(second);
}

// ---- formatting (src/lib/format.ts) ----------------------------------------

function sig3(n: number): string {
  if (n >= 100) return n.toFixed(0);
  if (n >= 10) return n.toFixed(1);
  return n.toFixed(2);
}

/** 46.4 Mbps, 2.02 Gbps: three significant digits. */
export function formatBps(bps: number | undefined | null): string {
  if (bps == null || !Number.isFinite(bps)) return "–";
  if (bps < 1) return "0 bps";
  const units = ["bps", "Kbps", "Mbps", "Gbps"];
  let v = bps;
  let u = 0;
  while (v >= 1000 && u < units.length - 1) {
    v /= 1000;
    u++;
  }
  return u === 0 ? `${Math.round(v)} bps` : `${sig3(v)} ${units[u]}`;
}

/** Axis labels: whole numbers where possible ("50 Mbps", "2.5 Gbps"). */
export function formatBpsAxis(bps: number): string {
  if (bps < 1) return "0";
  const units = ["bps", "Kbps", "Mbps", "Gbps"];
  let v = bps;
  let u = 0;
  while (v >= 1000 && u < units.length - 1) {
    v /= 1000;
    u++;
  }
  const text = Number.isInteger(v)
    ? String(v)
    : v >= 10
      ? String(Math.round(v))
      : v.toFixed(1).replace(/\.0$/, "");
  return `${text} ${units[u]}`;
}

export function formatBytes(bytes: number | undefined | null): string {
  if (bytes == null || !Number.isFinite(bytes)) return "–";
  if (bytes < 1) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB", "PB"];
  let v = bytes;
  let u = 0;
  while (v >= 1000 && u < units.length - 1) {
    v /= 1000;
    u++;
  }
  return u === 0 ? `${Math.round(v)} B` : `${sig3(v)} ${units[u]}`;
}

export function formatCount(
  n: number | undefined | null,
  locale?: string,
): string {
  if (n == null || !Number.isFinite(n)) return "–";
  return n.toLocaleString(locale);
}

/** 4d 8h 38m 46s, dropping leading zero units. */
export function formatDuration(totalSeconds: number | undefined): string {
  if (totalSeconds == null || !Number.isFinite(totalSeconds)) return "–";
  const s = Math.max(0, Math.floor(totalSeconds));
  const parts = [
    [Math.floor(s / 86400), "d"],
    [Math.floor((s % 86400) / 3600), "h"],
    [Math.floor((s % 3600) / 60), "m"],
    [s % 60, "s"],
  ] as const;
  const first = parts.findIndex(([v]) => v > 0);
  return parts
    .slice(first === -1 ? 3 : first)
    .map(([v, u]) => `${v}${u}`)
    .join(" ");
}

export interface SpeedInfo {
  label: string;
  color: string;
}

/** Link speed in switch vocabulary, each with its own hue (switch tokens --nw-speed-*). */
export function speedInfo(mbps: number | undefined | null): SpeedInfo | null {
  if (!mbps) return null;
  if (mbps >= 10000) return { label: "10 GbE", color: "var(--nw-speed-10g)" };
  if (mbps >= 5000) return { label: "5 GbE", color: "var(--nw-speed-5g)" };
  if (mbps >= 2500) return { label: "2.5 GbE", color: "var(--nw-speed-2g5)" };
  if (mbps >= 1000) return { label: "GbE", color: "var(--nw-speed-gbe)" };
  if (mbps >= 100) return { label: "FE", color: "var(--nw-speed-fe)" };
  return { label: "E", color: "var(--nw-speed-fe)" };
}

// ---- the merged model -------------------------------------------------------

export interface Rate {
  rx: number;
  tx: number;
}

export interface ClientEntry {
  mac: string;
  vlan: number;
  port: number | undefined;
  first?: number;
  last?: number;
  gone: boolean;
}

export interface Optic {
  present: boolean;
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

export interface Port {
  index: number;
  number: number;
  lan: string;
  media: "rj45" | "sfp";
  name: string;
  defaultName: string;
  description: string;
  up: boolean;
  enabled: boolean;
  speedMbps?: number;
  duplexFull?: boolean;
  mtu?: number;
  stats: Record<string, number>;
  pvid?: number;
  vlans: SwVlanMember[];
  neighbor?: SwNeighbor;
  macs: ClientEntry[];
  isUplink: boolean;
  rate?: Rate;
  errors: number;
  optic?: Optic;
  stpState?: string;
  linkSince?: number;
  /** HomeHub flagged this port as the uplink. */
  relayUplink: boolean;
}

export interface Sensor {
  name: string;
  celsius: number;
  max: number | null;
}

export interface SwitchModel {
  hostname: string;
  status: SwStatus | null;
  firmware: string;
  ip: string;
  managementVlan?: number;
  uptimeAt?: number;
  ports: Port[];
  uplink?: Port;
  clients: ClientEntry[];
  /** Every client record, including those gone from the address table. */
  allClients: ClientEntry[];
  vlans: { id: number; name: string; local?: boolean }[];
  temperatures: Sensor[];
  stp: SwStp | null;
  overview: SwOverview;
  fetchedAt?: number;
  identify: (mac: string) => Identity;
  vlanName: (id: number | undefined) => string;
  /** Rates were read from the traffic history, not guessed. */
  hasRates: boolean;
}

/** Names as the switch UI shows sensors: "CPU", "Port 3 PHY". */
function sensorName(name: string): string {
  if (/cpu|soc/i.test(name)) return "CPU";
  return name
    .replace(/[-_]thermal$/i, "")
    .replace(/^\w/, (c) => c.toUpperCase());
}

/** Errors in the switch UI's sense: chip drops and damaged frames, not frames for the CPU nothing wanted. */
const ERROR_KEYS = ["rx_dropped", "tx_dropped", "rx_crc_errors"];

/** The overview's newest 5 s rate for a port, refreshed every 10 s. */
function liveRate(raw: unknown): Rate | undefined {
  const r = raw as { rxBps?: unknown; txBps?: unknown } | undefined;
  return typeof r?.rxBps === "number"
    ? { rx: r.rxBps, tx: typeof r.txBps === "number" ? r.txBps : 0 }
    : undefined;
}

/** The newest rate of each port, from the 5 s history (the relay keeps no live rate). */
export function latestRates(
  traffic: SwTraffic | undefined,
): Map<number, Rate & { t: number }> {
  const out = new Map<number, Rate & { t: number }>();
  for (const s of traffic?.series ?? []) {
    const last = [...s.points]
      .reverse()
      .find((x) => x.rx != null || x.tx != null);
    if (s.port && last)
      out.set(s.port, {
        rx: last.rx ?? 0,
        tx: last.tx ?? 0,
        t: toMs(last.t) ?? 0,
      });
  }
  return out;
}

export interface Identity {
  mac: string;
  name: string;
  source: "alias" | "lldp" | "announced" | "vendor" | "mac";
  vendor: string;
  ip: string;
  model: string;
  category: Category;
  isPrivate: boolean;
}

export function buildModel(
  overview: SwOverview,
  clients: SwClients | undefined,
  traffic: SwTraffic | undefined,
  privateName: (tail: string) => string = (tail) => `Private device ${tail}`,
): SwitchModel {
  const status = overview.status ?? null;
  const rawPorts = unwrapList<SwPortRaw>(overview.ports, "ports");
  const neighbors = unwrapList<SwNeighbor>(overview.lldp, "neighbors");
  const optics = unwrapList<SwOptic>(overview.optics, "modules");
  const vlanAnswer = overview.vlans ?? { vlans: [], ports: {} };
  const stp = overview.stp ?? null;
  const list = clients?.devices ?? [];
  const rates = latestRates(traffic);

  // One record per (MAC, VLAN): the switch keeps one per port it saw, keep the newest.
  const byKey = new Map<string, ClientEntry>();
  for (const d of list) {
    const e: ClientEntry = {
      mac: d.mac.toLowerCase(),
      vlan: d.vlan ?? status?.management?.vlan ?? 0,
      port: d.portNumber ?? portNumberOf(d.port),
      first: toMs(d.first),
      last: toMs(d.last),
      gone: Boolean(d.gone),
    };
    const key = `${e.mac}-${e.vlan}`;
    const prev = byKey.get(key);
    if (
      !prev ||
      (prev.gone && !e.gone) ||
      (prev.gone === e.gone && (e.last ?? 0) > (prev.last ?? 0))
    ) {
      byKey.set(
        key,
        prev
          ? {
              ...e,
              first: Math.min(prev.first ?? Infinity, e.first ?? Infinity),
            }
          : e,
      );
    }
  }
  const allClients = [...byKey.values()];
  const live = allClients.filter((c) => !c.gone);

  const ports: Port[] = [];
  for (let i = 0; i < Math.max(PORT_COUNT, rawPorts.length); i++) {
    const raw = rawPorts.find(
      (p) => (p.number ?? portNumberOf(p.name)) === i + 1,
    );
    const n = i + 1;
    const lan = raw?.name ?? `lan${n}`;
    const stats = raw?.stats ?? {};
    const members =
      vlanAnswer.ports?.[lan] ?? vlanAnswer.ports?.[String(n)] ?? [];
    const optic = optics.find((o) => portNumberOf(o.port) === n);
    const stpPort = stp?.ports?.find((p) => portNumberOf(p.port) === n);
    const defaultName = `Port ${n}`;
    const up = raw?.up ?? false;
    ports.push({
      index: i,
      number: n,
      lan,
      media: raw?.media ?? (i >= 4 ? "sfp" : "rj45"),
      name: raw?.description || defaultName,
      defaultName,
      description: raw?.description ?? "",
      up,
      enabled: raw?.enabled ?? true,
      speedMbps: up ? (raw?.speed ?? undefined) : undefined,
      duplexFull: up ? raw?.duplex === "full" : undefined,
      mtu: raw?.mtu,
      stats,
      pvid: members.find((m) => m.pvid)?.id,
      vlans: members,
      neighbor: neighbors.find(
        (x) => (x.localPortNumber ?? x.port ?? portNumberOf(x.localPort)) === n,
      ),
      macs: live.filter((c) => c.port === n),
      isUplink: false,
      relayUplink: Boolean(raw?.isUplink),
      // The overview carries the newest 5 s rate (refreshed every 10 s);
      // the traffic history's last point can be 40 s old.
      rate: liveRate(raw) ?? rates.get(n),
      errors: ERROR_KEYS.reduce((a, k) => a + (stats[k] ?? 0), 0),
      optic: optic
        ? {
            ...optic,
            present: Boolean(optic.present),
            temperature: optic.temperature?.replace(/\s*degrees C.*$/i, " °C"),
          }
        : undefined,
      stpState: stpPort?.state,
      linkSince: up ? toMs(raw?.linkSince ?? undefined) : undefined,
    });
  }

  // The relay names the uplink; otherwise the linked port that learned the most addresses.
  const named =
    overview.uplinkPort != null
      ? ports.find((p) => p.number === overview.uplinkPort)
      : undefined;
  const flagged = ports.find((p) => p.relayUplink);
  if (named) named.isUplink = true;
  else if (flagged) flagged.isUplink = true;
  else {
    const candidates = ports.filter((p) => p.up && p.macs.length > 0);
    if (candidates.length > 1)
      candidates.reduce((a, b) =>
        b.macs.length > a.macs.length ? b : a,
      ).isUplink = true;
  }

  // Who each MAC is: your name, the LLDP neighbour, what it announced, its maker.
  const announced = new Map<string, SwAnnounced>();
  const vendors = new Map<string, string>();
  const aliases = new Map<string, string>();
  for (const d of list) {
    const mac = d.mac.toLowerCase();
    if (d.identity) announced.set(mac, d.identity);
    if (d.vendor) vendors.set(mac, d.vendor);
    if (d.alias) aliases.set(mac, d.alias);
  }
  const cache = new Map<string, Identity>();
  const identify = (mac: string): Identity => {
    const key = mac.toLowerCase();
    const hit = cache.get(key);
    if (hit) return hit;
    const neighbor = neighbors.find((x) => x.chassisId?.toLowerCase() === key);
    const org = vendors.get(key) ?? "";
    const vendor = org ? shortVendor(org) : "";
    const isPrivate = isRandomMac(key);
    const heard = announced.get(key);
    const heardName =
      heard?.friendly ||
      heard?.hostname ||
      heard?.fqdn?.split(".")[0] ||
      heard?.mdnsHost ||
      "";
    let name: string;
    let source: Identity["source"] = "mac";
    const alias = aliases.get(key);
    if (alias) [name, source] = [alias, "alias"];
    else if (neighbor?.name) [name, source] = [neighbor.name, "lldp"];
    else if (heardName) [name, source] = [heardName, "announced"];
    else if (vendor) [name, source] = [`${vendor} ${macTail(key)}`, "vendor"];
    else name = isPrivate ? privateName(macTail(key)) : key;
    // A vendor with no category falls through to the private-MAC guess (the switch UI's chain stopped there).
    const category: Category =
      categoryFromName(source === "mac" ? "" : name) ??
      (neighbor ? "switch" : null) ??
      (heard ? categoryFromAnnounced(heard) : null) ??
      (vendor ? categoryFromVendor(vendor) : null) ??
      (isPrivate ? "phone" : "unknown");
    const id: Identity = {
      mac: key,
      name,
      source,
      vendor,
      ip: heard?.ip || "",
      model: heard?.model || "",
      category,
      isPrivate,
    };
    cache.set(key, id);
    return id;
  };

  const vlans = (vlanAnswer.vlans ?? []).map((v) => ({
    id: v.id,
    name: v.name || `VLAN ${v.id}`,
    local: v.local,
  }));
  const vlanName = (id: number | undefined) => {
    if (id == null) return "–";
    const own = vlans.find((v) => v.id === id)?.name;
    if (!own) return `VLAN ${id}`;
    return own.toLowerCase() === "default" ? "Default" : own;
  };

  const rel = status?.release;
  return {
    hostname: status?.description || status?.hostname || "",
    status,
    firmware: rel
      ? rel.version === "SNAPSHOT"
        ? (rel.revision ?? "")
        : (rel.version ?? "")
      : "",
    ip: status?.management?.ip ?? "",
    managementVlan: status?.management?.vlan ?? undefined,
    ports,
    uplink: ports.find((p) => p.isUplink),
    clients: live,
    allClients,
    vlans,
    temperatures: (status?.temperatures ?? []).map((t) => ({
      name: sensorName(t.name),
      celsius: Math.round(t.celsius * 10) / 10,
      max: t.max ?? null,
    })),
    stp,
    overview,
    fetchedAt: toMs(overview.fetchedAt),
    identify,
    vlanName,
    hasRates: rates.size > 0,
  };
}

/** The device on the other end of a port's cable, as best the switch can tell. */
export function connectedIdentity(
  port: Port,
  identify: (mac: string) => Identity,
): Identity | null {
  if (!port.up) return null;
  if (port.neighbor) return identify(port.neighbor.chassisId);
  const ids = port.macs.map((m) => identify(m.mac));
  if (ids.length === 1) return ids[0];
  return (
    ids.find(
      (i) =>
        ["switch", "ap", "gateway"].includes(i.category) && i.source !== "mac",
    ) ?? null
  );
}

/** The warning limit per sensor: its own, else 85 °C for 10GBASE-T PHYs, else 70 °C. */
export const tempLimit = (t: { name: string; max?: number | null }) =>
  t.max ?? (/phy/i.test(t.name) ? 85 : 70);

/** Everything the pages need, polled through HomeHub. */
export function useSwitch() {
  const { sw, isLoading: listLoading } = useSwitchInstance();
  const id = sw?.id;
  const overview = useOverview(id);
  const clients = useClients(id);
  const rates = useTraffic(id, "15m", "all");
  const { t } = useTranslation();
  const model = useMemo(
    () =>
      overview.data
        ? buildModel(overview.data, clients.data, rates.data, (tail) =>
            t("console.network.privateDevice", { tail }),
          )
        : undefined,
    [overview.data, clients.data, rates.data, t],
  );
  return {
    sw,
    id,
    model,
    traffic15: rates.data,
    clientsLoaded: clients.isSuccess,
    isLoading: listLoading || (!!id && overview.isLoading),
    error: overview.error,
    refetch: () => {
      void overview.refetch();
      void clients.refetch();
      void rates.refetch();
    },
  };
}
