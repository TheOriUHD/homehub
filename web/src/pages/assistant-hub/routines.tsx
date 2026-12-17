import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import ReactMarkdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { ChevronDown, MessageSquare, Pencil, Play, Plus, Repeat, Trash2 } from "lucide-react";
import { api, isApiError, unwrap, type ApiSchemas } from "@/lib/api";
import { proactiveFeedKey, useOpenProactive } from "@/lib/assistant-inbox";
import { cn, formatDateTime, formatRelative } from "@/lib/utils";
import { StatusText, type Tone } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Card } from "@/ui/card";
import { ConfirmDialog } from "@/ui/confirm";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Field } from "@/ui/field";
import { Input, Textarea } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { SkeletonRows } from "@/ui/skeleton";
import { EmptyState, ErrorState } from "@/ui/states";
import { Switch } from "@/ui/switch";
import { useToast } from "@/ui/toast";
import {
  defaultSchedule,
  describeSchedule,
  parseSchedule,
  scheduleCron,
  weekdayNames,
  type Preset,
  type ScheduleForm,
} from "./schedule";

type Routine = ApiSchemas["AssistantRoutine"];
type RunResult = ApiSchemas["AssistantProactiveEntry"];
const KEY = ["assistant", "routines"];

const statusTone: Record<Routine["lastStatus"], Tone> = { "": "neutral", ok: "success", failed: "danger", skipped: "warning" };

const capitalize = (s: string) => s.charAt(0).toLocaleUpperCase() + s.slice(1);

const browserZone = () => Intl.DateTimeFormat().resolvedOptions().timeZone;

/** Ideas for a first routine, as the person would ask. */
const IDEAS = ["weekly", "garbage", "updates"] as const;

export function RoutinesTab() {
  const { t } = useTranslation();
  const [editing, setEditing] = useState<Routine | "new" | null>(null);
  const [idea, setIdea] = useState<(typeof IDEAS)[number] | null>(null);
  const list = useQuery({
    queryKey: KEY,
    queryFn: async () => unwrap(await api.GET("/assistant/routines")),
  });

  if (list.isLoading) return <Card><SkeletonRows rows={3} className="p-4" /></Card>;
  if (list.isError) return <Card><ErrorState error={list.error} onRetry={() => void list.refetch()} /></Card>;
  const rows = list.data ?? [];

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <p className="text-fg-muted min-w-0 flex-[1_1_20rem] text-sm">{t("assistantHub.routines.intro")}</p>
        <Button variant="primary" size="sm" onClick={() => setEditing("new")}>
          <Plus className="size-4" />
          {t("assistantHub.routines.add")}
        </Button>
      </div>

      {rows.length === 0 ? (
        <Card>
          <EmptyState title={t("assistantHub.routines.emptyTitle")} body={t("assistantHub.routines.emptyBody")} />
          <div className="flex flex-wrap justify-center gap-2 px-4 pb-6">
            {IDEAS.map((id) => (
              <Button
                key={id}
                size="sm"
                variant="secondary"
                onClick={() => {
                  setIdea(id);
                  setEditing("new");
                }}
              >
                {t(`assistantHub.routines.ideas.${id}.name`)}
              </Button>
            ))}
          </div>
        </Card>
      ) : (
        <div className="grid items-start gap-3 lg:grid-cols-2">
          {rows.map((r) => (
            <RoutineCard key={r.id} routine={r} onEdit={() => setEditing(r)} />
          ))}
        </div>
      )}

      {editing && (
        <RoutineDialog
          routine={editing === "new" ? null : editing}
          idea={editing === "new" ? idea : null}
          onClose={() => {
            setEditing(null);
            setIdea(null);
          }}
        />
      )}
    </div>
  );
}

