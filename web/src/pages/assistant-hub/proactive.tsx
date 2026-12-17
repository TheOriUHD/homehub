import { useEffect, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { api, isApiError, unwrap, type ApiSchemas } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Button } from "@/ui/button";
import { Card, CardBody, CardHeader } from "@/ui/card";
import { Input } from "@/ui/input";
import { SkeletonRows } from "@/ui/skeleton";
import { ErrorState } from "@/ui/states";
import { Switch } from "@/ui/switch";
import { useToast } from "@/ui/toast";

type Prefs = ApiSchemas["AssistantProactivePrefs"];
const KEY = ["assistant", "proactive", "prefs"];

export function ProactiveTab() {
  const prefs = useQuery({
    queryKey: KEY,
    queryFn: async () => unwrap(await api.GET("/assistant/proactive")),
  });
  if (prefs.isLoading)
    return (
      <Card>
        <SkeletonRows rows={6} className="p-4" />
      </Card>
    );
  if (prefs.isError)
    return (
      <Card>
        <ErrorState error={prefs.error} onRetry={() => void prefs.refetch()} />
      </Card>
    );
  return <PrefsForm saved={prefs.data!} />;
}

function PrefsForm({ saved }: { saved: Prefs }) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [p, setP] = useState<Prefs>(saved);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => setP(saved), [saved]);
  const set = (patch: Partial<Prefs>) => setP((cur) => ({ ...cur, ...patch }));
  const dirty = JSON.stringify(p) !== JSON.stringify(saved);

  const save = useMutation({
    mutationFn: async () =>
      unwrap(await api.PUT("/assistant/proactive", { body: p })),
    onSuccess: (next) => {
      setError(null);
      queryClient.setQueryData(KEY, next);
      toast("success", t("assistantHub.proactive.saved"));
    },
    onError: (err) =>
      setError(isApiError(err) ? err.message : t("common.unknownError")),
  });

  const off = !p.enabled;

  return (
    <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_20rem]">
      <Card>
        <CardHeader
          title={t("assistantHub.proactive.title")}
          description={t("assistantHub.proactive.intro")}
        />
        <div>
          <Row
            title={t("assistantHub.proactive.enabled")}
            hint={t("assistantHub.proactive.enabledHint")}
            control={
              <Switch
                checked={p.enabled}
                onCheckedChange={(v) => set({ enabled: v })}
                aria-label={t("assistantHub.proactive.enabled")}
              />
            }
          />
          <Row
            title={t("assistantHub.proactive.followUps")}
            hint={t("assistantHub.proactive.followUpsHint")}
            disabled={off}
            control={
              <Switch
                checked={p.followUps}
                disabled={off}
                onCheckedChange={(v) => set({ followUps: v })}
                aria-label={t("assistantHub.proactive.followUps")}
              />
            }
          />
          <Row
            title={t("assistantHub.proactive.headsUp")}
            hint={t("assistantHub.proactive.headsUpHint")}
            disabled={off}
            control={
              <Switch
                checked={p.eventHeadsUp}
                disabled={off}
                onCheckedChange={(v) => set({ eventHeadsUp: v })}
                aria-label={t("assistantHub.proactive.headsUp")}
              />
            }
          >
            {p.eventHeadsUp && !off && (
              <label className="text-fg-muted mt-2 flex items-center gap-2 text-sm">
                <Input
                  type="number"
                  min={5}
                  max={1440}
                  step={5}
                  className="w-20"
                  value={p.headsUpMinutes}
                  onChange={(e) =>
                    set({ headsUpMinutes: Number(e.target.value) })
                  }
                />
                {t("assistantHub.proactive.minutesBefore")}
              </label>
            )}
          </Row>
          <Row
            title={t("assistantHub.proactive.brief")}
            hint={t("assistantHub.proactive.briefHint")}
            disabled={off}
            control={
              <Switch
                checked={p.morningBrief}
                disabled={off}
                onCheckedChange={(v) => set({ morningBrief: v })}
                aria-label={t("assistantHub.proactive.brief")}
              />
            }
          >
            {p.morningBrief && !off && (
              <label className="text-fg-muted mt-2 flex items-center gap-2 text-sm">
                {t("assistantHub.proactive.at")}
                <Input
                  type="time"
                  className="w-28"
                  value={p.morningBriefTime}
                  onChange={(e) => set({ morningBriefTime: e.target.value })}
                />
              </label>
            )}
          </Row>
          <Row
            title={t("assistantHub.proactive.initiatives")}
            hint={t("assistantHub.proactive.initiativesHint")}
            disabled={off}
            control={
              <Switch
                checked={p.initiatives ?? true}
                disabled={off}
                onCheckedChange={(v) => set({ initiatives: v })}
                aria-label={t("assistantHub.proactive.initiatives")}
              />
            }
          />
          <Row
            title={t("assistantHub.proactive.quiet")}
            hint={t("assistantHub.proactive.quietHint")}
          >
            <div className="mt-2 flex flex-wrap items-center gap-2 text-sm">
              <Input
                type="time"
                className="w-28"
                aria-label={t("assistantHub.proactive.quietFrom")}
                value={p.quietStart}
                onChange={(e) => set({ quietStart: e.target.value })}
              />
              <span className="text-fg-muted">
                {t("assistantHub.proactive.to")}
              </span>
              <Input
                type="time"
                className="w-28"
                aria-label={t("assistantHub.proactive.quietUntil")}
                value={p.quietEnd}
                onChange={(e) => set({ quietEnd: e.target.value })}
              />
            </div>
          </Row>
          <Row
            title={t("assistantHub.proactive.cap")}
            hint={t("assistantHub.proactive.capHint")}
            disabled={off}
          >
            <label className="text-fg-muted mt-2 flex items-center gap-2 text-sm">
              <Input
                type="number"
                min={1}
                max={50}
                className="w-20"
                disabled={off}
                value={p.maxPerDay}
                onChange={(e) => set({ maxPerDay: Number(e.target.value) })}
              />
              {t("assistantHub.proactive.perDay")}
            </label>
          </Row>
        </div>
        <div className="border-edge flex flex-wrap items-center justify-end gap-2 border-t px-4 py-3">
          {error && (
            <p role="alert" className="text-danger mr-auto text-sm">
              {error}
            </p>
          )}
          <Button
            variant="ghost"
            disabled={!dirty || save.isPending}
            onClick={() => setP(saved)}
          >
            {t("assistantHub.proactive.reset")}
          </Button>
          <Button
            variant="primary"
            disabled={!dirty}
            loading={save.isPending}
            onClick={() => save.mutate()}
          >
            {t("common.save")}
          </Button>
        </div>
      </Card>

      <Card>
        <CardHeader title={t("assistantHub.proactive.howTitle")} />
        <CardBody className="text-fg-muted space-y-2 text-sm">
          <p>{t("assistantHub.proactive.how1")}</p>
          <p>{t("assistantHub.proactive.how2")}</p>
          <p>{t("assistantHub.proactive.how3")}</p>
        </CardBody>
      </Card>
    </div>
  );
}

function Row({
  title,
  hint,
  control,
  disabled,
  children,
}: {
  title: string;
  hint: string;
  control?: ReactNode;
  disabled?: boolean;
  children?: ReactNode;
}) {
  return (
    <div className="border-edge border-b px-4 py-3 last:border-b-0">
      <div className="flex items-start gap-4">
        <div className={cn("min-w-0 flex-1", disabled && "opacity-50")}>
          <p className="text-fg text-sm font-medium">{title}</p>
          <p className="text-fg-muted text-xs">{hint}</p>
        </div>
        {control && <div className="shrink-0 pt-0.5">{control}</div>}
      </div>
      {children}
    </div>
  );
}
