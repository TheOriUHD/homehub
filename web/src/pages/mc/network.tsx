import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Gauge, MemoryStick, Pickaxe, Users, Waypoints } from "lucide-react";
import type { McServer } from "@/lib/api";
import { capacityTextClass } from "@/lib/capacity";
import { cn } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { Card } from "@/ui/card";
import { PageLoader } from "@/ui/misc";
import { EmptyState, ErrorState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { PROXY_LOADERS, loaderLabel, networkPlayers, tpsTone, useMcOverview } from "./shared";
import { MiniStat } from "@/components/mini-stat";

/**
 * The network dashboard: one row per member server, proxy or subserver, each
 * a live headline (status, players, TPS, heap) linking into that server's
 * console.
 */
export function McNetworkPage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/mc/$instanceId/" });
  const overview = useMcOverview(instanceId);

  if (overview.isLoading) return <PageLoader />;
  if (overview.isError) {
    return (
      <Card>
        <ErrorState error={overview.error} onRetry={() => void overview.refetch()} />
      </Card>
    );
  }
  const servers = overview.data?.servers ?? [];
  if (servers.length === 0) {
    return (
      <Card>
        <EmptyState title={t("mc.network.emptyTitle")} />
      </Card>
    );
  }

  // Proxies first: they front the network.
  const ordered = [...servers].sort((a, b) => {
    const ap = PROXY_LOADERS.includes(a.loader ?? "") ? 0 : 1;
    const bp = PROXY_LOADERS.includes(b.loader ?? "") ? 0 : 1;
    return ap - bp;
  });

  const connected = servers.filter((sv) => sv.connected);
  // Proxy-aware: on a proxied network every player also appears on a backend,
  // so a raw sum double-counts. networkPlayers counts proxies when present.
  const { online: players, max: slots } = networkPlayers(servers);
  const tpsValues = connected
    .map((sv) => sv.status?.tps)
    .filter((v): v is number => typeof v === "number");
  const worstTps = tpsValues.length > 0 ? Math.min(...tpsValues) : null;
  const heapMb = connected.reduce((sum, sv) => sum + (sv.status?.heapUsedMb ?? 0), 0);

  return (
    <div className="space-y-4">
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <MiniStat
          icon={Pickaxe}
          label={t("mc.network.stats.servers")}
          value={`${connected.length}/${servers.length}`}
          tone={connected.length === servers.length ? "success" : "warning"}
        />
        <MiniStat icon={Users} label={t("mc.network.stats.players")} value={players} sub={slots > 0 ? `/ ${slots}` : undefined} />
        <MiniStat
          icon={Gauge}
          label={t("mc.network.stats.worstTps")}
          value={worstTps != null ? worstTps.toFixed(1) : "—"}
          tone={worstTps != null ? (worstTps >= 18 ? "success" : worstTps >= 15 ? "warning" : "danger") : undefined}
        />
        <MiniStat icon={MemoryStick} label={t("mc.network.stats.heap")} value={heapMb > 0 ? `${(heapMb / 1024).toFixed(1)} GB` : "—"} />
      </div>

      <Card>
        <Table>
          <THead>
            <TR>
              <TH>{t("mc.columns.server")}</TH>
              <TH>{t("mc.columns.status")}</TH>
              <TH>{t("mc.columns.version")}</TH>
              <TH className="text-right">{t("mc.stats.players")}</TH>
              <TH className="text-right">{t("mc.stats.tps")}</TH>
              <TH className="text-right">{t("mc.stats.heap")}</TH>
              <TH className="text-right">{t("mc.columns.backends")}</TH>
            </TR>
          </THead>
          <TBody>
            {ordered.map((server) => (
              <ServerRow key={server.id} instanceId={instanceId} server={server} />
            ))}
          </TBody>
        </Table>
      </Card>
    </div>
  );
}

function ServerRow({ instanceId, server }: { instanceId: string; server: McServer }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const isProxy = PROXY_LOADERS.includes(server.loader ?? "");
  const Icon = isProxy ? Waypoints : Pickaxe;
  const st = server.connected ? server.status : undefined;
  const params = { instanceId, serverId: server.id };
  return (
    <TR interactive onClick={() => void navigate({ to: "/mc/$instanceId/s/$serverId", params })}>
      <TD>
        <span className="flex items-center gap-2">
          <Icon aria-hidden className="text-fg-subtle size-4 shrink-0" />
          <Link
            to="/mc/$instanceId/s/$serverId"
            params={params}
            onClick={(e) => e.stopPropagation()}
            className="text-fg hover:text-accent font-medium whitespace-nowrap transition-colors"
          >
            {server.label}
          </Link>
        </span>
      </TD>
      <TD>
        <StatusText tone={server.connected ? "success" : "neutral"}>
          {server.connected ? t("mc.status.connected") : t("mc.status.offline")}
        </StatusText>
      </TD>
      <TD className="text-fg-muted whitespace-nowrap">
        {[loaderLabel(server.loader), server.mcVersion].filter(Boolean).join(" ") || t("mc.network.unknownLoader")}
      </TD>
      <TD className="text-right">{st ? t("mc.chips.players", { online: st.playersOnline, max: st.playersMax }) : "—"}</TD>
      <TD className={cn("text-right", typeof st?.tps === "number" && capacityTextClass[tpsTone(st.tps)])}>
        {typeof st?.tps === "number" ? st.tps.toFixed(1) : "—"}
      </TD>
      <TD className="text-right whitespace-nowrap">
        {typeof st?.heapUsedMb === "number" ? `${Math.round(st.heapUsedMb)} MB` : "—"}
      </TD>
      <TD className="text-right">{isProxy && (st?.downstream?.length ?? 0) > 0 ? st!.downstream!.length : "—"}</TD>
    </TR>
  );
}
