import { useState } from "react";
import { useTranslation } from "react-i18next";
import { ArchiveRestore, Check } from "lucide-react";
import { useAuth } from "@/lib/auth";
import type { PatchpilotHostRun } from "@/lib/api";
import { formatDateTime } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm";
import { useToast } from "@/ui/toast";
import { ppResource, useHostRunDecision } from "./shared";

type Tone = "success" | "warning" | "danger" | "neutral" | "info";

const snapshotTone: Record<string, Tone> = { creating: "info", created: "neutral", failed: "danger" };
const healthTone: Record<string, Tone> = { passed: "success", failed: "danger" };
const rollbackTone: Record<string, Tone> = { running: "info", done: "success", failed: "danger" };

/**
 * HostRunSafety is a host run's safety record: what happened to its snapshot,
 * health check and rollback, and, on a failure with a snapshot behind it, the
 * two ways out. Rollback loses data, so it is never taken for the owner; a host
 * with no snapshot has nothing to choose between and shows neither button.
 */
export function HostRunSafety({ instanceId, hostRun }: { instanceId: string; hostRun: PatchpilotHostRun }) {
  const { t } = useTranslation();
  const { can } = useAuth();
  const toast = useToast();
  const decide = useHostRunDecision(instanceId);
  const [confirm, setConfirm] = useState(false);

  const { snapshotState, healthState, rollbackState } = hostRun;
  if (!snapshotState && !healthState && !rollbackState) return null;

  const hostId = hostRun.hostId;
  const canDecide =
    hostRun.decidable && hostId != null && can(`${ppResource(instanceId)}/host/${hostId}`, "configure");
  const kept = hostRun.resolvedAt != null && rollbackState !== "done";
  const time = formatDateTime(hostRun.snapshotAt);

  const act = (action: "rollback" | "keep") => {
    if (!hostId) return;
    decide.mutate(
      { runId: hostRun.runId, hostId, action },
      {
        onSuccess: () => {
          setConfirm(false);
          toast("success", t(action === "rollback" ? "patchpilot.safety.rollbackStarted" : "patchpilot.safety.kept"));
        },
        onError: (e) => {
          setConfirm(false);
          toast("error", (e as { message?: string })?.message || t("common.unknownError"));
        },
      },
    );
  };

  return (
    <div className="space-y-1.5">
      <div className="flex flex-wrap items-center gap-1.5">
        {snapshotState && (
          <Badge tone={snapshotTone[snapshotState] ?? "neutral"}>
            {snapshotState === "created"
              ? t("patchpilot.safety.snapshot.created", { time })
              : t(`patchpilot.safety.snapshot.${snapshotState}`, { defaultValue: snapshotState })}
          </Badge>
        )}
        {healthState && (
          <Badge tone={healthTone[healthState] ?? "neutral"}>
            {t(`patchpilot.safety.health.${healthState}`, { defaultValue: healthState })}
          </Badge>
        )}
        {rollbackState && (
          <Badge tone={rollbackTone[rollbackState] ?? "neutral"}>
            {t(`patchpilot.safety.rollback.${rollbackState}`, { defaultValue: rollbackState })}
          </Badge>
        )}
        {kept && <Badge tone="neutral">{t("patchpilot.safety.keptBadge")}</Badge>}
      </div>
      {healthState === "failed" && hostRun.healthDetail && (
        <p className="text-fg-subtle max-w-xl text-xs">{hostRun.healthDetail}</p>
      )}
      {hostRun.rollbackDetail && <p className="text-fg-subtle max-w-xl text-xs">{hostRun.rollbackDetail}</p>}
      {canDecide && (
        <div className="flex flex-wrap items-center gap-2 pt-0.5">
          <Button variant="danger-ghost" size="sm" onClick={() => setConfirm(true)}>
            <ArchiveRestore className="size-4" />
            {t("patchpilot.safety.rollBack")}
          </Button>
          <Button variant="ghost" size="sm" loading={decide.isPending} onClick={() => act("keep")}>
            <Check className="size-4" />
            {t("patchpilot.safety.keep")}
          </Button>
        </div>
      )}
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={t("patchpilot.safety.confirmTitle", { host: hostRun.hostName })}
        body={t("patchpilot.safety.confirmBody", { host: hostRun.hostName, time })}
        confirmLabel={t("patchpilot.safety.rollBack")}
        loading={decide.isPending}
        onConfirm={() => act("rollback")}
      />
    </div>
  );
}
