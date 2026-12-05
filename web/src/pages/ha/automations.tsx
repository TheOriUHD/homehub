import { useMemo, useState } from "react";
import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Play, Zap } from "lucide-react";
import type { HaEntity } from "@/lib/api";
import { formatRelative } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Card, CardHeader } from "@/ui/card";
import { Switch } from "@/ui/switch";
import { EmptyState, ErrorState } from "@/ui/states";
import { SkeletonRows } from "@/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { EntityDetailDialog } from "./entity-detail";
import { isUnknownState, useHaEntities, useHaService } from "./shared";

export function HaAutomationsPage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/ha/$instanceId/automations" });
  const entities = useHaEntities(instanceId);
  const [detailId, setDetailId] = useState<string | null>(null);

  const byDomain = useMemo(() => {
    const list = entities.data?.entities ?? [];
    const pick = (domain: string) =>
      list.filter((e) => e.domain === domain).sort((a, b) => a.name.localeCompare(b.name));
    return { automations: pick("automation"), scenes: pick("scene"), scripts: pick("script") };
  }, [entities.data]);

  if (entities.isLoading) return <SkeletonRows rows={6} />;
  if (entities.isError) {
    return (
      <Card>
        <ErrorState error={entities.error} onRetry={() => void entities.refetch()} />
      </Card>
    );
  }

  const { automations, scenes, scripts } = byDomain;
  const detail = detailId
    ? (entities.data?.entities ?? []).find((e) => e.entityId === detailId)
    : undefined;

  if (automations.length === 0 && scenes.length === 0 && scripts.length === 0) {
    return (
      <Card>
        <EmptyState title={t("ha.automations.empty.title")} />
      </Card>
    );
  }

  return (
    <div className="space-y-4">
      {automations.length > 0 && (
        <Card>
          <CardHeader title={t("ha.automations.title")} />
          <Table>
            <THead>
              <TR>
                <TH className="w-12">{t("ha.automations.enabled")}</TH>
                <TH>{t("ha.automations.name")}</TH>
                <TH className="hidden sm:table-cell">{t("ha.automations.lastRun")}</TH>
                <TH />
              </TR>
            </THead>
            <TBody>
              {automations.map((entity) => (
                <AutomationRow
                  key={entity.entityId}
                  instanceId={instanceId}
                  entity={entity}
                  onOpenDetail={setDetailId}
                />
              ))}
            </TBody>
          </Table>
        </Card>
      )}

      {scenes.length > 0 && (
        <SimpleActionTable
          title={t("ha.automations.scenes")}
          instanceId={instanceId}
          entities={scenes}
          actionLabel={t("ha.scene.activate")}
          onOpenDetail={setDetailId}
        />
      )}

      {scripts.length > 0 && (
        <SimpleActionTable
          title={t("ha.automations.scripts")}
          instanceId={instanceId}
          entities={scripts}
          actionLabel={t("ha.script.run")}
          showRunning
          onOpenDetail={setDetailId}
        />
      )}

      {detail && (
        <EntityDetailDialog instanceId={instanceId} entity={detail} onClose={() => setDetailId(null)} />
      )}
    </div>
  );
}

function lastTriggered(entity: HaEntity): string | null {
  const v = entity.attributes.last_triggered;
  return typeof v === "string" && v ? v : null;
}

/** The entity's name as the way into its detail dialog. */
function NameButton({ entity, onOpen }: { entity: HaEntity; onOpen: (entityId: string) => void }) {
  return (
    <button
      type="button"
      onClick={() => onOpen(entity.entityId)}
      className="text-fg hover:text-accent block max-w-full cursor-pointer truncate text-left transition-colors"
    >
      {entity.name}
    </button>
  );
}

