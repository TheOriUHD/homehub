import { useCallback, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import {
  Aperture,
  CheckCircle2,
  Clock,
  Download,
  File as FileIcon,
  FileText,
  Film,
  Image as ImageIcon,
  Loader2,
  Music,
  Package,
  Table2,
  Trash2,
  Upload,
  Video,
  X,
  XCircle,
  type LucideIcon,
} from "lucide-react";
import {
  api,
  unwrap,
  type ConvertBatch,
  type ConvertCatalog,
  type ConvertFormat,
  type ConvertItem,
  type ConvertOption,
  type ConvertOutput,
} from "@/lib/api";
import { cn } from "@/lib/utils";
import { WorkbenchLayout } from "./workbench";
import { formatBytes } from "@/lib/file-lang";
import { useLiveInvalidate } from "@/lib/live";
import { Button } from "@/ui/button";
import { Card } from "@/ui/card";
import { StatusText, type Tone } from "@/ui/badge";
import { PageHeader } from "@/ui/page-header";
import { Slider } from "@/ui/slider";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { ConfirmDialog } from "@/ui/confirm";
import { useToast } from "@/ui/toast";

const CATEGORY_ICON: Record<string, LucideIcon> = {
  image: ImageIcon,
  raw: Aperture,
  video: Video,
  audio: Music,
  animation: Film,
  table: Table2,
  document: FileText,
};

const CATEGORY_ORDER = ["image", "raw", "video", "audio", "animation", "table", "document"];

/** A file the user has staged, with a client-side format guess (the server is
 *  authoritative once uploaded). */
type Picked = { key: string; file: File; format: ConvertFormat | null };

let pickCounter = 0;

/** The universal file converter: its own page under /tools, not a registry
 *  tool. Two phases: stage files + pick a target, then watch the batch run. */
export function ToolsConvertPage() {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();

  const catalogQuery = useQuery({
    queryKey: ["convert", "formats"],
    queryFn: async () => unwrap(await api.GET("/convert/formats")),
    staleTime: 60_000,
  });
  const catalog = catalogQuery.data;

  const index = useMemo(() => buildIndex(catalog), [catalog]);

  const [picked, setPicked] = useState<Picked[]>([]);
  const [target, setTarget] = useState<string | null>(null);
  const [options, setOptions] = useState<Record<string, number>>({});
  const [browseCategory, setBrowseCategory] = useState<string | null>(null);
  const [activeBatchId, setActiveBatchId] = useState<string | null>(null);
  const [progress, setProgress] = useState<number | null>(null);

  const addFiles = useCallback(
    (files: FileList | File[]) => {
      const next: Picked[] = [];
      for (const file of Array.from(files)) {
        next.push({ key: `p${++pickCounter}`, file, format: index.guess(file.name) });
      }
      if (next.length === 0) return;
      setPicked((prev) => [...prev, ...next].slice(0, 50));
      setBrowseCategory(null);
    },
    [index],
  );

  const removeFile = (key: string) => setPicked((prev) => prev.filter((p) => p.key !== key));
  const clearAll = () => {
    setPicked([]);
    setTarget(null);
    setOptions({});
  };

  const supported = picked.filter((p) => p.format);
  const targets = useMemo(() => commonTargets(supported, index, t), [supported, index, t]);
  const chosen = targets.find((x) => x.output.format === target) ?? null;
  const activeOptions: ConvertOption[] = chosen?.output.options ?? [];

  // Keep the selected target valid as the file set changes.
  if (target && !targets.some((x) => x.output.format === target)) {
    setTarget(null);
  }

  const upload = useMutation({
    mutationFn: async () => {
      if (!target) throw new Error(t("tools.converter.errors.noTarget"));
      const opts: Record<string, number> = {};
      for (const opt of activeOptions) {
        opts[opt.name] = options[opt.name] ?? opt.default;
      }
      return uploadConversion(picked.map((p) => p.file), target, opts, setProgress, t);
    },
    onSuccess: (batch) => {
      setProgress(null);
      setActiveBatchId(batch.id);
      queryClient.setQueryData(["convert", "batch", batch.id], batch);
      queryClient.invalidateQueries({ queryKey: ["convert", "list"] });
      clearAll();
    },
    onError: (err: Error) => {
      setProgress(null);
      toast("error", t("tools.converter.errors.uploadFailed"), err.message);
    },
  });

  const totalBytes = picked.reduce((n, p) => n + p.file.size, 0);
  const overCap = picked.length > 50 || totalBytes > 2 * 1024 ** 3;
  const skipped = picked.length - supported.length;

  return (
    <WorkbenchLayout>
      <div className="min-h-0 flex-1 space-y-4 overflow-y-auto">
        <PageHeader
          className="mb-3"
          title={t("tools.converter.title")}
          context={t("tools.converter.subtitle")}
          actions={catalog && <ToolBar catalog={catalog} />}
        />

        {/* INPUT: drop zone + staged files */}
        <Card className="p-4">
          <DropZone onFiles={addFiles} count={picked.length} />

          {picked.length > 0 && (
            <div className="mt-3">
              <div className="mb-1 flex items-center justify-between gap-2">
                <span className="text-fg-muted text-xs tabular-nums">
                  {t("tools.converter.fileCount", { count: picked.length })} · {formatBytes(totalBytes)}
                </span>
                <Button size="sm" variant="ghost" onClick={clearAll}>
                  {t("tools.converter.clearAll")}
                </Button>
              </div>
              <div className="border-edge overflow-hidden rounded-md border">
                <Table>
                  <TBody>
                    {picked.map((p) => (
                      <FileRow key={p.key} picked={p} onRemove={() => removeFile(p.key)} />
                    ))}
                  </TBody>
                </Table>
              </div>
              {overCap && <p className="text-danger pt-2 text-sm">{t("tools.converter.overCap")}</p>}
            </div>
          )}

          {picked.length === 0 && catalog && (
            <CategoryBrowser
              catalog={catalog}
              active={browseCategory}
              onPick={(c) => setBrowseCategory((cur) => (cur === c ? null : c))}
            />
          )}
        </Card>

        {/* OUTPUT: target grid + options + convert */}
        {supported.length > 0 && (
          <Card className="p-4">
            <h2 className="text-fg text-base font-semibold">{t("tools.converter.convertTo")}</h2>
            <p className="text-fg-muted mb-3 text-xs">
              {t("tools.converter.sharedFormats")}{" "}
              {skipped > 0 && <span className="text-warning">{t("tools.converter.skipped", { count: skipped })}</span>}
            </p>

            {targets.length === 0 ? (
              <p className="text-fg-muted text-sm">{t("tools.converter.noShared")}</p>
            ) : (
              <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-6">
                {targets.map((x) => (
                  <TargetTile
                    key={x.output.format}
                    target={x}
                    selected={target === x.output.format}
                    onSelect={() => setTarget(x.output.format)}
                  />
                ))}
              </div>
            )}

            {chosen && activeOptions.length > 0 && (
              <div className="border-edge mt-4 space-y-4 border-t pt-4">
                {activeOptions.map((opt) => (
                  <OptionSlider
                    key={opt.name}
                    option={opt}
                    value={options[opt.name] ?? opt.default}
                    onChange={(v) => setOptions((o) => ({ ...o, [opt.name]: v }))}
                  />
                ))}
              </div>
            )}

            <div className="mt-4 flex items-center gap-3">
              <Button
                variant="primary"
                disabled={!target || overCap || upload.isPending}
                loading={upload.isPending}
                onClick={() => upload.mutate()}
              >
                <Upload className="size-4" />
                {t("tools.converter.convertFiles", { count: supported.length })}
              </Button>
              {progress !== null && (
                <div className="flex flex-1 items-center gap-2">
                  <div className="bg-bg-subtle h-1.5 flex-1 overflow-hidden rounded-sm">
                    <div className="bg-accent h-full transition-[width] duration-150" style={{ width: `${progress}%` }} />
                  </div>
                  <span className="text-fg-muted w-10 text-right text-xs tabular-nums">{progress}%</span>
                </div>
              )}
            </div>
          </Card>
        )}

        {/* Active batch */}
        {activeBatchId && <ActiveBatch id={activeBatchId} onDismiss={() => setActiveBatchId(null)} />}

        {/* Recent conversions */}
        <RecentConversions activeId={activeBatchId} onOpen={setActiveBatchId} />
      </div>
    </WorkbenchLayout>
  );
}

// ---- tool availability bar -------------------------------------------------

function ToolBar({ catalog }: { catalog: ConvertCatalog }) {
  const { t } = useTranslation();
  const tools: { key: keyof ConvertCatalog["tools"]; label: string }[] = [
    { key: "imagemagick", label: "ImageMagick" },
    { key: "ffmpeg", label: "FFmpeg" },
    { key: "libraw", label: "LibRaw" },
    { key: "pandoc", label: "Pandoc" },
  ];
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs" title={t("tools.converter.tablesAlways")}>
      {tools.map((tool) => {
        const ok = catalog.tools[tool.key];
        return (
          <span
            key={tool.key}
            title={t(ok ? "tools.converter.toolAvailable" : "tools.converter.toolMissing", { name: tool.label })}
          >
            <StatusText tone={ok ? "success" : "neutral"}>{tool.label}</StatusText>
          </span>
        );
      })}
    </div>
  );
}

