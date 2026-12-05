// Saving finished downloads to the phone. The Web Share API with files is what
// puts the "Save Image / Save Video" button in iOS's share sheet, so a whole
// batch lands in Photos in one tap. Safari only opens the sheet inside the
// user's tap, a few seconds at most after it, so the files have to be in memory
// BEFORE the tap: they are fetched in the background as soon as they finish.
import { useCallback, useEffect, useRef, useState } from "react";

export type SaveFile = {
  /** The file's id, also its cache key. */
  id: string;
  grabId: string;
  name: string;
  mime: string;
  bytes: number;
};

/** True on iPhone and iPad, including iPadOS reporting itself as a Mac. */
export function isIOS(): boolean {
  const ua = navigator.userAgent;
  return (
    /iPad|iPhone|iPod/.test(ua) ||
    (ua.includes("Macintosh") && navigator.maxTouchPoints > 1)
  );
}

/** Whether this browser can hand real files to the share sheet. */
export function canShareFiles(): boolean {
  try {
    if (
      typeof navigator.share !== "function" ||
      typeof navigator.canShare !== "function"
    )
      return false;
    return navigator.canShare({
      files: [new File([new Uint8Array(1)], "a.jpg", { type: "image/jpeg" })],
    });
  } catch {
    return false;
  }
}

export const fileUrl = (f: Pick<SaveFile, "grabId" | "id">, inline = false) =>
  `/api/grab/${f.grabId}/files/${f.id}${inline ? "?inline=1" : ""}`;

export const thumbUrl = (f: Pick<SaveFile, "grabId" | "id">) =>
  `/api/grab/${f.grabId}/files/${f.id}/thumb`;

/** How much is fetched ahead of the tap: the part about to be saved and the
 *  one after it. A phone holds fetched files in memory, and a tab that holds
 *  gigabytes is the one iOS kills or whose share sheet fails. */
export const CACHE_BYTES = 900 * 1024 * 1024;
/** One share sheet takes at most this much. 31 videos of 1.6 GB in one sheet
 *  failed on an iPhone; parts of a few hundred MB save reliably, each with one
 *  tap. A file larger than this goes alone. */
export const BATCH_BYTES = 400 * 1024 * 1024;
export const BATCH_COUNT = 12;

/** Splits files into groups a share sheet can take, keeping their order. */
export function batches<T extends { bytes: number }>(files: T[]): T[][] {
  const out: T[][] = [];
  let cur: T[] = [];
  let size = 0;
  for (const f of files) {
    if (
      cur.length > 0 &&
      (size + f.bytes > BATCH_BYTES || cur.length >= BATCH_COUNT)
    ) {
      out.push(cur);
      cur = [];
      size = 0;
    }
    cur.push(f);
    size += f.bytes;
  }
  if (cur.length > 0) out.push(cur);
  return out;
}

/** A plain ASCII name for the share sheet: Photos ignores it, and a long or
 *  exotic title only gives the sheet something to choke on. */
export function shareName(f: Pick<SaveFile, "id" | "name">): string {
  const dot = f.name.lastIndexOf(".");
  const ext =
    dot > 0
      ? f.name
          .slice(dot + 1)
          .replace(/[^A-Za-z0-9]/g, "")
          .slice(0, 5)
          .toLowerCase()
      : "";
  return `${f.id.replace(/[^A-Za-z0-9]/g, "").slice(-12) || "file"}${ext ? "." + ext : ""}`;
}

export async function fetchAsFile(
  f: SaveFile,
  signal?: AbortSignal,
): Promise<File> {
  const res = await fetch(fileUrl(f, true), {
    credentials: "same-origin",
    signal,
  });
  if (!res.ok) throw new Error(`HTTP ${res.status}`);
  const blob = await res.blob();
  // The type must be right or the share sheet will not offer Photos.
  return new File([blob], shareName(f), {
    type: f.mime,
    lastModified: Date.now(),
  });
}

