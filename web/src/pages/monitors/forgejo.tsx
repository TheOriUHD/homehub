import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { GitBranch, GitFork, Tag, TriangleAlert } from "lucide-react";
import { MiniStat } from "@/components/mini-stat";
import { formatBytes, formatDateTime, formatRelative } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { EmptyState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useForgejoOverview } from "./queries";
import { Figures, MonitorPage, Panel } from "./shared";

export function ForgejoModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/forgejo/$instanceId" });
  const query = useForgejoOverview(instanceId);

  return (
    <MonitorPage type="forgejo" instanceId={instanceId} query={query}>
      {(o, instance) => {
        const base = instance.webUrl?.replace(/\/$/, "");
        const stale = o.repositories.filter((r) => r.mirrorStale).length;
        return (
          <>
            <Figures>
              <MiniStat icon={GitBranch} label={t("monitors.forgejo.repositories")} value={o.repositories.length} />
              <MiniStat icon={GitFork} label={t("monitors.forgejo.mirrors")} value={o.mirrors} />
              <MiniStat icon={TriangleAlert} label={t("monitors.forgejo.stale")} value={stale} tone={stale > 0 ? "warning" : undefined} />
              <MiniStat icon={Tag} label={t("monitors.common.version")} value={o.version} />
            </Figures>
            <Panel title={t("monitors.forgejo.repositories")} count={o.repositories.length}>
              {o.repositories.length === 0 ? (
                <EmptyState title={t("monitors.forgejo.noRepositories")} />
              ) : (
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("monitors.forgejo.repository")}</TH>
                      <TH>{t("monitors.forgejo.kind")}</TH>
                      <TH>{t("monitors.forgejo.branch")}</TH>
                      <TH>{t("monitors.common.size")}</TH>
                      <TH>{t("monitors.forgejo.updated")}</TH>
                      <TH>{t("monitors.forgejo.lastMirror")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {o.repositories.map((r) => (
                      <TR key={r.path}>
                        <TD className="font-medium whitespace-nowrap">
                          <span className="text-fg-muted font-normal">{`${r.owner}/`}</span>
                          {base ? (
                            <a href={`${base}/${r.path}`} target="_blank" rel="noopener noreferrer" className="text-fg hover:underline">
                              {r.name}
                            </a>
                          ) : (
                            <span className="text-fg">{r.name}</span>
                          )}
                        </TD>
                        <TD className="text-fg-muted">{r.mirror ? t("monitors.forgejo.mirror") : t("monitors.forgejo.source")}</TD>
                        <TD className="text-fg-muted font-mono text-xs">{r.defaultBranch || "—"}</TD>
                        <TD className="text-fg-muted">{formatBytes(r.sizeBytes)}</TD>
                        <TD className="text-fg-muted whitespace-nowrap" title={formatDateTime(r.updatedAt)}>
                          {formatRelative(r.updatedAt)}
                        </TD>
                        <TD className="whitespace-nowrap" title={formatDateTime(r.mirroredAt)}>
                          {!r.mirror ? (
                            <span className="text-fg-subtle">—</span>
                          ) : (
                            <StatusText tone={r.mirrorStale ? "warning" : "success"}>{formatRelative(r.mirroredAt)}</StatusText>
                          )}
                        </TD>
                      </TR>
                    ))}
                  </TBody>
                </Table>
              )}
            </Panel>
          </>
        );
      }}
    </MonitorPage>
  );
}
