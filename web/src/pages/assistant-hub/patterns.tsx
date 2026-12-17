import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import { BellRing, CalendarDays, CalendarSync, Check, Clock, MapPin, Pencil, Plus, Sparkles, Trash2, X } from "lucide-react";
import { api, isApiError, unwrap, type ApiSchemas } from "@/lib/api";
import { cn, formatDateTime } from "@/lib/utils";
import { useCalendars } from "@/pages/calendar/shared";
import { Badge } from "@/ui/badge";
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

type RawPattern = ApiSchemas["AssistantEventPattern"];
// The schema's allOf leaves the always-present fields optional in TS; the
// server always sends them, this just says so once.
type Pattern = RawPattern & {
  matchTerms: string[];
  durationMin: number;
  allDay: boolean;
  location: string;
  notes: string;
  reminderMin: number[];
  followUpMode: NonNullable<RawPattern["followUpMode"]>;
};
const normalize = (p: RawPattern): Pattern => ({
  ...p,
  matchTerms: p.matchTerms ?? [],
  durationMin: p.durationMin ?? 0,
  allDay: p.allDay ?? false,
  location: p.location ?? "",
  notes: p.notes ?? "",
  reminderMin: p.reminderMin ?? [],
  followUpMode: p.followUpMode ?? "off",
});
type PatternInput = ApiSchemas["AssistantEventPatternInput"];
type Mode = NonNullable<PatternInput["followUpMode"]>;
const KEY = ["assistant", "patterns"];
const NO_CALENDAR = "none";

/** "1 h 30 min", "45 min", "2 days". */
export function minutesText(t: TFunction, min: number): string {
  if (min === 0) return t("assistantHub.units.atStart");
  if (min % 1440 === 0) return t("assistantHub.units.days", { count: min / 1440 });
  if (min % 60 === 0) return t("assistantHub.units.hours", { count: min / 60 });
  if (min > 60) return t("assistantHub.units.hoursMinutes", { h: Math.floor(min / 60), m: min % 60 });
  return t("assistantHub.units.minutes", { count: min });
}

/** "4 to 6 weeks", "every 10 days". */
function intervalText(t: TFunction, lo: number, hi: number): string {
  const weeks = lo % 7 === 0 && hi % 7 === 0;
  const unit = weeks ? "weeks" : "days";
  const a = weeks ? lo / 7 : lo;
  const b = weeks ? hi / 7 : hi;
  return a === b
    ? t(`assistantHub.patterns.every.${unit}`, { count: a })
    : t(`assistantHub.patterns.between.${unit}`, { lo: a, hi: b });
}

function dateOnly(iso: string): string {
  return new Date(iso).toLocaleDateString(document.documentElement.lang || undefined, { dateStyle: "medium" });
}

function inputOf(p: Pattern): PatternInput {
  return {
    name: p.name,
    matchTerms: p.matchTerms,
    title: p.title,
    durationMin: p.durationMin,
    allDay: p.allDay,
    location: p.location,
    notes: p.notes,
    calendarId: p.calendarId,
    reminderMin: p.reminderMin,
    followUpMinDays: p.followUpMinDays,
    followUpMaxDays: p.followUpMaxDays,
    followUpMode: p.followUpMode,
  };
}

