import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { api, isApiError, unwrap, type McPlayer } from "@/lib/api";
import { Badge, StatusText } from "@/ui/badge";
import { Card, CardHeader } from "@/ui/card";
import { Dialog, DialogContent } from "@/ui/dialog";
import { CopyButton, PageLoader } from "@/ui/misc";
import { EmptyState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { ItemGrid, MinecraftInventory, SkinFace, type Inventory } from "./inventory";
import { useMcServer } from "./shared";

/**
 * Online players, live via "players-changed" pushes patching the shared
 * overview cache. Each row shows the cheap live fields (position, health,
 * gamemode, ping); clicking one opens the full on-demand detail — inventory,
 * armor, ender chest, effects, and statistics fetched from the companion.
 * Behind a Velocity proxy the downstream backends get their own table.
 */
export function McPlayersPage() {
  const { t } = useTranslation();
  const { instanceId, serverId } = useParams({ from: "/shell/mc/$instanceId/s/$serverId/players" });
  const server = useMcServer(instanceId, serverId);
  const [selected, setSelected] = useState<McPlayer | null>(null);

  if (!server) return <PageLoader />;

  const players = server.players ?? [];
  const downstream = server.status?.downstream ?? [];

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader
          title={
            <>
              {t("mc.players.onlineTitle")}
              {server.connected && server.status && (
                <span className="text-fg-muted ml-2 text-xs font-normal tabular-nums">
                  {t("mc.chips.players", { online: server.status.playersOnline, max: server.status.playersMax })}
                </span>
              )}
            </>
          }
        />
        {players.length === 0 ? (
          <EmptyState title={server.connected ? t("mc.players.empty.title") : t("mc.players.offline.title")} />
        ) : (
          <Table>
            <THead>
              <TR>
                <TH>{t("mc.players.columns.player")}</TH>
                <TH>{t("mc.players.columns.mode")}</TH>
                <TH className="text-right">{t("mc.players.columns.level")}</TH>
                <TH className="text-right">{t("mc.players.columns.health")}</TH>
                <TH className="text-right">{t("mc.players.columns.food")}</TH>
                <TH>{t("mc.players.columns.world")}</TH>
                <TH>{t("mc.players.columns.position")}</TH>
                <TH className="text-right">{t("mc.players.columns.ping")}</TH>
              </TR>
            </THead>
            <TBody>
              {players.map((player) => (
                <PlayerRow
                  key={player.uuid ?? player.name}
                  player={player}
                  onOpen={() => player.uuid && setSelected(player)}
                />
              ))}
            </TBody>
          </Table>
        )}
      </Card>

      {downstream.length > 0 && (
        <Card>
          <CardHeader title={t("mc.players.downstreamTitle")} description={t("mc.players.downstreamBody")} />
          <Table>
            <THead>
              <TR>
                <TH>{t("mc.columns.server")}</TH>
                <TH className="text-right">{t("mc.stats.players")}</TH>
              </TR>
            </THead>
            <TBody>
              {downstream.map((backend) => (
                <TR key={backend.name}>
                  <TD className="text-fg font-medium">{backend.name}</TD>
                  <TD className="text-right">{backend.players}</TD>
                </TR>
              ))}
            </TBody>
          </Table>
        </Card>
      )}

      {selected?.uuid && (
        <PlayerDetailDialog
          instanceId={instanceId}
          serverId={serverId}
          player={players.find((p) => p.uuid === selected.uuid) ?? selected}
          onClose={() => setSelected(null)}
        />
      )}
    </div>
  );
}

/** Health/hunger are meaningless outside survival-like modes: hide them. */
function hasVitalsBars(gameMode?: string | null): boolean {
  return gameMode !== "creative" && gameMode !== "spectator";
}

function pingTone(ms: number): "success" | "warning" | "danger" {
  if (ms < 60) return "success";
  if (ms < 150) return "warning";
  return "danger";
}

