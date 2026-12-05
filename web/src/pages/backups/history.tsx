import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { FileClock } from "lucide-react";
import { api, unwrap, type BackupRun } from "@/lib/api";
import { formatBytes, formatDateTime, formatRelative } from "@/lib/utils";
import { Card, CardHeader } from "@/ui/card";
import { StatusText } from "@/ui/badge";
import { EmptyState, ErrorState } from "@/ui/states";
import { SkeletonRows } from "@/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { Tooltip } from "@/ui/tooltip";

/** Locale-neutral compact duration between two run timestamps. */
function runDuration(startedAt: string, finishedAt?: string | null): string {
  if (!finishedAt) return "—";
  const seconds = Math.max(0, (new Date(finishedAt).getTime() - new Date(startedAt).getTime()) / 1000);
  if (seconds < 1) return "<1s";
  if (seconds < 60) return `${Math.round(seconds)}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${Math.round(seconds % 60)}s`;
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`;
}

function RunStatus({ run }: { run: BackupRun }) {
  const { t } = useTranslation();
  if (run.status === "running") {
    return (
      <StatusText tone="info">{t("backups.history.status.running")}</StatusText>
    );
  }
  if (run.status === "succeeded") {
    return <StatusText tone="success">{t("backups.history.status.succeeded")}</StatusText>;
  }
  const failed = <StatusText tone="danger">{t("backups.history.status.failed")}</StatusText>;
  // The failure reason rides on a hover tooltip — the row stays scannable.
  return run.error ? (
    <Tooltip label={run.error}>
      <span className="inline-flex cursor-help">{failed}</span>
    </Tooltip>
  ) : (
    failed
  );
}

export function RunsSection() {
  const { t } = useTranslation();

  const runs = useQuery({
    queryKey: ["backups", "runs"],
    queryFn: async () =>
      unwrap(await api.GET("/backups/runs", { params: { query: { limit: 50 } } })),
    // Runs progress server-side; keep the table fresh while it's on screen.
    refetchInterval: 15_000,
  });

  return (
    <Card>
      <CardHeader title={t("backups.history.title")} description={t("backups.history.intro")} />
      {runs.isLoading ? (
        <SkeletonRows rows={4} className="p-4" />
      ) : runs.isError ? (
        <ErrorState error={runs.error} onRetry={() => void runs.refetch()} />
      ) : (runs.data ?? []).length === 0 ? (
        <EmptyState
          icon={FileClock}
          title={t("backups.history.empty.title")}
        />
      ) : (
        <Table>
          <THead>
            <tr>
              <TH>{t("backups.history.columns.kind")}</TH>
              <TH>{t("backups.history.columns.target")}</TH>
              <TH className="hidden lg:table-cell">{t("backups.history.columns.archive")}</TH>
              <TH>{t("backups.history.columns.status")}</TH>
              <TH className="hidden text-right sm:table-cell">{t("backups.history.columns.size")}</TH>
              <TH className="hidden text-right md:table-cell">{t("backups.history.columns.duration")}</TH>
              <TH>{t("backups.history.columns.started")}</TH>
            </tr>
          </THead>
          <TBody>
            {runs.data!.map((run) => (
              <TR key={run.id}>
                <TD className="text-fg whitespace-nowrap">{t(`backups.history.kind.${run.kind}`)}</TD>
                <TD className="text-fg whitespace-nowrap">{run.targetName || "—"}</TD>
                <TD className="hidden lg:table-cell">
                  <span className="text-fg-muted block max-w-72 truncate font-mono text-xs" title={run.filePath ?? undefined}>
                    {run.filePath ? run.filePath.split("/").pop() : "—"}
                  </span>
                </TD>
                <TD>
                  <RunStatus run={run} />
                </TD>
                <TD className="text-fg-muted hidden text-right whitespace-nowrap sm:table-cell">
                  {run.sizeBytes > 0 ? formatBytes(run.sizeBytes) : "—"}
                </TD>
                <TD className="text-fg-muted hidden text-right whitespace-nowrap md:table-cell">
                  {runDuration(run.startedAt, run.finishedAt)}
                </TD>
                <TD className="text-fg-muted whitespace-nowrap" title={formatDateTime(run.startedAt)}>
                  {formatRelative(run.startedAt)}
                </TD>
              </TR>
            ))}
          </TBody>
        </Table>
      )}
    </Card>
  );
}
