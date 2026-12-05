import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type DragEvent, type KeyboardEvent, type MouseEvent } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
  ArrowDown,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  CornerLeftUp,
  Download,
  Eye,
  EyeOff,
  File as FileIcon,
  FilePlus,
  Folder,
  FolderPlus,
  FolderUp,
  Home,
  Link2,
  MoreHorizontal,
  Plus,
  RefreshCw,
  Trash2,
  Upload,
  X,
} from "lucide-react";
import { api, isApiError, unwrap } from "@/lib/api";
import { cn, formatBytes, formatDateTime } from "@/lib/utils";
import { Button } from "@/ui/button";
import { ConfirmDialog } from "@/ui/confirm";
import { Input } from "@/ui/input";
import { ErrorState } from "@/ui/states";
import { Tooltip } from "@/ui/tooltip";
import { useToast } from "@/ui/toast";
import { ConnectPanel } from "./connect";
import { EditorDialog, ImageDialog, NameDialog, PropertiesDialog } from "./dialogs";
import {
  DRAG_TYPE,
  baseName,
  downloadUrl,
  gatherDrop,
  gatherPicked,
  isDir,
  isImage,
  joinPath,
  listKey,
  parentOf,
  startDownload,
  zipUrl,
  type DragPayload,
  type Gathered,
  type SftpEntry,
  type SftpSession,
} from "./shared";

const ROW = 32;
const OVERSCAN = 12;

type SortKey = "name" | "size" | "modified" | "perms";

/** What a pane can ask of the page, which is what knows about the other pane. */
export type PaneActions = {
  upload: (sessionId: string, dir: string, gathered: Gathered) => void;
  transfer: (kind: "copy" | "move", from: DragPayload, to: { sessionId: string; dir: string }) => void;
  remove: (sessionId: string, paths: string[]) => void;
  disconnect: (sessionId: string) => void;
};

type Dialogs =
  | { kind: "mkdir" }
  | { kind: "touch" }
  | { kind: "rename"; entry: SftpEntry }
  | { kind: "props"; entries: SftpEntry[] }
  | { kind: "edit"; entry: SftpEntry }
  | { kind: "image"; entry: SftpEntry }
  | { kind: "delete"; entries: SftpEntry[] };

function compare(a: SftpEntry, b: SftpEntry, key: SortKey): number {
  switch (key) {
    case "size":
      return a.size - b.size;
    case "modified":
      return a.modified.localeCompare(b.modified);
    case "perms":
      return a.perms.localeCompare(b.perms);
    default:
      return a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" });
  }
}

function EntryIcon({ entry }: { entry: SftpEntry }) {
  if (entry.kind === "link") return <Link2 className={cn("size-4 shrink-0", entry.linkKind === "broken" ? "text-danger" : "text-accent")} aria-hidden />;
  if (isDir(entry)) return <Folder className="text-accent size-4 shrink-0" aria-hidden />;
  return <FileIcon className="text-fg-subtle size-4 shrink-0" aria-hidden />;
}

type MenuItem = { label: string; onSelect: () => void; danger?: boolean; hint?: string } | "separator";

