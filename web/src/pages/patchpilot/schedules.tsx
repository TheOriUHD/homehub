import { useMemo, useState } from "react";
import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import cronstrue from "cronstrue";
import { CalendarClock, Pencil, Play, Plus, Trash2 } from "lucide-react";
import {
  isApiError,
  type PatchpilotHost,
  type PatchpilotSchedule,
} from "@/lib/api";
import { cn, formatRelative } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Card } from "@/ui/card";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { PageLoader } from "@/ui/misc";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/ui/select";
import { EmptyState, ErrorState } from "@/ui/states";
import { Switch } from "@/ui/switch";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useToast } from "@/ui/toast";
import {
  useDeleteSchedule,
  usePatchpilotHosts,
  usePatchpilotSchedules,
  useRunFleet,
  useRunSchedule,
  useSaveSchedule,
} from "./shared";
import { CriticalRunConfirm, CriticalScheduleConfirm } from "./critical";

/**
 * PatchpilotSchedulesPage lists the fleet's recurring patch windows and hosts
 * the create/edit editor. Cron is never free-typed: schedules are composed
 * from a frequency + structured time inputs, and existing expressions are
 * parsed back into those inputs when editing.
 */
export function PatchpilotSchedulesPage() {
  const { t } = useTranslation();
  const { instanceId } = useParams({ from: "/shell/patchpilot/$instanceId" });

  const schedules = usePatchpilotSchedules(instanceId);
  const [editing, setEditing] = useState<PatchpilotSchedule | null>(null);
  const [creating, setCreating] = useState(false);

  if (schedules.isLoading) return <PageLoader />;
  if (schedules.isError) {
    return (
      <Card>
        <ErrorState
          error={schedules.error}
          onRetry={() => void schedules.refetch()}
        />
      </Card>
    );
  }

  const list = schedules.data ?? [];

  return (
    <div className="space-y-4">
      {list.length > 0 && (
        <div className="flex justify-end">
          <Button variant="primary" size="sm" onClick={() => setCreating(true)}>
            <Plus className="size-4" />
            {t("patchpilot.schedules.add")}
          </Button>
        </div>
      )}

      {list.length === 0 ? (
        <Card>
          <EmptyState
            icon={CalendarClock}
            title={t("patchpilot.schedules.empty.title")}
            action={
              <Button
                variant="primary"
                size="sm"
                onClick={() => setCreating(true)}
              >
                <Plus className="size-4" />
                {t("patchpilot.schedules.add")}
              </Button>
            }
          />
        </Card>
      ) : (
        <Card>
          <Table>
            <THead>
              <TR>
                <TH>{t("patchpilot.schedules.form.name")}</TH>
                <TH>{t("patchpilot.schedules.when")}</TH>
                <TH>{t("patchpilot.schedules.form.hosts")}</TH>
                <TH>{t("patchpilot.schedules.nextRun")}</TH>
                <TH>{t("patchpilot.schedules.lastRun")}</TH>
                <TH>{t("patchpilot.schedules.enabled")}</TH>
                <TH aria-label={t("common.actions")} />
              </TR>
            </THead>
            <TBody>
              {list.map((schedule) => (
                <ScheduleRow
                  key={schedule.id}
                  instanceId={instanceId}
                  schedule={schedule}
                  all={list}
                  onEdit={() => setEditing(schedule)}
                />
              ))}
            </TBody>
          </Table>
        </Card>
      )}

      {(creating || editing) && (
        <ScheduleEditor
          instanceId={instanceId}
          schedule={editing}
          all={list}
          onClose={() => {
            setCreating(false);
            setEditing(null);
          }}
        />
      )}
    </div>
  );
}

// ---- one schedule row ------------------------------------------------------

