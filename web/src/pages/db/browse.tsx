import { useEffect, useId, useMemo, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import {
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  ChevronLeft,
  ChevronRight,
  Loader2,
  Pencil,
  Plus,
  Trash2,
} from "lucide-react";
import {
  api,
  unwrap,
  isApiError,
  type DbColumn,
  type DbInstance,
  type DbObjectSchema,
} from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { cn } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Card, CardHeader } from "@/ui/card";
import { ConfirmDialog } from "@/ui/confirm";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Field } from "@/ui/field";
import { Input, Textarea } from "@/ui/input";
import { PageHeader } from "@/ui/page-header";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { Switch } from "@/ui/switch";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { ErrorState } from "@/ui/states";
import { SkeletonRows } from "@/ui/skeleton";
import { useToast } from "@/ui/toast";
import { CreateCollectionDialog, CreateTableDialog } from "./create";
import { dbDatabaseResource, prettyDocument, useDbInstances, useDbObjectSchema } from "./shared";

/*
 * The Adminer-style browser for one table or collection: a real data grid
 * (sort, per-column filters, pagination) with full row/document editing, a
 * structure view, and the destructive operations behind typed confirms.
 * Everything mutating mirrors the control grant on the database; the server
 * still authorizes and audits every call.
 */

const PAGE_SIZES = [25, 50, 100, 250];

type FilterOp = "eq" | "ne" | "lt" | "lte" | "gt" | "gte" | "like" | "is_null" | "not_null";
type DraftOp = "auto" | FilterOp;
const FILTER_OPS: DraftOp[] = ["auto", "eq", "ne", "lt", "lte", "gt", "gte", "like", "is_null", "not_null"];

type FilterDraft = { op: DraftOp; value: string };

/** buildTriple turns one column's filter draft into a `col:op:value` param. */
function buildTriple(column: string, draft: FilterDraft): string | null {
  if (draft.op === "is_null" || draft.op === "not_null") return `${column}:${draft.op}:`;
  const value = draft.value;
  if (value === "") return null;
  if (draft.op === "auto") {
    // Bare numbers filter exact; anything else becomes a contains-match.
    return /^-?\d+(\.\d+)?$/.test(value.trim())
      ? `${column}:eq:${value.trim()}`
      : `${column}:like:%${value}%`;
  }
  return `${column}:${draft.op}:${value}`;
}

/** The identity payload: primary-key values as loaded, or every column when keyless. */
function rowIdentity(
  dataColumns: string[],
  row: (string | null)[],
  primaryKey: string[],
): Record<string, string | null> {
  const keys = primaryKey.length > 0 ? primaryKey : dataColumns;
  const identity: Record<string, string | null> = {};
  for (const key of keys) {
    const idx = dataColumns.indexOf(key);
    if (idx >= 0) identity[key] = row[idx];
  }
  return identity;
}

function identitySummary(identity: Record<string, string | null>): string {
  const parts = Object.entries(identity).map(([k, v]) => `${k} = ${v ?? "NULL"}`);
  return parts.length > 3 ? `${parts.slice(0, 3).join(", ")}, …` : parts.join(", ");
}

/** extractId pulls a document's _id out as extended JSON, or null when absent. */
function extractId(doc: string): string | null {
  try {
    const parsed: unknown = JSON.parse(doc);
    if (parsed !== null && typeof parsed === "object" && "_id" in parsed) {
      return JSON.stringify((parsed as Record<string, unknown>)._id);
    }
  } catch {
    /* unparseable documents just lose their row actions */
  }
  return null;
}

export function DbBrowsePage() {
  const { instanceId, database, object } = useParams({
    from: "/shell/db/$instanceId/browse/$database/$object",
  });
  const instances = useDbInstances();
  const instance = instances.data?.find((row) => row.id === instanceId);
  if (!instance) return null;
  // Keyed so grid state (sort, filters, page) never leaks across objects.
  return (
    <BrowseView
      key={`${database}/${object}`}
      instance={instance}
      database={database}
      object={object}
    />
  );
}