function RoutineCard({ routine: r, onEdit }: { routine: Routine; onEdit: () => void }) {
  const { t, i18n } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [confirm, setConfirm] = useState(false);
  const [showOutput, setShowOutput] = useState(false);
  const [result, setResult] = useState<RunResult | null>(null);

  const toggle = useMutation({
    mutationFn: async (enabled: boolean) =>
      unwrap(
        await api.PUT("/assistant/routines/{id}", {
          params: { path: { id: r.id } },
          body: { name: r.name, prompt: r.prompt, schedule: r.schedule, timezone: r.timezone, enabled },
        }),
      ),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: KEY }),
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });
  const run = useMutation({
    mutationFn: async () =>
      unwrap(await api.POST("/assistant/routines/{id}/run", { params: { path: { id: r.id } } })),
    onSuccess: (entry) => {
      setResult(entry);
      void queryClient.invalidateQueries({ queryKey: KEY });
      void queryClient.invalidateQueries({ queryKey: proactiveFeedKey });
    },
    onError: (err) => toast("error", t("assistantHub.routines.runFailed"), isApiError(err) ? err.message : undefined),
  });
  const del = useMutation({
    mutationFn: async () => unwrap(await api.DELETE("/assistant/routines/{id}", { params: { path: { id: r.id } } })),
    onSuccess: () => {
      setConfirm(false);
      void queryClient.invalidateQueries({ queryKey: KEY });
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  const zone = r.timezone && r.timezone !== browserZone() ? r.timezone : null;

  return (
    <Card className={cn(!r.enabled && "opacity-80")}>
      <div className="flex items-start gap-3 px-4 pt-3">
        <Repeat className={cn("mt-1 size-4 shrink-0", r.enabled ? "text-accent" : "text-fg-subtle")} />
        <div className="min-w-0 flex-1">
          <h3 className="text-fg truncate text-base font-semibold">{r.name}</h3>
          <p className="text-fg-muted text-sm">
            {capitalize(describeSchedule(r.schedule, t, i18n.language))}
            {zone && <span className="text-fg-subtle"> ({zone})</span>}
          </p>
        </div>
        <Switch
          checked={r.enabled}
          disabled={toggle.isPending}
          onCheckedChange={(v) => toggle.mutate(v)}
          aria-label={r.enabled ? t("assistantHub.routines.disable") : t("assistantHub.routines.enable")}
          className="mt-1"
        />
      </div>

      <p className="text-fg mx-4 mt-2 line-clamp-3 text-sm break-words whitespace-pre-wrap">{r.prompt}</p>

      <dl className="text-fg-muted grid gap-x-4 gap-y-1 px-4 py-3 text-xs sm:grid-cols-2">
        <div>
          <dt className="text-fg-subtle">{t("assistantHub.routines.nextRun")}</dt>
          <dd className="text-fg">
            {r.enabled && r.nextRunAt ? (
              <>
                {formatDateTime(r.nextRunAt)} <span className="text-fg-muted">({formatRelative(r.nextRunAt)})</span>
              </>
            ) : (
              t("assistantHub.routines.paused")
            )}
          </dd>
        </div>
        <div>
          <dt className="text-fg-subtle">{t("assistantHub.routines.lastRun")}</dt>
          <dd>
            {r.lastRunAt ? (
              <StatusText tone={statusTone[r.lastStatus]} className="text-fg">
                {t(`assistantHub.routines.status.${r.lastStatus || "none"}`)} · {formatRelative(r.lastRunAt)}
              </StatusText>
            ) : (
              <span className="text-fg">{t("assistantHub.routines.neverRun")}</span>
            )}
          </dd>
        </div>
      </dl>

      {r.lastOutput && (
        <div className="border-edge border-t">
          <button
            type="button"
            onClick={() => setShowOutput((v) => !v)}
            aria-expanded={showOutput}
            className="text-fg-muted hover:text-fg flex w-full cursor-pointer items-center gap-1.5 px-4 py-2 text-xs transition-colors"
          >
            <ChevronDown className={cn("size-3.5 transition-transform", !showOutput && "-rotate-90")} />
            {t("assistantHub.routines.lastOutput")}
          </button>
          {showOutput && (
            <div className="text-fg max-h-64 overflow-y-auto px-4 pb-3 text-sm break-words">
              <Markdown text={r.lastOutput} />
            </div>
          )}
        </div>
      )}

      <div className="border-edge flex flex-wrap items-center gap-1 border-t px-2 py-1.5">
        <Button size="sm" variant="ghost" loading={run.isPending} onClick={() => run.mutate()}>
          {!run.isPending && <Play className="size-4" />}
          {run.isPending ? t("assistantHub.routines.running") : t("assistantHub.routines.runNow")}
        </Button>
        <Button size="sm" variant="ghost" onClick={onEdit}>
          <Pencil className="size-4" />
          {t("common.edit")}
        </Button>
        <Button size="sm" variant="danger-ghost" className="ml-auto" onClick={() => setConfirm(true)}>
          <Trash2 className="size-4" />
          {t("common.delete")}
        </Button>
      </div>

      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={t("assistantHub.routines.deleteTitle", { name: r.name })}
        body={t("assistantHub.routines.deleteBody")}
        confirmLabel={t("common.delete")}
        loading={del.isPending}
        onConfirm={() => del.mutate()}
      />
      {result && <RunResultDialog routine={r} result={result} onClose={() => setResult(null)} />}
    </Card>
  );
}

function Markdown({ text }: { text: string }) {
  return (
    <div className="space-y-2 [&_a]:text-accent [&_li]:ml-4 [&_ol]:list-decimal [&_ul]:list-disc">
      <ReactMarkdown remarkPlugins={[remarkGfm]}>{text}</ReactMarkdown>
    </div>
  );
}

function RunResultDialog({ routine, result, onClose }: { routine: Routine; result: RunResult; onClose: () => void }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const openEntry = useOpenProactive();
  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        wide
        title={result.title || routine.name}
        description={t("assistantHub.routines.ranAt", { when: formatDateTime(result.sentAt) })}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.close")}
            </Button>
            {result.conversation && (
              <Button
                variant="primary"
                onClick={() => {
                  openEntry(result.conversation);
                  onClose();
                  void navigate({ to: "/assistant" });
                }}
              >
                <MessageSquare className="size-4" />
                {t("assistantHub.routines.openChat")}
              </Button>
            )}
          </>
        }
      >
        <div className="text-fg max-h-[50vh] overflow-y-auto text-sm break-words">
          {result.text ? <Markdown text={result.text} /> : <p className="text-fg-muted">{t("assistantHub.routines.noOutput")}</p>}
        </div>
      </DialogContent>
    </Dialog>
  );
}

