import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  AlertTriangle,
  CheckCircle2,
  ClipboardPaste,
  Download,
  ExternalLink,
  FileAudio,
  Image as ImageIcon,
  Loader2,
  Package,
  RefreshCw,
  Trash2,
  Video,
  VolumeX,
  X,
} from "lucide-react";
import {
  api,
  isApiError,
  unwrap,
  type Grab,
  type GrabEngineState,
  type GrabFile,
} from "@/lib/api";
import { cn } from "@/lib/utils";
import { formatBytes } from "@/lib/file-lang";
import { useLiveInvalidate } from "@/lib/live";
import { Button } from "@/ui/button";
import { Card } from "@/ui/card";
import { ConfirmDialog } from "@/ui/confirm";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Checkbox } from "@/ui/misc";
import { PageHeader } from "@/ui/page-header";
import { EmptyState } from "@/ui/states";
import { useToast } from "@/ui/toast";
import { WorkbenchLayout } from "../workbench";
import {
  batches,
  canShareFiles,
  describe,
  fileUrl,
  isAbort,
  isIOS,
  needsTap,
  thumbUrl,
  useFileCache,
  reportShare,
  type SaveFile,
} from "./share";
import { RedditLoginLink, XLoginLink } from "./reddit-login";

/** A finished file with the link it came from, the unit everything below acts on. */
type Item = SaveFile & { file: GrabFile; grab: Grab };

const ACTIVE = (g: Grab) => g.status === "queued" || g.status === "running";

/**
 * The link downloader. One job: dump links in, get phone-ready files out. The
 * server does the fetching (yt-dlp and friends) and makes every file something
 * an iPhone or Android plays and the Photos app accepts; this page is the
 * least possible friction around that: paste anywhere, no Enter, then Save to
 * Photos in one tap, or download a file, a selection or a ZIP.
 */