function BrowseView({
  instance,
  database,
  object,
}: {
  instance: DbInstance;
  database: string;
  object: string;
}) {
  const { t } = useTranslation();
  const { can } = useAuth();
  const canControl = can(dbDatabaseResource(instance, database), "control");

  const schema = useDbObjectSchema(instance.id, database, object);
  const [tab, setTab] = useState<"data" | "structure">("data");
  const [lastDurationMs, setLastDurationMs] = useState<number | null>(null);
  // The sibling-object builder ("New table" / "New collection" in this database).
  const [creatingSibling, setCreatingSibling] = useState(false);

  if (schema.isLoading) {
    return (
      <Card className="p-3">
        <SkeletonRows rows={4} />
      </Card>
    );
  }
  if (schema.isError) {
    return (
      <Card>
        <ErrorState error={schema.error} onRetry={() => void schema.refetch()} />
      </Card>
    );
  }

  const info = schema.data!;
  const isTable = info.kind === "table";
  const estimate = info.rowEstimate ?? 0;

  const tabs = [
    { key: "data" as const, label: t("db.browse.tabs.data") },
    { key: "structure" as const, label: t("db.browse.tabs.structure") },
  ];

  return (
    <div className="space-y-4">
      <PageHeader
        leading={
          <Link
            to="/db/$instanceId"
            params={{ instanceId: instance.id }}
            aria-label={t("db.tabs.databases")}
            title={t("db.tabs.databases")}
            className="interactive-muted flex size-8 shrink-0 items-center justify-center"
          >
            <ArrowLeft className="size-4" aria-hidden />
          </Link>
        }
        title={
          <span className="min-w-0 font-mono text-base font-medium break-all">
            <span className="text-fg-muted">{database}.</span>
            {object}
          </span>
        }
        context={
          <>
            {t(`db.databases.objects.kind.${info.kind}`)}
            {" · "}
            {t(isTable ? "db.browse.estRows" : "db.browse.estDocs", {
              count: estimate,
              formatted: estimate.toLocaleString(),
            })}
            {lastDurationMs !== null && <> · {t("db.browse.lastFetch", { ms: lastDurationMs.toFixed(1) })}</>}
          </>
        }
        actions={
          canControl && (
            <Button variant="secondary" onClick={() => setCreatingSibling(true)}>
              <Plus className="size-4" aria-hidden />
              {t(instance.engine === "mysql" ? "db.create.table.button" : "db.create.collection.button")}
            </Button>
          )
        }
      />

      <nav className="border-edge flex gap-1 border-b">
        {tabs.map((entry) => (
          <button
            key={entry.key}
            onClick={() => setTab(entry.key)}
            className={cn(
              "-mb-px shrink-0 cursor-pointer border-b-2 px-3 py-2 text-sm font-medium transition-colors",
              tab === entry.key ? "border-accent text-fg" : "text-fg-muted hover:text-fg border-transparent",
            )}
          >
            {entry.label}
          </button>
        ))}
      </nav>

      {tab === "data" ? (
        isTable ? (
          <SqlDataTab
            instanceId={instance.id}
            database={database}
            object={object}
            info={info}
            canControl={canControl}
            onDuration={setLastDurationMs}
          />
        ) : (
          <MongoDataTab
            instanceId={instance.id}
            database={database}
            object={object}
            info={info}
            canControl={canControl}
            onDuration={setLastDurationMs}
          />
        )
      ) : (
        <StructureTab
          instanceId={instance.id}
          database={database}
          object={object}
          info={info}
          canDelete={can(dbDatabaseResource(instance, database), "delete")}
        />
      )}

      {creatingSibling &&
        (instance.engine === "mysql" ? (
          <CreateTableDialog
            instanceId={instance.id}
            database={database}
            onClose={() => setCreatingSibling(false)}
          />
        ) : (
          <CreateCollectionDialog
            instanceId={instance.id}
            database={database}
            onClose={() => setCreatingSibling(false)}
          />
        ))}
    </div>
  );
}

/* ------------------------------- SQL grid ------------------------------- */

