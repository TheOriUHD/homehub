// Data for the Timeline. Every query keys on a time BUCKET (the day, or one
// zoom window), never on the playhead itself, so scrubbing never refetches
// (DESIGN.md 4.7 rule 11). keepPreviousData stops a rail or chart from
// blanking while the next bucket loads.
//
// Errors come back as ApiFailure with the server's own message (an Aperture
// token without the scope answers 403 aperture_scope), which panels show as-is.
import { useMemo } from "react";
import { keepPreviousData, useQueries, useQuery } from "@tanstack/react-query";
import { api, unwrap, type ApertureCamera, type ApiSchemas, type Signal } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useIntegrations } from "@/lib/systems";
import { DAY_MS } from "../protect/timeline";

// ---- NVR ------------------------------------------------------------------

export const nvrBase = (nvr: string, camera?: string) =>
  `/api/nvr/${encodeURIComponent(nvr)}${camera ? `/cameras/${encodeURIComponent(camera)}` : ""}`;

export type NvrRange = ApiSchemas["ApertureCoverage"]["ranges"][number];
export type NvrSegment = ApiSchemas["ApertureSegments"]["segments"][number];
export type NvrEvent = ApiSchemas["ApertureEvent"];

/** The Aperture instances this person can see. */
export function useNvrInstances() {
  const integrations = useIntegrations();
  const list = useMemo(() => (integrations.data ?? []).filter((i) => i.type === "aperture"), [integrations.data]);
  return { list, isLoading: integrations.isLoading };
}

/** One instance's cameras, shared with the NVR module page's cache. */
export function useNvrCameras(nvr: string | undefined) {
  return useQuery({
    queryKey: ["nvr", nvr, "overview"],
    queryFn: async () => unwrap(await api.GET("/nvr/{id}/overview", { params: { path: { id: nvr! } } })),
    enabled: !!nvr,
    refetchInterval: 60_000,
    select: (d) => d.cameras as ApertureCamera[],
  });
}

/** Recorded ranges for the rail: the selected day ±1 day (rule 3). */
export function useCoverage(nvr: string, camera: string, dayStart: number, enabled: boolean, today: boolean) {
  return useQuery({
    queryKey: ["tl-coverage", nvr, camera, dayStart],
    queryFn: async () =>
      unwrap(
        await api.GET("/nvr/{id}/cameras/{cameraId}/coverage", {
          params: { path: { id: nvr, cameraId: camera }, query: { from: dayStart - DAY_MS, to: dayStart + 2 * DAY_MS } },
        }),
      ).ranges,
    enabled,
    placeholderData: keepPreviousData,
    refetchInterval: today ? 15_000 : false,
    retry: false,
  });
}

/**
 * One day's segments, for playlist offset math. Asked with exactly the from/to
 * of that day's hls playlist (rule 3), and never with placeholder data, since
 * another day's list would map every offset wrong.
 */
export function useSegments(nvr: string, camera: string, dayStart: number, enabled: boolean, today: boolean) {
  return useQuery({
    queryKey: ["tl-segments", nvr, camera, dayStart],
    queryFn: async () =>
      unwrap(
        await api.GET("/nvr/{id}/cameras/{cameraId}/segments", {
          params: { path: { id: nvr, cameraId: camera }, query: { from: dayStart, to: dayStart + DAY_MS } },
        }),
      ).segments,
    enabled,
    refetchInterval: today ? 15_000 : false,
    retry: false,
  });
}

/** Camera detections for the cameras on the page, one query per instance, ±1 day. */
export function useDetections(byNvr: Map<string, string[]>, dayStart: number, today: boolean) {
  const entries = [...byNvr.entries()];
  return useQueries({
    queries: entries.map(([nvr, cams]) => ({
      queryKey: ["tl-events", nvr, cams.join(","), dayStart],
      queryFn: async () => {
        const out: NvrEvent[] = [];
        let cursor: string | undefined;
        // Up to 2,000 events across three days; busier days show the first pages.
        for (let page = 0; page < 4; page++) {
          const res = unwrap(
            await api.GET("/nvr/{id}/events", {
              params: {
                path: { id: nvr },
                query: { cameras: cams.join(","), from: dayStart - DAY_MS, to: dayStart + 2 * DAY_MS, limit: 500, cursor },
              },
            }),
          );
          out.push(...res.events);
          cursor = res.nextCursor ?? undefined;
          if (!cursor) break;
        }
        return { nvr, events: out };
      },
      placeholderData: keepPreviousData,
      refetchInterval: today ? 15_000 : (false as const),
      retry: false,
    })),
  });
}

export const inRanges = (ranges: { start: number; end: number }[] | undefined, t: number) =>
  !!ranges?.some((r) => t >= r.start && t < r.end);

// ---- signals ----------------------------------------------------------------

/** HomeHub's live signal stream (what the Signals page shows), unless hidden for this account. */
export function useTimelineSignals() {
  const { me } = useAuth();
  const hidden = !!me?.signalsHidden;
  const q = useQuery({
    queryKey: ["signals"],
    queryFn: async () => unwrap(await api.GET("/signals", { params: { query: { limit: 500 } } })),
    refetchInterval: 60_000,
    enabled: !hidden,
  });
  return { hidden, items: (q.data?.items ?? []) as Signal[], isError: q.isError, error: q.error };
}

