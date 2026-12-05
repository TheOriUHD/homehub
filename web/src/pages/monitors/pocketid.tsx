import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { useMetricHistory } from "@/lib/metrics";
import { cn } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { usePocketidOverview } from "./queries";
import { MonitorPage, Panel, percent } from "./shared";

const BUCKETS = 48;
const DAY = 24 * 60 * 60 * 1000;

/** Row is one service: its state now and a day of history in half-hour bars. */
function Row({ name, up, resource, metric }: { name: string; up: boolean; resource: string; metric: string }) {
  const { t } = useTranslation();
  const points = useMetricHistory(resource, metric, DAY);
  const now = Date.now();
  const buckets = Array.from({ length: BUCKETS }, () => ({ sum: 0, n: 0 }));
  for (const point of points) {
    const slot = Math.floor((1 - (now - point.ts) / DAY) * BUCKETS);
    if (slot >= 0 && slot < BUCKETS) {
      buckets[slot].sum += point.value;
      buckets[slot].n++;
    }
  }
  const seen = points.length > 0;
  const share = seen ? points.reduce((sum, point) => sum + point.value, 0) / points.length : null;
  return (
    <TR>
      <TD className="text-fg font-medium whitespace-nowrap">{name}</TD>
      <TD>
        <StatusText tone={up ? "success" : "danger"}>{up ? t("monitors.pocketid.up") : t("monitors.pocketid.down")}</StatusText>
      </TD>
      <TD className="text-fg-muted whitespace-nowrap">{percent(share)}</TD>
      <TD className="w-full">
        <span className="flex h-4 min-w-40 items-stretch gap-px" aria-hidden>
          {buckets.map((bucket, i) => (
            <span
              key={i}
              className={cn(
                "min-w-0 flex-1 rounded-[1px]",
                bucket.n === 0 ? "bg-edge" : bucket.sum / bucket.n >= 0.999 ? "bg-success" : bucket.sum / bucket.n > 0 ? "bg-warning" : "bg-danger",
              )}
            />
          ))}
        </span>
      </TD>
    </TR>
  );
}

export function PocketidModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/pocketid/$instanceId" });
  const query = usePocketidOverview(instanceId);
  const resource = `pocketid/${instanceId}`;

  return (
    <MonitorPage type="pocketid" instanceId={instanceId} query={query}>
      {(o) => (
        <>
          <Panel title={t("monitors.pocketid.services")}>
            <Table>
              <THead>
                <TR>
                  <TH>{t("common.name")}</TH>
                  <TH>{t("monitors.pocketid.state")}</TH>
                  <TH>{t("monitors.pocketid.uptime")}</TH>
                  <TH>{t("monitors.pocketid.history")}</TH>
                </TR>
              </THead>
              <TBody>
                <Row name="Pocket ID" up={o.pocketId} resource={resource} metric="pocketid_up" />
                {o.gate != null && <Row name={t("monitors.pocketid.gate")} up={o.gate} resource={resource} metric="gate_up" />}
              </TBody>
            </Table>
          </Panel>
          <p className="text-fg-muted text-xs">{t("monitors.pocketid.independent")}</p>
        </>
      )}
    </MonitorPage>
  );
}