/**
 * A store of fetched files keyed by id, with a memory ceiling. Files that are no
 * longer wanted are dropped first; the newest wanted ones stay.
 */
export function useFileCache(wanted: SaveFile[], enabled: boolean) {
  const cache = useRef(new Map<string, File>());
  const inflight = useRef(new Map<string, Promise<boolean>>());
  const [version, setVersion] = useState(0);
  const bump = useCallback(() => setVersion((v) => v + 1), []);

  // Drop what is no longer in the list (deleted or expired).
  useEffect(() => {
    const keep = new Set(wanted.map((f) => f.id));
    let changed = false;
    for (const id of [...cache.current.keys()]) {
      if (!keep.has(id)) {
        cache.current.delete(id);
        changed = true;
      }
    }
    if (changed) bump();
  }, [wanted, bump]);

  const used = () =>
    [...cache.current.values()].reduce((n, f) => n + f.size, 0);

  /**
   * Fetch one file into the cache; true when it is there afterwards. A file
   * already being fetched (by the background pass) is waited for, not fetched
   * twice. Only an explicit request (with `keep`, the files the current share
   * needs) may evict others to make room; the background pass never does.
   */
  const load = useCallback(
    (f: SaveFile, keep?: Set<string>): Promise<boolean> => {
      if (cache.current.has(f.id)) return Promise.resolve(true);
      const running = inflight.current.get(f.id);
      if (running) return running;
      const p = (async () => {
        if (used() + f.bytes > CACHE_BYTES) {
          // The background pass stops at the ceiling. A tap asks for what it
          // needs regardless, after dropping files this share does not use.
          if (!keep) return false;
          for (const id of [...cache.current.keys()]) {
            if (used() + f.bytes <= CACHE_BYTES) break;
            if (!keep.has(id)) cache.current.delete(id);
          }
        }
        const file = await fetchAsFile(f);
        cache.current.set(f.id, file);
        bump();
        return true;
      })().finally(() => inflight.current.delete(f.id));
      inflight.current.set(f.id, p);
      return p;
    },
    [bump],
  );

  // Background prefetch, three at a time, oldest finished first.
  useEffect(() => {
    if (!enabled) return;
    let stop = false;
    const queue = wanted.filter((f) => !cache.current.has(f.id));
    const worker = async () => {
      for (;;) {
        const f = queue.shift();
        if (!f || stop) return;
        try {
          await load(f);
        } catch {
          /* it will be fetched on demand, and report then */
        }
      }
    };
    void Promise.all([worker(), worker(), worker()]);
    return () => {
      stop = true;
    };
  }, [wanted, enabled, load]);

  return {
    version,
    has: (id: string) => cache.current.has(id),
    get: (id: string) => cache.current.get(id),
    load,
  };
}

/** Tells the server why a share failed: the browser's error, counts and bytes,
 *  never names. The server log is the only place a phone's error can be read. */
export function reportShare(
  stage: string,
  e: unknown,
  files: (File | { bytes: number })[],
) {
  try {
    void fetch("/api/grab/share-report", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({
        stage,
        error: describe(e),
        files: files.length,
        bytes: files.reduce(
          (n, f) => n + (f instanceof File ? f.size : f.bytes),
          0,
        ),
      }),
    });
  } catch {
    /* reporting must never make things worse */
  }
}

/** "Name: message" of whatever the browser threw, so a failure says why. */
export function describe(e: unknown): string {
  if (e instanceof DOMException) return `${e.name}: ${e.message}`;
  if (e instanceof Error) return `${e.name}: ${e.message}`;
  return String(e);
}

export function isAbort(e: unknown): boolean {
  return e instanceof DOMException && e.name === "AbortError";
}

/** The browser wants a fresh tap before it will open the sheet. */
export function needsTap(e: unknown): boolean {
  return e instanceof DOMException && e.name === "NotAllowedError";
}