// ---- metrics ----------------------------------------------------------------

export function useMetricCatalog() {
  return useQuery({
    queryKey: ["metrics", "series"],
    queryFn: async () => unwrap(await api.GET("/metrics/series")),
    staleTime: 60_000,
  });
}

export interface MetricPt {
  ts: number;
  value: number;
}

// Raw samples are kept 48 h and 5-minute rollups 14 days by default; the
// server picks the tier from the span (raw ≤ 6 h, 5 min ≤ 4 d, 1 h beyond),
// so an older window asks for a span long enough to reach a tier that still
// holds it.
const RAW_SPAN = 6 * 3_600_000;
const FIVE_SPAN = 4 * DAY_MS;

const HOUR = 3_600_000;

/**
 * Points around the playhead, for the value at that moment and its recent
 * change. The bucket is one hour; the fetch spans the hour before and the
 * hour holding the playhead, so at least an hour of lookback is always there
 * and scrubbing within the hour never refetches.
 */
export function useMetricAround(resource: string, metric: string, selectedMs: number, nowMs: number) {
  const bucket = Math.floor(selectedMs / HOUR);
  let from = (bucket - 1) * HOUR;
  let to = (bucket + 1) * HOUR;
  const age = nowMs - from;
  const widen = (span: number) => {
    if (to - from > span) return;
    from = to - span - 60_000;
  };
  if (age > 46 * HOUR) widen(RAW_SPAN);
  if (age > 13.5 * DAY_MS) widen(FIVE_SPAN);
  const live = to > nowMs - 60_000;
  return useQuery({
    queryKey: ["tl-metric", resource, metric, from, to],
    queryFn: async () =>
      unwrap(
        await api.GET("/metrics/query", {
          params: { query: { resource, metric, from: new Date(from).toISOString(), to: new Date(Math.min(to, nowMs + HOUR)).toISOString() } },
        }),
      ),
    placeholderData: keepPreviousData,
    staleTime: live ? 15_000 : 5 * 60_000,
    refetchInterval: live ? 30_000 : false,
    select: (d): MetricPt[] => d.points.map((p) => ({ ts: new Date(p.ts).getTime(), value: p.avg })),
  });
}

export interface HaEntityInfo {
  inst: string;
  entityId: string;
  domain: string;
  name: string;
  area?: string;
  /** On one of the owner's HA dashboards or on HomeHub's own HA board. */
  used: boolean;
  dashboards: string[];
}

/**
 * Every Home Assistant entity per instance, with friendly name and area, and
 * which of them the owner actually uses: on HA's own dashboards (used=true)
 * or on HomeHub's HA board. Keyed "<instance>/<entity_id>".
 */
export function useHaDirectory(instances: string[]) {
  const all = useQueries({
    queries: instances.map((id) => ({
      queryKey: ["ha", id, "entities"],
      queryFn: async () => unwrap(await api.GET("/ha/{id}/entities", { params: { path: { id } } })),
      staleTime: 5 * 60_000,
      retry: false,
    })),
  });
  const used = useQueries({
    queries: instances.map((id) => ({
      queryKey: ["ha", id, "entities", "used"],
      queryFn: async () => unwrap(await api.GET("/ha/{id}/entities", { params: { path: { id }, query: { used: true } } })),
      staleTime: 5 * 60_000,
      retry: false,
    })),
  });
  const boards = useQueries({
    queries: instances.map((id) => ({
      queryKey: ["ha", id, "dashboard"],
      queryFn: async () => unwrap(await api.GET("/ha/{id}/dashboard", { params: { path: { id } } })),
      staleTime: 60_000,
      retry: false,
    })),
  });
  const stamp = [...all, ...used, ...boards].map((r) => r.dataUpdatedAt).join(",");
  const map = useMemo(() => {
    const m = new Map<string, HaEntityInfo>();
    instances.forEach((inst, i) => {
      const areas = new Map((all[i].data?.areas ?? used[i].data?.areas ?? []).map((a) => [a.id, a.name]));
      const dash = new Map((used[i].data?.entities ?? []).map((e) => [e.entityId, e.dashboards ?? []]));
      const board = new Set((boards[i].data?.cards ?? []).flatMap((c) => c.entityIds));
      for (const e of [...(all[i].data?.entities ?? []), ...(used[i].data?.entities ?? [])]) {
        const key = `${inst}/${e.entityId}`;
        if (m.has(key)) continue;
        m.set(key, {
          inst,
          entityId: e.entityId,
          domain: e.domain,
          name: e.name || e.entityId,
          area: e.areaId ? areas.get(e.areaId) : undefined,
          used: dash.has(e.entityId) || board.has(e.entityId),
          dashboards: dash.get(e.entityId) ?? [],
        });
      }
    });
    return m;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [stamp, instances.join(",")]);
  const loading = [...all, ...used].some((r) => r.isLoading);
  return { map, loading };
}