// ---- drop zone -------------------------------------------------------------

function DropZone({ onFiles, count }: { onFiles: (f: FileList) => void; count: number }) {
  const { t } = useTranslation();
  const inputRef = useRef<HTMLInputElement>(null);
  const [over, setOver] = useState(false);
  return (
    <div
      onDragOver={(e) => {
        e.preventDefault();
        setOver(true);
      }}
      onDragLeave={() => setOver(false)}
      onDrop={(e) => {
        e.preventDefault();
        setOver(false);
        if (e.dataTransfer.files.length) onFiles(e.dataTransfer.files);
      }}
      onClick={() => inputRef.current?.click()}
      role="button"
      tabIndex={0}
      onKeyDown={(e) => {
        if (e.key === "Enter" || e.key === " ") inputRef.current?.click();
      }}
      className={cn(
        "flex cursor-pointer flex-col items-center justify-center gap-1 rounded-md border border-dashed px-4 py-8 text-center transition-colors",
        over ? "border-accent bg-accent-soft" : "border-edge-strong hover:border-accent",
      )}
    >
      <Upload className="text-fg-muted size-4" />
      <p className="text-fg text-sm font-medium">{count > 0 ? t("tools.converter.addMore") : t("tools.converter.dropHere")}</p>
      <p className="text-fg-muted text-xs">{t("tools.converter.limits")}</p>
      <input
        ref={inputRef}
        type="file"
        multiple
        className="hidden"
        onChange={(e) => {
          if (e.target.files?.length) onFiles(e.target.files);
          e.target.value = "";
        }}
      />
    </div>
  );
}

