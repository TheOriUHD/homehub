// One query per monitoring type. The Overview cards and the module pages share
// these, so a card and its page read the same cached answer.
import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api";

const REFRESH = 30_000;

export function usePbsOverview(id: string | undefined) {
  return useQuery({
    queryKey: ["pbs", id, "overview"],
    queryFn: async () => unwrap(await api.GET("/pbs/{id}/overview", { params: { path: { id: id! } } })),
    enabled: !!id,
    refetchInterval: REFRESH,
  });
}

export function usePostgresqlOverview(id: string | undefined) {
  return useQuery({
    queryKey: ["postgresql", id, "overview"],
    queryFn: async () => unwrap(await api.GET("/postgresql/{id}/overview", { params: { path: { id: id! } } })),
    enabled: !!id,
    refetchInterval: REFRESH,
  });
}

export function usePostgresqlTables(id: string, database: string | undefined) {
  return useQuery({
    queryKey: ["postgresql", id, "tables", database],
    queryFn: async () =>
      unwrap(await api.GET("/postgresql/{id}/databases/{database}/tables", { params: { path: { id, database: database! } } })),
    enabled: !!database,
    refetchInterval: 60_000,
  });
}

export function useUnraidOverview(id: string | undefined) {
  return useQuery({
    queryKey: ["unraid", id, "overview"],
    queryFn: async () => unwrap(await api.GET("/unraid/{id}/overview", { params: { path: { id: id! } } })),
    enabled: !!id,
    refetchInterval: REFRESH,
  });
}

export function useForgejoOverview(id: string | undefined) {
  return useQuery({
    queryKey: ["forgejo", id, "overview"],
    queryFn: async () => unwrap(await api.GET("/forgejo/{id}/overview", { params: { path: { id: id! } } })),
    enabled: !!id,
    refetchInterval: 60_000,
  });
}

export function usePrometheusOverview(id: string | undefined) {
  return useQuery({
    queryKey: ["prometheus", id, "overview"],
    queryFn: async () => unwrap(await api.GET("/prometheus/{id}/overview", { params: { path: { id: id! } } })),
    enabled: !!id,
    refetchInterval: REFRESH,
  });
}

export function useGrafanaOverview(id: string | undefined) {
  return useQuery({
    queryKey: ["grafana", id, "overview"],
    queryFn: async () => unwrap(await api.GET("/grafana/{id}/overview", { params: { path: { id: id! } } })),
    enabled: !!id,
    refetchInterval: 60_000,
  });
}

export function useUptimekumaOverview(id: string | undefined) {
  return useQuery({
    queryKey: ["uptimekuma", id, "overview"],
    queryFn: async () => unwrap(await api.GET("/uptimekuma/{id}/overview", { params: { path: { id: id! } } })),
    enabled: !!id,
    refetchInterval: REFRESH,
  });
}

export function useNtfyOverview(id: string | undefined) {
  return useQuery({
    queryKey: ["ntfy", id, "overview"],
    queryFn: async () => unwrap(await api.GET("/ntfy/{id}/overview", { params: { path: { id: id! } } })),
    enabled: !!id,
    refetchInterval: REFRESH,
  });
}

export function usePocketidOverview(id: string | undefined) {
  return useQuery({
    queryKey: ["pocketid", id, "overview"],
    queryFn: async () => unwrap(await api.GET("/pocketid/{id}/overview", { params: { path: { id: id! } } })),
    enabled: !!id,
    refetchInterval: REFRESH,
  });
}

export function cloudflaredOverviewQuery(id: string) {
  return {
    queryKey: ["cloudflared", id, "overview"],
    queryFn: async () => unwrap(await api.GET("/cloudflared/{id}/overview", { params: { path: { id } } })),
    refetchInterval: REFRESH,
  };
}

export function useCloudflaredOverview(id: string) {
  return useQuery(cloudflaredOverviewQuery(id));
}
