import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ChevronDown, ChevronUp, X } from "lucide-react";
import { cn, formatBytes } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { Button } from "@/ui/button";
import type { Pending, SftpTask } from "./shared";
import { parentOf } from "./shared";

type UploadStatus = "queued" | "running" | "done" | "skipped" | "failed" | "cancelled";

export type Upload = {
  id: number;
  sessionId: string;
  name: string;
  path: string;
  loaded: number;
  total: number;
  status: UploadStatus;
  error?: string;
};

/** How many files go up at once. Past this the browser's own limit queues them. */
const PARALLEL = 3;

/**
 * useUploads is the queue for files coming from this computer. They go one
 * request per file so each has its own progress, its own failure, and can be
 * cancelled alone.
 */
export function useUploads(onLanded: (sessionId: string, dir: string) => void, onGone: (sessionId: string) => void) {
  const [uploads, setUploads] = useState<Upload[]>([]);
  const queue = useRef<{ upload: Upload; file: File; overwrite: boolean }[]>([]);
  const live = useRef(new Map<number, XMLHttpRequest>());
  const nextId = useRef(1);
  const callbacks = useRef({ onLanded, onGone });
  callbacks.current = { onLanded, onGone };

  const patch = useCallback((id: number, change: Partial<Upload>) => {
    setUploads((rows) => rows.map((row) => (row.id === id ? { ...row, ...change } : row)));
  }, []);

  const pump = useCallback(() => {
    while (live.current.size < PARALLEL && queue.current.length > 0) {
      const { upload, file, overwrite } = queue.current.shift()!;
      const xhr = new XMLHttpRequest();
      live.current.set(upload.id, xhr);
      patch(upload.id, { status: "running" });
      const query = `path=${encodeURIComponent(upload.path)}${overwrite ? "&overwrite=1" : ""}`;
      xhr.open("PUT", `/api/sftp/sessions/${upload.sessionId}/upload?${query}`);
      xhr.upload.onprogress = (e) => patch(upload.id, { loaded: e.loaded });
      const finish = (change: Partial<Upload>) => {
        live.current.delete(upload.id);
        patch(upload.id, change);
        callbacks.current.onLanded(upload.sessionId, parentOf(upload.path));
        pump();
      };
      xhr.onload = () => {
        if (xhr.status < 300) return finish({ status: "done", loaded: upload.total });
        if (xhr.status === 409) return finish({ status: "skipped" });
        if (xhr.status === 404) callbacks.current.onGone(upload.sessionId);
        let message = xhr.statusText;
        try {
          message = (JSON.parse(xhr.responseText) as { message?: string }).message ?? message;
        } catch {
          // A proxy's error page, say. The status text stands.
        }
        finish({ status: "failed", error: message });
      };
      xhr.onerror = () => finish({ status: "failed", error: "connection lost" });
      xhr.onabort = () => finish({ status: "cancelled" });
      xhr.send(file);
    }
  }, [patch]);

  const enqueue = useCallback(
    (sessionId: string, files: Pending[], overwrite: boolean) => {
      const added = files.map(({ file, path }) => {
        const upload: Upload = {
          id: nextId.current++, sessionId, name: file.name, path, loaded: 0, total: file.size, status: "queued",
        };
        queue.current.push({ upload, file, overwrite });
        return upload;
      });
      setUploads((rows) => [...rows, ...added]);
      pump();
    },
    [pump],
  );

  const cancel = useCallback(
    (id: number) => {
      const xhr = live.current.get(id);
      if (xhr) return xhr.abort();
      queue.current = queue.current.filter((q) => q.upload.id !== id);
      patch(id, { status: "cancelled" });
    },
    [patch],
  );

  const clear = useCallback(() => {
    setUploads((rows) => rows.filter((row) => row.status === "running" || row.status === "queued"));
  }, []);

  // A page unload would silently cut every upload off mid-file.
  const active = uploads.some((row) => row.status === "running" || row.status === "queued");
  useEffect(() => {
    if (!active) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [active]);

  return { uploads, enqueue, cancel, clear };
}

const uploadTone = { queued: "neutral", running: "info", done: "success", skipped: "warning", failed: "danger", cancelled: "neutral" } as const;
const taskTone = { running: "info", done: "success", failed: "danger", cancelled: "neutral" } as const;

function Bar({ share, tone }: { share: number; tone: "info" | "success" | "danger" | "neutral" | "warning" }) {
  return (
    <span className="bg-edge block h-1 overflow-hidden rounded-[1px]" aria-hidden>
      <span
        className={cn("block h-full", tone === "danger" ? "bg-danger" : tone === "success" ? "bg-success" : "bg-accent")}
        style={{ width: `${Math.min(100, share * 100)}%` }}
      />
    </span>
  );
}

/** Transfers is the queue under the panes: what is moving, and what went wrong. */
export function Transfers({
  uploads,
  tasks,
  onCancelUpload,
  onCancelTask,
  onClear,
}: {
  uploads: Upload[];
  tasks: SftpTask[];
  onCancelUpload: (id: number) => void;
  onCancelTask: (id: string) => void;
  onClear: () => void;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(true);
  const active =
    uploads.filter((u) => u.status === "running" || u.status === "queued").length +
    tasks.filter((task) => task.status === "running").length;
  const failed = uploads.filter((u) => u.status === "failed").length + tasks.filter((task) => task.status === "failed").length;
  const total = uploads.length + tasks.length;
  if (total === 0) return null;

  return (
    <section className="border-edge bg-surface shrink-0 rounded-lg border" aria-label={t("tools.sftp.transfers.title")}>
      <div className="flex h-8 items-center gap-3 px-3">
        <button type="button" className="text-fg flex items-center gap-1.5 text-xs font-medium" onClick={() => setOpen((v) => !v)} aria-expanded={open}>
          {open ? <ChevronDown className="size-3.5" aria-hidden /> : <ChevronUp className="size-3.5" aria-hidden />}
          {t("tools.sftp.transfers.title")}
        </button>
        <span className="text-fg-muted text-xs tabular-nums">
          {t("tools.sftp.transfers.summary", { active, total })}
          {failed > 0 && <span className="text-danger ml-2">{t("tools.sftp.transfers.failed", { count: failed })}</span>}
        </span>
        <Button variant="ghost" size="sm" className="ml-auto" onClick={onClear}>
          {t("tools.sftp.transfers.clear")}
        </Button>
      </div>
      {open && (
        <ul className="border-edge max-h-40 overflow-y-auto border-t">
          {tasks.map((task) => {
            const share = task.bytes > 0 ? task.bytesDone / task.bytes : task.items > 0 ? task.itemsDone / task.items : 0;
            return (
              <li key={task.id} className="border-edge grid grid-cols-[1fr_auto] items-center gap-x-3 border-b px-3 py-1.5 text-xs last:border-b-0">
                <div className="min-w-0">
                  <p className="text-fg truncate" title={task.current || task.to}>
                    {t(`tools.sftp.transfers.kind.${task.kind}`, { from: task.from, to: task.to })}
                  </p>
                  {task.status === "running" && <Bar share={share} tone="info" />}
                  {task.error && <p className="text-danger truncate" title={task.error}>{task.error}</p>}
                  {task.status === "running" && task.current && <p className="text-fg-muted truncate font-mono">{task.current}</p>}
                </div>
                <div className="flex items-center gap-2">
                  <span className="text-fg-muted tabular-nums">
                    {task.bytes > 0
                      ? `${formatBytes(task.bytesDone)} / ${formatBytes(task.bytes)}`
                      : `${task.itemsDone} / ${task.items}`}
                    {task.skipped > 0 && ` · ${t("tools.sftp.transfers.skipped", { count: task.skipped })}`}
                  </span>
                  <StatusText tone={taskTone[task.status]}>{t(`tools.sftp.transfers.status.${task.status}`)}</StatusText>
                  <Button variant="ghost" size="icon" aria-label={t("common.cancel")} onClick={() => onCancelTask(task.id)}>
                    <X />
                  </Button>
                </div>
              </li>
            );
          })}
          {uploads
            .slice()
            .reverse()
            .map((u) => (
              <li key={u.id} className="border-edge grid grid-cols-[1fr_auto] items-center gap-x-3 border-b px-3 py-1.5 text-xs last:border-b-0">
                <div className="min-w-0">
                  <p className="text-fg truncate" title={u.path}>{u.name}</p>
                  {u.status === "running" && <Bar share={u.total > 0 ? u.loaded / u.total : 0} tone="info" />}
                  {u.error && <p className="text-danger truncate" title={u.error}>{u.error}</p>}
                </div>
                <div className="flex items-center gap-2">
                  <span className="text-fg-muted tabular-nums">{formatBytes(u.total)}</span>
                  <StatusText tone={uploadTone[u.status]}>{t(`tools.sftp.transfers.status.${u.status}`)}</StatusText>
                  {(u.status === "running" || u.status === "queued") && (
                    <Button variant="ghost" size="icon" aria-label={t("common.cancel")} onClick={() => onCancelUpload(u.id)}>
                      <X />
                    </Button>
                  )}
                </div>
              </li>
            ))}
        </ul>
      )}
    </section>
  );
}