// ---- category browser (shown before any files are staged) ------------------

function CategoryBrowser({
  catalog,
  active,
  onPick,
}: {
  catalog: ConvertCatalog;
  active: string | null;
  onPick: (c: string) => void;
}) {
  const { t } = useTranslation();
  const label = (c: string) => (CATEGORY_ORDER.includes(c) ? t(`tools.converter.categories.${c}`) : c);
  const cats = CATEGORY_ORDER.filter((c) => catalog.categories.some((cc) => cc.id === c));
  const activeFormats = active ? catalog.formats.filter((f) => f.category === active && f.outputs.length > 0) : [];
  return (
    <div className="mt-4">
      <p className="text-fg-muted mb-1 text-xs">{t("tools.converter.browse")}</p>
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
        {cats.map((c) => {
          const Icon = CATEGORY_ICON[c] ?? FileIcon;
          return (
            <button
              key={c}
              onClick={() => onPick(c)}
              className={cn(
                "flex h-8 cursor-pointer items-center gap-2 rounded-md border px-2.5 text-left transition-colors",
                active === c ? "border-accent bg-accent-soft" : "border-edge hover:border-edge-strong hover:bg-surface-hover",
              )}
            >
              <Icon className="text-fg-muted size-4 shrink-0" />
              <span className="text-fg truncate text-sm">{label(c)}</span>
            </button>
          );
        })}
      </div>
      {active && (
        <p className="text-fg-muted mt-3 text-xs">
          {t("tools.converter.formatsIn", {
            category: label(active),
            formats: activeFormats.map((f) => f.extensions[0]).join(", "),
          })}
        </p>
      )}
    </div>
  );
}

