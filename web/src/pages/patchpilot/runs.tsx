import { useEffect, useState } from "react";
import { useParams } from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { ChevronRight, History, Terminal } from "lucide-react";
import type { PatchpilotHostRun, PatchpilotRun } from "@/lib/api";
import { live } from "@/lib/ws";
import { cn, formatRelative } from "@/lib/utils";
import { Badge, StatusDot, StatusText } from "@/ui/badge";
import { Card } from "@/ui/card";
import { Dialog, DialogContent } from "@/ui/dialog";
import { PageLoader } from "@/ui/misc";
import { EmptyState, ErrorState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { HostRunSafety } from "./host-run-safety";
import { ppTopic, runStatusTone, usePatchpilotRunDetail, usePatchpilotRuns } from "./shared";

/**
 * PatchpilotRunsPage is the run history of a fleet: every fleet-level run
 * newest-first, each opening a detail drawer that breaks the run down per
 * host with a collapsible log — streaming live while the run is in flight.
 */
export function PatchpilotRunsPage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/patchpilot/$instanceId" });
  const runs = usePatchpilotRuns(instanceId);
  const [openRun, setOpenRun] = useState<PatchpilotRun | null>(null);

  if (runs.isLoading) return <PageLoader />;
  if (runs.isError) {
    return (
      <Card>
        <ErrorState error={runs.error} onRetry={() => void runs.refetch()} />
      </Card>
    );
  }

  const rows = runs.data ?? [];

  return (
    <div className="space-y-4">
      {rows.length === 0 ? (
        <Card>
          <EmptyState
            icon={History}
            title={t("patchpilot.runs.empty.title")}
          />
        </Card>
      ) : (
        <Card>
          <Table>
            <THead>
              <TR>
                <TH>{t("patchpilot.runs.col.started")}</TH>
                <TH>{t("patchpilot.runs.col.trigger")}</TH>
                <TH>{t("patchpilot.runs.col.status")}</TH>
                <TH>{t("patchpilot.runs.col.summary")}</TH>
              </TR>
            </THead>
            <TBody>
              {rows.map((run) => (
                <RunRow key={run.id} run={run} onOpen={() => setOpenRun(run)} />
              ))}
            </TBody>
          </Table>
        </Card>
      )}

      <Dialog open={!!openRun} onOpenChange={(o) => !o && setOpenRun(null)}>
        {openRun && <RunDetailDialog key={openRun.id} instanceId={instanceId} listRun={openRun} />}
      </Dialog>
    </div>
  );
}

/** One row of the run history table. */
function RunRow({ run, onOpen }: { run: PatchpilotRun; onOpen: () => void }) {
  const { t } = useTranslation();
  const tone = runStatusTone(run.status);
  const statusLabel = t(`patchpilot.status.${run.status}`, { defaultValue: run.status });

  return (
    <TR interactive onClick={onOpen}>
      <TD className="text-fg whitespace-nowrap">{formatRelative(run.startedAt)}</TD>
      <TD className="text-fg-muted whitespace-nowrap">
        {t(`patchpilot.runs.trigger.${run.trigger}`, { defaultValue: run.trigger })}
      </TD>
      <TD>
        <StatusText tone={tone}>{statusLabel}</StatusText>
      </TD>
      <TD className="text-fg-muted">{run.summary}</TD>
    </TR>
  );
}

/**
 * RunDetailDialog fetches the full breakdown for one run and streams its logs
 * live while it is running. `running` drives both the 3s poll and the WS
 * subscription; the poll is the source of truth and live lines fill the gap
 * between polls, cleared whenever a fresh poll lands so nothing double-counts.
 */
