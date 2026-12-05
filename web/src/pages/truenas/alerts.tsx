import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Check, X } from "lucide-react";
import type { TruenasAlert } from "@/lib/api";
import { cn, formatRelative } from "@/lib/utils";
import { useToast } from "@/ui/toast";
import { StatusText } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Card, CardHeader } from "@/ui/card";
import { PageLoader } from "@/ui/misc";
import { EmptyState, ErrorState } from "@/ui/states";
import { Table, TBody, TD, TR } from "@/ui/table";
import { alertTone, useDismissTruenasAlert, useTruenasAlerts } from "./shared";

/**
 * TruenasAlertsPage is the full alert center behind the bell: every active
 * alert worst-first with per-row dismiss and a clear-all, then the already
 * dismissed ones muted below. They are acknowledged, not erased, exactly like
 * the NAS itself treats them.
 */
export function TruenasAlertsPage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/truenas/$instanceId" });
  const toast = useToast();

  const alerts = useTruenasAlerts(instanceId);
  const dismiss = useDismissTruenasAlert(instanceId);

  if (alerts.isLoading) return <PageLoader />;
  if (alerts.isError) {
    return (
      <Card>
        <ErrorState error={alerts.error} onRetry={() => void alerts.refetch()} />
      </Card>
    );
  }

  const rank = { danger: 0, warning: 1, info: 2, neutral: 3 } as const;
  const sorted = [...(alerts.data ?? [])].sort((a, b) => rank[alertTone(a.level)] - rank[alertTone(b.level)]);
  const active = sorted.filter((a) => !a.dismissed);
  const dismissed = sorted.filter((a) => a.dismissed);

  const onDismiss = (body: { uuid?: string; all?: boolean }) =>
    dismiss.mutate(body, {
      onError: (e) => toast("error", e instanceof Error ? e.message : String(e)),
    });

  if (active.length === 0 && dismissed.length === 0) {
    return (
      <Card>
        <EmptyState title={t("truenas.alerts.empty.title")} body={t("truenas.alerts.empty.body")} />
      </Card>
    );
  }

  return (
    <div className="space-y-4">
      <Card className="overflow-hidden">
        <CardHeader
          title={t("truenas.alerts.activeCount", { count: active.length })}
          actions={
            active.some((a) => a.uuid) ? (
              <Button variant="ghost" size="sm" disabled={dismiss.isPending} onClick={() => onDismiss({ all: true })}>
                <Check className="size-4" />
                {t("truenas.alerts.clearAll")}
              </Button>
            ) : undefined
          }
        />
        {active.length === 0 ? (
          <p className="text-fg-muted px-4 py-3 text-sm">{t("truenas.alerts.noneActive")}</p>
        ) : (
          <Table>
            <TBody>
              {active.map((alert, i) => (
                <AlertRow
                  key={alert.uuid ?? i}
                  alert={alert}
                  onDismiss={alert.uuid ? () => onDismiss({ uuid: alert.uuid }) : undefined}
                  dismissing={dismiss.isPending}
                />
              ))}
            </TBody>
          </Table>
        )}
      </Card>

      {dismissed.length > 0 && (
        <Card className="overflow-hidden">
          <CardHeader title={t("truenas.alerts.dismissedCount", { count: dismissed.length })} />
          <Table>
            <TBody>
              {dismissed.map((alert, i) => (
                <AlertRow key={alert.uuid ?? `d-${i}`} alert={alert} muted />
              ))}
            </TBody>
          </Table>
        </Card>
      )}
    </div>
  );
}

/** Levels arrive upper-cased from the NAS; show them in sentence case. */
function levelLabel(level: string): string {
  return level.charAt(0).toUpperCase() + level.slice(1).toLowerCase();
}

function AlertRow({
  alert,
  muted,
  dismissing,
  onDismiss,
}: {
  alert: TruenasAlert;
  muted?: boolean;
  dismissing?: boolean;
  onDismiss?: () => void;
}) {
  const { t } = useTranslation();
  const tone = alertTone(alert.level);
  return (
    <TR>
      <TD className="w-28 py-2 align-top">
        <StatusText tone={muted ? "neutral" : tone === "neutral" ? "info" : tone} className={cn(muted && "text-fg-muted")}>
          {levelLabel(alert.level)}
        </StatusText>
      </TD>
      <TD className={cn("min-w-56 py-2 align-top", muted ? "text-fg-muted" : "text-fg")}>{alert.message}</TD>
      <TD className="text-fg-muted w-32 py-2 text-right align-top whitespace-nowrap">
        {alert.createdAt && formatRelative(alert.createdAt)}
      </TD>
      <TD className="w-10 px-1 py-1 align-top">
        {onDismiss && (
          <Button
            variant="ghost"
            size="sm"
            className="px-1.5"
            disabled={dismissing}
            onClick={onDismiss}
            aria-label={t("truenas.alerts.dismiss")}
          >
            <X className="size-4" />
          </Button>
        )}
      </TD>
    </TR>
  );
}