// ---- staged file row -------------------------------------------------------

function FileRow({ picked, onRemove }: { picked: Picked; onRemove: () => void }) {
  const { t } = useTranslation();
  const Icon = picked.format ? (CATEGORY_ICON[picked.format.category] ?? FileIcon) : FileIcon;
  return (
    <TR>
      <TD className="w-full max-w-0">
        <span className="flex items-center gap-2">
          <Icon className="text-fg-muted size-4 shrink-0" />
          <span className="text-fg truncate font-mono text-xs">{picked.file.name}</span>
        </span>
      </TD>
      <TD className="text-fg-muted text-right text-xs whitespace-nowrap">{formatBytes(picked.file.size)}</TD>
      <TD className="whitespace-nowrap">
        {picked.format ? (
          <span className="text-fg-muted text-xs">{picked.format.label}</span>
        ) : (
          <span title={t("tools.converter.unsupportedHint")}>
            <StatusText tone="warning" className="text-xs">
              {t("tools.converter.unsupported")}
            </StatusText>
          </span>
        )}
      </TD>
      <TD className="w-8 pl-0">
        <Button size="icon" variant="ghost" className="size-7" onClick={onRemove} aria-label={t("tools.converter.removeFile")}>
          <X className="size-4" />
        </Button>
      </TD>
    </TR>
  );
}

// ---- target tile -----------------------------------------------------------

type TargetChoice = { output: ConvertOutput; available: boolean; reason?: string };

function TargetTile({ target, selected, onSelect }: { target: TargetChoice; selected: boolean; onSelect: () => void }) {
  const { output, available, reason } = target;
  return (
    <button
      disabled={!available}
      onClick={onSelect}
      title={!available ? reason : undefined}
      className={cn(
        "flex min-w-0 flex-col items-start rounded-md border px-2.5 py-1.5 text-left transition-colors",
        !available && "border-edge cursor-not-allowed opacity-50",
        available && !selected && "border-edge hover:border-edge-strong hover:bg-surface-hover cursor-pointer",
        selected && "border-accent bg-accent-soft cursor-pointer",
      )}
    >
      <span className="text-fg text-sm font-semibold">{output.format.toUpperCase()}</span>
      <span className="text-fg-muted max-w-full truncate text-xs">{output.note ? output.note : output.label}</span>
    </button>
  );
}

// ---- option slider ---------------------------------------------------------

function OptionSlider({ option, value, onChange }: { option: ConvertOption; value: number; onChange: (v: number) => void }) {
  const [live, setLive] = useState(value);
  return (
    <div>
      <div className="mb-1 flex items-center justify-between">
        <label className="text-fg text-sm font-medium">{option.label}</label>
        <span className="text-fg-muted text-xs tabular-nums">{live}</span>
      </div>
      <Slider
        value={value}
        min={option.min}
        max={option.max}
        aria-label={option.label}
        onValueChange={setLive}
        onValueCommit={onChange}
      />
    </div>
  );
}

