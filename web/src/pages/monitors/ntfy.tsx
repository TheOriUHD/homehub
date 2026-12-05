import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Gauge, HeartPulse, Mail } from "lucide-react";
import { MiniStat } from "@/components/mini-stat";
import { Figures, MonitorPage, Trend } from "./shared";
import { useNtfyOverview } from "./queries";

export function NtfyModulePage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/ntfy/$instanceId" });
  const query = useNtfyOverview(instanceId);
  const resource = `ntfy/${instanceId}`;

  return (
    <MonitorPage type="ntfy" instanceId={instanceId} query={query}>
      {(o) => (
        <>
          <Figures>
            <MiniStat
              icon={HeartPulse}
              label={t("monitors.ntfy.health")}
              value={o.healthy ? t("monitors.ntfy.healthy") : t("monitors.ntfy.unhealthy")}
              tone={o.healthy ? undefined : "danger"}
            />
            <MiniStat icon={Mail} label={t("monitors.ntfy.messages")} value={o.messages.toLocaleString()} />
            <MiniStat icon={Gauge} label={t("monitors.ntfy.rate")} value={`${Math.round(o.messageRate * 60)}/min`} />
          </Figures>
          <div className="grid gap-3 md:grid-cols-2">
            <Trend title={t("monitors.ntfy.messages")} resource={resource} metric="messages" />
            <Trend title={t("monitors.ntfy.rate")} resource={resource} metric="message_rate" />
          </div>
        </>
      )}
    </MonitorPage>
  );
}
