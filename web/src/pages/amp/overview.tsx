import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Gamepad2, Users } from "lucide-react";
import type { AmpServerInstance, AmpTarget } from "@/lib/api";
import { capacityBarClass } from "@/lib/capacity";
import { cn } from "@/lib/utils";
import { MiniStat } from "@/components/mini-stat";
import { StatusText } from "@/ui/badge";
import { Card, CardHeader } from "@/ui/card";
import { PageLoader } from "@/ui/misc";
import { EmptyState, ErrorState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { ampStateTone, useAmpLive, useAmpOverview } from "./shared";

/**
 * AmpOverviewPage is the panel dashboard: running and player counts, one row
 * per ADS target, then the game-server instances with live state, players,
 * and CPU/memory use.
 */
export function AmpOverviewPage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/amp/$instanceId/" });

  const overview = useAmpOverview(instanceId);
  useAmpLive(instanceId);

  if (overview.isLoading) return <PageLoader />;
  if (overview.isError) {
    return (
      <Card>
        <ErrorState error={overview.error} onRetry={() => void overview.refetch()} />
      </Card>
    );
  }

  const targets = overview.data!.targets;
  const allInstances = targets.flatMap((target) => target.instances);
  // The controller's own ADS "instance" is infrastructure, not a game server.
  const servers = allInstances.filter((inst) => inst.module !== "ADS");
  const running = servers.filter((inst) => inst.state === "running").length;
  const players = servers.reduce((sum, inst) => sum + (inst.players ?? 0), 0);

  return (
    <div className="space-y-4">
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <MiniStat
          icon={Gamepad2}
          label={t("amp.overview.serversRunning")}
          value={running}
          sub={`/ ${servers.length}`}
        />
        <MiniStat icon={Users} label={t("amp.overview.playersOnline")} value={players} />
      </div>

      <Card className="overflow-hidden">
        <CardHeader title={t("amp.overview.servers")} />
        {servers.length === 0 ? (
          <EmptyState title={t("amp.overview.emptyTitle")} body={t("amp.overview.emptyBody")} />
        ) : (
          <Table>
            <THead>
              <TR>
                <TH>{t("amp.overview.columns.name")}</TH>
                <TH>{t("amp.overview.columns.module")}</TH>
                <TH>{t("amp.overview.columns.state")}</TH>
                <TH className="text-right">{t("amp.overview.players")}</TH>
                <TH className="text-right">CPU</TH>
                <TH className="text-right">{t("amp.overview.memory")}</TH>
              </TR>
            </THead>
            <TBody>
              {servers.map((inst) => (
                <InstanceRow key={inst.id} panelId={instanceId} inst={inst} />
              ))}
            </TBody>
          </Table>
        )}
      </Card>

      {targets.length > 0 && (
        <Card className="overflow-hidden">
          <CardHeader title={t("amp.overview.hosts")} />
          <Table>
            <THead>
              <TR>
                <TH>{t("amp.overview.columns.name")}</TH>
                <TH>{t("amp.overview.columns.state")}</TH>
                <TH>CPU</TH>
                <TH>{t("amp.overview.columns.platform")}</TH>
                <TH className="text-right">{t("amp.overview.memory")}</TH>
              </TR>
            </THead>
            <TBody>
              {targets.map((target) => (
                <TargetRow key={target.instanceId} target={target} />
              ))}
            </TBody>
          </Table>
        </Card>
      )}
    </div>
  );
}

function TargetRow({ target }: { target: AmpTarget }) {
  const { t } = useTranslation();
  return (
    <TR>
      <TD className="text-fg font-medium whitespace-nowrap">{target.friendlyName}</TD>
      <TD>
        <StatusText tone={target.online ? "success" : "danger"}>
          {t(target.online ? "amp.overview.targetOnline" : "amp.overview.targetOffline")}
        </StatusText>
      </TD>
      <TD className="text-fg-muted">
        {target.cpuModel ? (
          <>
            {target.cpuModel}
            {target.cores ? ` · ${t("amp.overview.cores", { count: target.cores })}` : null}
          </>
        ) : (
          "—"
        )}
      </TD>
      <TD className="text-fg-muted">{target.platform || "—"}</TD>
      <TD className="text-fg-muted text-right whitespace-nowrap">
        {target.ramMb ? t("amp.overview.ram", { gb: (target.ramMb / 1024).toFixed(0) }) : "—"}
      </TD>
    </TR>
  );
}

function InstanceRow({ panelId, inst }: { panelId: string; inst: AmpServerInstance }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const cpu = inst.cpuPercent ?? null;
  const memPct = inst.memUsedMb != null && inst.memMaxMb ? (inst.memUsedMb / inst.memMaxMb) * 100 : null;

  return (
    <TR
      interactive
      onClick={() =>
        void navigate({ to: "/amp/$instanceId/i/$serverId", params: { instanceId: panelId, serverId: inst.id } })
      }
    >
      <TD className="font-medium whitespace-nowrap">
        <Link
          to="/amp/$instanceId/i/$serverId"
          params={{ instanceId: panelId, serverId: inst.id }}
          className="text-fg hover:text-accent transition-colors"
          onClick={(e) => e.stopPropagation()}
        >
          {inst.friendlyName}
        </Link>
      </TD>
      <TD className="text-fg-muted">
        {inst.moduleName}
        {inst.description ? ` · ${inst.description}` : ""}
      </TD>
      <TD>
        <StatusText tone={ampStateTone(inst.state)}>{t(`amp.state.${inst.state}`, { defaultValue: inst.state })}</StatusText>
      </TD>
      <TD className="text-fg-muted text-right">
        {inst.players != null ? `${inst.players}/${inst.maxPlayers ?? "?"}` : "—"}
      </TD>
      <UsageCell pct={cpu} value={cpu != null ? `${cpu.toFixed(0)}%` : "—"} />
      <UsageCell
        pct={memPct}
        value={
          inst.memUsedMb != null && inst.memMaxMb
            ? `${(inst.memUsedMb / 1024).toFixed(1)}/${(inst.memMaxMb / 1024).toFixed(0)} GB`
            : "—"
        }
      />
    </TR>
  );
}

function UsageCell({ pct, value }: { pct: number | null; value: string }) {
  return (
    <TD className="text-fg-muted text-right whitespace-nowrap">
      <span className="inline-flex items-center justify-end gap-2">
        {pct != null && (
          <span className="bg-bg-subtle block h-1 w-12 overflow-hidden rounded-sm">
            <span
              className={cn("block h-full rounded-sm", capacityBarClass(pct))}
              style={{ width: `${Math.min(100, Math.max(2, pct))}%` }}
            />
          </span>
        )}
        {value}
      </span>
    </TD>
  );
}