// ---- active batch ----------------------------------------------------------

function ActiveBatch({ id, onDismiss }: { id: string; onDismiss: () => void }) {
  const { t } = useTranslation();
  useLiveInvalidate("convert", [["convert", "batch", id], ["convert", "list"]]);

  const query = useQuery({
    queryKey: ["convert", "batch", id],
    queryFn: async () => unwrap(await api.GET("/convert/{id}", { params: { path: { id } } })),
    refetchInterval: (q) => {
      const status = q.state.data?.status;
      return status === "queued" || status === "running" ? 2000 : false;
    },
  });
  const batch = query.data;
  if (!batch) return null;

  const done = batch.items.filter((it) => it.status === "done");
  return (
    <Card className="overflow-hidden">
      <div className="border-edge flex flex-wrap items-center gap-2 border-b px-4 py-2">
        <h2 className="text-fg text-base font-semibold">{t("tools.converter.thisConversion")}</h2>
        <BatchStatus status={batch.status} />
        <span className="flex-1" />
        {done.length >= 2 && (
          <a href={`/api/convert/${batch.id}/download`}>
            <Button size="sm" variant="primary">
              <Package className="size-4" />
              {t("tools.converter.downloadZip")}
            </Button>
          </a>
        )}
        <Button size="icon" variant="ghost" className="size-7" onClick={onDismiss} aria-label={t("common.close")}>
          <X className="size-4" />
        </Button>
      </div>
      <Table>
        <TBody>
          {batch.items.map((it) => (
            <ItemRow key={it.id} batchId={batch.id} item={it} />
          ))}
        </TBody>
      </Table>
    </Card>
  );
}

function ItemRow({ batchId, item }: { batchId: string; item: ConvertItem }) {
  const { t } = useTranslation();
  return (
    <TR>
      <TD className="w-full max-w-0">
        <div className="flex items-center gap-2">
          <ItemStatusIcon status={item.status} />
          <div className="min-w-0">
            <div className="text-fg truncate font-mono text-xs">{item.outputName ?? item.sourceName}</div>
            {item.error && <div className="text-danger truncate text-xs">{item.error}</div>}
          </div>
        </div>
      </TD>
      <TD className="text-fg-muted text-right text-xs whitespace-nowrap">
        {item.status === "done" && item.outputBytes ? formatBytes(item.outputBytes) : formatBytes(item.sourceBytes)}
      </TD>
      <TD className="text-right whitespace-nowrap">
        {item.status === "done" ? (
          <a href={`/api/convert/${batchId}/items/${item.id}/download`}>
            <Button size="sm" variant="secondary">
              <Download className="size-4" />
              {t("tools.editor.download")}
            </Button>
          </a>
        ) : (
          <span className="text-fg-muted text-xs">{item.sourceFormat ? `${item.sourceFormat.toUpperCase()} →` : ""}</span>
        )}
      </TD>
    </TR>
  );
}

// ---- recent conversions ----------------------------------------------------