export function PatternsTab() {
  const { t } = useTranslation();
  const [editing, setEditing] = useState<Pattern | "new" | null>(null);
  const list = useQuery({
    queryKey: KEY,
    queryFn: async () => unwrap(await api.GET("/assistant/patterns")),
  });

  if (list.isLoading) return <Card><SkeletonRows rows={4} className="p-4" /></Card>;
  if (list.isError) return <Card><ErrorState error={list.error} onRetry={() => void list.refetch()} /></Card>;
  const rows = (list.data ?? []).map(normalize);
  const learned = rows.filter((p) => !p.confirmed);
  const kept = rows.filter((p) => p.confirmed);

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <p className="text-fg-muted min-w-0 flex-[1_1_20rem] text-sm">{t("assistantHub.patterns.intro")}</p>
        <Button variant="primary" size="sm" onClick={() => setEditing("new")}>
          <Plus className="size-4" />
          {t("assistantHub.patterns.add")}
        </Button>
      </div>

      {rows.length === 0 && (
        <Card>
          <EmptyState title={t("assistantHub.patterns.emptyTitle")} body={t("assistantHub.patterns.emptyBody")} />
        </Card>
      )}

      {learned.length > 0 && (
        <section className="space-y-2">
          <h2 className="text-fg flex items-center gap-2 text-sm font-semibold">
            <Sparkles className="text-warning size-4" />
            {t("assistantHub.patterns.learnedTitle")}
          </h2>
          <p className="text-fg-muted text-xs">{t("assistantHub.patterns.learnedBody")}</p>
          <div className="grid items-start gap-3 lg:grid-cols-2">
            {learned.map((p) => (
              <PatternCard key={p.id} pattern={p} onEdit={() => setEditing(p)} />
            ))}
          </div>
        </section>
      )}

      {kept.length > 0 && (
        <div className="grid items-start gap-3 lg:grid-cols-2">
          {kept.map((p) => (
            <PatternCard key={p.id} pattern={p} onEdit={() => setEditing(p)} />
          ))}
        </div>
      )}

      {editing && (
        <PatternDialog pattern={editing === "new" ? null : editing} onClose={() => setEditing(null)} />
      )}
    </div>
  );
}