function SqlDataTab({
  instanceId,
  database,
  object,
  info,
  canControl,
  onDuration,
}: {
  instanceId: string;
  database: string;
  object: string;
  info: DbObjectSchema;
  canControl: boolean;
  onDuration: (ms: number) => void;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();

  const schemaCols = useMemo(() => info.columns ?? [], [info.columns]);
  const primaryKey = useMemo(() => info.primaryKey ?? [], [info.primaryKey]);

  const [limit, setLimit] = useState(50);
  const [offset, setOffset] = useState(0);
  const [sort, setSort] = useState<{ column: string; dir: "asc" | "desc" } | null>(null);
  const [drafts, setDrafts] = useState<Record<string, FilterDraft>>({});
  const [applied, setApplied] = useState<string[]>([]);

  const data = useQuery({
    queryKey: [
      "db",
      instanceId,
      "browse",
      database,
      object,
      "data",
      { limit, offset, sort, filters: applied },
    ],
    queryFn: async () =>
      unwrap(
        await api.GET("/db/{id}/databases/{database}/objects/{object}/data", {
          params: {
            path: { id: instanceId, database, object },
            query: {
              limit,
              offset,
              ...(sort !== null ? { orderBy: sort.column, dir: sort.dir } : {}),
              ...(applied.length > 0 ? { filter: applied } : {}),
            },
          },
        }),
      ),
    placeholderData: keepPreviousData,
  });

  const durationMs = data.data?.durationMs;
  useEffect(() => {
    if (durationMs !== undefined) onDuration(durationMs);
  }, [durationMs, onDuration]);

  const columns = data.data?.columns ?? schemaCols.map((col) => col.name);
  const rows = data.data?.rows ?? [];
  const total = data.data?.total ?? 0;

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ["db", instanceId, "browse", database, object] });
    void queryClient.invalidateQueries({ queryKey: ["db", instanceId, "databases"] });
  };

  const getDraft = (column: string): FilterDraft => drafts[column] ?? { op: "auto", value: "" };

  const applyFrom = (next: Record<string, FilterDraft>) => {
    const triples: string[] = [];
    for (const column of columns) {
      const draft = next[column];
      if (!draft) continue;
      const triple = buildTriple(column, draft);
      if (triple !== null) triples.push(triple);
    }
    setApplied(triples);
    setOffset(0);
  };

  const clearFilters = () => {
    setDrafts({});
    setApplied([]);
    setOffset(0);
  };

  const cycleSort = (column: string) => {
    setOffset(0);
    setSort((prev) =>
      prev?.column === column
        ? prev.dir === "asc"
          ? { column, dir: "desc" }
          : null
        : { column, dir: "asc" },
    );
  };

  // Dialog state: null = closed; "add" = insert; a row = edit that row.
  const [editing, setEditing] = useState<"add" | { row: (string | null)[] } | null>(null);
  const [deleting, setDeleting] = useState<Record<string, string | null> | null>(null);

  const del = useMutation({
    mutationFn: async (identity: Record<string, string | null>) =>
      unwrap(
        await api.POST("/db/{id}/databases/{database}/objects/{object}/rows/delete", {
          params: { path: { id: instanceId, database, object } },
          body: { identity },
        }),
      ),
    onSuccess: (res) => {
      toast("success", t("db.browse.row.deleted", { count: res.affected }));
      setDeleting(null);
      invalidate();
    },
    onError: (err) =>
      toast("error", t("db.browse.row.failed"), isApiError(err) ? err.message : t("common.unknownError")),
  });

  const actionCol = canControl ? 1 : 0;

  return (
    <div className="space-y-3">
      {(canControl || applied.length > 0) && (
        <div className="flex flex-wrap items-center gap-2">
          {applied.length > 0 && (
            <>
              <Badge tone="accent">{t("db.browse.filter.active", { count: applied.length })}</Badge>
              <Button size="sm" variant="ghost" onClick={clearFilters}>
                {t("db.browse.filter.clear")}
              </Button>
            </>
          )}
          {canControl && (
            <Button variant="primary" className="ml-auto" onClick={() => setEditing("add")}>
              <Plus className="size-4" aria-hidden />
              {t("db.browse.addRow")}
            </Button>
          )}
        </div>
      )}

      <div className="card overflow-hidden">
        <div
          className={cn(
            "max-h-[65vh] overflow-auto transition-opacity",
            data.isPlaceholderData && "opacity-60",
          )}
        >
          <table className="w-full border-collapse font-mono text-xs tabular-nums">
            <thead>
              <tr>
                {columns.map((column) => {
                  const active = sort?.column === column;
                  const SortIcon = sort?.dir === "desc" ? ArrowDown : ArrowUp;
                  return (
                    <th key={column} className="bg-bg-subtle sticky top-0 z-10 h-8 p-0 text-left font-medium whitespace-nowrap">
                      <button
                        onClick={() => cycleSort(column)}
                        aria-label={t("db.browse.sortAria", { column })}
                        className={cn(
                          "hover:text-fg flex h-full w-full cursor-pointer items-center gap-1 px-3 transition-colors",
                          active ? "text-fg" : "text-fg-muted",
                        )}
                      >
                        {column}
                        {active && <SortIcon className="size-4 shrink-0" aria-hidden />}
                      </button>
                    </th>
                  );
                })}
                {actionCol > 0 && <th className="bg-bg-subtle sticky top-0 z-10 h-8 p-0" aria-hidden />}
              </tr>
              <tr>
                {columns.map((column) => (
                  <FilterCell
                    key={column}
                    column={column}
                    draft={getDraft(column)}
                    onChange={(draft, apply) => {
                      const next = { ...drafts, [column]: draft };
                      setDrafts(next);
                      if (apply) applyFrom(next);
                    }}
                  />
                ))}
                {actionCol > 0 && (
                  <th className="bg-bg-subtle shadow-[inset_0_-1px_0_var(--hh-edge)] sticky top-8 z-10 px-2 py-1" aria-hidden />
                )}
              </tr>
            </thead>
            <tbody>
              {data.isLoading ? (
                <tr>
                  <td colSpan={columns.length + actionCol} className="py-12 text-center">
                    <Loader2 aria-hidden className="text-fg-subtle inline size-4 animate-spin" />
                    <span className="sr-only">{t("common.loading")}</span>
                  </td>
                </tr>
              ) : data.isError ? (
                <tr>
                  <td colSpan={columns.length + actionCol} className="px-4 py-6">
                    {/* 400/502 carry the engine's real message, verbatim. */}
                    <pre role="alert" className="text-danger font-mono text-xs whitespace-pre-wrap">
                      {isApiError(data.error) ? data.error.message : t("common.unknownError")}
                    </pre>
                    <p className="text-fg-muted mt-1 font-sans text-xs">{t("db.browse.loadFailedHint")}</p>
                  </td>
                </tr>
              ) : rows.length === 0 ? (
                <tr>
                  <td
                    colSpan={columns.length + actionCol}
                    className="text-fg-muted px-4 py-8 text-center font-sans text-sm"
                  >
                    {t("db.browse.emptyRows")}
                  </td>
                </tr>
              ) : (
                rows.map((row, i) => (
                  <tr key={i} className="border-edge hover:bg-surface-hover border-t transition-colors first:border-t-0">
                    {row.map((cell, j) => (
                      <td
                        key={j}
                        title={cell ?? undefined}
                        className={cn(
                          "h-8 max-w-[24rem] overflow-hidden px-3 py-1 text-ellipsis whitespace-pre",
                          cell === null ? "text-fg-subtle italic" : "text-fg",
                        )}
                      >
                        {cell ?? "NULL"}
                      </td>
                    ))}
                    {actionCol > 0 && (
                      <td className="px-2 py-0.5 text-right whitespace-nowrap">
                        <RowAction label={t("db.browse.row.editAria")} onClick={() => setEditing({ row })}>
                          <Pencil />
                        </RowAction>
                        <RowAction
                          label={t("db.browse.row.deleteAria")}
                          onClick={() => setDeleting(rowIdentity(columns, row, primaryKey))}
                        >
                          <Trash2 />
                        </RowAction>
                      </td>
                    )}
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>

        <PaneFooter
          offset={offset}
          limit={limit}
          count={rows.length}
          total={total}
          durationMs={data.data?.durationMs}
          onOffset={setOffset}
          onLimit={(next) => {
            setLimit(next);
            setOffset(0);
          }}
        />
      </div>

      {editing !== null && (
        <RowDialog
          instanceId={instanceId}
          database={database}
          object={object}
          columns={schemaCols}
          primaryKey={primaryKey}
          dataColumns={columns}
          row={editing === "add" ? undefined : editing.row}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            invalidate();
          }}
        />
      )}

      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={t("db.browse.row.deleteTitle")}
        body={deleting !== null ? t("db.browse.row.deleteBody", { identity: identitySummary(deleting) }) : ""}
        confirmLabel={t("common.delete")}
        loading={del.isPending}
        onConfirm={() => deleting !== null && del.mutate(deleting)}
      />
    </div>
  );
}

/** One column's filter controls: a compact op picker plus the value input. */
function FilterCell({
  column,
  draft,
  onChange,
}: {
  column: string;
  draft: FilterDraft;
  onChange: (draft: FilterDraft, apply: boolean) => void;
}) {
  const { t } = useTranslation();
  const nullOp = draft.op === "is_null" || draft.op === "not_null";
  return (
    <th className="bg-bg-subtle shadow-[inset_0_-1px_0_var(--hh-edge)] sticky top-8 z-10 px-2 py-1 font-normal">
      <div className="flex min-w-28 items-center gap-1">
        <Select value={draft.op} onValueChange={(op) => onChange({ ...draft, op: op as DraftOp }, true)}>
          <SelectTrigger
            aria-label={t("db.browse.filter.opAria", { column })}
            className="h-7.5 w-auto min-w-13 shrink-0 gap-0.5 px-1.5 text-xs"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {FILTER_OPS.map((op) => (
              <SelectItem key={op} value={op}>
                {t(`db.browse.filter.ops.${op}`)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Input
          value={nullOp ? "" : draft.value}
          disabled={nullOp}
          onChange={(e) => onChange({ ...draft, value: e.target.value }, false)}
          onKeyDown={(e: ReactKeyboardEvent<HTMLInputElement>) => {
            if (e.key === "Enter") onChange(draft, true);
          }}
          placeholder={nullOp ? undefined : t("db.browse.filter.placeholder")}
          aria-label={t("db.browse.filter.valueAria", { column })}
          autoComplete="off"
          spellCheck={false}
          className="h-7.5 min-w-16 px-1.5 font-mono text-xs"
        />
      </div>
    </th>
  );
}

/** RowAction is the small icon button at the end of a grid row. */
function RowAction({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  return (
    <Button variant="ghost" size="icon" className="size-7" aria-label={label} onClick={onClick}>
      {children}
    </Button>
  );
}

/** RowDialog inserts or edits one SQL row — one input per column, NULL toggles. */
function RowDialog({
  instanceId,
  database,
  object,
  columns,
  primaryKey,
  dataColumns,
  row,
  onClose,
  onSaved,
}: {
  instanceId: string;
  database: string;
  object: string;
  columns: DbColumn[];
  primaryKey: string[];
  dataColumns: string[];
  row?: (string | null)[];
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const baseId = useId();
  const isEdit = row !== undefined;

  // Insert mode leaves auto_increment out entirely — the engine assigns it.
  const visible = useMemo(
    () => (isEdit ? columns : columns.filter((col) => !(col.extra ?? "").includes("auto_increment"))),
    [columns, isEdit],
  );

  const [values, setValues] = useState<Record<string, { text: string; isNull: boolean }>>(() => {
    const initial: Record<string, { text: string; isNull: boolean }> = {};
    for (const col of visible) {
      if (isEdit) {
        const idx = dataColumns.indexOf(col.name);
        const cell = idx >= 0 ? row[idx] : null;
        initial[col.name] = cell === null ? { text: "", isNull: true } : { text: cell, isNull: false };
      } else {
        initial[col.name] = { text: "", isNull: col.nullable };
      }
    }
    return initial;
  });
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const save = useMutation({
    mutationFn: async (): Promise<number | null> => {
      const payload: Record<string, string | null> = {};
      for (const col of visible) {
        const state = values[col.name];
        payload[col.name] = state.isNull ? null : state.text;
      }
      if (isEdit) {
        const res = unwrap(
          await api.PATCH("/db/{id}/databases/{database}/objects/{object}/rows", {
            params: { path: { id: instanceId, database, object } },
            body: { identity: rowIdentity(dataColumns, row, primaryKey), values: payload },
          }),
        );
        return res.affected;
      }
      unwrap(
        await api.POST("/db/{id}/databases/{database}/objects/{object}/rows", {
          params: { path: { id: instanceId, database, object } },
          body: { values: payload },
        }),
      );
      return null;
    },
    onSuccess: (affected) => {
      toast(
        "success",
        affected === null
          ? t("db.browse.row.added")
          : t("db.browse.row.updated", { count: affected }),
      );
      onSaved();
    },
    onError: (err) => {
      if (isApiError(err) && err.status === 403) {
        toast("error", t("db.browse.row.failed"), err.message);
        return;
      }
      // 400/502 carry a useful engine message — keep the form open, verbatim.
      setErrorMsg(isApiError(err) ? err.message : t("common.unknownError"));
    },
  });

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        wide
        title={isEdit ? t("db.browse.row.editTitle") : t("db.browse.row.addTitle")}
        description={t(isEdit ? "db.browse.row.editDescription" : "db.browse.row.addDescription", {
          database,
          object,
        })}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" loading={save.isPending} onClick={() => save.mutate()}>
              {isEdit ? t("common.save") : t("db.browse.row.insert")}
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          {visible.map((col) => {
            const state = values[col.name];
            const id = `${baseId}-${col.name}`;
            const auto = (col.extra ?? "").includes("auto_increment");
            return (
              <div key={col.name} className="space-y-1">
                <label htmlFor={id} className="flex flex-wrap items-center gap-x-2 font-mono text-xs">
                  <span className="text-fg font-medium">{col.name}</span>
                  <span className="text-fg-muted">
                    {[
                      col.type,
                      col.isPrimaryKey && t("db.browse.row.primaryKeyChip"),
                      auto && t("db.browse.row.autoIncrementChip"),
                    ]
                      .filter(Boolean)
                      .join(" · ")}
                  </span>
                </label>
                <div className="flex items-center gap-2">
                  <Input
                    id={id}
                    value={state.isNull ? "" : state.text}
                    disabled={state.isNull}
                    placeholder={!isEdit && col.default != null ? col.default : undefined}
                    onChange={(e) =>
                      setValues((prev) => ({
                        ...prev,
                        [col.name]: { text: e.target.value, isNull: false },
                      }))
                    }
                    autoComplete="off"
                    spellCheck={false}
                    className="font-mono text-xs"
                  />
                  {col.nullable && (
                    <label className="flex shrink-0 cursor-pointer items-center gap-1.5">
                      <Switch
                        checked={state.isNull}
                        onCheckedChange={(checked) =>
                          setValues((prev) => ({
                            ...prev,
                            [col.name]: { ...prev[col.name], isNull: checked },
                          }))
                        }
                        aria-label={`${col.name} ${t("db.browse.row.null")}`}
                      />
                      <span className="text-fg-muted font-mono text-xs">
                        {t("db.browse.row.null")}
                      </span>
                    </label>
                  )}
                </div>
              </div>
            );
          })}
          {errorMsg !== null && (
            <p role="alert" className="text-danger text-xs break-words">
              {errorMsg}
            </p>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

/* ----------------------------- Mongo documents ---------------------------- */

function MongoDataTab({
  instanceId,
  database,
  object,
  info,
  canControl,
  onDuration,
}: {
  instanceId: string;
  database: string;
  object: string;
  info: DbObjectSchema;
  canControl: boolean;
  onDuration: (ms: number) => void;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();

  const [limit, setLimit] = useState(50);
  const [offset, setOffset] = useState(0);
  const [filterDraft, setFilterDraft] = useState("");
  const [filterApplied, setFilterApplied] = useState<string | null>(null);
  const [filterError, setFilterError] = useState<string | null>(null);
  const [sortDraft, setSortDraft] = useState("");
  const [sortApplied, setSortApplied] = useState<string | null>(null);
  const [dir, setDir] = useState<"asc" | "desc">("asc");

  const apply = () => {
    const trimmed = filterDraft.trim();
    if (trimmed !== "") {
      try {
        JSON.parse(trimmed);
      } catch {
        setFilterError(t("db.browse.mongo.invalidFilter"));
        return;
      }
    }
    setFilterError(null);
    setFilterApplied(trimmed === "" ? null : trimmed);
    setSortApplied(sortDraft.trim() === "" ? null : sortDraft.trim());
    setOffset(0);
  };

  const data = useQuery({
    queryKey: [
      "db",
      instanceId,
      "browse",
      database,
      object,
      "data",
      { limit, offset, filter: filterApplied, sortField: sortApplied, dir },
    ],
    queryFn: async () =>
      unwrap(
        await api.GET("/db/{id}/databases/{database}/objects/{object}/data", {
          params: {
            path: { id: instanceId, database, object },
            query: {
              limit,
              offset,
              ...(filterApplied !== null ? { filter: [filterApplied] } : {}),
              ...(sortApplied !== null ? { sortField: sortApplied, dir } : {}),
            },
          },
        }),
      ),
    placeholderData: keepPreviousData,
  });

  const durationMs = data.data?.durationMs;
  useEffect(() => {
    if (durationMs !== undefined) onDuration(durationMs);
  }, [durationMs, onDuration]);

  const documents = data.data?.documents ?? [];
  const total = data.data?.total ?? 0;

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ["db", instanceId, "browse", database, object] });
    void queryClient.invalidateQueries({ queryKey: ["db", instanceId, "databases"] });
  };

  // Dialog state: "insert", or the original document being edited.
  const [editing, setEditing] = useState<"insert" | { doc: string; id: string } | null>(null);
  const [deleting, setDeleting] = useState<string | null>(null);

  const del = useMutation({
    mutationFn: async (id: string) =>
      unwrap(
        await api.POST("/db/{id}/databases/{database}/objects/{object}/rows/delete", {
          params: { path: { id: instanceId, database, object } },
          body: { id },
        }),
      ),
    onSuccess: (res) => {
      toast("success", t("db.browse.doc.deleted", { count: res.affected }));
      setDeleting(null);
      invalidate();
    },
    onError: (err) =>
      toast("error", t("db.browse.doc.failed"), isApiError(err) ? err.message : t("common.unknownError")),
  });

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <Input
          value={filterDraft}
          onChange={(e) => setFilterDraft(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && apply()}
          placeholder={t("db.browse.mongo.filterPlaceholder")}
          aria-label={t("db.browse.mongo.filterAria")}
          aria-invalid={filterError !== null ? true : undefined}
          autoComplete="off"
          spellCheck={false}
          className="min-w-52 flex-1 font-mono text-xs"
        />
        <Input
          value={sortDraft}
          onChange={(e) => setSortDraft(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && apply()}
          placeholder={t("db.browse.mongo.sortPlaceholder")}
          aria-label={t("db.browse.mongo.sortAria")}
          autoComplete="off"
          spellCheck={false}
          className="w-40 font-mono text-xs"
        />
        <Select
          value={dir}
          onValueChange={(next) => {
            setDir(next as "asc" | "desc");
            setOffset(0);
          }}
        >
          <SelectTrigger className="w-32" aria-label={t("db.browse.mongo.dirAria")}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="asc">{t("db.browse.mongo.dirAsc")}</SelectItem>
            <SelectItem value="desc">{t("db.browse.mongo.dirDesc")}</SelectItem>
          </SelectContent>
        </Select>
        {canControl && (
          <Button variant="primary" onClick={() => setEditing("insert")}>
            <Plus className="size-4" aria-hidden />
            {t("db.browse.insertDocument")}
          </Button>
        )}
      </div>
      {filterError !== null && (
        <p role="alert" className="text-danger text-xs">
          {filterError}
        </p>
      )}

      <div className="card overflow-hidden">
        <div
          className={cn(
            "max-h-[65vh] overflow-y-auto transition-opacity",
            data.isPlaceholderData && "opacity-60",
          )}
        >
          {data.isLoading ? (
            <div className="flex items-center justify-center py-12">
              <Loader2 aria-hidden className="text-fg-subtle size-4 animate-spin" />
              <span className="sr-only">{t("common.loading")}</span>
            </div>
          ) : data.isError ? (
            <pre role="alert" className="text-danger overflow-x-auto px-4 py-3 font-mono text-xs whitespace-pre-wrap">
              {isApiError(data.error) ? data.error.message : t("common.unknownError")}
            </pre>
          ) : documents.length === 0 ? (
            <p className="text-fg-muted px-4 py-8 text-center text-sm">{t("db.browse.emptyDocs")}</p>
          ) : (
            documents.map((doc, i) => {
              const id = extractId(doc);
              return (
                <div key={i} className={cn("flex items-start gap-2 px-3 py-2", i > 0 && "border-edge border-t")}>
                  <pre className="text-fg min-w-0 flex-1 overflow-x-auto font-mono text-xs leading-5">
                    {prettyDocument(doc)}
                  </pre>
                  {canControl && id !== null && (
                    <div className="flex shrink-0 gap-1">
                      <RowAction label={t("db.browse.doc.editAria")} onClick={() => setEditing({ doc, id })}>
                        <Pencil />
                      </RowAction>
                      <RowAction label={t("db.browse.doc.deleteAria")} onClick={() => setDeleting(id)}>
                        <Trash2 />
                      </RowAction>
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>

        <PaneFooter
          offset={offset}
          limit={limit}
          count={documents.length}
          total={total}
          durationMs={data.data?.durationMs}
          onOffset={setOffset}
          onLimit={(next) => {
            setLimit(next);
            setOffset(0);
          }}
        />
      </div>

      {editing !== null && (
        <DocumentDialog
          instanceId={instanceId}
          database={database}
          object={object}
          sampleKeys={info.sampleKeys ?? []}
          original={editing === "insert" ? null : editing}
          onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            invalidate();
          }}
        />
      )}

      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={t("db.browse.doc.deleteTitle")}
        body={deleting !== null ? t("db.browse.doc.deleteBody", { id: deleting }) : ""}
        confirmLabel={t("common.delete")}
        loading={del.isPending}
        onConfirm={() => deleting !== null && del.mutate(deleting)}
      />
    </div>
  );
}

/** DocumentDialog inserts or fully replaces one MongoDB document as JSON. */
function DocumentDialog({
  instanceId,
  database,
  object,
  sampleKeys,
  original,
  onClose,
  onSaved,
}: {
  instanceId: string;
  database: string;
  object: string;
  sampleKeys: string[];
  original: { doc: string; id: string } | null;
  onClose: () => void;
  onSaved: () => void;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const isEdit = original !== null;

  const [text, setText] = useState(() => {
    if (original !== null) return prettyDocument(original.doc);
    // Seed the skeleton from the collection's sampled keys.
    const skeleton: Record<string, string> = {};
    for (const key of sampleKeys) if (key !== "_id") skeleton[key] = "";
    return JSON.stringify(skeleton, null, 2);
  });
  const [errorMsg, setErrorMsg] = useState<string | null>(null);

  const save = useMutation({
    mutationFn: async (): Promise<number | null> => {
      if (isEdit) {
        const res = unwrap(
          await api.PATCH("/db/{id}/databases/{database}/objects/{object}/rows", {
            params: { path: { id: instanceId, database, object } },
            body: { id: original.id, document: text },
          }),
        );
        return res.affected;
      }
      unwrap(
        await api.POST("/db/{id}/databases/{database}/objects/{object}/rows", {
          params: { path: { id: instanceId, database, object } },
          body: { document: text },
        }),
      );
      return null;
    },
    onSuccess: (affected) => {
      toast(
        "success",
        affected === null
          ? t("db.browse.doc.inserted")
          : t("db.browse.doc.updated", { count: affected }),
      );
      onSaved();
    },
    onError: (err) => {
      if (isApiError(err) && err.status === 403) {
        toast("error", t("db.browse.doc.failed"), err.message);
        return;
      }
      setErrorMsg(isApiError(err) ? err.message : t("common.unknownError"));
    },
  });

  const submit = () => {
    try {
      JSON.parse(text);
    } catch {
      setErrorMsg(t("db.browse.doc.invalidJson"));
      return;
    }
    setErrorMsg(null);
    save.mutate();
  };

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        wide
        title={isEdit ? t("db.browse.doc.editTitle") : t("db.browse.doc.insertTitle")}
        description={t(isEdit ? "db.browse.doc.editDescription" : "db.browse.doc.insertDescription", {
          database,
          object,
        })}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" loading={save.isPending} onClick={submit}>
              {isEdit ? t("common.save") : t("db.browse.insertDocument")}
            </Button>
          </>
        }
      >
        <div className="space-y-3">
          <Textarea
            value={text}
            onChange={(e) => setText(e.target.value)}
            aria-label={t("db.browse.doc.jsonAria")}
            autoComplete="off"
            autoCorrect="off"
            autoCapitalize="off"
            spellCheck={false}
            className="min-h-56 font-mono text-xs leading-5"
          />
          {errorMsg !== null && (
            <p role="alert" className="text-danger text-xs break-words">
              {errorMsg}
            </p>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

/* ------------------------------- Pagination ------------------------------- */

function PaneFooter({
  offset,
  limit,
  count,
  total,
  durationMs,
  onOffset,
  onLimit,
}: {
  offset: number;
  limit: number;
  count: number;
  total: number;
  durationMs?: number;
  onOffset: (offset: number) => void;
  onLimit: (limit: number) => void;
}) {
  const { t } = useTranslation();
  const from = total === 0 ? 0 : offset + 1;
  const to = offset + count;

  return (
    <div className="bg-bg-subtle border-edge text-fg-muted flex flex-wrap items-center gap-x-4 gap-y-2 border-t px-3 py-1 text-xs tabular-nums">
      <span>
        {t("db.browse.pagination.range", {
          from: from.toLocaleString(),
          to: to.toLocaleString(),
          total: total.toLocaleString(),
        })}
      </span>
      {durationMs !== undefined && <span>{t("db.console.duration", { ms: durationMs.toFixed(1) })}</span>}
      <div className="ml-auto flex items-center gap-1">
        <Select value={String(limit)} onValueChange={(next) => onLimit(Number(next))}>
          <SelectTrigger
            aria-label={t("db.browse.pagination.pageSize")}
            className="h-7.5 w-auto gap-1 px-1.5 text-xs"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {PAGE_SIZES.map((size) => (
              <SelectItem key={size} value={String(size)}>
                {size}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Button
          variant="ghost"
          size="icon"
          className="size-7.5"
          aria-label={t("db.browse.pagination.prev")}
          disabled={offset === 0}
          onClick={() => onOffset(Math.max(0, offset - limit))}
        >
          <ChevronLeft />
        </Button>
        <Button
          variant="ghost"
          size="icon"
          className="size-7.5"
          aria-label={t("db.browse.pagination.next")}
          disabled={offset + limit >= total}
          onClick={() => onOffset(offset + limit)}
        >
          <ChevronRight />
        </Button>
      </div>
    </div>
  );
}

/* -------------------------------- Structure ------------------------------- */

function StructureTab({
  instanceId,
  database,
  object,
  info,
  canDelete,
}: {
  instanceId: string;
  database: string;
  object: string;
  info: DbObjectSchema;
  /** Emptying or dropping an object is a delete, not an edit. */
  canDelete: boolean;
}) {
  const { t } = useTranslation();
  const isTable = info.kind === "table";
  const indexes = info.indexes ?? [];

  return (
    <div className="space-y-4">
      {isTable ? (
        <Card className="overflow-hidden">
          <CardHeader title={t("db.browse.structure.columns")} />
          <Table>
            <THead>
              <TR>
                <TH className="pl-4">{t("db.browse.structure.colName")}</TH>
                <TH>{t("db.browse.structure.colType")}</TH>
                <TH>{t("db.browse.structure.colNullable")}</TH>
                <TH>{t("db.browse.structure.colDefault")}</TH>
                <TH>{t("db.browse.structure.colKeys")}</TH>
              </TR>
            </THead>
            <TBody>
              {(info.columns ?? []).map((col) => (
                <TR key={col.name}>
                  <TD className="text-fg pl-4 font-mono text-xs">{col.name}</TD>
                  <TD className="text-fg-muted font-mono text-xs">{col.type}</TD>
                  <TD className="text-fg-muted">
                    {col.nullable
                      ? t("db.browse.structure.nullableYes")
                      : t("db.browse.structure.nullableNo")}
                  </TD>
                  <TD className="text-fg-muted font-mono text-xs">
                    {col.default != null ? col.default : "—"}
                  </TD>
                  <TD>
                    <span className="text-fg-muted font-mono text-xs">
                      {[
                        col.isPrimaryKey && t("db.browse.row.primaryKeyChip"),
                        (col.extra ?? "").includes("auto_increment") && t("db.browse.row.autoIncrementChip"),
                        col.key && col.key !== "PRI" && col.key,
                      ]
                        .filter(Boolean)
                        .join(" · ") || "—"}
                    </span>
                  </TD>
                </TR>
              ))}
            </TBody>
          </Table>
        </Card>
      ) : (
        <Card>
          <CardHeader title={t("db.browse.structure.overview")} />
          <div className="space-y-3 px-4 py-3">
            <p className="text-fg-muted text-sm">
              {t("db.browse.estDocs", {
                count: info.rowEstimate ?? 0,
                formatted: (info.rowEstimate ?? 0).toLocaleString(),
              })}
            </p>
            <div>
              <p className="text-fg mb-1 text-sm font-medium">{t("db.browse.structure.sampleKeys")}</p>
              <div className="text-fg-muted flex flex-wrap gap-x-3 gap-y-0.5 font-mono text-xs">
                {(info.sampleKeys ?? []).map((key) => (
                  <span key={key}>{key}</span>
                ))}
              </div>
              <p className="text-fg-muted mt-1 text-xs">{t("db.browse.structure.sampleKeysHint")}</p>
            </div>
          </div>
        </Card>
      )}

      <Card className="overflow-hidden">
        <CardHeader title={t("db.browse.structure.indexes")} />
        {indexes.length === 0 ? (
          <p className="text-fg-muted px-4 py-3 text-sm">
            {t("db.browse.structure.noIndexes")}
          </p>
        ) : (
          <Table>
            <THead>
              <TR>
                <TH className="pl-4">{t("db.browse.structure.idxName")}</TH>
                <TH>{t("db.browse.structure.idxUnique")}</TH>
                <TH>{t("db.browse.structure.idxColumns")}</TH>
              </TR>
            </THead>
            <TBody>
              {indexes.map((idx) => (
                <TR key={idx.name}>
                  <TD className="text-fg pl-4 font-mono text-xs">{idx.name}</TD>
                  <TD>
                    {idx.unique ? (
                      <span className="text-fg-muted">{t("db.browse.structure.nullableYes")}</span>
                    ) : (
                      <span className="text-fg-subtle">—</span>
                    )}
                  </TD>
                  <TD className="text-fg-muted font-mono text-xs">{idx.columns.join(", ")}</TD>
                </TR>
              ))}
            </TBody>
          </Table>
        )}
      </Card>

      {canDelete && (
        <DangerZone instanceId={instanceId} database={database} object={object} info={info} />
      )}
    </div>
  );
}

/* ------------------------------- Danger zone ------------------------------ */

function DangerZone({
  instanceId,
  database,
  object,
  info,
}: {
  instanceId: string;
  database: string;
  object: string;
  info: DbObjectSchema;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const navigate = useNavigate();

  const isTable = info.kind === "table";
  const formatted = (info.rowEstimate ?? 0).toLocaleString();
  const [confirming, setConfirming] = useState<"truncate" | "drop" | null>(null);

  const truncate = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.POST("/db/{id}/databases/{database}/objects/{object}/truncate", {
          params: { path: { id: instanceId, database, object } },
          body: { confirm: true },
        }),
      ),
    onSuccess: () => {
      toast("success", t("db.browse.danger.truncated", { object }));
      setConfirming(null);
      void queryClient.invalidateQueries({ queryKey: ["db", instanceId, "browse", database, object] });
      void queryClient.invalidateQueries({ queryKey: ["db", instanceId, "databases"] });
    },
    onError: (err) =>
      toast("error", t("db.browse.danger.failed"), isApiError(err) ? err.message : t("common.unknownError")),
  });

  const drop = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.DELETE("/db/{id}/databases/{database}/objects/{object}", {
          params: { path: { id: instanceId, database, object }, query: { confirm: true } },
        }),
      ),
    onSuccess: () => {
      toast("success", t("db.browse.danger.dropped", { object }));
      queryClient.removeQueries({ queryKey: ["db", instanceId, "browse", database, object] });
      void queryClient.invalidateQueries({ queryKey: ["db", instanceId, "databases"] });
      void navigate({ to: "/db/$instanceId", params: { instanceId } });
    },
    onError: (err) =>
      toast("error", t("db.browse.danger.failed"), isApiError(err) ? err.message : t("common.unknownError")),
  });

  return (
    <>
      <Card className="border-danger/40 overflow-hidden">
        <CardHeader title={<span className="text-danger">{t("db.browse.danger.title")}</span>} />
        <div className="divide-edge divide-y">
          {isTable && (
            <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
              <div className="min-w-0">
                <p className="text-fg text-sm font-medium">{t("db.browse.danger.truncate")}</p>
                <p className="text-fg-muted text-xs">{t("db.browse.danger.truncateDesc", { formatted })}</p>
              </div>
              <Button variant="danger-ghost" size="sm" onClick={() => setConfirming("truncate")}>
                {t("db.browse.danger.truncate")}
              </Button>
            </div>
          )}
          <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3">
            <div className="min-w-0">
              <p className="text-fg text-sm font-medium">
                {t(isTable ? "db.browse.danger.dropTable" : "db.browse.danger.dropCollection")}
              </p>
              <p className="text-fg-muted text-xs">{t("db.browse.danger.dropDesc", { object })}</p>
            </div>
            <Button variant="danger-ghost" size="sm" onClick={() => setConfirming("drop")}>
              {t(isTable ? "db.browse.danger.dropTable" : "db.browse.danger.dropCollection")}
            </Button>
          </div>
        </div>
      </Card>

      {confirming === "truncate" && (
        <TypedConfirmDialog
          title={t("db.browse.danger.truncateConfirmTitle", { object })}
          body={t("db.browse.danger.truncateConfirmBody", { database, object, formatted })}
          verifyText={object}
          confirmLabel={t("db.browse.danger.truncate")}
          loading={truncate.isPending}
          onConfirm={() => truncate.mutate()}
          onClose={() => setConfirming(null)}
        />
      )}
      {confirming === "drop" && (
        <TypedConfirmDialog
          title={t("db.browse.danger.dropConfirmTitle", { object })}
          body={t(
            isTable
              ? "db.browse.danger.dropConfirmBodyTable"
              : "db.browse.danger.dropConfirmBodyCollection",
            { database, object, formatted },
          )}
          verifyText={object}
          confirmLabel={t(isTable ? "db.browse.danger.dropTable" : "db.browse.danger.dropCollection")}
          loading={drop.isPending}
          onConfirm={() => drop.mutate()}
          onClose={() => setConfirming(null)}
        />
      )}
    </>
  );
}

/** TypedConfirmDialog gates truly destructive actions behind typing the name. */
function TypedConfirmDialog({
  title,
  body,
  verifyText,
  confirmLabel,
  loading,
  onConfirm,
  onClose,
}: {
  title: string;
  body: string;
  verifyText: string;
  confirmLabel: string;
  loading: boolean;
  onConfirm: () => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [typed, setTyped] = useState("");
  const matches = typed === verifyText;

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        title={title}
        description={body}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button variant="danger" loading={loading} disabled={!matches} onClick={onConfirm}>
              {confirmLabel}
            </Button>
          </>
        }
      >
        <Field label={t("db.browse.danger.typeToConfirm", { name: verifyText })}>
          {(fieldProps) => (
            <Input
              {...fieldProps}
              autoFocus
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && matches && !loading) onConfirm();
              }}
              placeholder={t("db.browse.danger.confirmPlaceholder", { name: verifyText })}
              autoComplete="off"
              spellCheck={false}
              className="font-mono"
            />
          )}
        </Field>
      </DialogContent>
    </Dialog>
  );
}