function RecentConversions({ activeId, onOpen }: { activeId: string | null; onOpen: (id: string) => void }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();
  const toast = useToast();
  const [confirmId, setConfirmId] = useState<string | null>(null);
  useLiveInvalidate("convert", [["convert", "list"]]);

  const query = useQuery({
    queryKey: ["convert", "list"],
    queryFn: async () => unwrap(await api.GET("/convert")),
    refetchInterval: (q) => (q.state.data?.some((b) => b.status === "queued" || b.status === "running") ? 3000 : false),
  });

  const del = useMutation({
    mutationFn: async (id: string) => unwrap(await api.DELETE("/convert/{id}", { params: { path: { id } } })),
    onSuccess: () => {
      setConfirmId(null);
      queryClient.invalidateQueries({ queryKey: ["convert", "list"] });
      toast("success", t("tools.converter.deleted"));
    },
    onError: (e: Error) => toast("error", t("tools.converter.errors.deleteFailed"), e.message),
  });

  const batches = (query.data ?? []).filter((b) => b.id !== activeId);
  if (batches.length === 0) return null;

  return (
    <section>
      <h2 className="text-fg mb-2 text-base font-semibold">{t("tools.converter.recent")}</h2>
      <Card className="overflow-hidden">
        <Table>
          <THead>
            <TR>
              <TH>{t("tools.converter.colConversion")}</TH>
              <TH>{t("tools.converter.colStatus")}</TH>
              <TH className="hidden sm:table-cell">{t("tools.converter.colExpires")}</TH>
              <TH />
            </TR>
          </THead>
          <TBody>
            {batches.map((b) => (
              <RecentRow key={b.id} batch={b} onOpen={() => onOpen(b.id)} onDelete={() => setConfirmId(b.id)} />
            ))}
          </TBody>
        </Table>
      </Card>
      <ConfirmDialog
        open={confirmId !== null}
        onOpenChange={(open) => !open && setConfirmId(null)}
        title={t("tools.converter.deleteTitle")}
        body={t("tools.converter.deleteBody")}
        confirmLabel={t("tools.converter.deleteConfirm")}
        loading={del.isPending}
        onConfirm={() => confirmId && del.mutate(confirmId)}
      />
    </section>
  );
}

function RecentRow({ batch, onOpen, onDelete }: { batch: ConvertBatch; onOpen: () => void; onDelete: () => void }) {
  const { t } = useTranslation();
  const done = batch.items.filter((it) => it.status === "done").length;
  return (
    <TR interactive onClick={onOpen}>
      <TD className="w-full max-w-0">
        <button type="button" className="text-fg block max-w-full cursor-pointer truncate text-left">
          {t("tools.converter.fileCount", { count: batch.items.length })} → {batch.targetFormat.toUpperCase()}
          {done > 0 && <span className="text-fg-muted"> · {t("tools.converter.ready", { count: done })}</span>}
        </button>
      </TD>
      <TD>
        <BatchStatus status={batch.status} />
      </TD>
      <TD className="text-fg-muted hidden text-xs whitespace-nowrap sm:table-cell">{expiryLabel(batch.expiresAt, t)}</TD>
      <TD className="pl-0 text-right whitespace-nowrap" onClick={(e) => e.stopPropagation()}>
        {batch.items.some((it) => it.status === "done") && (
          <a
            href={`/api/convert/${batch.id}/download`}
            className="interactive-muted inline-flex size-7 items-center justify-center align-middle"
            title={t("tools.converter.downloadZip")}
            aria-label={t("tools.converter.downloadZip")}
          >
            <Download className="size-4" />
          </a>
        )}
        <button
          onClick={onDelete}
          aria-label={t("common.delete")}
          title={t("common.delete")}
          className="interactive-muted hover:text-danger inline-flex size-7 cursor-pointer items-center justify-center align-middle"
        >
          <Trash2 className="size-4" />
        </button>
      </TD>
    </TR>
  );
}

// ---- small pieces ----------------------------------------------------------

function BatchStatus({ status }: { status: ConvertBatch["status"] }) {
  const { t } = useTranslation();
  const tones: Record<ConvertBatch["status"], Tone> = {
    queued: "neutral",
    running: "info",
    done: "success",
    partial: "warning",
    failed: "danger",
  };
  return <StatusText tone={tones[status]}>{t(`tools.converter.status.${status}`)}</StatusText>;
}

function ItemStatusIcon({ status }: { status: ConvertItem["status"] }) {
  switch (status) {
    case "done":
      return <CheckCircle2 className="text-success size-4 shrink-0" />;
    case "failed":
      return <XCircle className="text-danger size-4 shrink-0" />;
    case "converting":
      return <Loader2 className="text-fg-muted size-4 shrink-0 animate-spin" />;
    default:
      return <Clock className="text-fg-subtle size-4 shrink-0" />;
  }
}