function AutomationRow({
  instanceId,
  entity,
  onOpenDetail,
}: {
  instanceId: string;
  entity: HaEntity;
  onOpenDetail: (entityId: string) => void;
}) {
  const { t } = useTranslation();
  const svc = useHaService(instanceId);
  const triggered = lastTriggered(entity);
  const when = triggered
    ? t("ha.automations.lastTriggered", { time: formatRelative(triggered) })
    : t("ha.automations.neverTriggered");

  return (
    <TR>
      <TD>
        <Switch
          checked={entity.state === "on"}
          disabled={svc.isPending || isUnknownState(entity.state)}
          aria-label={entity.name}
          onCheckedChange={(on) =>
            svc.mutate({ entityId: entity.entityId, service: on ? "turn_on" : "turn_off" })
          }
        />
      </TD>
      <TD className="max-w-0 w-full">
        <NameButton entity={entity} onOpen={onOpenDetail} />
        <p className="text-fg-muted truncate text-xs sm:hidden">{when}</p>
      </TD>
      <TD className="text-fg-muted hidden text-xs whitespace-nowrap sm:table-cell">{when}</TD>
      <TD className="text-right whitespace-nowrap">
        <Button
          size="sm"
          disabled={svc.isPending}
          loading={svc.isPending && svc.variables?.service === "trigger"}
          onClick={() => svc.mutate({ entityId: entity.entityId, service: "trigger" })}
        >
          <Zap /> {t("ha.automations.triggerNow")}
        </Button>
      </TD>
    </TR>
  );
}

/** A scene or script table: name, last activity, and one action per row. */
function SimpleActionTable({
  title,
  instanceId,
  entities,
  actionLabel,
  showRunning,
  onOpenDetail,
}: {
  title: string;
  instanceId: string;
  entities: HaEntity[];
  actionLabel: string;
  showRunning?: boolean;
  onOpenDetail: (entityId: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <Card>
      <CardHeader title={title} />
      <Table>
        <THead>
          <TR>
            <TH>{t("ha.automations.name")}</TH>
            <TH className="hidden sm:table-cell">{t("ha.automations.lastRun")}</TH>
            <TH />
          </TR>
        </THead>
        <TBody>
          {entities.map((entity) => (
            <SimpleActionRow
              key={entity.entityId}
              instanceId={instanceId}
              entity={entity}
              actionLabel={actionLabel}
              showRunning={showRunning}
              onOpenDetail={onOpenDetail}
            />
          ))}
        </TBody>
      </Table>
    </Card>
  );
}

function SimpleActionRow({
  instanceId,
  entity,
  actionLabel,
  showRunning,
  onOpenDetail,
}: {
  instanceId: string;
  entity: HaEntity;
  actionLabel: string;
  showRunning?: boolean;
  onOpenDetail: (entityId: string) => void;
}) {
  const { t } = useTranslation();
  const svc = useHaService(instanceId);
  const triggered = lastTriggered(entity);
  // A scene's state is the timestamp it last activated.
  const activated =
    entity.domain === "scene" && !Number.isNaN(Date.parse(entity.state)) ? entity.state : null;
  const when = triggered
    ? t("ha.automations.lastTriggered", { time: formatRelative(triggered) })
    : activated
      ? t("ha.automations.lastActivated", { time: formatRelative(activated) })
      : null;
  const subtitle = when ? (
    <span className="text-fg-muted text-xs">{when}</span>
  ) : (
    <span className="text-fg-subtle font-mono text-xs">{entity.entityId}</span>
  );

  return (
    <TR>
      <TD className="max-w-0 w-full">
        <div className="flex min-w-0 items-center gap-2">
          <NameButton entity={entity} onOpen={onOpenDetail} />
          {showRunning && entity.state === "on" && (
            <StatusText tone="info" className="text-xs">
              {t("ha.automations.running")}
            </StatusText>
          )}
        </div>
        <p className="truncate sm:hidden">{subtitle}</p>
      </TD>
      <TD className="hidden whitespace-nowrap sm:table-cell">{subtitle}</TD>
      <TD className="text-right whitespace-nowrap">
        <Button
          size="sm"
          disabled={svc.isPending}
          loading={svc.isPending}
          onClick={() => svc.mutate({ entityId: entity.entityId, service: "turn_on" })}
        >
          <Play /> {actionLabel}
        </Button>
      </TD>
    </TR>
  );
}
