import { useQueries } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Pickaxe, Users } from "lucide-react";
import { api, unwrap, type Integration, type McOverview } from "@/lib/api";
import { capacityTextClass } from "@/lib/capacity";
import { statusTone, useIntegrations } from "@/lib/systems";
import { cn } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { Card } from "@/ui/card";
import { PageLoader } from "@/ui/misc";
import { PageHeader } from "@/ui/page-header";
import { EmptyState, ErrorState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { MiniStat } from "@/components/mini-stat";
import { mcOverviewKey, networkPlayers, tpsTone } from "./shared";

/**
 * McLandingPage is the Minecraft dashboard across every network: summary
 * stats up top, then one live row per network with players, TPS, and heap.
 */
export function McLandingPage() {
  const { t } = useTranslation();
  const integrations = useIntegrations();

  const rows = (integrations.data ?? []).filter(
    (row): row is Integration => row.type === "minecraft" && row.enabled,
  );

  const overviews = useQueries({
    queries: rows.map((row) => ({
      queryKey: mcOverviewKey(row.id),
      queryFn: async () =>
        unwrap(await api.GET("/mc/{id}/overview", { params: { path: { id: row.id } } })),
      refetchInterval: 15_000,
    })),
  });

  if (integrations.isLoading) return <PageLoader />;
  if (integrations.isError) {
    return (
      <Card>
        <ErrorState error={integrations.error} onRetry={() => void integrations.refetch()} />
      </Card>
    );
  }

  const byId = new Map<string, McOverview>();
  rows.forEach((row, i) => {
    const data = overviews[i]?.data;
    if (data) byId.set(row.id, data);
  });

  const allServers = rows.flatMap((row) => byId.get(row.id)?.servers ?? []);
  const connected = allServers.filter((s) => s.connected).length;
  const totals = rows.map((row) => networkPlayers(byId.get(row.id)?.servers ?? []));
  const players = totals.reduce((sum, t) => sum + t.online, 0);
  const maxPlayers = totals.reduce((sum, t) => sum + t.max, 0);

  return (
    <div>
      <PageHeader title={t("mc.landing.title")} context={t("mc.landing.subtitle")} />

      <div className="space-y-4">
        <div className="grid grid-cols-2 gap-3">
          <MiniStat icon={Pickaxe} label={t("mc.landing.serversConnected")} value={`${connected}/${allServers.length}`} />
          <MiniStat
            icon={Users}
            label={t("mc.landing.playersOnline")}
            value={maxPlayers > 0 ? `${players}/${maxPlayers}` : String(players)}
          />
        </div>

        <Card>
          {rows.length === 0 ? (
            <EmptyState title={t("mc.landing.emptyTitle")} />
          ) : (
            <Table>
              <THead>
                <TR>
                  <TH>{t("mc.columns.network")}</TH>
                  <TH>{t("mc.columns.status")}</TH>
                  <TH className="text-right">{t("mc.columns.servers")}</TH>
                  <TH className="text-right">{t("mc.stats.players")}</TH>
                  <TH className="text-right">{t("mc.stats.tps")}</TH>
                  <TH className="text-right">{t("mc.stats.heap")}</TH>
                </TR>
              </THead>
              <TBody>
                {rows.map((row) => (
                  <NetworkRow key={row.id} row={row} overview={byId.get(row.id)} />
                ))}
              </TBody>
            </Table>
          )}
        </Card>
      </div>
    </div>
  );
}

function NetworkRow({ row, overview }: { row: Integration; overview: McOverview | undefined }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const servers = overview?.servers ?? [];
  const online = servers.filter((s) => s.connected);
  const { online: playersOnline, max: playersMax } = networkPlayers(servers);
  const worstTps = online.reduce<number | null>((worst, s) => {
    if (typeof s.status?.tps !== "number") return worst;
    return worst === null ? s.status.tps : Math.min(worst, s.status.tps);
  }, null);
  const heapUsed = online.reduce((sum, s) => sum + (s.status?.heapUsedMb ?? 0), 0);

  return (
    <TR interactive onClick={() => void navigate({ to: "/mc/$instanceId", params: { instanceId: row.id } })}>
      <TD>
        <Link
          to="/mc/$instanceId"
          params={{ instanceId: row.id }}
          onClick={(e) => e.stopPropagation()}
          className="text-fg hover:text-accent font-medium transition-colors"
        >
          {row.name}
        </Link>
      </TD>
      <TD>
        <StatusText tone={statusTone[row.status]}>{t(`integrations.status.${row.status}`)}</StatusText>
      </TD>
      <TD className="text-fg-muted text-right">
        {servers.length > 0 ? servers.length : t("mc.landing.notPairedMeta")}
      </TD>
      <TD className="text-right">{online.length > 0 ? `${playersOnline}/${playersMax}` : "—"}</TD>
      <TD className={cn("text-right", worstTps !== null && capacityTextClass[tpsTone(worstTps)])}>
        {worstTps !== null ? worstTps.toFixed(1) : "—"}
      </TD>
      <TD className="text-right whitespace-nowrap">{heapUsed > 0 ? `${(heapUsed / 1024).toFixed(1)} GB` : "—"}</TD>
    </TR>
  );
}