function PatternCard({ pattern: p, onEdit }: { pattern: Pattern; onEdit: () => void }) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const calendars = useCalendars();
  const [confirm, setConfirm] = useState(false);
  const calendar = calendars.data?.find((c) => c.id === p.calendarId);

  const keep = useMutation({
    mutationFn: async () =>
      unwrap(await api.PUT("/assistant/patterns/{id}", { params: { path: { id: p.id } }, body: inputOf(p) })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: KEY }),
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });
  const del = useMutation({
    mutationFn: async () => unwrap(await api.DELETE("/assistant/patterns/{id}", { params: { path: { id: p.id } } })),
    onSuccess: () => {
      setConfirm(false);
      void queryClient.invalidateQueries({ queryKey: KEY });
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  const hasWindow = p.followUpMinDays != null && p.followUpMaxDays != null;
  const now = Date.now();
  const due = p.nextDueFrom && p.nextDueUntil && p.followUpMode !== "off";
  const overdue = due && new Date(p.nextDueUntil!).getTime() < now;
  const inWindow = due && !overdue && new Date(p.nextDueFrom!).getTime() <= now;

  return (
    <Card className={cn("overflow-hidden", !p.confirmed && "border-warning/60")}>
      <div className="flex items-start gap-3 px-4 pt-3">
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <h3 className="text-fg truncate text-base font-semibold">{p.name}</h3>
            {!p.confirmed ? (
              <Badge tone="warning">{t("assistantHub.patterns.learned")}</Badge>
            ) : p.source === "assistant" ? (
              <Badge tone="info">{t("assistantHub.patterns.fromChat")}</Badge>
            ) : null}
          </div>
          <p className="text-fg-muted truncate text-sm">
            {p.title !== p.name ? t("assistantHub.patterns.booksAs", { title: p.title }) : t("assistantHub.patterns.booksSame")}
          </p>
        </div>
        {p.confirmed && (
          <div className="flex shrink-0 gap-0.5">
            <Button size="icon" variant="ghost" className="size-7" aria-label={t("common.edit")} onClick={onEdit}>
              <Pencil className="size-4" />
            </Button>
            <Button
              size="icon"
              variant="danger-ghost"
              className="size-7"
              aria-label={t("common.delete")}
              onClick={() => setConfirm(true)}
            >
              <Trash2 className="size-4" />
            </Button>
          </div>
        )}
      </div>

      <dl className="grid gap-x-4 gap-y-1.5 px-4 py-3 text-sm sm:grid-cols-2">
        <Detail icon={Clock} label={t("assistantHub.patterns.duration")}>
          {p.allDay ? t("assistantHub.patterns.allDay") : p.durationMin > 0 ? minutesText(t, p.durationMin) : t("common.none")}
        </Detail>
        <Detail icon={MapPin} label={t("assistantHub.patterns.location")}>
          {p.location || t("common.none")}
        </Detail>
        <Detail icon={CalendarDays} label={t("assistantHub.patterns.calendar")}>
          {calendar ? (
            <span className="inline-flex min-w-0 items-center gap-1.5">
              <span aria-hidden className="size-2 shrink-0 rounded-sm" style={{ background: calendar.color }} />
              <span className="truncate">{calendar.name}</span>
            </span>
          ) : (
            t("assistantHub.patterns.defaultCalendar")
          )}
        </Detail>
        <Detail icon={BellRing} label={t("assistantHub.patterns.reminders")}>
          {p.reminderMin.length > 0
            ? p.reminderMin
                .slice()
                .sort((a, b) => b - a)
                .map((m) => (m === 0 ? t("assistantHub.units.atStart") : t("assistantHub.units.before", { span: minutesText(t, m) })))
                .join(", ")
            : t("common.none")}
        </Detail>
        <Detail icon={CalendarSync} label={t("assistantHub.patterns.followUp")} wide>
          {p.followUpMode === "off" || !hasWindow
            ? t("assistantHub.patterns.followUpOff")
            : t(`assistantHub.patterns.mode.${p.followUpMode}`, {
                interval: intervalText(t, p.followUpMinDays!, p.followUpMaxDays!),
              })}
        </Detail>
      </dl>

      {(p.matchTerms.length > 0 || p.occurrences > 0) && (
        <div className="flex flex-wrap items-center gap-1.5 px-4 pb-3">
          {p.matchTerms.map((term) => (
            <Badge key={term}>{term}</Badge>
          ))}
          {p.occurrences > 0 && (
            <span className="text-fg-subtle text-xs">
              {p.lastOccurrence
                ? t("assistantHub.patterns.seen", { count: p.occurrences, last: dateOnly(p.lastOccurrence) })
                : t("assistantHub.patterns.seenCount", { count: p.occurrences })}
            </span>
          )}
        </div>
      )}

      {due && (
        <div
          className={cn(
            "border-edge flex items-center gap-2 border-t px-4 py-2 text-xs",
            overdue ? "text-warning" : inWindow ? "text-accent" : "text-fg-muted",
          )}
        >
          <CalendarSync className="size-3.5 shrink-0" />
          {overdue
            ? t("assistantHub.patterns.overdue", { date: dateOnly(p.nextDueUntil!) })
            : dateOnly(p.nextDueFrom!) === dateOnly(p.nextDueUntil!)
              ? t("assistantHub.patterns.nextOn", { date: dateOnly(p.nextDueFrom!) })
              : t("assistantHub.patterns.nextWindow", { from: dateOnly(p.nextDueFrom!), until: dateOnly(p.nextDueUntil!) })}
        </div>
      )}

      {!p.confirmed && (
        <div className="border-edge bg-warning-soft/40 flex flex-wrap items-center gap-2 border-t px-4 py-2">
          <p className="text-fg-muted min-w-0 flex-[1_1_12rem] text-xs">{t("assistantHub.patterns.learnedQuestion")}</p>
          <Button size="sm" variant="primary" loading={keep.isPending} onClick={() => keep.mutate()}>
            <Check className="size-4" />
            {t("assistantHub.patterns.keep")}
          </Button>
          <Button size="sm" variant="secondary" onClick={onEdit}>
            <Pencil className="size-4" />
            {t("common.edit")}
          </Button>
          <Button size="sm" variant="danger-ghost" onClick={() => setConfirm(true)}>
            <X className="size-4" />
            {t("common.delete")}
          </Button>
        </div>
      )}

      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={t("assistantHub.patterns.deleteTitle", { name: p.name })}
        body={t("assistantHub.patterns.deleteBody")}
        confirmLabel={t("common.delete")}
        loading={del.isPending}
        onConfirm={() => del.mutate()}
      />
    </Card>
  );
}

function Detail({
  icon: Icon,
  label,
  wide,
  children,
}: {
  icon: typeof Clock;
  label: string;
  wide?: boolean;
  children: React.ReactNode;
}) {
  return (
    <div className={cn("flex min-w-0 items-start gap-2", wide && "sm:col-span-2")}>
      <Icon className="text-fg-subtle mt-0.5 size-4 shrink-0" aria-hidden />
      <dt className="sr-only">{label}</dt>
      <dd className="text-fg min-w-0 break-words">{children}</dd>
    </div>
  );
}

/* ---- editor ----------------------------------------------------------------- */

const REMINDER_CHOICES = [0, 5, 10, 15, 30, 60, 120, 1440, 2880, 10080];

type Form = {
  name: string;
  terms: string;
  title: string;
  hours: string;
  minutes: string;
  allDay: boolean;
  location: string;
  notes: string;
  calendarId: string;
  reminders: number[];
  mode: Mode;
  unit: "days" | "weeks";
  lo: string;
  hi: string;
};

function formOf(p: Pattern | null): Form {
  const lo = p?.followUpMinDays;
  const hi = p?.followUpMaxDays;
  const weeks = lo != null && hi != null ? lo % 7 === 0 && hi % 7 === 0 : true;
  return {
    name: p?.name ?? "",
    terms: (p?.matchTerms ?? []).join(", "),
    title: p?.title ?? "",
    hours: p ? String(Math.floor(p.durationMin / 60)) : "1",
    minutes: p ? String(p.durationMin % 60) : "0",
    allDay: p?.allDay ?? false,
    location: p?.location ?? "",
    notes: p?.notes ?? "",
    calendarId: p?.calendarId ?? NO_CALENDAR,
    reminders: p?.reminderMin ?? [],
    mode: p?.followUpMode ?? "off",
    unit: weeks ? "weeks" : "days",
    lo: lo != null ? String(weeks ? lo / 7 : lo) : "",
    hi: hi != null ? String(weeks ? hi / 7 : hi) : "",
  };
}

function PatternDialog({ pattern, onClose }: { pattern: Pattern | null; onClose: () => void }) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const calendars = useCalendars();
  const [f, setF] = useState<Form>(() => formOf(pattern));
  const [error, setError] = useState<string | null>(null);
  const set = (patch: Partial<Form>) => setF((cur) => ({ ...cur, ...patch }));

  const writable = (calendars.data ?? []).filter(
    (c) => c.kind !== "trash" && (!c.readOnly || c.id === pattern?.calendarId),
  );

  const save = useMutation({
    mutationFn: async (body: PatternInput) =>
      pattern
        ? unwrap(await api.PUT("/assistant/patterns/{id}", { params: { path: { id: pattern.id } }, body }))
        : unwrap(await api.POST("/assistant/patterns", { body })),
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: KEY });
      toast("success", t("assistantHub.patterns.saved"));
      onClose();
    },
    onError: (err) => setError(isApiError(err) ? err.message : t("common.unknownError")),
  });

  const submit = () => {
    setError(null);
    const mult = f.unit === "weeks" ? 7 : 1;
    const lo = f.lo.trim() ? Math.round(Number(f.lo) * mult) : undefined;
    const hi = f.hi.trim() ? Math.round(Number(f.hi) * mult) : lo;
    const duration = f.allDay ? 0 : (Number(f.hours) || 0) * 60 + (Number(f.minutes) || 0);
    save.mutate({
      name: f.name.trim(),
      title: f.title.trim() || f.name.trim(),
      matchTerms: f.terms
        .split(",")
        .map((s) => s.trim())
        .filter(Boolean),
      durationMin: duration,
      allDay: f.allDay,
      location: f.location.trim(),
      notes: f.notes.trim(),
      calendarId: f.calendarId === NO_CALENDAR ? undefined : f.calendarId,
      reminderMin: f.reminders,
      followUpMode: f.mode,
      followUpMinDays: lo,
      followUpMaxDays: hi ?? lo,
    });
  };

  const windowNeeded = f.mode !== "off" && !f.lo.trim();

  return (
    <Dialog open onOpenChange={(o) => !o && onClose()}>
      <DialogContent
        wide
        title={pattern ? t("assistantHub.patterns.editTitle") : t("assistantHub.patterns.addTitle")}
        description={t("assistantHub.patterns.editBody")}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="primary"
              loading={save.isPending}
              disabled={!f.name.trim() || windowNeeded}
              onClick={submit}
            >
              {pattern && !pattern.confirmed ? t("assistantHub.patterns.saveKeep") : t("common.save")}
            </Button>
          </>
        }
      >
        <form
          className="space-y-4"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={t("assistantHub.patterns.name")} hint={t("assistantHub.patterns.nameHint")}>
              {(p) => <Input {...p} autoFocus maxLength={80} value={f.name} onChange={(e) => set({ name: e.target.value })} />}
            </Field>
            <Field label={t("assistantHub.patterns.eventTitle")} hint={t("assistantHub.patterns.eventTitleHint")}>
              {(p) => (
                <Input
                  {...p}
                  maxLength={200}
                  value={f.title}
                  placeholder={f.name}
                  onChange={(e) => set({ title: e.target.value })}
                />
              )}
            </Field>
          </div>
          <Field label={t("assistantHub.patterns.terms")} hint={t("assistantHub.patterns.termsHint")} optional={t("common.optional")}>
            {(p) => <Input {...p} value={f.terms} onChange={(e) => set({ terms: e.target.value })} />}
          </Field>

          <div className="grid gap-3 sm:grid-cols-2">
            <div className="space-y-1">
              <p className="text-fg text-sm font-medium">{t("assistantHub.patterns.duration")}</p>
              <div className="flex items-center gap-2">
                <Input
                  type="number"
                  min={0}
                  max={168}
                  aria-label={t("assistantHub.patterns.hours")}
                  className="w-16"
                  disabled={f.allDay}
                  value={f.hours}
                  onChange={(e) => set({ hours: e.target.value })}
                />
                <span className="text-fg-muted text-sm">{t("assistantHub.patterns.hoursShort")}</span>
                <Input
                  type="number"
                  min={0}
                  max={59}
                  step={5}
                  aria-label={t("assistantHub.patterns.minutes")}
                  className="w-16"
                  disabled={f.allDay}
                  value={f.minutes}
                  onChange={(e) => set({ minutes: e.target.value })}
                />
                <span className="text-fg-muted text-sm">{t("assistantHub.patterns.minutesShort")}</span>
                <label className="text-fg ml-auto flex items-center gap-2 text-sm">
                  <Switch checked={f.allDay} onCheckedChange={(v) => set({ allDay: v })} />
                  {t("assistantHub.patterns.allDay")}
                </label>
              </div>
            </div>
            <Field label={t("assistantHub.patterns.calendar")}>
              {(p) => (
                <Select value={f.calendarId} onValueChange={(v) => set({ calendarId: v })}>
                  <SelectTrigger id={p.id}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value={NO_CALENDAR}>{t("assistantHub.patterns.defaultCalendar")}</SelectItem>
                    {writable.map((c) => (
                      <SelectItem key={c.id} value={c.id}>
                        {c.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              )}
            </Field>
          </div>

          <Field label={t("assistantHub.patterns.location")} optional={t("common.optional")}>
            {(p) => <Input {...p} maxLength={300} value={f.location} onChange={(e) => set({ location: e.target.value })} />}
          </Field>
          <Field label={t("assistantHub.patterns.notes")} optional={t("common.optional")}>
            {(p) => <Textarea {...p} rows={2} maxLength={2000} value={f.notes} onChange={(e) => set({ notes: e.target.value })} />}
          </Field>

          <div className="space-y-1.5">
            <p className="text-fg text-sm font-medium">{t("assistantHub.patterns.reminders")}</p>
            <div className="flex flex-wrap gap-1.5">
              {REMINDER_CHOICES.map((m) => {
                const on = f.reminders.includes(m);
                const full = !on && f.reminders.length >= 5;
                return (
                  <button
                    key={m}
                    type="button"
                    aria-pressed={on}
                    disabled={full}
                    onClick={() =>
                      set({ reminders: on ? f.reminders.filter((x) => x !== m) : [...f.reminders, m].sort((a, b) => a - b) })
                    }
                    className={cn(
                      "h-7 cursor-pointer rounded-md border px-2 text-xs transition-colors disabled:cursor-not-allowed disabled:opacity-40",
                      on
                        ? "border-accent bg-accent-soft text-accent-soft-fg"
                        : "border-edge text-fg-muted hover:text-fg hover:border-edge-strong",
                    )}
                  >
                    {m === 0 ? t("assistantHub.units.atStart") : t("assistantHub.units.before", { span: minutesText(t, m) })}
                  </button>
                );
              })}
            </div>
          </div>

          <div className="border-edge space-y-3 rounded-lg border p-3">
            <div>
              <p className="text-fg text-sm font-medium">{t("assistantHub.patterns.followUp")}</p>
              <p className="text-fg-muted text-xs">{t("assistantHub.patterns.followUpHint")}</p>
            </div>
            <div role="radiogroup" className="border-edge flex w-fit overflow-hidden rounded-md border">
              {(["off", "suggest", "book"] as Mode[]).map((m) => (
                <button
                  key={m}
                  type="button"
                  role="radio"
                  aria-checked={f.mode === m}
                  onClick={() => set({ mode: m })}
                  className={cn(
                    "border-edge h-7 cursor-pointer border-l px-3 text-xs transition-colors first:border-l-0",
                    f.mode === m ? "bg-accent text-accent-fg" : "text-fg-muted hover:text-fg hover:bg-surface-hover",
                  )}
                >
                  {t(`assistantHub.patterns.modeName.${m}`)}
                </button>
              ))}
            </div>
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <span className="text-fg-muted">{t("assistantHub.patterns.nextAfter")}</span>
              <Input
                type="number"
                min={1}
                aria-label={t("assistantHub.patterns.earliest")}
                className="w-16"
                value={f.lo}
                onChange={(e) => set({ lo: e.target.value })}
              />
              <span className="text-fg-muted">{t("assistantHub.patterns.to")}</span>
              <Input
                type="number"
                min={1}
                aria-label={t("assistantHub.patterns.latest")}
                className="w-16"
                value={f.hi}
                placeholder={f.lo}
                onChange={(e) => set({ hi: e.target.value })}
              />
              <Select value={f.unit} onValueChange={(v) => set({ unit: v as Form["unit"] })}>
                <SelectTrigger className="w-28" aria-label={t("assistantHub.patterns.unit")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="weeks">{t("assistantHub.patterns.unitWeeks")}</SelectItem>
                  <SelectItem value="days">{t("assistantHub.patterns.unitDays")}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            {windowNeeded && <p className="text-warning text-xs">{t("assistantHub.patterns.windowNeeded")}</p>}
            {f.mode === "book" && <p className="text-fg-muted text-xs">{t("assistantHub.patterns.bookHint")}</p>}
          </div>

          {pattern?.lastOccurrence && (
            <p className="text-fg-subtle text-xs">
              {t("assistantHub.patterns.lastSeen", { when: formatDateTime(pattern.lastOccurrence) })}
            </p>
          )}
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
