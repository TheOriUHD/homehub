import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { MapPin, Pencil, Pin, PinOff, Plus, Search, Sparkles, Star, StickyNote, Trash2, User } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { api, isApiError, unwrap, type ApiSchemas } from "@/lib/api";
import { cn, formatRelative } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Card, CardBody, CardHeader } from "@/ui/card";
import { ConfirmDialog } from "@/ui/confirm";
import { Field } from "@/ui/field";
import { Input, Textarea } from "@/ui/input";
import { Checkbox } from "@/ui/misc";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { SkeletonRows } from "@/ui/skeleton";
import { EmptyState, ErrorState } from "@/ui/states";
import { Tooltip } from "@/ui/tooltip";
import { useToast } from "@/ui/toast";

type Memory = ApiSchemas["AssistantMemory"];
type Kind = Memory["kind"];
type Draft = { kind: Kind; subject: string; content: string; pinned: boolean };

const KINDS: Kind[] = ["fact", "preference", "person", "place"];
const kindIcon: Record<Kind, LucideIcon> = { fact: StickyNote, preference: Star, person: User, place: MapPin };
const KEY = ["assistant", "memories"];

export function MemoryTab() {
  const { t } = useTranslation();
  const [filter, setFilter] = useState("");
  const [adding, setAdding] = useState(false);
  const list = useQuery({
    queryKey: KEY,
    queryFn: async () => unwrap(await api.GET("/assistant/memories")),
  });

  const shown = useMemo(() => {
    const q = filter.trim().toLowerCase();
    const rows = list.data ?? [];
    return q ? rows.filter((m) => `${m.subject} ${m.content}`.toLowerCase().includes(q)) : rows;
  }, [list.data, filter]);

  if (list.isLoading) return <Card><SkeletonRows rows={5} className="p-4" /></Card>;
  if (list.isError) return <Card><ErrorState error={list.error} onRetry={() => void list.refetch()} /></Card>;
  const total = list.data?.length ?? 0;

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <p className="text-fg-muted min-w-0 flex-[1_1_20rem] text-sm">{t("assistantHub.memory.intro")}</p>
        {total > 0 && (
          <div className="relative w-full sm:w-56">
            <Search className="text-fg-subtle pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2" />
            <Input
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder={t("assistantHub.memory.filter")}
              aria-label={t("assistantHub.memory.filter")}
              className="pl-8"
            />
          </div>
        )}
        {!adding && (
          <Button variant="primary" size="sm" onClick={() => setAdding(true)}>
            <Plus className="size-4" />
            {t("assistantHub.memory.add")}
          </Button>
        )}
      </div>

      {adding && <NewMemory onDone={() => setAdding(false)} />}

      {total === 0 && !adding ? (
        <Card>
          <EmptyState
            title={t("assistantHub.memory.emptyTitle")}
            body={t("assistantHub.memory.emptyBody")}
            action={
              <Button size="sm" onClick={() => setAdding(true)}>
                <Plus className="size-4" />
                {t("assistantHub.memory.add")}
              </Button>
            }
          />
        </Card>
      ) : shown.length === 0 && total > 0 ? (
        <Card>
          <EmptyState title={t("assistantHub.memory.noMatch")} />
        </Card>
      ) : (
        <div className="grid items-start gap-4 xl:grid-cols-2">
          {KINDS.map((kind) => {
            const rows = shown.filter((m) => m.kind === kind);
            if (rows.length === 0) return null;
            const Icon = kindIcon[kind];
            return (
              <Card key={kind}>
                <CardHeader
                  title={
                    <span className="flex items-center gap-2">
                      <Icon className="text-fg-muted size-4" />
                      {t(`assistantHub.memory.kinds.${kind}`)}
                      <span className="text-fg-subtle text-xs font-normal tabular-nums">{rows.length}</span>
                    </span>
                  }
                />
                <ul>
                  {rows.map((m) => (
                    <MemoryRow key={m.id} memory={m} />
                  ))}
                </ul>
              </Card>
            );
          })}
        </div>
      )}
    </div>
  );
}

function useSaveMemory(id: string | null, onDone: () => void) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: async (d: Draft) => {
      const body = { kind: d.kind, subject: d.subject.trim(), content: d.content.trim(), pinned: d.pinned };
      return id
        ? unwrap(await api.PUT("/assistant/memories/{id}", { params: { path: { id } }, body }))
        : unwrap(await api.POST("/assistant/memories", { body }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: KEY });
      onDone();
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });
}