/** ContextMenu sits where the click was, kept inside the window. */
function ContextMenu({ x, y, items, onClose }: { x: number; y: number; items: MenuItem[]; onClose: () => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [pos, setPos] = useState({ x, y });
  useLayoutEffect(() => {
    const box = ref.current?.getBoundingClientRect();
    if (!box) return;
    setPos({ x: Math.max(8, Math.min(x, window.innerWidth - box.width - 8)), y: Math.max(8, Math.min(y, window.innerHeight - box.height - 8)) });
    ref.current?.querySelector("button")?.focus();
  }, [x, y]);
  useEffect(() => {
    const away = (e: Event) => {
      if (!ref.current?.contains(e.target as Node)) onClose();
    };
    document.addEventListener("pointerdown", away);
    return () => document.removeEventListener("pointerdown", away);
  }, [onClose]);
  return (
    <div
      ref={ref}
      role="menu"
      style={{ left: pos.x, top: pos.y }}
      className="bg-overlay border-edge shadow-overlay fixed z-50 min-w-48 rounded-md border p-1"
      onKeyDown={(e) => {
        const buttons = Array.from(ref.current?.querySelectorAll("button") ?? []);
        const at = buttons.indexOf(document.activeElement as HTMLButtonElement);
        if (e.key === "Escape") onClose();
        if (e.key === "ArrowDown") buttons[(at + 1) % buttons.length]?.focus();
        if (e.key === "ArrowUp") buttons[(at - 1 + buttons.length) % buttons.length]?.focus();
        e.stopPropagation();
        if (e.key.startsWith("Arrow")) e.preventDefault();
      }}
    >
      {items.map((item, i) =>
        item === "separator" ? (
          <div key={i} className="bg-edge my-1 h-px" />
        ) : (
          <button
            key={item.label}
            type="button"
            role="menuitem"
            className={cn(
              "hover:bg-surface-hover focus:bg-surface-hover flex w-full items-center justify-between gap-6 rounded-sm px-2 py-1 text-left text-sm focus:outline-none",
              item.danger ? "text-danger" : "text-fg",
            )}
            onClick={() => {
              onClose();
              item.onSelect();
            }}
          >
            {item.label}
            {item.hint && <span className="text-fg-subtle text-xs">{item.hint}</span>}
          </button>
        ),
      )}
    </div>
  );
}

export function Pane({
  session,
  sessions,
  path,
  active,
  other,
  actions,
  onFocus,
  onNavigate,
  onSession,
}: {
  session: SftpSession | null;
  sessions: SftpSession[];
  path: string | undefined;
  active: boolean;
  /** The other pane's folder, when split view has one to send things to. */
  other: { session: SftpSession; path: string } | null;
  actions: PaneActions;
  onFocus: () => void;
  onNavigate: (path: string) => void;
  onSession: (id: string | null) => void;
}) {
  const { t } = useTranslation();
  const toast = useToast();
  const qc = useQueryClient();
  const sessionId = session?.id ?? "";
  const dir = path ?? session?.home ?? "/";

  const listing = useQuery({
    queryKey: listKey(sessionId, dir),
    queryFn: async () =>
      unwrap(await api.GET("/sftp/sessions/{id}/list", { params: { path: { id: sessionId }, query: { path: dir } } })),
    enabled: !!session,
    retry: false,
    refetchOnWindowFocus: false,
  });
  // A gone session is the page's business: it drops the tab.
  useEffect(() => {
    if (listing.isError && isApiError(listing.error) && listing.error.status === 404) {
      void qc.invalidateQueries({ queryKey: ["sftp", "sessions"] });
    }
  }, [listing.isError, listing.error, qc]);

  const refresh = useCallback(() => void qc.invalidateQueries({ queryKey: listKey(sessionId, dir) }), [qc, sessionId, dir]);

  // ---- view ------------------------------------------------------------------
  const [sort, setSort] = useState<{ key: SortKey; desc: boolean }>({ key: "name", desc: false });
  const [filter, setFilter] = useState("");
  const [hidden, setHidden] = useState(false);
  const rows = useMemo(() => {
    const needle = filter.trim().toLowerCase();
    const out = (listing.data?.entries ?? []).filter(
      (e) => (hidden || !e.name.startsWith(".")) && (!needle || e.name.toLowerCase().includes(needle)),
    );
    out.sort((a, b) => {
      if (isDir(a) !== isDir(b)) return isDir(a) ? -1 : 1;
      const order = compare(a, b, sort.key);
      return sort.desc ? -order : order;
    });
    return out;
  }, [listing.data, filter, hidden, sort]);

  // ---- history ---------------------------------------------------------------
  const history = useRef<{ back: string[]; forward: string[] }>({ back: [], forward: [] });
  const go = useCallback(
    (next: string) => {
      if (next === dir) return;
      history.current = { back: [...history.current.back, dir], forward: [] };
      onNavigate(next);
    },
    [dir, onNavigate],
  );
  const back = () => {
    const previous = history.current.back.pop();
    if (previous === undefined) return;
    history.current.forward.push(dir);
    onNavigate(previous);
  };
  const forward = () => {
    const next = history.current.forward.pop();
    if (next === undefined) return;
    history.current.back.push(dir);
    onNavigate(next);
  };

  // ---- selection -------------------------------------------------------------
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [cursor, setCursor] = useState<string | null>(null);
  const anchor = useRef<string | null>(null);
  useEffect(() => {
    setSelected(new Set());
    setCursor(null);
    anchor.current = null;
    setFilter("");
  }, [dir, sessionId]);
  const picked = useMemo(() => rows.filter((e) => selected.has(e.path)), [rows, selected]);
  const selectRange = (to: string) => {
    const a = rows.findIndex((e) => e.path === (anchor.current ?? to));
    const b = rows.findIndex((e) => e.path === to);
    setSelected(new Set(rows.slice(Math.min(a, b), Math.max(a, b) + 1).map((e) => e.path)));
  };
  const clickRow = (e: MouseEvent, entry: SftpEntry) => {
    setCursor(entry.path);
    if (e.shiftKey) return selectRange(entry.path);
    anchor.current = entry.path;
    if (e.ctrlKey || e.metaKey) {
      setSelected((prev) => {
        const next = new Set(prev);
        if (!next.delete(entry.path)) next.add(entry.path);
        return next;
      });
      return;
    }
    setSelected(new Set([entry.path]));
    // Fingers have no double click, so a tap opens.
    if (window.matchMedia("(pointer: coarse)").matches) open(entry);
  };

  const open = (entry: SftpEntry) => {
    if (isDir(entry)) return go(entry.path);
    if (entry.linkKind === "broken" || entry.kind === "other") return;
    if (isImage(entry.name)) return setDialog({ kind: "image", entry });
    setDialog({ kind: "edit", entry });
  };

  // ---- dialogs and menus -----------------------------------------------------
  const [dialog, setDialog] = useState<Dialogs | null>(null);
  const [menu, setMenu] = useState<{ x: number; y: number; items: MenuItem[] } | null>(null);
  const fail = (err: unknown) => toast("error", isApiError(err) ? err.message : t("common.unknownError"));

  const toOther = (kind: "copy" | "move", entries: SftpEntry[]) => {
    if (!other || entries.length === 0) return;
    actions.transfer(kind, { sessionId, paths: entries.map((e) => e.path) }, { sessionId: other.session.id, dir: other.path });
  };

  const entryItems = (entry: SftpEntry): MenuItem[] => {
    const targets = selected.has(entry.path) ? picked : [entry];
    const one = targets.length === 1;
    return [
      ...(one ? [{ label: isDir(entry) ? t("tools.sftp.menu.open") : t("tools.sftp.menu.edit"), hint: "Enter", onSelect: () => open(entry) }] : []),
      { label: t("tools.sftp.menu.download"), onSelect: () => startDownload(sessionId, targets) },
      ...(other
        ? [
            { label: t("tools.sftp.menu.copyOther"), hint: "F5", onSelect: () => toOther("copy", targets) },
            { label: t("tools.sftp.menu.moveOther"), hint: "F6", onSelect: () => toOther("move", targets) },
          ]
        : []),
      "separator" as const,
      ...(one ? [{ label: t("tools.sftp.menu.rename"), hint: "F2", onSelect: () => setDialog({ kind: "rename", entry }) }] : []),
      { label: t("tools.sftp.menu.copyPath"), onSelect: () => void navigator.clipboard?.writeText(targets.map((e) => e.path).join("\n")) },
      { label: t("tools.sftp.menu.properties"), onSelect: () => setDialog({ kind: "props", entries: targets }) },
      "separator" as const,
      { label: t("tools.sftp.menu.delete"), hint: "Del", danger: true, onSelect: () => setDialog({ kind: "delete", entries: targets }) },
    ];
  };

  const paneItems = (): MenuItem[] => [
    { label: t("tools.sftp.menu.newFolder"), hint: "F7", onSelect: () => setDialog({ kind: "mkdir" }) },
    { label: t("tools.sftp.menu.newFile"), onSelect: () => setDialog({ kind: "touch" }) },
    { label: t("tools.sftp.menu.upload"), onSelect: () => fileInput.current?.click() },
    { label: t("tools.sftp.menu.uploadFolder"), onSelect: () => folderInput.current?.click() },
    "separator",
    { label: t("tools.sftp.menu.refresh"), onSelect: refresh },
  ];

  // ---- keyboard --------------------------------------------------------------
  const scroller = useRef<HTMLDivElement>(null);
  const [view, setView] = useState({ top: 0, height: 400 });
  useEffect(() => {
    const el = scroller.current;
    if (!el) return;
    const observer = new ResizeObserver(() => setView((v) => ({ ...v, height: el.clientHeight })));
    observer.observe(el);
    return () => observer.disconnect();
  }, [session]);

  const reveal = (index: number) => {
    const el = scroller.current;
    if (!el) return;
    const top = index * ROW;
    if (top < el.scrollTop) el.scrollTop = top;
    else if (top + ROW > el.scrollTop + el.clientHeight) el.scrollTop = top + ROW - el.clientHeight;
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if ((e.target as HTMLElement).closest("input, textarea")) return;
    const index = rows.findIndex((row) => row.path === cursor);
    const move = (to: number) => {
      const entry = rows[Math.max(0, Math.min(rows.length - 1, to))];
      if (!entry) return;
      e.preventDefault();
      setCursor(entry.path);
      reveal(rows.indexOf(entry));
      if (e.shiftKey) selectRange(entry.path);
      else {
        anchor.current = entry.path;
        setSelected(new Set([entry.path]));
      }
    };
    const targets = picked.length > 0 ? picked : rows.filter((row) => row.path === cursor);
    const take = (fn: () => void) => {
      e.preventDefault();
      fn();
    };
    switch (e.key) {
      case "ArrowDown":
        return move(index + 1);
      case "ArrowUp":
        return move(index - 1);
      case "Home":
        return move(0);
      case "End":
        return move(rows.length - 1);
      case "PageDown":
        return move(index + Math.floor(view.height / ROW));
      case "PageUp":
        return move(index - Math.floor(view.height / ROW));
      case "Enter":
        if (index >= 0) take(() => open(rows[index]));
        return;
      case "Backspace":
        return take(() => go(parentOf(dir)));
      case "Delete":
      case "F8":
        if (targets.length > 0) take(() => setDialog({ kind: "delete", entries: targets }));
        return;
      case "F2":
        if (targets.length === 1) take(() => setDialog({ kind: "rename", entry: targets[0] }));
        return;
      case "F5":
        return take(() => (other && targets.length > 0 ? toOther("copy", targets) : refresh()));
      case "F6":
        if (other && targets.length > 0) take(() => toOther("move", targets));
        return;
      case "F7":
        return take(() => setDialog({ kind: "mkdir" }));
      case "Escape":
        return setSelected(new Set());
      case "a":
        if (e.ctrlKey || e.metaKey) take(() => setSelected(new Set(rows.map((row) => row.path))));
        return;
    }
  };

  // ---- drag and drop ---------------------------------------------------------
  const [dropAt, setDropAt] = useState<string | null>(null);
  const accepts = (e: DragEvent) => e.dataTransfer.types.includes(DRAG_TYPE) || e.dataTransfer.types.includes("Files");

  const dragStart = (e: DragEvent, entry: SftpEntry) => {
    const entries = selected.has(entry.path) ? picked : [entry];
    if (!selected.has(entry.path)) setSelected(new Set([entry.path]));
    const payload: DragPayload = { sessionId, paths: entries.map((row) => row.path) };
    e.dataTransfer.setData(DRAG_TYPE, JSON.stringify(payload));
    e.dataTransfer.effectAllowed = "copyMove";
    // Chromium turns this into a file when the drag leaves for the desktop.
    // Other browsers ignore it, and the drag stays inside the page.
    const single = entries.length === 1 && !isDir(entries[0]);
    const url = single ? downloadUrl(sessionId, entries[0].path) : zipUrl(sessionId, entries.map((row) => row.path));
    const name = single ? entries[0].name : entries.length === 1 ? `${entries[0].name}.zip` : "selection.zip";
    e.dataTransfer.setData("DownloadURL", `application/octet-stream:${name.replaceAll(":", "_")}:${location.origin}${url}`);
  };

  const dragOver = (e: DragEvent, target: string) => {
    if (!accepts(e)) return;
    e.preventDefault();
    e.stopPropagation();
    if (dropAt !== target) setDropAt(target);
  };

  const drop = (e: DragEvent, target: string) => {
    if (!session) return;
    e.preventDefault();
    e.stopPropagation();
    setDropAt(null);
    onFocus();
    const raw = e.dataTransfer.getData(DRAG_TYPE);
    if (raw) {
      const from = JSON.parse(raw) as DragPayload;
      // Within one connection a drag moves, like any file manager; across
      // connections it copies, and a modifier flips either one.
      const same = from.sessionId === sessionId;
      const kind = same ? (e.ctrlKey || e.altKey ? "copy" : "move") : e.shiftKey ? "move" : "copy";
      actions.transfer(kind, from, { sessionId, dir: target });
      return;
    }
    void gatherDrop(e.dataTransfer, target).then(
      (gathered) => actions.upload(sessionId, target, gathered),
      fail,
    );
  };

  const fileInput = useRef<HTMLInputElement>(null);
  const folderInput = useRef<HTMLInputElement>(null);
  useEffect(() => {
    // React has no prop for this one.
    folderInput.current?.setAttribute("webkitdirectory", "");
  }, [session]);
  const picked_ = (e: React.ChangeEvent<HTMLInputElement>) => {
    if (e.target.files?.length) actions.upload(sessionId, dir, gatherPicked(e.target.files, dir));
    e.target.value = "";
  };

  // ---- path bar --------------------------------------------------------------
  const [editing, setEditing] = useState<string | null>(null);
  const crumbs = useMemo(() => {
    const parts = dir.split("/").filter(Boolean);
    return parts.map((part, i) => ({ label: part, path: `/${parts.slice(0, i + 1).join("/")}` }));
  }, [dir]);

  const tabs = (
    <div className="border-edge no-scrollbar flex shrink-0 items-center gap-1 overflow-x-auto border-b px-1" role="tablist">
      {sessions.map((s) => (
        <span
          key={s.id}
          role="tab"
          aria-selected={s.id === sessionId}
          className={cn(
            "-mb-px flex shrink-0 items-center gap-1 border-b-2 px-2 py-1.5 text-xs font-medium",
            s.id === sessionId ? "border-accent text-fg" : "text-fg-muted hover:text-fg border-transparent",
          )}
        >
          <button type="button" title={`${s.username}@${s.host}:${s.port}\n${s.fingerprint}`} onClick={() => onSession(s.id)}>
            {s.label}
          </button>
          <button type="button" aria-label={t("tools.sftp.disconnect", { name: s.label })} className="hover:text-danger" onClick={() => actions.disconnect(s.id)}>
            <X className="size-3" aria-hidden />
          </button>
        </span>
      ))}
      <Tooltip label={t("tools.sftp.newConnection")}>
        <Button variant="ghost" size="icon" className="size-6" aria-label={t("tools.sftp.newConnection")} onClick={() => onSession(null)}>
          <Plus />
        </Button>
      </Tooltip>
    </div>
  );

  if (!session) {
    return (
      <section className={cn("border-edge bg-surface flex min-h-0 flex-col rounded-lg border", active && "border-edge-strong")} onPointerDown={onFocus}>
        {sessions.length > 0 && tabs}
        <ConnectPanel
          onConnected={(s) => {
            void qc.invalidateQueries({ queryKey: ["sftp", "sessions"] });
            onSession(s.id);
          }}
          onCancel={sessions.length > 0 ? () => onSession(sessions[0].id) : undefined}
        />
      </section>
    );
  }

  const first = Math.max(0, Math.floor(view.top / ROW) - OVERSCAN);
  const last = Math.min(rows.length, Math.ceil((view.top + view.height) / ROW) + OVERSCAN);
  const shownBytes = picked.reduce((sum, e) => sum + (isDir(e) ? 0 : e.size), 0);
  const tool = (label: string, icon: React.ReactNode, onClick: () => void, disabled?: boolean) => (
    <Tooltip label={label}>
      <Button variant="ghost" size="icon" aria-label={label} disabled={disabled} onClick={onClick}>
        {icon}
      </Button>
    </Tooltip>
  );
  const header = (key: SortKey, label: string, className?: string) => (
    <button
      type="button"
      className={cn("text-fg-muted hover:text-fg flex items-center gap-1 truncate text-left text-xs font-medium", className)}
      onClick={() => setSort((prev) => ({ key, desc: prev.key === key ? !prev.desc : false }))}
    >
      {label}
      {sort.key === key && (sort.desc ? <ArrowDown className="size-3" aria-hidden /> : <ArrowUp className="size-3" aria-hidden />)}
    </button>
  );
  const columns = "grid grid-cols-[minmax(0,1fr)_4.5rem] @lg:grid-cols-[minmax(0,1fr)_4.5rem_9.5rem] @3xl:grid-cols-[minmax(0,1fr)_4.5rem_9.5rem_6.5rem_4.5rem] items-center gap-x-3";

  return (
    <section
      className={cn("@container border-edge bg-surface flex min-h-0 min-w-0 flex-col rounded-lg border focus:outline-none", active && "border-edge-strong")}
      tabIndex={0}
      aria-label={session.label}
      onFocus={onFocus}
      onPointerDown={onFocus}
      onKeyDown={onKeyDown}
    >
      {tabs}
      <input ref={fileInput} type="file" multiple hidden onChange={picked_} />
      <input ref={folderInput} type="file" hidden onChange={picked_} />

      <div className="border-edge flex shrink-0 flex-wrap items-center gap-0.5 border-b px-1 py-0.5">
        {tool(t("tools.sftp.back"), <ArrowLeft />, back, history.current.back.length === 0)}
        {tool(t("tools.sftp.forward"), <ArrowRight />, forward, history.current.forward.length === 0)}
        {tool(t("tools.sftp.up"), <CornerLeftUp />, () => go(parentOf(dir)), dir === "/")}
        {tool(t("tools.sftp.home"), <Home />, () => go(session.home))}
        {tool(t("tools.sftp.menu.refresh"), <RefreshCw className={cn(listing.isFetching && "animate-spin")} />, refresh)}
        <span className="bg-edge mx-1 h-5 w-px" aria-hidden />
        {tool(t("tools.sftp.menu.newFolder"), <FolderPlus />, () => setDialog({ kind: "mkdir" }))}
        {tool(t("tools.sftp.menu.newFile"), <FilePlus />, () => setDialog({ kind: "touch" }))}
        {tool(t("tools.sftp.menu.upload"), <Upload />, () => fileInput.current?.click())}
        {tool(t("tools.sftp.menu.uploadFolder"), <FolderUp />, () => folderInput.current?.click())}
        {tool(t("tools.sftp.menu.download"), <Download />, () => startDownload(sessionId, picked), picked.length === 0)}
        {tool(t("tools.sftp.menu.delete"), <Trash2 />, () => setDialog({ kind: "delete", entries: picked }), picked.length === 0)}
        <span className="bg-edge mx-1 h-5 w-px" aria-hidden />
        {tool(hidden ? t("tools.sftp.hideHidden") : t("tools.sftp.showHidden"), hidden ? <Eye /> : <EyeOff />, () => setHidden((v) => !v))}
        <Input
          aria-label={t("tools.sftp.filter")}
          placeholder={t("tools.sftp.filter")}
          className="ml-auto h-7 w-24 text-xs @3xl:w-40"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
      </div>

      <div className="border-edge flex h-8 shrink-0 items-center border-b px-2">
        {editing !== null ? (
          <input
            autoFocus
            aria-label={t("tools.sftp.path")}
            className="text-fg w-full bg-transparent font-mono text-xs focus:outline-none"
            value={editing}
            onChange={(e) => setEditing(e.target.value)}
            onBlur={() => setEditing(null)}
            onKeyDown={(e) => {
              if (e.key === "Escape") setEditing(null);
              if (e.key === "Enter") {
                const next = editing.trim();
                setEditing(null);
                if (next.startsWith("/")) go(next.length > 1 ? next.replace(/\/+$/, "") : next);
              }
            }}
          />
        ) : (
          <div className="no-scrollbar flex min-w-0 flex-1 items-center overflow-x-auto font-mono text-xs" onClick={(e) => e.target === e.currentTarget && setEditing(dir)}>
            <button type="button" className={cn("text-fg-muted hover:text-fg shrink-0 px-0.5", dropAt === "/" && "bg-accent-soft")} onClick={() => go("/")} onDragOver={(e) => dragOver(e, "/")} onDrop={(e) => drop(e, "/")}>
              /
            </button>
            {crumbs.map((crumb) => (
              <span key={crumb.path} className="flex shrink-0 items-center">
                <button
                  type="button"
                  className={cn("text-fg-muted hover:text-fg px-0.5", crumb.path === dir && "text-fg font-medium", dropAt === crumb.path && "bg-accent-soft")}
                  onClick={() => go(crumb.path)}
                  onDragOver={(e) => dragOver(e, crumb.path)}
                  onDrop={(e) => drop(e, crumb.path)}
                >
                  {crumb.label}
                </button>
                <span className="text-fg-subtle">/</span>
              </span>
            ))}
            <button type="button" className="min-w-8 flex-1 self-stretch" aria-label={t("tools.sftp.path")} onClick={() => setEditing(dir)} />
          </div>
        )}
      </div>

      <div className={cn(columns, "border-edge h-7 shrink-0 border-b px-3")}>
        {header("name", t("common.name"))}
        {header("size", t("tools.sftp.columns.size"), "justify-end")}
        {header("modified", t("tools.sftp.columns.modified"), "hidden @lg:flex")}
        {header("perms", t("tools.sftp.columns.perms"), "hidden @3xl:flex")}
        <span className="text-fg-muted hidden truncate text-xs font-medium @3xl:block">{t("tools.sftp.columns.owner")}</span>
      </div>

      <div
        ref={scroller}
        className={cn("relative min-h-0 flex-1 overflow-y-auto", dropAt === dir && "bg-accent-soft outline-accent outline-2 -outline-offset-2")}
        role="grid"
        aria-label={dir}
        onScroll={(e) => {
          const top = e.currentTarget.scrollTop;
          setView((v) => ({ ...v, top }));
        }}
        onClick={(e) => e.target === e.currentTarget && setSelected(new Set())}
        onContextMenu={(e) => {
          e.preventDefault();
          setMenu({ x: e.clientX, y: e.clientY, items: paneItems() });
        }}
        onDragOver={(e) => dragOver(e, dir)}
        onDragLeave={(e) => {
          if (!e.currentTarget.contains(e.relatedTarget as Node)) setDropAt(null);
        }}
        onDrop={(e) => drop(e, dir)}
      >
        {listing.isError && !listing.data ? (
          <ErrorState error={listing.error} onRetry={refresh} />
        ) : !listing.isLoading && rows.length === 0 ? (
          <p className="text-fg-muted pointer-events-none px-3 py-8 text-center text-sm">
            {filter ? t("tools.sftp.noMatch") : t("tools.sftp.empty")}
          </p>
        ) : (
          <div style={{ height: rows.length * ROW }} className="relative">
            {rows.slice(first, last).map((entry, i) => {
              const isSelected = selected.has(entry.path);
              return (
                <div
                  key={entry.path}
                  role="row"
                  aria-selected={isSelected}
                  draggable
                  style={{ top: (first + i) * ROW, height: ROW }}
                  className={cn(
                    columns,
                    "border-edge absolute inset-x-0 cursor-default border-b px-3 text-sm select-none",
                    isSelected ? "bg-accent-soft" : "hover:bg-surface-hover",
                    cursor === entry.path && active && "outline-accent outline-1 -outline-offset-1",
                    dropAt === entry.path && "bg-accent-soft outline-accent outline-2 -outline-offset-2",
                  )}
                  onClick={(e) => clickRow(e, entry)}
                  onDoubleClick={() => open(entry)}
                  onContextMenu={(e) => {
                    e.preventDefault();
                    e.stopPropagation();
                    if (!isSelected) setSelected(new Set([entry.path]));
                    setCursor(entry.path);
                    setMenu({ x: e.clientX, y: e.clientY, items: entryItems(entry) });
                  }}
                  onDragStart={(e) => dragStart(e, entry)}
                  onDragEnd={() => setDropAt(null)}
                  {...(isDir(entry) ? { onDragOver: (e: DragEvent) => dragOver(e, entry.path), onDrop: (e: DragEvent) => drop(e, entry.path) } : {})}
                >
                  <span className="flex min-w-0 items-center gap-2">
                    <EntryIcon entry={entry} />
                    <span className="text-fg truncate" title={entry.linkTarget ? `${entry.name} → ${entry.linkTarget}` : entry.name}>
                      {entry.name}
                    </span>
                    <button
                      type="button"
                      className="text-fg-subtle hover:text-fg ml-auto shrink-0 [@media(pointer:fine)]:hidden"
                      aria-label={t("tools.sftp.more")}
                      onClick={(e) => {
                        e.stopPropagation();
                        setMenu({ x: e.clientX, y: e.clientY, items: entryItems(entry) });
                      }}
                    >
                      <MoreHorizontal className="size-4" aria-hidden />
                    </button>
                  </span>
                  <span className="text-fg-muted text-right text-xs tabular-nums">{isDir(entry) ? "" : formatBytes(entry.size)}</span>
                  <span className="text-fg-muted hidden truncate text-xs tabular-nums @lg:block">{formatDateTime(entry.modified)}</span>
                  <span className="text-fg-muted hidden truncate font-mono text-xs @3xl:block" title={entry.mode}>{entry.perms}</span>
                  <span className="text-fg-muted hidden truncate text-xs tabular-nums @3xl:block">{`${entry.uid}:${entry.gid}`}</span>
                </div>
              );
            })}
          </div>
        )}
      </div>

      <footer className="border-edge text-fg-muted flex h-6 shrink-0 items-center gap-3 border-t px-3 text-xs tabular-nums">
        <span>{t("tools.sftp.count", { count: rows.length })}</span>
        {picked.length > 0 && <span>{t("tools.sftp.selected", { count: picked.length, size: formatBytes(shownBytes) })}</span>}
        {listing.data?.truncated && <span className="text-warning">{t("tools.sftp.truncated")}</span>}
        {listing.data?.freeBytes != null && (
          <span className="ml-auto truncate">{t("tools.sftp.free", { free: formatBytes(listing.data.freeBytes), size: formatBytes(listing.data.sizeBytes ?? 0) })}</span>
        )}
      </footer>

      {menu && <ContextMenu {...menu} onClose={() => setMenu(null)} />}

      {dialog?.kind === "mkdir" && (
        <NameDialog
          title={t("tools.sftp.menu.newFolder")}
          confirm={t("common.create")}
          onClose={() => setDialog(null)}
          onSubmit={async (name) => {
            unwrap(await api.POST("/sftp/sessions/{id}/mkdir", { params: { path: { id: sessionId } }, body: { path: joinPath(dir, name) } }));
            refresh();
          }}
        />
      )}
      {dialog?.kind === "touch" && (
        <NameDialog
          title={t("tools.sftp.menu.newFile")}
          confirm={t("common.create")}
          onClose={() => setDialog(null)}
          onSubmit={async (name) => {
            unwrap(await api.PUT("/sftp/sessions/{id}/text", { params: { path: { id: sessionId } }, body: { path: joinPath(dir, name), content: "" } }));
            refresh();
          }}
        />
      )}
      {dialog?.kind === "rename" && (
        <NameDialog
          title={t("tools.sftp.menu.rename")}
          initial={dialog.entry.name}
          confirm={t("tools.sftp.menu.rename")}
          onClose={() => setDialog(null)}
          onSubmit={async (name) => {
            unwrap(
              await api.POST("/sftp/sessions/{id}/rename", {
                params: { path: { id: sessionId } },
                body: { from: dialog.entry.path, to: joinPath(dir, name) },
              }),
            );
            refresh();
          }}
        />
      )}
      {dialog?.kind === "props" && <PropertiesDialog sessionId={sessionId} entries={dialog.entries} onDone={refresh} onClose={() => setDialog(null)} />}
      {dialog?.kind === "edit" && (
        <EditorDialog sessionId={sessionId} path={dialog.entry.path} name={dialog.entry.name} onSaved={refresh} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "image" && <ImageDialog sessionId={sessionId} path={dialog.entry.path} name={dialog.entry.name} onClose={() => setDialog(null)} />}
      <ConfirmDialog
        open={dialog?.kind === "delete"}
        onOpenChange={(isOpen) => !isOpen && setDialog(null)}
        title={t("tools.sftp.delete.title", { count: dialog?.kind === "delete" ? dialog.entries.length : 0 })}
        body={
          dialog?.kind === "delete" ? (
            <>
              <span className="block">{t("tools.sftp.delete.body", { name: session.label })}</span>
              <span className="text-fg mt-2 block max-h-32 overflow-y-auto font-mono text-xs">
                {dialog.entries.slice(0, 20).map((e) => (
                  <span key={e.path} className="block truncate">{baseName(e.path)}{isDir(e) ? "/" : ""}</span>
                ))}
              </span>
            </>
          ) : null
        }
        confirmLabel={t("common.delete")}
        onConfirm={() => {
          if (dialog?.kind === "delete") actions.remove(sessionId, dialog.entries.map((e) => e.path));
          setDialog(null);
        }}
      />
    </section>
  );
}