/** "maxHealth" becomes "Max health", "swim_speed" becomes "Swim speed". */
function labelFromKey(key: string): string {
  const words = key.replace(/_/g, " ").replace(/([A-Z])/g, " $1").trim().toLowerCase();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

function PlayerRow({ player, onOpen }: { player: McPlayer; onOpen: () => void }) {
  const { t } = useTranslation();
  const survivalLike = hasVitalsBars(player.gameMode);
  const health = survivalLike && typeof player.health === "number" ? player.health : null;
  const maxHealth = typeof player.maxHealth === "number" && player.maxHealth > 0 ? player.maxHealth : 20;
  const food = survivalLike && typeof player.food === "number" ? player.food : null;
  return (
    <TR interactive={!!player.uuid} onClick={onOpen}>
      <TD>
        <span className="flex items-center gap-2">
          <SkinFace uuid={player.uuid} size={24} className="shrink-0 rounded-sm" />
          <button
            type="button"
            onClick={onOpen}
            disabled={!player.uuid}
            className="text-fg enabled:hover:text-accent cursor-pointer font-medium whitespace-nowrap transition-colors disabled:cursor-default"
          >
            {player.name}
          </button>
        </span>
      </TD>
      <TD className="text-fg-muted whitespace-nowrap">
        {player.gameMode ? t(`mc.gameMode.${player.gameMode}`, { defaultValue: labelFromKey(player.gameMode) }) : "—"}
      </TD>
      <TD className="text-right">{typeof player.level === "number" ? player.level : "—"}</TD>
      <TD className="text-right whitespace-nowrap">
        {health !== null ? `${health.toFixed(0)}/${maxHealth.toFixed(0)}` : "—"}
      </TD>
      <TD className="text-right">{food !== null ? `${food}/20` : "—"}</TD>
      <TD className="text-fg-muted font-mono text-xs whitespace-nowrap">
        {player.world ? player.world.replace(/^minecraft:/, "") : "—"}
      </TD>
      <TD className="text-fg-muted font-mono text-xs whitespace-nowrap">
        {typeof player.x === "number"
          ? `${Math.round(player.x)}, ${Math.round(player.y ?? 0)}, ${Math.round(player.z ?? 0)}`
          : "—"}
      </TD>
      <TD className="text-right">
        {typeof player.pingMs === "number" ? (
          <StatusText tone={pingTone(player.pingMs)}>{player.pingMs} ms</StatusText>
        ) : (
          "—"
        )}
      </TD>
    </TR>
  );
}

type PlayerDetail = {
  gameMode?: string;
  position?: { world?: string; x: number; y: number; z: number };
  vitals?: Record<string, number>;
  effects?: Array<{ type: string; amplifier: number; durationTicks: number }>;
  inventory?: Inventory;
  enderChest?: Array<{ slot?: number; type: string; count: number; name?: string; enchants?: Record<string, number> }>;
  statistics?: Record<string, number>;
  op?: boolean;
};

function PlayerDetailDialog({
  instanceId,
  serverId,
  player,
  onClose,
}: {
  instanceId: string;
  serverId: string;
  player: McPlayer;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const detail = useQuery({
    queryKey: ["mc", instanceId, "player", serverId, player.uuid],
    queryFn: async () =>
      unwrap(
        await api.GET("/mc/{id}/servers/{serverId}/players/{playerUuid}", {
          params: { path: { id: instanceId, serverId, playerUuid: player.uuid! } },
        }),
      ),
    refetchInterval: 2_000,
  });
  const d = detail.data as PlayerDetail | undefined;

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        wide
        title={player.name}
        description={player.uuid && <span className="font-mono text-xs break-all">{player.uuid}</span>}
      >
        <div className="space-y-4">
          <div className="flex items-center gap-2">
            <SkinFace uuid={player.uuid} size={32} className="shrink-0 rounded-sm" />
            {d?.op && <Badge tone="neutral">{t("mc.detail.operator")}</Badge>}
            {d?.gameMode && (
              <Badge tone="neutral">{t(`mc.gameMode.${d.gameMode}`, { defaultValue: labelFromKey(d.gameMode) })}</Badge>
            )}
            {player.uuid && <CopyButton value={player.uuid} className="ml-auto" />}
          </div>
          {detail.isLoading && <PageLoader className="py-8" />}
          {detail.isError && (
            <p className="text-danger text-sm">
              {isApiError(detail.error) ? detail.error.message : t("common.unknownError")}
            </p>
          )}
          {d && (
            <>
              {d.position && (
                <Section title={t("mc.detail.position")}>
                  <p className="text-fg text-sm">
                    <span className="font-mono text-xs">{d.position.world}</span>{" "}
                    <span className="font-mono text-xs">
                      {d.position.x.toFixed(1)}, {d.position.y.toFixed(1)}, {d.position.z.toFixed(1)}
                    </span>
                  </p>
                </Section>
              )}
              {d.vitals &&
                (() => {
                  const hidden = hasVitalsBars(d.gameMode)
                    ? []
                    : ["health", "maxHealth", "food", "saturation", "remainingAir", "maximumAir"];
                  const entries = Object.entries(d.vitals).filter(([k]) => !hidden.includes(k));
                  return entries.length > 0 ? (
                    <Section title={t("mc.detail.vitals")}>
                      <StatGrid entries={entries} />
                    </Section>
                  ) : null;
                })()}
              {(d.effects?.length ?? 0) > 0 && (
                <Section title={t("mc.detail.effects")}>
                  <div className="flex flex-wrap gap-1">
                    {d.effects!.map((e, i) => (
                      <Badge key={i} tone="neutral">
                        {labelFromKey(e.type.toLowerCase())} {e.amplifier + 1}
                      </Badge>
                    ))}
                  </div>
                </Section>
              )}
              {d.inventory && (
                <Section title={t("mc.detail.inventory")}>
                  <MinecraftInventory
                    inventory={{ ...d.inventory, heldSlot: player.heldSlot ?? d.inventory.heldSlot }}
                    uuid={player.uuid ?? undefined}
                  />
                </Section>
              )}
              {(d.enderChest?.length ?? 0) > 0 && (
                <Section title={t("mc.detail.enderChest")}>
                  <ItemGrid items={d.enderChest!} />
                </Section>
              )}
              {d.statistics && (
                <Section title={t("mc.detail.statistics")}>
                  <StatGrid entries={Object.entries(d.statistics)} />
                </Section>
              )}
            </>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

function StatGrid({ entries }: { entries: Array<[string, number]> }) {
  return (
    <dl className="grid grid-cols-1 gap-x-4 gap-y-1 text-sm tabular-nums sm:grid-cols-3">
      {entries.map(([k, v]) => (
        <div key={k} className="flex justify-between gap-2">
          <dt className="text-fg-muted">{labelFromKey(k)}</dt>
          <dd className="text-fg font-medium">{Number.isInteger(v) ? v.toLocaleString() : v.toFixed(1)}</dd>
        </div>
      ))}
    </dl>
  );
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div>
      <p className="text-fg mb-2 text-sm font-semibold">{title}</p>
      {children}
    </div>
  );
}