function MemoryForm({
  initial,
  saving,
  onSave,
  onCancel,
}: {
  initial: Draft;
  saving: boolean;
  onSave: (d: Draft) => void;
  onCancel: () => void;
}) {
  const { t } = useTranslation();
  const [d, setD] = useState<Draft>(initial);
  const valid = d.content.trim().length > 0;
  return (
    <form
      className="space-y-3"
      onSubmit={(e) => {
        e.preventDefault();
        if (valid) onSave(d);
      }}
    >
      <div className="grid gap-3 sm:grid-cols-[10rem_1fr]">
        <Field label={t("assistantHub.memory.kind")}>
          {(p) => (
            <Select value={d.kind} onValueChange={(v) => setD({ ...d, kind: v as Kind })}>
              <SelectTrigger id={p.id}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {KINDS.map((k) => (
                  <SelectItem key={k} value={k}>
                    {t(`assistantHub.memory.kindOne.${k}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          )}
        </Field>
        <Field label={t("assistantHub.memory.subject")} optional={t("common.optional")}>
          {(p) => (
            <Input
              {...p}
              maxLength={120}
              value={d.subject}
              placeholder={t(`assistantHub.memory.subjectHint.${d.kind}`)}
              onChange={(e) => setD({ ...d, subject: e.target.value })}
            />
          )}
        </Field>
      </div>
      <Field label={t("assistantHub.memory.content")}>
        {(p) => (
          <Textarea
            {...p}
            autoFocus
            maxLength={2000}
            rows={3}
            value={d.content}
            placeholder={t("assistantHub.memory.contentHint")}
            onChange={(e) => setD({ ...d, content: e.target.value })}
          />
        )}
      </Field>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Checkbox
          checked={d.pinned}
          onCheckedChange={(v) => setD({ ...d, pinned: v })}
          label={t("assistantHub.memory.pinLabel")}
        />
        <div className="flex gap-2">
          <Button type="button" size="sm" variant="ghost" onClick={onCancel}>
            {t("common.cancel")}
          </Button>
          <Button type="submit" size="sm" variant="primary" loading={saving} disabled={!valid}>
            {t("common.save")}
          </Button>
        </div>
      </div>
    </form>
  );
}

function NewMemory({ onDone }: { onDone: () => void }) {
  const { t } = useTranslation();
  const save = useSaveMemory(null, onDone);
  return (
    <Card>
      <CardHeader title={t("assistantHub.memory.addTitle")} description={t("assistantHub.memory.addBody")} />
      <CardBody>
        <MemoryForm
          initial={{ kind: "fact", subject: "", content: "", pinned: false }}
          saving={save.isPending}
          onSave={(d) => save.mutate(d)}
          onCancel={onDone}
        />
      </CardBody>
    </Card>
  );
}

function MemoryRow({ memory: m }: { memory: Memory }) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [editing, setEditing] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const save = useSaveMemory(m.id, () => setEditing(false));

  const pin = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.PUT("/assistant/memories/{id}", {
          params: { path: { id: m.id } },
          body: { kind: m.kind, subject: m.subject, content: m.content, pinned: !m.pinned },
        }),
      ),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: KEY }),
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });
  const del = useMutation({
    mutationFn: async () => unwrap(await api.DELETE("/assistant/memories/{id}", { params: { path: { id: m.id } } })),
    onSuccess: () => {
      setConfirm(false);
      void queryClient.invalidateQueries({ queryKey: KEY });
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  if (editing) {
    return (
      <li className="border-edge bg-surface-hover/40 border-b px-4 py-3 last:border-b-0">
        <MemoryForm
          initial={{ kind: m.kind, subject: m.subject, content: m.content, pinned: m.pinned }}
          saving={save.isPending}
          onSave={(d) => save.mutate(d)}
          onCancel={() => setEditing(false)}
        />
      </li>
    );
  }

  return (
    <li className="group border-edge flex gap-3 border-b px-4 py-2.5 last:border-b-0">
      <div className="min-w-0 flex-1">
        {m.subject && <p className="text-fg-muted text-xs font-medium">{m.subject}</p>}
        <p className="text-fg text-sm break-words whitespace-pre-wrap">{m.content}</p>
        <div className="text-fg-subtle mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs">
          {m.pinned && (
            <Badge tone="accent">
              <Pin className="size-3" />
              {t("assistantHub.memory.pinned")}
            </Badge>
          )}
          <Badge tone={m.source === "assistant" ? "info" : "neutral"}>
            {m.source === "assistant" && <Sparkles className="size-3" />}
            {t(`assistantHub.memory.source.${m.source}`)}
          </Badge>
          <span>
            {m.lastUsedAt
              ? t("assistantHub.memory.lastUsed", { when: formatRelative(m.lastUsedAt) })
              : t("assistantHub.memory.neverUsed")}
          </span>
        </div>
      </div>
      <div className="flex shrink-0 items-start gap-0.5">
        <Tooltip label={m.pinned ? t("assistantHub.memory.unpin") : t("assistantHub.memory.pin")}>
          <Button
            size="icon"
            variant="ghost"
            className={cn("size-7", m.pinned && "text-accent")}
            aria-label={m.pinned ? t("assistantHub.memory.unpin") : t("assistantHub.memory.pin")}
            loading={pin.isPending}
            onClick={() => pin.mutate()}
          >
            {!pin.isPending && (m.pinned ? <PinOff className="size-4" /> : <Pin className="size-4" />)}
          </Button>
        </Tooltip>
        <Tooltip label={t("common.edit")}>
          <Button size="icon" variant="ghost" className="size-7" aria-label={t("common.edit")} onClick={() => setEditing(true)}>
            <Pencil className="size-4" />
          </Button>
        </Tooltip>
        <Tooltip label={t("assistantHub.memory.forget")}>
          <Button
            size="icon"
            variant="danger-ghost"
            className="size-7"
            aria-label={t("assistantHub.memory.forget")}
            onClick={() => setConfirm(true)}
          >
            <Trash2 className="size-4" />
          </Button>
        </Tooltip>
      </div>
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title={t("assistantHub.memory.forgetTitle")}
        body={t("assistantHub.memory.forgetBody")}
        confirmLabel={t("assistantHub.memory.forget")}
        loading={del.isPending}
        onConfirm={() => del.mutate()}
      />
    </li>
  );
}
