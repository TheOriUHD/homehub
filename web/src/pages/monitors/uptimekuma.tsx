import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Activity, ArrowDown, ArrowUp, Wrench } from "lucide-react";
import { MiniStat } from "@/components/mini-stat";
import { cn } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { EmptyState } from "@/ui/states";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useUptimekumaOverview } from "./queries";
import { Figures, MonitorPage, Panel, percent } from "./shared";

const STATUS: Record<number, { key: string; tone: "success" | "danger" | "warning" | "info" | "neutral"; bar: string }> = {
  0: { key: "down", tone: "danger", bar: "bg-danger" },
  1: { key: "up", tone: "success", bar: "bg-success" },
  2: { key: "pending", tone: "warning", bar: "bg-warning" },
  3: { key: "maintenance", tone: "info", bar: "bg-info" },
};
const UNKNOWN = { key: "unknown", tone: "neutral", bar: "bg-edge" } as const;

function Beats({ beats }: { beats: number[] }) {
  return (
    <span className="flex h-4 w-40 items-stretch gap-px" aria-hidden>
      {beats.map((beat, i) => (
        <span key={i} className={cn("min-w-0 flex-1 rounded-[1px]", (STATUS[beat] ?? UNKNOWN).bar)} />
      ))}
    </span>
  );
}

export function UptimekumaModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/uptimekuma/$instanceId" });
  const query = useUptimekumaOverview(instanceId);

  return (
    <MonitorPage type="uptimekuma" instanceId={instanceId} query={query}>
      {(o) => {
        const monitors = o.groups.flatMap((g) => g.monitors);
        const count = (status: number) => monitors.filter((m) => m.status === status).length;
        return (
          <>
            <Figures>
              <MiniStat icon={Activity} label={t("monitors.uptimekuma.monitors")} value={monitors.length} />
              <MiniStat icon={ArrowUp} label={t("monitors.uptimekuma.status.up")} value={count(1)} />
              <MiniStat icon={ArrowDown} label={t("monitors.uptimekuma.status.down")} value={count(0)} tone={count(0) > 0 ? "danger" : undefined} />
              <MiniStat icon={Wrench} label={t("monitors.uptimekuma.status.maintenance")} value={count(3)} />
            </Figures>
            {o.groups.length === 0 && <EmptyState title={t("monitors.uptimekuma.noMonitors")} />}
            {o.groups.map((group) => (
              <Panel key={group.name} title={group.name} count={group.monitors.length}>
                <Table>
                  <THead>
                    <TR>
                      <TH className="w-full">{t("common.name")}</TH>
                      <TH>{t("monitors.uptimekuma.state")}</TH>
                      <TH>{t("monitors.uptimekuma.ping")}</TH>
                      <TH>{t("monitors.uptimekuma.uptime")}</TH>
                      <TH>{t("monitors.uptimekuma.recent")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {group.monitors.map((m) => {
                      const status = STATUS[m.status] ?? UNKNOWN;
                      return (
                        <TR key={m.id}>
                          <TD className="text-fg font-medium whitespace-nowrap">{m.name}</TD>
                          <TD>
                            <StatusText tone={status.tone}>{t(`monitors.uptimekuma.status.${status.key}`)}</StatusText>
                          </TD>
                          <TD className="text-fg-muted whitespace-nowrap">{m.pingMs != null ? `${Math.round(m.pingMs)} ms` : "—"}</TD>
                          <TD className="text-fg-muted whitespace-nowrap">{percent(m.uptime24h)}</TD>
                          <TD>
                            <Beats beats={m.beats} />
                          </TD>
                        </TR>
                      );
                    })}
                  </TBody>
                </Table>
              </Panel>
            ))}
          </>
        );
      }}
    </MonitorPage>
  );
}
