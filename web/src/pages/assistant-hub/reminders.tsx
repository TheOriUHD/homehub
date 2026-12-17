import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { BellRing, CalendarSync, Plus, X } from "lucide-react";
import { api, isApiError, unwrap, type ApiSchemas } from "@/lib/api";
import { formatDateTime, formatRelative } from "@/lib/utils";
import { Badge, StatusText } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Card, CardBody, CardHeader } from "@/ui/card";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { SkeletonRows } from "@/ui/skeleton";
import { EmptyState, ErrorState } from "@/ui/states";
import { useToast } from "@/ui/toast";

type Reminder = ApiSchemas["AssistantReminder"];
const KEY = ["assistant", "reminders"];

const pad = (n: number) => String(n).padStart(2, "0");

/** A datetime-local value in the browser's zone. */
function localInput(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** The next full hour, at least 15 minutes out: a sensible default. */
function nextHour(): string {
  const d = new Date(Date.now() + 15 * 60_000);
  d.setMinutes(0, 0, 0);
  d.setHours(d.getHours() + 1);
  return localInput(d);
}

export function RemindersTab() {
  const { t } = useTranslation();
  const list = useQuery({
    queryKey: KEY,
    queryFn: async () => unwrap(await api.GET("/assistant/reminders")),
    // Pending ones turn into sent ones on their own.
    refetchInterval: 60_000,
  });

  if (list.isLoading) return <Card><SkeletonRows rows={4} className="p-4" /></Card>;
  if (list.isError) return <Card><ErrorState error={list.error} onRetry={() => void list.refetch()} /></Card>;
  const rows = list.data ?? [];
  const pending = rows.filter((r) => r.status === "pending");
  const past = rows.filter((r) => r.status !== "pending");

  return (
    <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_22rem]">
      <div className="space-y-4">
        <Card>
          <CardHeader title={t("assistantHub.reminders.pending")} description={t("assistantHub.reminders.intro")} />
          {pending.length === 0 ? (
            <EmptyState title={t("assistantHub.reminders.emptyTitle")} body={t("assistantHub.reminders.emptyBody")} />
          ) : (
            <ul>
              {pending.map((r) => (
                <ReminderRow key={r.id} reminder={r} />
              ))}
            </ul>
          )}
        </Card>
        {past.length > 0 && (
          <Card>
            <CardHeader title={t("assistantHub.reminders.recent")} description={t("assistantHub.reminders.recentBody")} />
            <ul>
              {past.map((r) => (
                <ReminderRow key={r.id} reminder={r} />
              ))}
            </ul>
          </Card>
        )}
      </div>
      <NewReminder />
    </div>
  );
}

function ReminderRow({ reminder: r }: { reminder: Reminder }) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const cancel = useMutation({
    mutationFn: async () =>
      unwrap(await api.DELETE("/assistant/reminders/{id}", { params: { path: { id: r.id } } })),
    onSuccess: () => {
      toast("success", t("assistantHub.reminders.cancelled"));
      void queryClient.invalidateQueries({ queryKey: KEY });
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });
  const pending = r.status === "pending";
  return (
    <li className="border-edge flex items-start gap-3 border-b px-4 py-2.5 last:border-b-0">
      {r.source === "follow_up" ? (
        <CalendarSync className="text-fg-subtle mt-0.5 size-4 shrink-0" />
      ) : (
        <BellRing className="text-fg-subtle mt-0.5 size-4 shrink-0" />
      )}
      <div className="min-w-0 flex-1">
        <p className={pending ? "text-fg text-sm break-words" : "text-fg-muted text-sm break-words"}>{r.text}</p>
        <div className="text-fg-subtle mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs">
          {pending ? (
            <span>
              {formatDateTime(r.dueAt)} <span className="text-fg-muted">({formatRelative(r.dueAt)})</span>
            </span>
          ) : r.status === "sent" ? (
            <StatusText tone="success" className="text-fg-muted">
              {t("assistantHub.reminders.sentAt", { when: formatDateTime(r.sentAt ?? r.dueAt) })}
            </StatusText>
          ) : (
            <StatusText tone="neutral" className="text-fg-muted">
              {t("assistantHub.reminders.wasCancelled", { when: formatDateTime(r.dueAt) })}
            </StatusText>
          )}
          {r.source === "follow_up" && <Badge tone="info">{t("assistantHub.reminders.followUp")}</Badge>}
        </div>
      </div>
      {pending && (
        <Button size="sm" variant="ghost" loading={cancel.isPending} onClick={() => cancel.mutate()}>
          {!cancel.isPending && <X className="size-4" />}
          {t("assistantHub.reminders.cancel")}
        </Button>
      )}
    </li>
  );
}

function NewReminder() {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [text, setText] = useState("");
  const [when, setWhen] = useState(nextHour);
  const [error, setError] = useState<string | null>(null);

  const due = when ? new Date(when) : null;
  const inPast = due ? due.getTime() < Date.now() : false;

  const create = useMutation({
    mutationFn: async () =>
      unwrap(await api.POST("/assistant/reminders", { body: { text: text.trim(), dueAt: due!.toISOString() } })),
    onSuccess: () => {
      toast("success", t("assistantHub.reminders.added"));
      setText("");
      setWhen(nextHour());
      setError(null);
      void queryClient.invalidateQueries({ queryKey: KEY });
    },
    onError: (err) => setError(isApiError(err) ? err.message : t("common.unknownError")),
  });

  return (
    <Card>
      <CardHeader title={t("assistantHub.reminders.addTitle")} description={t("assistantHub.reminders.addBody")} />
      <CardBody>
        <form
          className="space-y-3"
          onSubmit={(e) => {
            e.preventDefault();
            if (text.trim() && due && !inPast) create.mutate();
          }}
        >
          <Field label={t("assistantHub.reminders.text")}>
            {(p) => (
              <Input
                {...p}
                maxLength={500}
                value={text}
                placeholder={t("assistantHub.reminders.textHint")}
                onChange={(e) => setText(e.target.value)}
              />
            )}
          </Field>
          <Field
            label={t("assistantHub.reminders.when")}
            error={inPast ? t("assistantHub.reminders.inPast") : error}
            hint={due && !inPast ? formatRelative(due.toISOString()) : undefined}
          >
            {(p) => (
              <Input {...p} type="datetime-local" value={when} min={localInput(new Date())} onChange={(e) => setWhen(e.target.value)} />
            )}
          </Field>
          <Button
            type="submit"
            variant="primary"
            className="w-full"
            loading={create.isPending}
            disabled={!text.trim() || !due || inPast}
          >
            <Plus className="size-4" />
            {t("assistantHub.reminders.add")}
          </Button>
        </form>
      </CardBody>
    </Card>
  );
}