export function ToolsDownloadPage() {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [preview, setPreview] = useState<Item | null>(null);
  const [confirmClear, setConfirmClear] = useState(false);
  useLiveInvalidate("grab", [["grab", "list"]]);

  const list = useQuery({
    queryKey: ["grab", "list"],
    queryFn: async () => unwrap(await api.GET("/grab")),
    // Live events refresh it; this is the safety net while work is in flight.
    refetchInterval: (q) => (q.state.data?.some(ACTIVE) ? 2500 : false),
  });
  const status = useQuery({
    queryKey: ["grab", "status"],
    queryFn: async () => unwrap(await api.GET("/grab/status")),
    staleTime: 30_000,
  });
  const grabs = list.data;

  const items: Item[] = useMemo(
    () =>
      (grabs ?? [])
        .filter((g) => g.status === "done")
        .flatMap((g) =>
          g.files.map((file) => ({
            id: file.id,
            grabId: g.id,
            name: file.name,
            mime: file.mime,
            bytes: file.bytes,
            file,
            grab: g,
          })),
        ),
    [grabs],
  );

  // ---- adding links --------------------------------------------------------

  const add = useMutation({
    mutationFn: async (text: string) =>
      unwrap(await api.POST("/grab", { body: { text } })),
    onSuccess: (results) => {
      void queryClient.invalidateQueries({ queryKey: ["grab", "list"] });
      const added = results.filter((r) => !r.error && !r.existing).length;
      const existing = results.filter((r) => r.existing).length;
      const bad = results.filter((r) => r.error).length;
      const parts = [
        added > 0 && t("tools.downloader.added", { count: added }),
        existing > 0 && t("tools.downloader.alreadyHave", { count: existing }),
        bad > 0 && t("tools.downloader.skipped", { count: bad }),
      ].filter(Boolean);
      toast(
        added > 0 || existing > 0 ? "success" : "error",
        parts.join(". "),
        results.find((r) => r.error)?.error,
      );
    },
    onError: (e) => {
      toast(
        "error",
        isApiError(e, "no_links")
          ? t("tools.downloader.noLinks")
          : e instanceof Error
            ? e.message
            : t("common.unknownError"),
      );
    },
  });
  const addText = useCallback(
    (text: string) => {
      if (text.trim()) add.mutate(text);
    },
    [add],
  );

  // Paste anywhere on the page, no field needed, nothing to confirm; also links
  // handed in by a share shortcut (?url= or ?text=).
  useEffect(() => {
    const onPaste = (e: ClipboardEvent) => {
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" || target.tagName === "TEXTAREA")
      )
        return; // the box handles its own
      const text = e.clipboardData?.getData("text") ?? "";
      if (text.trim()) {
        e.preventDefault();
        addText(text);
      }
    };
    window.addEventListener("paste", onPaste);
    return () => window.removeEventListener("paste", onPaste);
  }, [addText]);
  const handedIn = useRef(false);
  useEffect(() => {
    if (handedIn.current) return;
    handedIn.current = true;
    const q = new URLSearchParams(window.location.search);
    const text = [q.get("url"), q.get("text"), q.get("title")]
      .filter(Boolean)
      .join("\n");
    if (text.trim()) {
      addText(text);
      window.history.replaceState(null, "", window.location.pathname);
    }
  }, [addText]);

  // ---- actions on grabs ----------------------------------------------------

  const retry = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.POST("/grab/{id}/retry", { params: { path: { id } } })),
    onSuccess: () =>
      void queryClient.invalidateQueries({ queryKey: ["grab", "list"] }),
  });
  const del = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.DELETE("/grab/{id}", { params: { path: { id } } })),
    onSuccess: () =>
      void queryClient.invalidateQueries({ queryKey: ["grab", "list"] }),
  });
  const clear = useMutation({
    mutationFn: async () => unwrap(await api.DELETE("/grab")),
    onSuccess: () => {
      setConfirmClear(false);
      setSelected(new Set());
      void queryClient.invalidateQueries({ queryKey: ["grab", "list"] });
    },
  });

  // Selection holds only files that still exist.
  useEffect(() => {
    setSelected((cur) => {
      const ids = new Set(items.map((i) => i.id));
      const next = new Set([...cur].filter((id) => ids.has(id)));
      return next.size === cur.size ? cur : next;
    });
  }, [items]);

  const target =
    selected.size > 0 ? items.filter((i) => selected.has(i.id)) : items;
  const finished = (grabs ?? []).filter((g) => !ACTIVE(g)).length;

  return (
    <WorkbenchLayout>
      <PageHeader
        className="mb-3 shrink-0"
        title={t("tools.downloader.title")}
        context={t("tools.downloader.subtitle")}
      />
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto pb-2">
        <EngineBanner status={status.data} />
        <PasteCard onText={addText} busy={add.isPending} />
        {list.isLoading ? null : (grabs ?? []).length === 0 ? (
          <Card>
            <EmptyState
              title={t("tools.downloader.emptyTitle")}
              body={t("tools.downloader.emptyBody")}
            />
          </Card>
        ) : (
          <Card className="overflow-hidden">
            <div className="border-edge flex flex-wrap items-center gap-x-3 gap-y-1 border-b px-3 py-2">
              {items.length > 0 && (
                <Checkbox
                  checked={items.length > 0 && selected.size === items.length}
                  onCheckedChange={(on) =>
                    setSelected(
                      on ? new Set(items.map((i) => i.id)) : new Set(),
                    )
                  }
                  label={
                    <span className="text-fg-muted text-xs">
                      {t("tools.downloader.selectAll")}
                    </span>
                  }
                />
              )}
              <span className="flex-1" />
              <span className="text-fg-subtle hidden text-xs sm:inline">
                {t("tools.downloader.kept")}
              </span>
              {finished > 0 && (
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => setConfirmClear(true)}
                >
                  <Trash2 className="size-4" />
                  {t("tools.downloader.clearFinished")}
                </Button>
              )}
            </div>
            <ul className="divide-edge divide-y">
              {(grabs ?? []).map((g) => (
                <GrabRow
                  key={g.id}
                  grab={g}
                  selected={selected}
                  onToggle={(id, on) =>
                    setSelected((cur) => {
                      const next = new Set(cur);
                      if (on) next.add(id);
                      else next.delete(id);
                      return next;
                    })
                  }
                  onPreview={(file) =>
                    setPreview(items.find((i) => i.id === file.id) ?? null)
                  }
                  onRetry={() => retry.mutate(g.id)}
                  onRemove={() => del.mutate(g.id)}
                />
              ))}
            </ul>
          </Card>
        )}
      </div>
      {items.length > 0 && (
        <ActionBar
          items={items}
          target={target}
          selectedCount={selected.size}
          onClear={() => setSelected(new Set())}
        />
      )}
      <PreviewDialog item={preview} onClose={() => setPreview(null)} />
      <ConfirmDialog
        open={confirmClear}
        onOpenChange={setConfirmClear}
        title={t("tools.downloader.clearConfirmTitle")}
        body={t("tools.downloader.clearConfirmBody")}
        confirmLabel={t("tools.downloader.clearFinished")}
        loading={clear.isPending}
        onConfirm={() => clear.mutate()}
      />
    </WorkbenchLayout>
  );
}

