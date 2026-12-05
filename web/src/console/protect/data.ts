// Data for the Protect app: which Aperture instance it shows, the overview
// (cameras, storage, bitrate) and events. Everything goes through HomeHub's
// backend: Aperture has no CORS and its token never reaches the browser.
import { useEffect, useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useSearch } from "@tanstack/react-router";
import type { TFunction } from "i18next";
import { Car, Footprints, Package, PawPrint, PersonStanding, Waves, type LucideIcon } from "lucide-react";
import { api, isApiError, unwrap, type ApertureCamera, type ApiSchemas, type Integration } from "@/lib/api";
import { useIntegrations } from "@/lib/systems";

export type ProtectEvent = ApiSchemas["ApertureEvent"];
export type ProtectCamera = ApertureCamera;

/** The Aperture instance Protect shows: ?nvr=<id>, else the first one. */
export function useProtectNvr(): { nvr: Integration | undefined; list: Integration[]; isLoading: boolean } {
  const search = useSearch({ strict: false }) as { nvr?: string };
  const integrations = useIntegrations();
  const list = useMemo(() => (integrations.data ?? []).filter((i) => i.type === "aperture"), [integrations.data]);
  const nvr = list.find((i) => i.id === search.nvr) ?? list[0];
  return { nvr, list, isLoading: integrations.isLoading };
}

/** Cameras, storage and bitrate; shares its cache with the NVR page and Timeline. */
export function useOverview(nvr: string | undefined, refetchMs = 15_000) {
  return useQuery({
    queryKey: ["nvr", nvr, "overview"],
    queryFn: async () => unwrap(await api.GET("/nvr/{id}/overview", { params: { path: { id: nvr! } } })),
    enabled: !!nvr,
    refetchInterval: refetchMs,
  });
}

export interface EventParams {
  cameras?: string[];
  from?: number;
  to?: number;
  types?: string[];
  limit?: number;
}

export async function fetchEvents(nvr: string, p: EventParams & { cursor?: string }) {
  return unwrap(
    await api.GET("/nvr/{id}/events", {
      params: {
        path: { id: nvr },
        query: {
          cameras: p.cameras?.length ? p.cameras.join(",") : undefined,
          from: p.from,
          to: p.to,
          types: p.types?.length ? p.types.join(",") : undefined,
          limit: p.limit,
          cursor: p.cursor,
        },
      },
    }),
  );
}

/** One page of events. Key the window on a bucket, never on a playhead. */
export function useEvents(nvr: string | undefined, p: EventParams, opts: { refetchMs?: number | false; enabled?: boolean } = {}) {
  return useQuery({
    queryKey: ["protect-events", nvr, p.cameras?.join(",") ?? "", p.from, p.to, p.types?.join(",") ?? "", p.limit],
    queryFn: () => fetchEvents(nvr!, p),
    enabled: !!nvr && (opts.enabled ?? true),
    refetchInterval: opts.refetchMs ?? 30_000,
    retry: (n, err) => !isApiError(err, "aperture_scope") && n < 1,
  });
}

/** Aperture's own error sentence when it names a fix (a missing scope). */
export function errorText(err: unknown, t: TFunction): string {
  if (isApiError(err)) return err.message;
  return t("console.protect.errors.generic");
}

export function isScopeError(err: unknown): boolean {
  return isApiError(err, "aperture_scope") || isApiError(err, "aperture_camera");
}

// ---- media URLs (same origin, session cookie) --------------------------------

const base = (nvr: string, cameraId: string) => `/api/nvr/${encodeURIComponent(nvr)}/cameras/${encodeURIComponent(cameraId)}`;
export const snapshotUrl = (nvr: string, cameraId: string, bust?: number) =>
  `${base(nvr, cameraId)}/snapshot.jpg${bust ? `?b=${bust}` : ""}`;

// ---- event classification ------------------------------------------------------

export type Category = "person" | "vehicle" | "animal" | "package" | "motion" | "audio";

export const CATEGORY_ICON: Record<string, LucideIcon> = {
  person: PersonStanding,
  vehicle: Car,
  animal: PawPrint,
  package: Package,
  audio: Waves,
  motion: Footprints,
};

export const iconFor = (category: string): LucideIcon => CATEGORY_ICON[category] ?? Footprints;

/** "Smart" means something was recognised; plain motion and audio are "basic". */
export const isSmart = (e: ProtectEvent) => e.category === "person" || e.category === "vehicle" || e.category === "animal" || e.category === "package";

/** The confidence a card shows: the best recognised object, else the event score. */
export const confidenceOf = (e: ProtectEvent): number | null => e.confidence ?? e.score ?? null;

// ---- time -------------------------------------------------------------------

/** A clock that ticks every `ms` (one per page, passed down to tiles). */
export function useNow(ms = 1000): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const i = window.setInterval(() => setNow(Date.now()), ms);
    return () => window.clearInterval(i);
  }, [ms]);
  return now;
}

/** UniFi's detection time: "14 Minutes Ago", "Today, 01:15", "Yesterday, 23:40", "Nov 10, 08:05". */
export function detTime(ms: number, t: TFunction, lang: string): string {
  const d = new Date(ms);
  const now = new Date();
  const mins = Math.floor((Date.now() - ms) / 60_000);
  if (mins < 60) return t("console.protect.time.minutesAgo", { count: Math.max(1, mins) });
  const loc = lang.startsWith("de") ? "de-DE" : "en-GB";
  const hm = d.toLocaleTimeString(loc, { hour: "2-digit", minute: "2-digit", hour12: false });
  if (d.toDateString() === now.toDateString()) return t("console.protect.time.today", { time: hm });
  const y = new Date(now);
  y.setDate(now.getDate() - 1);
  if (d.toDateString() === y.toDateString()) return t("console.protect.time.yesterday", { time: hm });
  return `${d.toLocaleDateString(lang.startsWith("de") ? "de-DE" : "en-US", { month: "short", day: "numeric" })}, ${hm}`;
}

/** "8s", "3m 12s", "1h 4m". */
export function fmtDuration(ms: number): string {
  const s = Math.max(1, Math.round(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${s % 60}s`;
  return `${Math.floor(m / 60)}h ${m % 60}m`;
}

/** "7d 9h", "3h 12m". */
export function humanAge(fromMs: number): string {
  let s = Math.max(0, Math.floor((Date.now() - fromMs) / 1000));
  const d = Math.floor(s / 86_400);
  s -= d * 86_400;
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d) return `${d}d ${h}h`;
  return h ? `${h}h ${m}m` : `${m}m`;
}

export function fmtBps(bps: number): string {
  if (bps >= 1e9) return `${(bps / 1e9).toFixed(1)} Gbps`;
  if (bps >= 1e6) return `${(bps / 1e6).toFixed(1)} Mbps`;
  if (bps >= 1e3) return `${Math.round(bps / 1e3)} kbps`;
  return `${Math.round(bps)} bps`;
}

// ---- navigation ----------------------------------------------------------------

/** A console address with its search: the console's routes are added at
 * runtime, so the router's types do not know them. */
export function go(path: string, search?: Record<string, string | undefined>): { to: never; search: never } {
  return { to: path, search } as unknown as { to: never; search: never };
}
