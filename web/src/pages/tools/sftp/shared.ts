// What the SFTP browser's pieces share: types, path helpers and the two raw
// routes the generated client cannot stream.
import type { ApiSchemas } from "@/lib/api";

export type SftpSession = ApiSchemas["SftpSession"];
export type SftpEntry = ApiSchemas["SftpEntry"];
export type SftpListing = ApiSchemas["SftpListing"];
export type SftpTask = ApiSchemas["SftpTask"];

export const isDir = (e: SftpEntry) => e.kind === "dir" || e.linkKind === "dir";

export function joinPath(dir: string, name: string): string {
  return `${dir.replace(/\/+$/, "")}/${name}`;
}

export function parentOf(path: string): string {
  const trimmed = path.replace(/\/+$/, "");
  const cut = trimmed.lastIndexOf("/");
  return cut <= 0 ? "/" : trimmed.slice(0, cut);
}

export function baseName(path: string): string {
  return path.replace(/\/+$/, "").split("/").pop() ?? path;
}

/** A name must stay one path segment. */
export function validName(name: string): boolean {
  return name.trim() !== "" && !name.includes("/") && name !== "." && name !== "..";
}

export function listKey(sessionId: string, path: string) {
  return ["sftp", "list", sessionId, path] as const;
}

export function downloadUrl(sessionId: string, path: string): string {
  return `/api/sftp/sessions/${sessionId}/download?path=${encodeURIComponent(path)}`;
}

export function zipUrl(sessionId: string, paths: string[]): string {
  return `/api/sftp/sessions/${sessionId}/zip?${paths.map((p) => `path=${encodeURIComponent(p)}`).join("&")}`;
}

/** Browsers and proxies start dropping long URLs near 8 KB. */
const MAX_URL = 6000;

/**
 * startDownload hands a download to the browser, so it shows in its own bar and
 * survives leaving this page. One file goes as itself, anything else as a zip.
 */
export function startDownload(sessionId: string, entries: SftpEntry[]) {
  if (entries.length === 0) return;
  const paths = entries.map((e) => e.path);
  const single = entries.length === 1 && !isDir(entries[0]);
  const url = single ? downloadUrl(sessionId, paths[0]) : zipUrl(sessionId, paths);
  if (url.length <= MAX_URL) {
    const a = document.createElement("a");
    a.href = url;
    a.download = "";
    a.click();
    return;
  }
  const form = document.createElement("form");
  form.method = "post";
  form.action = `/api/sftp/sessions/${sessionId}/zip`;
  for (const p of paths) {
    const input = document.createElement("input");
    input.type = "hidden";
    input.name = "path";
    input.value = p;
    form.append(input);
  }
  document.body.append(form);
  form.submit();
  form.remove();
}

/** A file on its way up, with the path it lands on. */
export type Pending = { file: File; path: string };

/** What a drop or file picker yields: files, and folders that may be empty. */
export type Gathered = { files: Pending[]; dirs: string[] };

function readAll(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
  // readEntries hands back at most 100 at a time and ends with an empty batch.
  return new Promise((resolve, reject) => {
    const all: FileSystemEntry[] = [];
    const next = () =>
      reader.readEntries((batch) => {
        if (batch.length === 0) return resolve(all);
        all.push(...batch);
        next();
      }, reject);
    next();
  });
}

async function gatherEntry(entry: FileSystemEntry, dir: string, out: Gathered): Promise<void> {
  const target = joinPath(dir, entry.name);
  if (entry.isFile) {
    const file = await new Promise<File>((resolve, reject) => (entry as FileSystemFileEntry).file(resolve, reject));
    out.files.push({ file, path: target });
    return;
  }
  out.dirs.push(target);
  const children = await readAll((entry as FileSystemDirectoryEntry).createReader());
  for (const child of children) await gatherEntry(child, target, out);
}

/**
 * gatherDrop walks whatever came off the desktop. The entries have to be taken
 * from the event synchronously: the list is emptied once the handler returns.
 */
export async function gatherDrop(data: DataTransfer, dir: string): Promise<Gathered> {
  const out: Gathered = { files: [], dirs: [] };
  const entries = Array.from(data.items)
    .filter((item) => item.kind === "file")
    .map((item) => item.webkitGetAsEntry())
    .filter((e): e is FileSystemEntry => e !== null);
  if (entries.length === 0) {
    for (const file of Array.from(data.files)) out.files.push({ file, path: joinPath(dir, file.name) });
    return out;
  }
  for (const entry of entries) await gatherEntry(entry, dir, out);
  return out;
}

/** gatherPicked reads a file input, which keeps folder structure in webkitRelativePath. */
export function gatherPicked(files: FileList, dir: string): Gathered {
  const out: Gathered = { files: [], dirs: [] };
  for (const file of Array.from(files)) {
    out.files.push({ file, path: joinPath(dir, file.webkitRelativePath || file.name) });
  }
  return out;
}

/** The top-level names of a gathered drop, which is what can collide. */
export function topNames(gathered: Gathered, dir: string): string[] {
  const names = new Set<string>();
  const prefix = dir.replace(/\/+$/, "") + "/";
  for (const p of [...gathered.files.map((f) => f.path), ...gathered.dirs]) {
    names.add(p.slice(prefix.length).split("/")[0]);
  }
  return [...names];
}

const IMAGE = /\.(png|jpe?g|gif|webp|avif|bmp|svg|ico)$/i;
export const isImage = (name: string) => IMAGE.test(name);

/** Internal drag payload. The type name is what tells it from a desktop drop. */
export const DRAG_TYPE = "application/x-homehub-sftp";
export type DragPayload = { sessionId: string; paths: string[] };

const LAYOUT_KEY = "hh-sftp-layout";

export type PaneLayout = { sessionId: string | null; paths: Record<string, string> };
export type Layout = { split: boolean; panes: [PaneLayout, PaneLayout] };

export function loadLayout(): Layout {
  try {
    const raw = localStorage.getItem(LAYOUT_KEY);
    if (raw) return JSON.parse(raw) as Layout;
  } catch {
    // Private mode or a malformed value: start clean.
  }
  return { split: false, panes: [{ sessionId: null, paths: {} }, { sessionId: null, paths: {} }] };
}

export function saveLayout(layout: Layout) {
  try {
    localStorage.setItem(LAYOUT_KEY, JSON.stringify(layout));
  } catch {
    // Only a convenience: the page works without it.
  }
}