// ---- the paste box -----------------------------------------------------------

/** One big button and one box. Pasting into either adds at once. */
function PasteCard({
  onText,
  busy,
}: {
  onText: (text: string) => void;
  busy: boolean;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const box = useRef<HTMLTextAreaElement>(null);
  const [text, setText] = useState("");
  const canRead = typeof navigator.clipboard?.readText === "function";

  const readClipboard = async () => {
    try {
      const clip = await navigator.clipboard.readText();
      if (clip.trim()) onText(clip);
      else box.current?.focus();
    } catch {
      toast("info", t("tools.downloader.clipboardDenied"));
      box.current?.focus();
    }
  };

  return (
    <Card className="p-3">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-stretch">
        {canRead && (
          <Button
            size="lg"
            variant="primary"
            className="h-11 sm:w-48"
            onClick={() => void readClipboard()}
            disabled={busy}
          >
            {busy ? (
              <Loader2 className="size-5 animate-spin" />
            ) : (
              <ClipboardPaste className="size-5" />
            )}
            {t("tools.downloader.paste")}
          </Button>
        )}
        <textarea
          ref={box}
          value={text}
          rows={1}
          enterKeyHint="go"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          aria-label={t("tools.downloader.inputPlaceholder")}
          placeholder={t("tools.downloader.inputPlaceholder")}
          onChange={(e) => setText(e.target.value)}
          onPaste={(e) => {
            // The point of the box: a paste is a submit.
            const pasted = e.clipboardData.getData("text");
            if (pasted.trim()) {
              e.preventDefault();
              onText(pasted);
              setText("");
            }
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter" && !e.shiftKey) {
              e.preventDefault();
              if (text.trim()) {
                onText(text);
                setText("");
              }
            }
          }}
          onDrop={(e) => {
            const dropped =
              e.dataTransfer.getData("text/uri-list") ||
              e.dataTransfer.getData("text");
            if (dropped.trim()) {
              e.preventDefault();
              onText(dropped);
            }
          }}
          className="border-edge bg-surface text-fg placeholder:text-fg-subtle focus:border-accent h-11 flex-1 resize-none rounded-md border px-3 py-2.5 text-base outline-none sm:text-sm"
        />
        {text.trim() !== "" && (
          <Button
            size="lg"
            variant="secondary"
            className="h-11"
            onClick={() => {
              onText(text);
              setText("");
            }}
          >
            {t("tools.downloader.add")}
          </Button>
        )}
      </div>
      <p className="text-fg-subtle mt-2 text-xs">
        {t("tools.downloader.pasteHint")}
      </p>
    </Card>
  );
}

// ---- the engine banner ---------------------------------------------------------