/* ---- editor ----------------------------------------------------------------- */

const PRESETS: Preset[] = ["daily", "weekdays", "weekly", "monthly", "custom"];

function RoutineDialog({
  routine,
  idea,
  onClose,
}: {
  routine: Routine | null;
  idea: (typeof IDEAS)[number] | null;
  onClose: () => void;
}) {
  const { t, i18n } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [name, setName] = useState(routine?.name ?? (idea ? t(`assistantHub.routines.ideas.${idea}.name`) : ""));
  const [prompt, setPrompt] = useState(routine?.prompt ?? (idea ? t(`assistantHub.routines.ideas.${idea}.prompt`) : ""));
  const [schedule, setSchedule] = useState<ScheduleForm>(() => {
    if (routine) return parseSchedule(routine.schedule);
    if (idea === "weekly") return { ...defaultSchedule(), preset: "weekly", weekday: 0, time: "18:00" };
    if (idea === "garbage") return { ...defaultSchedule(), preset: "daily", time: "19:00" };
    if (idea === "updates") return { ...defaultSchedule(), preset: "weekly", weekday: 6, time: "10:00" };
    return defaultSchedule();
  });
  const [timezone, setTimezone] = useState(routine?.timezone || browserZone());
  const [enabled, setEnabled] = useState(routine?.enabled ?? true);
  const [error, setError] = useState<string | null>(null);
  const set = (patch: Partial<ScheduleForm>) => setSchedule((cur) => ({ ...cur, ...patch }));
  const days = weekdayNames(i18n.language);
  const zones = useMemo(() => {
    try {
      return Intl.supportedValuesOf("timeZone");
    } catch {
      return [];
    }
  }, []);

  const cron = scheduleCron(schedule);
  const save = useMutation({
    mutationFn: async () => {
      const body = { name: name.trim(), prompt: prompt.trim(), schedule: cron, timezone: timezone.trim(), enabled };
      return routine
        ? unwrap(await api.PUT("/assistant/routines/{id}", { params: { path: { id: routine.id } }, body }))
        : unwrap(await api.POST("/assistant/routines", { body }));
    },
    onSuccess: () => {
      toast("success", t("assistantHub.routines.saved"));
      void queryClient.invalidateQueries({ queryKey: KEY });
      onClose();
    },
    onError: (err) => setError(isApiError(err) ? err.message : t("common.unknownError")),
  });

  const valid = name.trim() && prompt.trim() && cron.split(" ").length === 5;

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        wide
        title={routine ? t("assistantHub.routines.editTitle") : t("assistantHub.routines.addTitle")}
        description={t("assistantHub.routines.editBody")}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" loading={save.isPending} disabled={!valid} onClick={() => save.mutate()}>
              {t("common.save")}
            </Button>
          </>
        }
      >
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (valid) save.mutate();
          }}
        >
          <Field label={t("assistantHub.routines.name")}>
            {(p) => <Input {...p} autoFocus maxLength={80} value={name} onChange={(e) => setName(e.target.value)} />}
          </Field>
          <Field label={t("assistantHub.routines.prompt")} hint={t("assistantHub.routines.promptHint")}>
            {(p) => (
              <Textarea {...p} rows={4} maxLength={2000} value={prompt} onChange={(e) => setPrompt(e.target.value)} />
            )}
          </Field>

          <div className="border-edge space-y-3 rounded-lg border p-3">
            <p className="text-fg text-sm font-medium">{t("assistantHub.routines.when.title")}</p>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={t("assistantHub.routines.repeat")}>
                {(p) => (
                  <Select
                    value={schedule.preset}
                    onValueChange={(v) => set({ preset: v as Preset, cron: v === "custom" ? cron : schedule.cron })}
                  >
                    <SelectTrigger id={p.id}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {PRESETS.map((x) => (
                        <SelectItem key={x} value={x}>
                          {t(`assistantHub.routines.presets.${x}`)}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                )}
              </Field>
              {schedule.preset !== "custom" && (
                <Field label={t("assistantHub.routines.time")}>
                  {(p) => (
                    <Input {...p} type="time" value={schedule.time} onChange={(e) => set({ time: e.target.value })} />
                  )}
                </Field>
              )}
              {schedule.preset === "weekly" && (
                <Field label={t("assistantHub.routines.weekday")}>
                  {(p) => (
                    <Select value={String(schedule.weekday)} onValueChange={(v) => set({ weekday: Number(v) })}>
                      <SelectTrigger id={p.id}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {/* Monday first, as calendars here are read. */}
                        {[1, 2, 3, 4, 5, 6, 0].map((d) => (
                          <SelectItem key={d} value={String(d)}>
                            {days[d]}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  )}
                </Field>
              )}
              {schedule.preset === "monthly" && (
                <Field label={t("assistantHub.routines.monthDay")} hint={t("assistantHub.routines.monthDayHint")}>
                  {(p) => (
                    <Input
                      {...p}
                      type="number"
                      min={1}
                      max={31}
                      value={schedule.monthDay}
                      onChange={(e) => set({ monthDay: Math.min(31, Math.max(1, Number(e.target.value) || 1)) })}
                    />
                  )}
                </Field>
              )}
              {schedule.preset === "custom" && (
                <Field label={t("assistantHub.routines.cron")} hint={t("assistantHub.routines.cronHint")}>
                  {(p) => (
                    <Input
                      {...p}
                      className="font-mono"
                      value={schedule.cron}
                      placeholder="0 18 * * 0"
                      onChange={(e) => set({ cron: e.target.value })}
                    />
                  )}
                </Field>
              )}
            </div>
            <Field label={t("assistantHub.routines.timezone")} hint={t("assistantHub.routines.timezoneHint")}>
              {(p) => (
                <>
                  <Input
                    {...p}
                    list="hh-routine-zones"
                    maxLength={64}
                    value={timezone}
                    onChange={(e) => setTimezone(e.target.value)}
                  />
                  <datalist id="hh-routine-zones">
                    {zones.map((z) => (
                      <option key={z} value={z} />
                    ))}
                  </datalist>
                </>
              )}
            </Field>
            <p className="text-fg-muted text-xs">
              {t("assistantHub.routines.preview", { when: describeSchedule(cron, t, i18n.language) })}
            </p>
          </div>

          <label className="text-fg flex items-center gap-2 text-sm">
            <Switch checked={enabled} onCheckedChange={setEnabled} />
            {t("assistantHub.routines.enabledLabel")}
          </label>
          {error && (
            <p role="alert" className="text-danger text-sm">
              {error}
            </p>
          )}
          <button type="submit" hidden />
        </form>
      </DialogContent>
    </Dialog>
  );
}
