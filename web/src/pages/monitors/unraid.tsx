import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { HardDrive, Layers, ShieldCheck, Thermometer } from "lucide-react";
import { MiniStat } from "@/components/mini-stat";
import { formatBytes, formatDateTime, formatDuration, formatRelative } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { EmptyState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useUnraidOverview } from "./queries";
import { Figures, MonitorPage, Panel, Usage, percent } from "./shared";

const BAD_DISK = new Set(["DISK_DSBL", "DISK_NP_DSBL", "DISK_DSBL_NEW", "DISK_NP_MISSING", "DISK_INVALID", "DISK_WRONG"]);

export function UnraidModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/unraid/$instanceId" });
  const query = useUnraidOverview(instanceId);

  return (
    <MonitorPage type="unraid" instanceId={instanceId} query={query}>
      {(o) => {
        const temps = o.disks.flatMap((d) => (d.temperatureC == null ? [] : [d.temperatureC]));
        const stateLabel = t(`monitors.unraid.states.${o.state}`, { defaultValue: o.state });
        const parityLabel = t(`monitors.unraid.parityStatus.${o.parity.status}`, { defaultValue: o.parity.status });
        return (
          <>
            <Figures>
              <MiniStat icon={Layers} label={t("monitors.unraid.array")} value={stateLabel} tone={o.state === "STARTED" ? undefined : "danger"} />
              <MiniStat icon={HardDrive} label={t("monitors.common.used")} value={o.totalBytes > 0 ? percent(o.usedBytes / o.totalBytes) : "—"} sub={o.totalBytes > 0 ? formatBytes(o.totalBytes) : undefined} />
              <MiniStat icon={Thermometer} label={t("monitors.unraid.hottest")} value={temps.length > 0 ? `${Math.max(...temps)} °C` : "—"} />
              <MiniStat
                icon={ShieldCheck}
                label={t("monitors.unraid.parity")}
                value={parityLabel}
                sub={o.parity.date ? formatRelative(o.parity.date) : undefined}
                tone={o.parity.errors > 0 ? "danger" : undefined}
              />
            </Figures>

            <Panel title={t("monitors.unraid.disks")} count={o.disks.length}>
              {o.disks.length === 0 ? (
                <EmptyState title={t("monitors.unraid.noDisks")} />
              ) : (
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("common.name")}</TH>
                      <TH>{t("monitors.unraid.role")}</TH>
                      <TH>{t("monitors.unraid.status")}</TH>
                      <TH>{t("monitors.unraid.temperature")}</TH>
                      <TH>{t("monitors.common.used")}</TH>
                      <TH>{t("monitors.common.total")}</TH>
                      <TH>{t("monitors.unraid.errors")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {o.disks.map((d) => (
                      <TR key={d.name}>
                        <TD className="text-fg font-medium">{d.name}</TD>
                        <TD className="text-fg-muted">{t(`monitors.unraid.roles.${d.role}`, { defaultValue: d.role })}</TD>
                        <TD>
                          <StatusText tone={BAD_DISK.has(d.status) ? "danger" : d.status === "DISK_OK" ? "success" : "warning"}>
                            {t(`monitors.unraid.diskStatus.${d.status}`, { defaultValue: d.status })}
                          </StatusText>
                        </TD>
                        <TD className="text-fg-muted">
                          {d.temperatureC != null ? `${d.temperatureC} °C` : d.spinning === false ? t("monitors.unraid.asleep") : "—"}
                        </TD>
                        <TD>{d.role === "PARITY" ? <span className="text-fg-subtle">—</span> : <Usage used={d.usedBytes} total={d.totalBytes} />}</TD>
                        <TD className="text-fg-muted">{formatBytes(d.totalBytes)}</TD>
                        <TD className={d.errors > 0 ? "text-danger" : "text-fg-muted"}>{d.errors}</TD>
                      </TR>
                    ))}
                  </TBody>
                </Table>
              )}
            </Panel>

            <Panel title={t("monitors.unraid.lastParity")}>
              <Table>
                <THead>
                  <TR>
                    <TH>{t("monitors.unraid.status")}</TH>
                    <TH>{t("monitors.unraid.date")}</TH>
                    <TH>{t("monitors.unraid.duration")}</TH>
                    <TH>{t("monitors.unraid.errors")}</TH>
                  </TR>
                </THead>
                <TBody>
                  <TR>
                    <TD className="text-fg font-medium">
                      {parityLabel}
                      {o.parity.running && o.parity.progress != null && ` ${o.parity.progress} %`}
                    </TD>
                    <TD className="text-fg-muted whitespace-nowrap">{formatDateTime(o.parity.date)}</TD>
                    <TD className="text-fg-muted">{o.parity.durationSeconds != null ? formatDuration(o.parity.durationSeconds) : "—"}</TD>
                    <TD className={o.parity.errors > 0 ? "text-danger" : "text-fg-muted"}>{o.parity.errors}</TD>
                  </TR>
                </TBody>
              </Table>
            </Panel>

            <Panel title={t("monitors.unraid.shares")} count={o.shares.length}>
              {o.shares.length === 0 ? (
                <EmptyState title={t("monitors.unraid.noShares")} />
              ) : (
                <Table>
                  <THead>
                    <TR>
                      <TH>{t("common.name")}</TH>
                      <TH>{t("monitors.common.used")}</TH>
                      <TH>{t("monitors.unraid.free")}</TH>
                      <TH>{t("monitors.unraid.comment")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {o.shares.map((s) => {
                      // Unraid leaves size at 0 on most shares; used plus free is the real span.
                      const span = s.totalBytes > 0 ? s.totalBytes : s.usedBytes + s.freeBytes;
                      return (
                        <TR key={s.name}>
                          <TD className="text-fg font-medium">{s.name}</TD>
                          <TD>
                            <Usage used={s.usedBytes} total={span} />
                          </TD>
                          <TD className="text-fg-muted">{formatBytes(s.freeBytes)}</TD>
                          <TD className="text-fg-muted">{s.comment || "—"}</TD>
                        </TR>
                      );
                    })}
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