function ScheduleRow({
  instanceId,
  schedule,
  all,
  onEdit,
}: {
  instanceId: string;
  schedule: PatchpilotSchedule;
  all: PatchpilotSchedule[];
  onEdit: () => void;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const save = useSaveSchedule(instanceId);
  const run = useRunSchedule(instanceId);
  const runFleet = useRunFleet(instanceId);
  const remove = useDeleteSchedule(instanceId);
  const hosts = usePatchpilotHosts(instanceId);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [runConfirm, setRunConfirm] = useState(false);

  const after = schedule.afterScheduleId
    ? all.find((s) => s.id === schedule.afterScheduleId)
    : undefined;
  const cronHuman = schedule.afterScheduleId
    ? t("patchpilot.schedules.chain.summary", {
        name: after?.name ?? "?",
        count: schedule.afterDelayMinutes ?? 0,
      })
    : humanizeCron(schedule.cronExpr);

  // The schedule's hosts, split by criticality. A "run now" that includes a
  // critical host is gated behind the timed confirm (the schedule itself runs
  // unchanged); "Skip critical" runs just the non-critical hosts.
  const scheduleHosts = (hosts.data ?? []).filter((h) =>
    schedule.hostIds.includes(h.id),
  );
  const criticalTargets = scheduleHosts.filter((h) => h.critical);
  const nonCriticalTargets = scheduleHosts.filter((h) => !h.critical);

  const toggleEnabled = (enabled: boolean) => {
    save.mutate(
      { id: schedule.id, body: scheduleToInput(schedule, { enabled }) },
      {
        onError: (err) =>
          toast(
            "error",
            isApiError(err) ? err.message : t("common.unknownError"),
          ),
      },
    );
  };

  const doRunNow = () => {
    setRunConfirm(false);
    run.mutate(schedule.id, {
      onSuccess: () =>
        toast(
          "success",
          t("patchpilot.schedules.runStarted", { name: schedule.name }),
        ),
      onError: (err) => {
        if (isApiError(err) && err.status === 409) {
          toast("warning", t("patchpilot.schedules.runBusy"));
          return;
        }
        toast(
          "error",
          isApiError(err) ? err.message : t("common.unknownError"),
        );
      },
    });
  };
  const runNow = () =>
    criticalTargets.length > 0 ? setRunConfirm(true) : doRunNow();

  // Skip critical: run the schedule's non-critical hosts now, via a manual run.
  const doRunSkip = () => {
    setRunConfirm(false);
    runFleet.mutate(
      { hostIds: nonCriticalTargets.map((h) => h.id) },
      {
        onSuccess: () =>
          toast(
            "success",
            t("patchpilot.schedules.runStarted", { name: schedule.name }),
          ),
        onError: (err) => {
          if (isApiError(err) && err.status === 409) {
            toast("warning", t("patchpilot.schedules.runBusy"));
            return;
          }
          toast(
            "error",
            isApiError(err) ? err.message : t("common.unknownError"),
          );
        },
      },
    );
  };

  const doDelete = () => {
    remove.mutate(schedule.id, {
      onSuccess: () => {
        toast(
          "success",
          t("patchpilot.schedules.deleted", { name: schedule.name }),
        );
        setConfirmDelete(false);
      },
      onError: (err) =>
        toast(
          "error",
          isApiError(err) ? err.message : t("common.unknownError"),
        ),
    });
  };

  return (
    <TR className={cn(!schedule.enabled && "opacity-70")}>
      <TD>
        <div className="text-fg flex items-center gap-2 font-medium whitespace-nowrap">
          {schedule.name}
          {schedule.suppressReboot && (
            <Badge tone="neutral">{t("patchpilot.schedules.noReboot")}</Badge>
          )}
        </div>
        {schedule.lastSkipReason && (
          <p className="text-fg-muted text-xs">
            {t("patchpilot.schedules.skipped", {
              reason: schedule.lastSkipReason,
            })}
          </p>
        )}
      </TD>
      <TD className="text-fg-muted">{cronHuman}</TD>
      <TD className="text-fg-muted whitespace-nowrap">
        {t("patchpilot.schedules.hosts", { count: schedule.hostIds.length })}
      </TD>
      <TD className="text-fg-muted whitespace-nowrap">
        {schedule.nextRunAt ? formatRelative(schedule.nextRunAt) : "—"}
      </TD>
      <TD className="text-fg-muted whitespace-nowrap">
        {schedule.lastRunAt ? formatRelative(schedule.lastRunAt) : "—"}
      </TD>
      <TD>
        <Switch
          checked={schedule.enabled}
          onCheckedChange={toggleEnabled}
          disabled={save.isPending}
          aria-label={t("patchpilot.schedules.enabledLabel")}
        />
      </TD>
      <TD>
        <div className="flex items-center justify-end gap-1 whitespace-nowrap">
          <Button
            variant="secondary"
            size="sm"
            loading={run.isPending}
            onClick={runNow}
          >
            <Play className="size-4" />
            {t("patchpilot.schedules.runNow")}
          </Button>
          <Button
            variant="ghost"
            size="sm"
            onClick={onEdit}
            aria-label={t("common.edit")}
          >
            <Pencil className="size-4" />
          </Button>
          <Button
            variant="danger-ghost"
            size="sm"
            onClick={() => setConfirmDelete(true)}
            aria-label={t("common.delete")}
          >
            <Trash2 className="size-4" />
          </Button>
        </div>

        {confirmDelete && (
          <Dialog
            open
            onOpenChange={(open) => !open && setConfirmDelete(false)}
          >
            <DialogContent
              title={t("patchpilot.schedules.deleteTitle")}
              footer={
                <>
                  <Button
                    variant="ghost"
                    onClick={() => setConfirmDelete(false)}
                  >
                    {t("common.cancel")}
                  </Button>
                  <Button
                    variant="danger"
                    loading={remove.isPending}
                    onClick={doDelete}
                  >
                    {t("common.delete")}
                  </Button>
                </>
              }
            >
              <p className="text-fg-muted text-sm">
                {t("patchpilot.schedules.deleteConfirm", {
                  name: schedule.name,
                })}
              </p>
            </DialogContent>
          </Dialog>
        )}
        <CriticalRunConfirm
          open={runConfirm}
          onOpenChange={setRunConfirm}
          criticalNames={criticalTargets.map((h) => h.name)}
          skipCount={nonCriticalTargets.length}
          loading={run.isPending || runFleet.isPending}
          onConfirm={doRunNow}
          onSkipCritical={nonCriticalTargets.length > 0 ? doRunSkip : undefined}
        />
      </TD>
    </TR>
  );
}

// ---- editor ----------------------------------------------------------------

type Frequency = "hourly" | "daily" | "weekly" | "monthly";

const FREQUENCIES: Frequency[] = ["hourly", "daily", "weekly", "monthly"];

// A monthly schedule picks either a fixed calendar day ("dom") or a weekday
// occurrence ("weekday"), e.g. the first Saturday of the month.
type MonthlyMode = "dom" | "weekday";

// Occurrence values for the weekday mode: 1st–4th, plus "L" for the last one.
const OCCURRENCES = ["1", "2", "3", "4", "L"] as const;

function ScheduleEditor({
  instanceId,
  schedule,
  all,
  onClose,
}: {
  instanceId: string;
  schedule: PatchpilotSchedule | null;
  all: PatchpilotSchedule[];
  onClose: () => void;
}) {
  const { t, i18n } = useTranslation();
  const toast = useToast();
  const save = useSaveSchedule(instanceId);
  const hosts = usePatchpilotHosts(instanceId);
  const isEdit = schedule !== null;

  const seed = useMemo(
    () => parseCron(schedule?.cronExpr),
    [schedule?.cronExpr],
  );

  const [name, setName] = useState(schedule?.name ?? "");
  const [frequency, setFrequency] = useState<Frequency>(seed.frequency);
  const [minute, setMinute] = useState(seed.minute);
  const [hour, setHour] = useState(seed.hour);
  const [dow, setDow] = useState(seed.dow);
  const [dom, setDom] = useState(seed.dom);
  const [monthlyMode, setMonthlyMode] = useState<MonthlyMode>(seed.monthlyMode);
  const [nth, setNth] = useState(seed.nth);
  const [hostIds, setHostIds] = useState<string[]>(schedule?.hostIds ?? []);
  const [suppressReboot, setSuppressReboot] = useState(
    schedule?.suppressReboot ?? false,
  );
  const [stopOnFailure, setStopOnFailure] = useState(
    schedule?.stopOnFailure ?? true,
  );
  const [confirmSave, setConfirmSave] = useState(false);
  // A schedule starts at a time, or after another schedule's successful run.
  const [afterId, setAfterId] = useState<string>(
    schedule?.afterScheduleId ?? "",
  );
  const [delay, setDelay] = useState(String(schedule?.afterDelayMinutes ?? 15));
  const [chained, setChained] = useState(Boolean(schedule?.afterScheduleId));
  const others = all.filter((s) => s.id !== schedule?.id);

  // Locale-aware weekday labels; 2024-01-07 (UTC) is a Sunday → index 0.
  const weekdayLabels = useMemo(() => {
    const fmt = new Intl.DateTimeFormat(i18n.language, { weekday: "long" });
    return Array.from({ length: 7 }, (_, i) =>
      fmt.format(new Date(Date.UTC(2024, 0, 7 + i))),
    );
  }, [i18n.language]);

  const cronExpr = buildCron(frequency, {
    minute,
    hour,
    dow,
    dom,
    monthlyMode,
    nth,
  });
  const afterName = others.find((s) => s.id === afterId)?.name ?? "";
  const cronHuman = chained
    ? t("patchpilot.schedules.chain.summary", {
        name: afterName,
        count: Number(delay),
      })
    : humanizeCron(cronExpr);

  const hostList = hosts.data ?? [];
  const canSave =
    name.trim().length > 0 &&
    hostIds.length > 0 &&
    (!chained || afterId !== "");

  const toggleHost = (id: string) => {
    setHostIds((prev) =>
      prev.includes(id) ? prev.filter((h) => h !== id) : [...prev, id],
    );
  };

  // Hosts marked critical that this schedule would target — saving with any of
  // them prompts a one-time acknowledgement (scheduled runs are unchanged).
  const criticalSelected = hostList.filter(
    (h) => h.critical && hostIds.includes(h.id),
  );

  const doSave = () => {
    save.mutate(
      {
        id: schedule?.id,
        body: {
          name: name.trim(),
          cronExpr: chained ? "" : cronExpr,
          afterScheduleId: chained ? afterId : null,
          afterDelayMinutes: Number(delay),
          enabled: schedule?.enabled ?? true,
          suppressReboot,
          stopOnFailure,
          hostIds,
        },
      },
      {
        onSuccess: () => {
          setConfirmSave(false);
          toast(
            "success",
            isEdit
              ? t("patchpilot.schedules.saved")
              : t("patchpilot.schedules.created"),
          );
          onClose();
        },
        onError: (err) =>
          toast(
            "error",
            isApiError(err) ? err.message : t("common.unknownError"),
          ),
      },
    );
  };
  const submit = () =>
    criticalSelected.length > 0 ? setConfirmSave(true) : doSave();

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        wide
        title={
          isEdit
            ? t("patchpilot.schedules.editTitle")
            : t("patchpilot.schedules.add")
        }
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="primary"
              disabled={!canSave}
              loading={save.isPending}
              onClick={submit}
            >
              {isEdit ? t("common.save") : t("common.create")}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <Field label={t("patchpilot.schedules.form.name")}>
            {(p) => (
              <Input
                {...p}
                autoFocus
                value={name}
                onChange={(e) => setName(e.target.value)}
                placeholder={t("patchpilot.schedules.form.namePlaceholder")}
              />
            )}
          </Field>

          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t("patchpilot.schedules.chain.starts")}>
              {() => (
                <Select
                  value={chained ? "after" : "time"}
                  onValueChange={(v) => setChained(v === "after")}
                >
                  <SelectTrigger>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="time">
                      {t("patchpilot.schedules.chain.atTime")}
                    </SelectItem>
                    <SelectItem value="after" disabled={others.length === 0}>
                      {t("patchpilot.schedules.chain.afterOther")}
                    </SelectItem>
                  </SelectContent>
                </Select>
              )}
            </Field>
          </div>

          {chained && (
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label={t("patchpilot.schedules.chain.after")}>
                {() => (
                  <Select value={afterId} onValueChange={setAfterId}>
                    <SelectTrigger>
                      <SelectValue
                        placeholder={t("patchpilot.schedules.chain.pick")}
                      />
                    </SelectTrigger>
                    <SelectContent>
                      {others.map((o) => (
                        <SelectItem key={o.id} value={o.id}>
                          {o.name}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
              </Field>
              <Field
                label={t("patchpilot.schedules.chain.delay")}
                hint={t("patchpilot.schedules.chain.delayHint")}
              >
                {(p) => (
                  <Input
                    {...p}
                    type="number"
                    min={0}
                    max={720}
                    value={delay}
                    onChange={(e) =>
                      setDelay(clampField(e.target.value, 0, 720, 15))
                    }
                  />
                )}
              </Field>
            </div>
          )}

          {!chained && (
            <>
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={t("patchpilot.schedules.form.frequency")}>
                  {() => (
                    <Select
                      value={frequency}
                      onValueChange={(v) => setFrequency(v as Frequency)}
                    >
                      <SelectTrigger>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {FREQUENCIES.map((f) => (
                          <SelectItem key={f} value={f}>
                            {t(`patchpilot.schedules.freq.${f}`)}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  )}
                </Field>

                {frequency === "weekly" && (
                  <Field label={t("patchpilot.schedules.form.dayOfWeek")}>
                    {() => (
                      <Select value={dow} onValueChange={setDow}>
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {weekdayLabels.map((label, i) => (
                            <SelectItem key={i} value={String(i)}>
                              {label}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    )}
                  </Field>
                )}

                {frequency === "monthly" && (
                  <Field label={t("patchpilot.schedules.form.monthlyMode")}>
                    {() => (
                      <Select
                        value={monthlyMode}
                        onValueChange={(v) => setMonthlyMode(v as MonthlyMode)}
                      >
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectItem value="dom">
                            {t("patchpilot.schedules.form.monthlyModeDom")}
                          </SelectItem>
                          <SelectItem value="weekday">
                            {t("patchpilot.schedules.form.monthlyModeWeekday")}
                          </SelectItem>
                        </SelectContent>
                      </Select>
                    )}
                  </Field>
                )}
              </div>

              {frequency === "monthly" && monthlyMode === "dom" && (
                <Field
                  label={t("patchpilot.schedules.form.dayOfMonth")}
                  hint={t("patchpilot.schedules.form.dayOfMonthHint")}
                >
                  {(p) => (
                    <Input
                      {...p}
                      type="number"
                      min={1}
                      max={28}
                      value={dom}
                      onChange={(e) =>
                        setDom(clampField(e.target.value, 1, 28, 1))
                      }
                    />
                  )}
                </Field>
              )}

              {frequency === "monthly" && monthlyMode === "weekday" && (
                <div className="grid gap-4 sm:grid-cols-2">
                  <Field label={t("patchpilot.schedules.form.occurrence")}>
                    {() => (
                      <Select value={nth} onValueChange={setNth}>
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {OCCURRENCES.map((n) => (
                            <SelectItem key={n} value={n}>
                              {t(`patchpilot.schedules.occurrence.${n}`)}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    )}
                  </Field>
                  <Field label={t("patchpilot.schedules.form.dayOfWeek")}>
                    {() => (
                      <Select value={dow} onValueChange={setDow}>
                        <SelectTrigger>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {weekdayLabels.map((label, i) => (
                            <SelectItem key={i} value={String(i)}>
                              {label}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    )}
                  </Field>
                </div>
              )}

              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={t("patchpilot.schedules.form.minute")}>
                  {(p) => (
                    <Input
                      {...p}
                      type="number"
                      min={0}
                      max={59}
                      value={minute}
                      onChange={(e) =>
                        setMinute(clampField(e.target.value, 0, 59, 0))
                      }
                    />
                  )}
                </Field>
                {frequency !== "hourly" && (
                  <Field label={t("patchpilot.schedules.form.hour")}>
                    {(p) => (
                      <Input
                        {...p}
                        type="number"
                        min={0}
                        max={23}
                        value={hour}
                        onChange={(e) =>
                          setHour(clampField(e.target.value, 0, 23, 0))
                        }
                      />
                    )}
                  </Field>
                )}
              </div>
            </>
          )}

          <div className="bg-bg-subtle text-fg rounded-md px-3 py-2 text-sm">
            {t("patchpilot.schedules.form.cronPreview", { cron: cronHuman })}
          </div>

          <div className="space-y-2">
            <div className="text-fg flex items-baseline gap-2 text-sm font-medium">
              {t("patchpilot.schedules.form.hosts")}
              <span className="text-fg-muted text-xs font-normal">
                {t("patchpilot.schedules.form.selectHosts")}
              </span>
            </div>
            {hosts.isLoading ? (
              <p className="text-fg-subtle text-sm">{t("common.loading")}</p>
            ) : hostList.length === 0 ? (
              <p className="text-fg-subtle text-sm">
                {t("patchpilot.schedules.form.noHosts")}
              </p>
            ) : (
              <div className="flex flex-wrap gap-2">
                {hostList.map((host) => (
                  <HostChip
                    key={host.id}
                    host={host}
                    selected={hostIds.includes(host.id)}
                    onToggle={() => toggleHost(host.id)}
                  />
                ))}
              </div>
            )}
          </div>

          <label className="border-edge flex items-start gap-3 rounded-lg border px-3 py-2">
            <Switch
              checked={suppressReboot}
              onCheckedChange={setSuppressReboot}
              className="mt-0.5"
            />
            <span className="min-w-0">
              <span className="text-fg block text-sm font-medium">
                {t("patchpilot.schedules.form.suppressReboot")}
              </span>
              <span className="text-fg-subtle block text-xs">
                {t("patchpilot.schedules.form.suppressRebootHint")}
              </span>
            </span>
          </label>

          <label className="border-edge flex items-start gap-3 rounded-lg border px-3 py-2">
            <Switch
              checked={stopOnFailure}
              onCheckedChange={setStopOnFailure}
              className="mt-0.5"
            />
            <span className="min-w-0">
              <span className="text-fg block text-sm font-medium">
                {t("patchpilot.schedules.form.stopOnFailure")}
              </span>
              <span className="text-fg-subtle block text-xs">
                {t("patchpilot.schedules.form.stopOnFailureHint")}
              </span>
            </span>
          </label>
        </div>
      </DialogContent>
      <CriticalScheduleConfirm
        open={confirmSave}
        onOpenChange={setConfirmSave}
        hostNames={criticalSelected.map((h) => h.name)}
        loading={save.isPending}
        onConfirm={doSave}
      />
    </Dialog>
  );
}

function HostChip({
  host,
  selected,
  onToggle,
}: {
  host: PatchpilotHost;
  selected: boolean;
  onToggle: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onToggle}
      aria-pressed={selected}
      className={cn(
        "flex cursor-pointer flex-col items-start rounded-md border px-3 py-1 text-left transition-colors",
        selected
          ? "border-accent bg-accent-soft text-accent-soft-fg"
          : "border-edge bg-bg-subtle text-fg-muted hover:text-fg",
      )}
    >
      <span className="text-sm font-medium">{host.name}</span>
      <span className="font-mono text-xs">{host.hostname}</span>
    </button>
  );
}

// ---- cron helpers ----------------------------------------------------------

/** Best-effort plain-English summary; falls back to the raw expression. */
function humanizeCron(expr: string): string {
  try {
    return cronstrue.toString(expr, { use24HourTimeFormat: true });
  } catch {
    return expr;
  }
}

function buildCron(
  frequency: Frequency,
  parts: {
    minute: string;
    hour: string;
    dow: string;
    dom: string;
    monthlyMode: MonthlyMode;
    nth: string;
  },
): string {
  const m = parts.minute || "0";
  const h = parts.hour || "0";
  switch (frequency) {
    case "hourly":
      return `${m} * * * *`;
    case "daily":
      return `${m} ${h} * * *`;
    case "weekly":
      return `${m} ${h} * * ${parts.dow || "0"}`;
    case "monthly":
      if (parts.monthlyMode === "weekday") {
        const d = parts.dow || "0";
        // "6L" = last <weekday>, "6#1".."6#4" = first..fourth <weekday>.
        return parts.nth === "L"
          ? `${m} ${h} * * ${d}L`
          : `${m} ${h} * * ${d}#${parts.nth || "1"}`;
      }
      return `${m} ${h} ${parts.dom || "1"} * *`;
  }
}

type CronSeed = {
  frequency: Frequency;
  minute: string;
  hour: string;
  dow: string;
  dom: string;
  monthlyMode: MonthlyMode;
  nth: string;
};

const DEFAULT_SEED: CronSeed = {
  frequency: "daily",
  minute: "0",
  hour: "3",
  dow: "0",
  dom: "1",
  monthlyMode: "dom",
  nth: "1",
};

/** Parse a 5-field cron back into the structured editor inputs. */
function parseCron(expr: string | undefined): CronSeed {
  if (!expr) return DEFAULT_SEED;
  const fields = expr.trim().split(/\s+/);
  if (fields.length !== 5) return DEFAULT_SEED;
  const [min, hr, dom, mon, dow] = fields;
  const isNum = (v: string) => /^\d+$/.test(v);

  // Anything with lists/ranges/steps in month is beyond the builder's shape.
  if (mon !== "*") return DEFAULT_SEED;

  // Monthly nth-weekday extension: "6#1".."6#4" (first..fourth) or "6L" (last).
  const nthMatch = /^([0-6])#([1-4])$/.exec(dow);
  const lastMatch = /^([0-6])L$/.exec(dow);
  if (isNum(min) && isNum(hr) && dom === "*" && (nthMatch || lastMatch)) {
    const wd = nthMatch ? nthMatch[1] : lastMatch![1];
    const nth = nthMatch ? nthMatch[2] : "L";
    return {
      ...DEFAULT_SEED,
      frequency: "monthly",
      minute: min,
      hour: hr,
      dow: wd,
      monthlyMode: "weekday",
      nth,
    };
  }

  if (isNum(min) && hr === "*" && dom === "*" && dow === "*") {
    return { ...DEFAULT_SEED, frequency: "hourly", minute: min, hour: "0" };
  }
  if (isNum(min) && isNum(hr) && dow !== "*" && isNum(dow)) {
    return { ...DEFAULT_SEED, frequency: "weekly", minute: min, hour: hr, dow };
  }
  if (isNum(min) && isNum(hr) && dom !== "*" && isNum(dom)) {
    return {
      ...DEFAULT_SEED,
      frequency: "monthly",
      minute: min,
      hour: hr,
      dom,
    };
  }
  if (isNum(min) && isNum(hr) && dom === "*" && dow === "*") {
    return { ...DEFAULT_SEED, frequency: "daily", minute: min, hour: hr };
  }
  return DEFAULT_SEED;
}

function clampField(
  raw: string,
  min: number,
  max: number,
  fallback: number,
): string {
  if (raw === "") return "";
  const n = Number(raw);
  if (!Number.isFinite(n)) return String(fallback);
  return String(Math.max(min, Math.min(max, Math.trunc(n))));
}

/** Rebuild a full schedule input from an existing schedule, applying a patch. */
function scheduleToInput(
  schedule: PatchpilotSchedule,
  patch: { enabled?: boolean } = {},
) {
  return {
    name: schedule.name,
    cronExpr: schedule.cronExpr,
    afterScheduleId: schedule.afterScheduleId ?? null,
    afterDelayMinutes: schedule.afterDelayMinutes,
    hostIds: schedule.hostIds,
    enabled: patch.enabled ?? schedule.enabled,
    suppressReboot: schedule.suppressReboot,
    stopOnFailure: schedule.stopOnFailure,
  };
}