// ---- helpers ---------------------------------------------------------------

type CatalogIndex = {
  byId: Map<string, ConvertFormat>;
  guess: (name: string) => ConvertFormat | null;
};

function buildIndex(catalog: ConvertCatalog | undefined): CatalogIndex {
  const byId = new Map<string, ConvertFormat>();
  const byExt = new Map<string, ConvertFormat>();
  for (const f of catalog?.formats ?? []) {
    byId.set(f.id, f);
    for (const ext of f.extensions) if (!byExt.has(ext)) byExt.set(ext, f);
  }
  return {
    byId,
    guess: (name: string) => {
      const dot = name.lastIndexOf(".");
      if (dot < 0) return null;
      return byExt.get(name.slice(dot + 1).toLowerCase()) ?? null;
    },
  };
}

/** The intersection of allowed outputs across the staged (supported) files. A
 *  target is available only if every file's edge to it is available. */
function commonTargets(supported: Picked[], index: CatalogIndex, t: TFunction): TargetChoice[] {
  if (supported.length === 0) return [];
  const sourceIds = Array.from(new Set(supported.map((p) => p.format!.id)));
  const outputMaps = sourceIds.map((id) => {
    const m = new Map<string, ConvertOutput>();
    for (const o of index.byId.get(id)?.outputs ?? []) m.set(o.format, o);
    return m;
  });

  const first = outputMaps[0];
  const result: TargetChoice[] = [];
  for (const [toId, firstOut] of first) {
    if (!outputMaps.every((m) => m.has(toId))) continue; // not shared by all
    let available = true;
    let reason: string | undefined;
    for (const m of outputMaps) {
      const o = m.get(toId)!;
      if (!o.available) {
        available = false;
        reason = o.unavailableReason ?? t("tools.converter.toolNotInstalled");
        break;
      }
    }
    result.push({ output: firstOut, available, reason });
  }
  result.sort((a, b) => {
    if (a.available !== b.available) return a.available ? -1 : 1;
    return a.output.format.localeCompare(b.output.format);
  });
  return result;
}

/** Raw XHR upload so we get real progress; the session cookie rides along
 *  (same-origin). openapi-fetch is awkward for multipart, so this is by hand. */
function uploadConversion(
  files: File[],
  target: string,
  options: Record<string, number>,
  onProgress: (pct: number) => void,
  t: TFunction,
): Promise<ConvertBatch> {
  return new Promise((resolve, reject) => {
    const form = new FormData();
    form.append("target", target);
    form.append("options", JSON.stringify(options));
    for (const file of files) form.append("files", file, file.name);

    const xhr = new XMLHttpRequest();
    xhr.open("POST", "/api/convert");
    xhr.withCredentials = true;
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) onProgress(Math.round((e.loaded / e.total) * 100));
    };
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve(JSON.parse(xhr.responseText) as ConvertBatch);
        } catch {
          reject(new Error(t("tools.converter.errors.badResponse")));
        }
        return;
      }
      let message = t("tools.converter.errors.uploadStatus", { status: xhr.status });
      try {
        const body = JSON.parse(xhr.responseText) as { message?: string };
        if (body.message) message = body.message;
      } catch {
        /* keep default */
      }
      reject(new Error(message));
    };
    xhr.onerror = () => reject(new Error(t("tools.converter.errors.network")));
    xhr.send(form);
  });
}

function expiryLabel(iso: string, t: TFunction): string {
  const ms = new Date(iso).getTime() - Date.now();
  if (ms <= 0) return t("tools.converter.expired");
  const hours = Math.floor(ms / 3_600_000);
  if (hours >= 1) return t("tools.converter.expiresHours", { count: hours });
  const mins = Math.max(1, Math.floor(ms / 60_000));
  return t("tools.converter.expiresMinutes", { count: mins });
}