function EngineBanner({ status }: { status: GrabEngineState | undefined }) {
  const { t } = useTranslation();
  const toast = useToast();
  const queryClient = useQueryClient();
  const ytdlp = status?.engines.find((e) => e.name === "yt-dlp");
  const install = useMutation({
    mutationFn: async () => unwrap(await api.POST("/grab/engines/update")),
    onSuccess: (state) => {
      queryClient.setQueryData(["grab", "status"], state);
      const y = state.engines.find((e) => e.name === "yt-dlp");
      if (y?.installed && y.version) {
        toast(
          "success",
          t("tools.downloader.engine.updated", { version: y.version }),
        );
      } else {
        toast("error", t("tools.downloader.engine.notAnswering"));
      }
    },
    // The server's reason (a network or checksum error) is in the audit log;
    // the toast stays a sentence people can read.
    onError: () => toast("error", t("tools.downloader.engine.installFailed")),
  });
  if (!status) return null;

  if (!status.ffmpeg) {
    return (
      <Card className="flex items-start gap-2 p-3">
        <AlertTriangle className="text-warning mt-0.5 size-4 shrink-0" />
        <p className="text-fg text-sm">
          {t("tools.downloader.engine.noFfmpeg")}
        </p>
      </Card>
    );
  }
  if (!ytdlp?.installed) {
    return (
      <Card className="flex flex-wrap items-center gap-3 p-3">
        <AlertTriangle className="text-warning size-4 shrink-0" />
        <div className="min-w-0 flex-1">
          <p className="text-fg text-sm font-medium">
            {t("tools.downloader.engine.missingTitle")}
          </p>
          <p className="text-fg-muted text-xs">
            {t("tools.downloader.engine.missingBody")}
            {!status.canManage && ` ${t("tools.downloader.engine.askAdmin")}`}
          </p>
        </div>
        {status.canManage && (
          <Button
            size="sm"
            variant="primary"
            onClick={() => install.mutate()}
            disabled={install.isPending}
          >
            {install.isPending ? (
              <Loader2 className="size-4 animate-spin" />
            ) : (
              <Download className="size-4" />
            )}
            {install.isPending
              ? t("tools.downloader.engine.installing")
              : t("tools.downloader.engine.install")}
          </Button>
        )}
      </Card>
    );
  }
  // Installed: a quiet line for admins, who are the ones who can fix a broken site.
  if (status.canManage && ytdlp.managed) {
    return (
      <div className="text-fg-subtle flex flex-wrap items-center gap-2 px-1 text-xs">
        <span>
          {t("tools.downloader.engine.version", {
            version: ytdlp.version ?? "",
          })}
        </span>
        <span className="hidden sm:inline">
          {t("tools.downloader.engine.updateHint")}
        </span>
        <button
          type="button"
          onClick={() => install.mutate()}
          disabled={install.isPending}
          className="text-accent inline-flex cursor-pointer items-center gap-1 hover:underline disabled:opacity-60"
        >
          <RefreshCw
            className={cn("size-3", install.isPending && "animate-spin")}
          />
          {t("tools.downloader.engine.update")}
        </button>
        <RedditLoginLink />
        <XLoginLink />
      </div>
    );
  }
  if (status.canManage) {
    return (
      <div className="text-fg-subtle flex flex-wrap items-center gap-2 px-1 text-xs">
        <RedditLoginLink />
        <XLoginLink />
      </div>
    );
  }
  return null;
}
// ---- one link and its files ----------------------------------------------------