function RunDetailDialog({ instanceId, listRun }: { instanceId: string; listRun: PatchpilotRun }) {
  const { t } = useTranslation();
  const qc = useQueryClient();

  const [running, setRunning] = useState(listRun.status === "running");
  const detail = usePatchpilotRunDetail(instanceId, listRun.id, running);

  const run = detail.data?.run ?? listRun;
  const hostRuns = detail.data?.hostRuns ?? [];

  // Follow the run's real status from the detail poll — start/stop live mode.
  useEffect(() => {
    const status = detail.data?.run.status;
    if (status) setRunning(status === "running");
  }, [detail.data?.run.status]);

  // Live-appended lines per hostRun, cleared whenever a fresh poll arrives (the
  // polled log already contains everything captured up to that point).
  const [liveLines, setLiveLines] = useState<Record<string, string[]>>({});
  useEffect(() => {
    setLiveLines({});
  }, [detail.data]);

  useEffect(() => {
    if (!running) return;
    return live.subscribe(ppTopic(instanceId), (payload) => {
      const frame = payload as { event?: string; data?: unknown } | undefined;
      if (frame?.event === "log.line") {
        const d = frame.data as { runId?: string; hostRunId?: string; line?: string } | undefined;
        if (!d || d.runId !== listRun.id || !d.hostRunId) return;
        const hostRunId = d.hostRunId;
        const line = d.line ?? "";
        setLiveLines((prev) => ({ ...prev, [hostRunId]: [...(prev[hostRunId] ?? []), line] }));
      } else if (frame?.event === "run.event") {
        // Nudge the detail query; a terminal runStatus settles on the next poll.
        void qc.invalidateQueries({ queryKey: ["patchpilot", instanceId, "run", listRun.id] });
      }
    });
  }, [running, instanceId, listRun.id, qc]);

  const tone = runStatusTone(run.status);
  const statusLabel = t(`patchpilot.status.${run.status}`, { defaultValue: run.status });

  return (
    <DialogContent title={t("patchpilot.runs.title")} wide>
      {/* Run header */}
      <div className="space-y-3">
        <div className="flex flex-wrap items-center gap-2">
          <StatusDot tone={tone} />
          <span className="text-fg text-base font-semibold">{statusLabel}</span>
          <span className="text-fg-muted text-xs">
            {t(`patchpilot.runs.trigger.${run.trigger}`, { defaultValue: run.trigger })}
          </span>
        </div>
        <p className="text-fg-muted text-sm">{run.summary}</p>
        <p className="text-fg-muted flex flex-wrap gap-x-4 gap-y-1 text-xs">
          <span>
            {t("patchpilot.runs.startedAt")}: {formatRelative(run.startedAt)}
          </span>
          {run.finishedAt && (
            <span>
              {t("patchpilot.runs.finishedAt")}: {formatRelative(run.finishedAt)}
            </span>
          )}
        </p>
      </div>

      {/* Per-host breakdown */}
      <div className="mt-4 space-y-2">
        <h3 className="text-fg text-sm font-semibold">{t("patchpilot.runs.hostRuns")}</h3>
        {detail.isLoading && hostRuns.length === 0 ? (
          <PageLoader />
        ) : detail.isError ? (
          <Card>
            <ErrorState error={detail.error} onRetry={() => void detail.refetch()} />
          </Card>
        ) : (
          hostRuns.map((hostRun, i) => (
            <HostRunCard
              key={hostRun.id ?? i}
              instanceId={instanceId}
              hostRun={hostRun}
              liveLines={liveLines[hostRun.id] ?? []}
            />
          ))
        )}
      </div>
    </DialogContent>
  );
}

/** One host's slice of the run: status header plus a collapsible log. */
function HostRunCard({
  instanceId,
  hostRun,
  liveLines,
}: {
  instanceId: string;
  hostRun: PatchpilotHostRun;
  liveLines: string[];
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const tone = runStatusTone(hostRun.status);

  const stored = hostRun.log ?? "";
  const extra = liveLines.length ? liveLines.join("\n") : "";
  const log = [stored, extra].filter(Boolean).join(stored && extra ? "\n" : "");

  return (
    <Card className="overflow-hidden">
      <div className="flex flex-wrap items-center gap-2 px-4 py-3">
        <StatusDot tone={tone} />
        <span className="text-fg text-sm font-medium">{hostRun.hostName}</span>
        <span className="text-fg-muted text-xs">
          {t("patchpilot.runs.packages", { count: hostRun.packagesUpgraded })}
        </span>
        {hostRun.rebootRequired && <Badge tone="warning">{t("patchpilot.runs.rebootRequired")}</Badge>}
        {hostRun.errorSummary && (
          <span className="text-fg-muted min-w-0 truncate text-xs">{hostRun.errorSummary}</span>
        )}
      </div>
      {(hostRun.snapshotState || hostRun.healthState || hostRun.rollbackState) && (
        <div className="px-4 pb-3">
          <HostRunSafety instanceId={instanceId} hostRun={hostRun} />
        </div>
      )}

      <div className="border-edge border-t">
        <button
          type="button"
          onClick={() => setOpen((v) => !v)}
          className="text-fg-muted hover:text-fg flex w-full cursor-pointer items-center gap-1 px-4 py-2 text-left text-xs font-medium transition-colors"
        >
          <ChevronRight className={cn("size-4 transition-transform", open && "rotate-90")} />
          <Terminal className="size-4" />
          {t("patchpilot.runs.log")}
        </button>
        {open && (
          <div className="px-4 pb-3">
            {log ? (
              <pre className="bg-bg-subtle max-h-96 overflow-auto rounded-md p-3 font-mono text-xs whitespace-pre-wrap">
                {log}
              </pre>
            ) : (
              <p className="text-fg-subtle text-xs">{t("patchpilot.runs.noLog")}</p>
            )}
          </div>
        )}
      </div>
    </Card>
  );
}
