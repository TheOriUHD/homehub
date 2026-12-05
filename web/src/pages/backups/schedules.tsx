import { useEffect, useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { CalendarClock, Trash2 } from "lucide-react";
import {
  api,
  unwrap,
  isApiError,
  type BackupSchedule,
  type BackupTarget,
} from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { formatDateTime, formatRelative } from "@/lib/utils";
import { Card, CardHeader } from "@/ui/card";
import { Button } from "@/ui/button";
import { Input } from "@/ui/input";
import { Field } from "@/ui/field";
import { Switch } from "@/ui/switch";
import { Dialog, DialogContent } from "@/ui/dialog";
import { ConfirmDialog } from "@/ui/confirm";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { EmptyState, ErrorState } from "@/ui/states";
import { SkeletonRows } from "@/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useToast } from "@/ui/toast";
import { BACKUPS_RES } from "./shared";
import { buildCron, describeCron, looksLikeCron, weekdayName, type CronPreset } from "./cron";

export function SchedulesSection({ targets }: { targets: BackupTarget[] }) {
  const { t } = useTranslation();
  const toast = useToast();
  const { can } = useAuth();
  const queryClient = useQueryClient();

  const canConfigure = can(BACKUPS_RES, "configure");

  const schedules = useQuery({
    queryKey: ["backups", "schedules"],
    queryFn: async () => unwrap(await api.GET("/backups/schedules")),
  });

  const [addOpen, setAddOpen] = useState(false);
  const [deleting, setDeleting] = useState<BackupSchedule | null>(null);

  const toggle = useMutation({
    mutationFn: async ({ schedule, enabled }: { schedule: BackupSchedule; enabled: boolean }) =>
      unwrap(
        await api.PATCH("/backups/schedules/{id}", {
          params: { path: { id: schedule.id } },
          body: { cron: schedule.cron, enabled },
        }),
      ),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["backups", "schedules"] }),
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  const remove = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.DELETE("/backups/schedules/{id}", { params: { path: { id } } })),
    onSuccess: () => {
      setDeleting(null);
      toast("success", t("backups.schedules.deleted"));
      void queryClient.invalidateQueries({ queryKey: ["backups", "schedules"] });
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  return (
    <Card>
      <CardHeader
        title={t("backups.schedules.title")}
        description={t("backups.schedules.intro")}
        actions={
          canConfigure ? (
            <Button size="sm" variant="secondary" disabled={targets.length === 0} onClick={() => setAddOpen(true)}>
              {t("backups.schedules.add")}
            </Button>
          ) : undefined
        }
      />
        {schedules.isLoading ? (
          <SkeletonRows rows={2} className="p-4" />
        ) : schedules.isError ? (
          <ErrorState error={schedules.error} onRetry={() => void schedules.refetch()} />
        ) : (schedules.data ?? []).length === 0 ? (
          <EmptyState
            icon={CalendarClock}
            title={t("backups.schedules.empty.title")}
          />
        ) : (
          <Table>
            <THead>
              <TR>
                <TH>{t("backups.schedules.target")}</TH>
                <TH>{t("backups.schedules.cadence")}</TH>
                <TH>{t("backups.schedules.nextRunCol")}</TH>
                <TH>{t("backups.schedules.lastRunCol")}</TH>
                <TH>{t("common.enabled")}</TH>
                <TH aria-label={t("common.actions")} />
              </TR>
            </THead>
            <TBody>
              {schedules.data!.map((schedule) => {
                const description = describeCron(schedule.cron, t);
                return (
                  <TR key={schedule.id}>
                    <TD className="text-fg font-medium whitespace-nowrap">{schedule.targetName}</TD>
                    <TD className="whitespace-nowrap">
                      <code className="text-fg-muted font-mono text-xs">{schedule.cron}</code>
                      {description && <span className="text-fg-muted ml-2">{description}</span>}
                    </TD>
                    <TD className="text-fg-muted whitespace-nowrap">
                      {schedule.enabled && schedule.nextRunAt
                        ? formatDateTime(schedule.nextRunAt)
                        : t("backups.schedules.paused")}
                    </TD>
                    <TD className="text-fg-muted whitespace-nowrap">
                      {schedule.lastRunAt ? formatRelative(schedule.lastRunAt) : t("backups.schedules.lastNever")}
                    </TD>
                    <TD>
                      <Switch
                        checked={schedule.enabled}
                        disabled={!canConfigure || toggle.isPending}
                        aria-label={t("backups.schedules.toggleAria", { name: schedule.targetName })}
                        onCheckedChange={(enabled) => toggle.mutate({ schedule, enabled })}
                      />
                    </TD>
                    <TD>
                      {canConfigure && (
                        <div className="flex justify-end">
                          <Button
                            size="sm"
                            variant="danger-ghost"
                            aria-label={t("common.delete")}
                            onClick={() => setDeleting(schedule)}
                          >
                            <Trash2 className="size-4" />
                          </Button>
                        </div>
                      )}
                    </TD>
                  </TR>
                );
              })}
            </TBody>
          </Table>
        )}

      <AddScheduleDialog open={addOpen} onOpenChange={setAddOpen} targets={targets} />

      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={t("backups.schedules.deleteConfirmTitle")}
        body={t("backups.schedules.deleteConfirmBody", { name: deleting?.targetName ?? "" })}
        confirmLabel={t("common.delete")}
        loading={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
      />
    </Card>
  );
}

// ---- add dialog ------------------------------------------------------------

function AddScheduleDialog({
  open,
  onOpenChange,
  targets,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  targets: BackupTarget[];
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();

  const [targetId, setTargetId] = useState("");
  const [preset, setPreset] = useState<CronPreset>("daily");
  const [time, setTime] = useState("03:00");
  const [weekday, setWeekday] = useState("0");
  const [customCron, setCustomCron] = useState("");

  useEffect(() => {
    if (!open) return;
    setTargetId(targets.length === 1 ? targets[0].id : "");
    setPreset("daily");
    setTime("03:00");
    setWeekday("0");
    setCustomCron("");
  }, [open, targets]);

  const cron =
    preset === "custom" ? customCron.trim() : buildCron(preset, time, Number(weekday));
  const cronValid = looksLikeCron(cron);
  const description = useMemo(
    () => (cronValid ? describeCron(cron, t) : null),
    [cron, cronValid, t],
  );

  const create = useMutation({
    mutationFn: async () =>
      unwrap(await api.POST("/backups/schedules", { body: { targetId, cron } })),
    onSuccess: () => {
      toast("success", t("backups.schedules.created"));
      void queryClient.invalidateQueries({ queryKey: ["backups", "schedules"] });
      onOpenChange(false);
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  const valid = targetId !== "" && cronValid;

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        title={t("backups.schedules.add")}
        footer={
          <>
            <Button variant="ghost" onClick={() => onOpenChange(false)}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" disabled={!valid} loading={create.isPending} onClick={() => create.mutate()}>
              {t("common.create")}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Field label={t("backups.schedules.target")}>
            {(p) => (
              <Select value={targetId} onValueChange={setTargetId}>
                <SelectTrigger id={p.id}>
                  <SelectValue placeholder={t("backups.schedules.targetPlaceholder")} />
                </SelectTrigger>
                <SelectContent>
                  {targets.map((target) => (
                    <SelectItem key={target.id} value={target.id}>
                      {target.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
          </Field>

          <Field label={t("backups.schedules.cadence")}>
            {(p) => (
              <Select value={preset} onValueChange={(v) => setPreset(v as CronPreset)}>
                <SelectTrigger id={p.id}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="daily">{t("backups.schedules.presetDaily")}</SelectItem>
                  <SelectItem value="weekly">{t("backups.schedules.presetWeekly")}</SelectItem>
                  <SelectItem value="custom">{t("backups.schedules.presetCustom")}</SelectItem>
                </SelectContent>
              </Select>
            )}
          </Field>

          {preset === "weekly" && (
            <Field label={t("backups.schedules.day")}>
              {(p) => (
                <Select value={weekday} onValueChange={setWeekday}>
                  <SelectTrigger id={p.id}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {[1, 2, 3, 4, 5, 6, 0].map((day) => (
                      <SelectItem key={day} value={String(day)}>
                        {weekdayName(day)}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              )}
            </Field>
          )}

          {preset !== "custom" ? (
            <Field label={t("backups.schedules.time")}>
              {(p) => (
                <Input
                  {...p}
                  type="time"
                  required
                  className="max-w-36"
                  value={time}
                  onChange={(e) => setTime(e.target.value || "03:00")}
                />
              )}
            </Field>
          ) : (
            <Field
              label={t("backups.schedules.cron")}
              hint={t("backups.schedules.cronHint")}
              error={customCron.trim() !== "" && !cronValid ? t("backups.schedules.invalidCron") : null}
            >
              {(p) => (
                <Input
                  {...p}
                  className="font-mono text-sm"
                  placeholder="30 3 * * *"
                  value={customCron}
                  onChange={(e) => setCustomCron(e.target.value)}
                />
              )}
            </Field>
          )}

          {cronValid && (
            <div className="bg-bg-subtle rounded-md px-3 py-2">
              <code className="text-fg font-mono text-xs">{cron}</code>
              <p className="text-fg-muted text-xs">
                {description
                  ? t("backups.schedules.preview", { text: description })
                  : t("backups.schedules.previewCustom")}
              </p>
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