function GrabRow({
  grab,
  selected,
  onToggle,
  onPreview,
  onRetry,
  onRemove,
}: {
  grab: Grab;
  selected: Set<string>;
  onToggle: (id: string, on: boolean) => void;
  onPreview: (f: GrabFile) => void;
  onRetry: () => void;
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  const running = ACTIVE(grab);
  const heading = grab.title || grab.url.replace(/^https?:\/\/(www\.)?/, "");

  if (grab.status === "done" && grab.files.length > 0) {
    return (
      <li>
        {grab.files.map((f, i) => (
          <FileRow
            key={f.id}
            grab={grab}
            file={f}
            first={i === 0}
            selected={selected.has(f.id)}
            onToggle={(on) => onToggle(f.id, on)}
            onPreview={() => onPreview(f)}
            onRemove={onRemove}
          />
        ))}
      </li>
    );
  }

  return (
    <li className="flex items-start gap-3 px-3 py-2.5">
      <div className="bg-bg-subtle text-fg-subtle flex size-14 shrink-0 items-center justify-center rounded-md sm:size-16">
        {running ? (
          <Loader2 className="size-5 animate-spin" />
        ) : (
          <AlertTriangle className="text-danger size-5" />
        )}
      </div>
      <div className="min-w-0 flex-1">
        <p className="text-fg truncate text-sm font-medium" title={grab.url}>
          {heading}
        </p>
        {running ? (
          <>
            <p className="text-fg-muted text-xs">
              {grab.status === "queued"
                ? t("tools.downloader.stage.queued")
                : t(`tools.downloader.stage.${grab.stage || "resolving"}`)}
              {grab.status === "running" &&
                grab.stage === "downloading" &&
                grab.progress > 0 &&
                ` ${Math.round(grab.progress * 100)}%`}
              {grab.status === "running" &&
                grab.item != null &&
                grab.items != null &&
                ` · ${t("tools.downloader.itemOf", { item: grab.item, items: grab.items })}`}
            </p>
            {grab.status === "running" && (
              <div className="bg-bg-subtle mt-1.5 h-1 overflow-hidden">
                <div
                  className={cn(
                    "bg-accent h-full transition-[width]",
                    grab.progress <= 0 && "w-1/4 animate-pulse",
                  )}
                  style={
                    grab.progress > 0
                      ? { width: `${Math.round(grab.progress * 100)}%` }
                      : undefined
                  }
                />
              </div>
            )}
          </>
        ) : (
          <p className="text-danger text-xs break-words">
            {grab.error || t("tools.downloader.failed")}
          </p>
        )}
      </div>
      <div className="flex shrink-0 items-center gap-1">
        {grab.status === "failed" && (
          <Button
            size="icon"
            variant="ghost"
            onClick={onRetry}
            aria-label={t("tools.downloader.retry")}
            title={t("tools.downloader.retry")}
          >
            <RefreshCw className="size-4" />
          </Button>
        )}
        <Button
          size="icon"
          variant="ghost"
          onClick={onRemove}
          aria-label={t("tools.downloader.remove")}
          title={t("tools.downloader.remove")}
        >
          <X className="size-4" />
        </Button>
      </div>
    </li>
  );
}

function KindIcon({ kind, className }: { kind: string; className?: string }) {
  const Icon =
    kind === "video" ? Video : kind === "audio" ? FileAudio : ImageIcon;
  return <Icon className={className} />;
}

function duration(ms: number): string {
  const s = Math.round(ms / 1000);
  const m = Math.floor(s / 60);
  return `${m}:${String(s % 60).padStart(2, "0")}`;
}

function FileRow({
  grab,
  file,
  first,
  selected,
  onToggle,
  onPreview,
  onRemove,
}: {
  grab: Grab;
  file: GrabFile;
  first: boolean;
  selected: boolean;
  onToggle: (on: boolean) => void;
  onPreview: () => void;
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  const ref = { grabId: grab.id, id: file.id };
  const meta = [
    t(`tools.downloader.kind.${file.kind}`),
    file.width > 0 && `${file.width}×${file.height}`,
    file.durationMs > 0 && duration(file.durationMs),
    formatBytes(file.bytes),
  ].filter(Boolean);
  return (
    <div
      className={cn(
        "flex items-center gap-3 px-3 py-2.5",
        !first && "border-edge border-t",
      )}
    >
      <Checkbox
        checked={selected}
        onCheckedChange={onToggle}
        label={<span className="sr-only">{file.name}</span>}
      />
      <button
        type="button"
        onClick={onPreview}
        aria-label={`${t("tools.downloader.preview")}: ${file.name}`}
        className="bg-bg-subtle text-fg-subtle relative flex size-14 shrink-0 cursor-pointer items-center justify-center overflow-hidden rounded-md sm:size-16"
      >
        {file.hasThumb ? (
          <img
            src={thumbUrl(ref)}
            alt=""
            loading="lazy"
            className="size-full object-cover"
            draggable={false}
          />
        ) : (
          <KindIcon kind={file.kind} className="size-6" />
        )}
        {file.kind === "video" && (
          <span className="absolute right-1 bottom-1 rounded bg-black/60 px-1 text-[10px] leading-4 text-white">
            {file.hasAudio ? (
              duration(file.durationMs)
            ) : (
              <VolumeX className="inline size-3" />
            )}
          </span>
        )}
      </button>
      <div className="min-w-0 flex-1">
        <p className="text-fg truncate text-sm font-medium" title={file.name}>
          {file.name}
        </p>
        <p className="text-fg-muted truncate text-xs">
          {[grab.platform, grab.uploader].filter(Boolean).join(" · ")}
          {(grab.platform || grab.uploader) && " · "}
          {meta.join(" · ")}
        </p>
        {file.kind === "video" && !file.hasAudio && (
          <p className="text-fg-subtle text-xs">
            {t("tools.downloader.noSound")}
          </p>
        )}
        {file.note && (
          <p className="text-fg-subtle truncate text-xs">
            {t("tools.downloader.adjusted", { note: file.note })}
          </p>
        )}
      </div>
      <div className="flex shrink-0 items-center gap-0.5">
        <a
          href={fileUrl(ref)}
          download={file.name}
          aria-label={t("tools.downloader.download")}
          title={t("tools.downloader.download")}
        >
          <span className="hh-button-icon text-fg-muted hover:text-fg hover:bg-surface-hover inline-flex items-center justify-center rounded-md">
            <Download className="size-4" />
          </span>
        </a>
        <a
          href={grab.url}
          target="_blank"
          rel="noreferrer noopener"
          aria-label={t("tools.downloader.openOriginal")}
          title={t("tools.downloader.openOriginal")}
          className="hidden sm:block"
        >
          <span className="hh-button-icon text-fg-muted hover:text-fg hover:bg-surface-hover inline-flex items-center justify-center rounded-md">
            <ExternalLink className="size-4" />
          </span>
        </a>
        <Button
          size="icon"
          variant="ghost"
          onClick={onRemove}
          aria-label={t("tools.downloader.remove")}
          title={t("tools.downloader.remove")}
        >
          <X className="size-4" />
        </Button>
      </div>
    </div>
  );
}

// ---- save and download -----------------------------------------------------------

type SavePhase =
  | { kind: "idle" }
  | { kind: "preparing"; done: number; total: number }
  | { kind: "ready"; files: File[] };

/**
 * The bar of things to do with finished files. With nothing selected it acts on
 * everything finished; with a selection, on that.
 */
function ActionBar({
  items,
  target,
  selectedCount,
  onClear,
}: {
  items: Item[];
  target: Item[];
  selectedCount: number;
  onClear: () => void;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const share = useMemo(canShareFiles, []);
  const ios = useMemo(isIOS, []);
  const [phase, setPhase] = useState<SavePhase>({ kind: "idle" });
  const [part, setPart] = useState(0);
  const [zipping, setZipping] = useState(false);

  const parts = useMemo(() => batches(target), [target]);
  const partIdx = Math.min(part, Math.max(parts.length - 1, 0));
  // Only the part about to be saved and the next one are fetched ahead.
  const ahead = useMemo(
    () => [...(parts[partIdx] ?? []), ...(parts[partIdx + 1] ?? [])],
    [parts, partIdx],
  );
  const cache = useFileCache(ahead, share);
  // A changed target starts again from its first part.
  const targetKey = target.map((x) => x.id).join(",");
  useEffect(() => {
    setPart(0);
    setPhase({ kind: "idle" });
  }, [targetKey]);

  const label = ios
    ? t("tools.downloader.saveToPhotos")
    : t("tools.downloader.saveToGallery");
  const current = parts[partIdx] ?? [];

  const open = async (files: File[]) => {
    try {
      if (!navigator.canShare({ files }))
        throw new Error(t("tools.downloader.shareRefused"));
      await navigator.share({ files });
      setPhase({ kind: "idle" });
      if (partIdx + 1 < parts.length) setPart(partIdx + 1);
      else if (parts.length > 1) {
        // The last part went out: start over from the first, and say so.
        setPart(0);
        toast(
          "success",
          t("tools.downloader.allPartsDone", { count: parts.length }),
        );
      }
    } catch (e) {
      if (isAbort(e)) {
        setPhase({ kind: "idle" });
        return;
      }
      if (needsTap(e)) {
        // Fetching took long enough that the browser wants a fresh tap.
        setPhase({ kind: "ready", files });
        return;
      }
      setPhase({ kind: "idle" });
      reportShare("share", e, files);
      toast("error", t("tools.downloader.shareFailed"), describe(e));
    }
  };

  const onSave = () => {
    if (phase.kind === "ready") {
      void open(phase.files); // a fresh tap: nothing awaited before the sheet
      return;
    }
    const files = current.map((f) => cache.get(f.id));
    if (files.every((f): f is File => !!f)) {
      void open(files); // everything was fetched in the background: share inside the tap
      return;
    }
    void (async () => {
      let done = 0;
      const keep = new Set(current.map((f) => f.id));
      setPhase({ kind: "preparing", done, total: current.length });
      try {
        for (const f of current) {
          if (!cache.has(f.id)) {
            const ok = await cache.load(f, keep);
            if (!ok && !cache.has(f.id))
              throw new Error(t("tools.downloader.shareFailed"));
          }
          setPhase({ kind: "preparing", done: ++done, total: current.length });
        }
        const ready = current.map((f) => cache.get(f.id)!);
        await open(ready);
      } catch (e) {
        setPhase({ kind: "idle" });
        reportShare("fetch", e, current);
        toast("error", t("tools.downloader.shareFailed"), describe(e));
      }
    })();
  };

  // The zip is a link made on the server: a phone's download manager fetches
  // it without the page's cookie, and it has an exact size to show progress.
  const downloadZip = async () => {
    setZipping(true);
    try {
      const res = await fetch("/api/grab/zip-link", {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          files: selectedCount === 0 ? [] : target.map((x) => x.id),
        }),
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const link = (await res.json()) as { url: string };
      window.location.assign(link.url);
    } catch (e) {
      toast("error", t("tools.downloader.zipFailed"), describe(e));
    } finally {
      setZipping(false);
    }
  };

  const downloadSeparately = () => {
    target.forEach((f, i) => {
      window.setTimeout(() => {
        const a = document.createElement("a");
        a.href = fileUrl(f);
        a.download = f.name;
        document.body.appendChild(a);
        a.click();
        a.remove();
      }, i * 450);
    });
  };

  const single = target.length === 1;
  const saveText =
    phase.kind === "preparing"
      ? t("tools.downloader.preparing", {
          done: phase.done,
          total: phase.total,
        })
      : phase.kind === "ready"
        ? t("tools.downloader.readyToSave")
        : parts.length > 1
          ? `${label} · ${t("tools.downloader.partOf", { part: partIdx + 1, parts: parts.length })}`
          : t("tools.downloader.saveCount", { label, count: target.length });

  return (
    <div className="border-edge bg-surface shrink-0 rounded-lg border p-2 shadow-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-fg-muted px-1 text-xs">
          {selectedCount > 0
            ? t("tools.downloader.selectedCount", { count: selectedCount })
            : t("tools.downloader.filesCount", { count: items.length })}
        </span>
        {selectedCount > 0 && (
          <button
            type="button"
            onClick={onClear}
            className="text-accent cursor-pointer text-xs hover:underline"
          >
            {t("tools.downloader.clearSelection")}
          </button>
        )}
        <span className="flex-1" />
        {share && (
          <Button
            variant="primary"
            className="whitespace-nowrap max-sm:order-first max-sm:basis-full max-sm:justify-center"
            size="lg"
            onClick={onSave}
            disabled={phase.kind === "preparing" || current.length === 0}
          >
            {phase.kind === "preparing" ? (
              <Loader2 className="size-4 animate-spin" />
            ) : (
              <CheckCircle2 className="size-4" />
            )}
            {saveText}
          </Button>
        )}
        {single ? (
          <a
            href={fileUrl(target[0])}
            download={target[0].name}
            className="max-sm:flex-1"
          >
            <Button
              variant={share ? "secondary" : "primary"}
              className="w-full"
            >
              <Download className="size-4" />
              {t("tools.downloader.download")}
            </Button>
          </a>
        ) : (
          <>
            <Button
              variant={share ? "secondary" : "primary"}
              className="whitespace-nowrap max-sm:flex-1"
              loading={zipping}
              onClick={() => void downloadZip()}
            >
              <Package className="size-4" />
              {selectedCount > 0
                ? t("tools.downloader.downloadSelected")
                : t("tools.downloader.downloadAll")}
            </Button>
            <Button
              variant="ghost"
              className="whitespace-nowrap max-sm:flex-1"
              onClick={downloadSeparately}
            >
              <Download className="size-4" />
              {t("tools.downloader.downloadSeparately")}
            </Button>
          </>
        )}
      </div>
      {share && !ios && (
        <p className="text-fg-subtle mt-1 px-1 text-xs">
          {t("tools.downloader.shareHelp")}
        </p>
      )}
    </div>
  );
}

// ---- preview ----------------------------------------------------------------------

function PreviewDialog({
  item,
  onClose,
}: {
  item: Item | null;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  return (
    <Dialog open={item !== null} onOpenChange={(o) => !o && onClose()}>
      {item && (
        <DialogContent
          title={item.name}
          description={t("tools.downloader.kept")}
          wide
        >
          <div className="bg-black">
            {item.file.kind === "video" && (
              <video
                src={fileUrl(item, true)}
                controls
                playsInline
                autoPlay
                muted={!item.file.hasAudio}
                className="max-h-[70vh] w-full"
              />
            )}
            {item.file.kind === "audio" && (
              <audio
                src={fileUrl(item, true)}
                controls
                autoPlay
                className="w-full"
              />
            )}
            {item.file.kind === "image" && (
              <img
                src={fileUrl(item, true)}
                alt={item.name}
                className="mx-auto max-h-[70vh] object-contain"
              />
            )}
          </div>
        </DialogContent>
      )}
    </Dialog>
  );
}
