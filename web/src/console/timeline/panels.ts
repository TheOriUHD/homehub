// The panels a person put beside the scrubber. Kept in localStorage so a
// set-up survives reloads, and carried in the link (?p=) when a moment is
// shared, so the receiver sees the same panels at the same time.

/** Size on the 12-column grid: w columns, h rows of 56px. Absent on lists saved before sizes existed. */
export interface Sized {
  w?: number;
  h?: number;
}

export type Panel = Sized &
  (
    | { kind: "camera"; nvr: string; camera: string }
    | { kind: "ha"; resource: string; metric: string }
    | { kind: "metric"; resource: string; metric: string }
    | { kind: "events" }
  );

export const COLS = 12;
export const ROW_PX = 56;
const DEFAULT: Record<Panel["kind"], [number, number]> = { camera: [6, 6], ha: [2, 2], metric: [2, 2], events: [4, 6] };
const MIN: Record<Panel["kind"], [number, number]> = { camera: [4, 4], ha: [2, 2], metric: [2, 2], events: [3, 4] };
const MAX_H = 16;

/** The panel's size, defaulted and clamped to its kind's minimum. */
export function sizeOf(p: Panel): { w: number; h: number } {
  return clampSize(p.kind, p.w ?? DEFAULT[p.kind][0], p.h ?? DEFAULT[p.kind][1]);
}

export function clampSize(kind: Panel["kind"], w: number, h: number): { w: number; h: number } {
  const [mw, mh] = MIN[kind];
  return { w: Math.min(COLS, Math.max(mw, Math.round(w))), h: Math.min(MAX_H, Math.max(mh, Math.round(h))) };
}

export const panelKey = (p: Panel) =>
  p.kind === "camera" ? `camera:${p.nvr}/${p.camera}` : p.kind === "events" ? "events" : `${p.kind}:${p.resource}|${p.metric}`;

const STORE = "hh.timeline.panels";

function valid(x: unknown): x is Panel {
  if (!x || typeof x !== "object") return false;
  const p = x as Record<string, unknown>;
  if (p.w !== undefined && typeof p.w !== "number") return false;
  if (p.h !== undefined && typeof p.h !== "number") return false;
  if (p.kind === "camera") return typeof p.nvr === "string" && typeof p.camera === "string";
  if (p.kind === "ha" || p.kind === "metric") return typeof p.resource === "string" && typeof p.metric === "string";
  return p.kind === "events";
}

function parse(raw: string | null | undefined): Panel[] | null {
  if (!raw) return null;
  try {
    const v: unknown = JSON.parse(raw);
    return Array.isArray(v) ? v.filter(valid) : null;
  } catch {
    return null;
  }
}

export function loadPanels(fromUrl?: string): Panel[] {
  const url = parse(fromUrl);
  if (url) return url;
  try {
    return parse(localStorage.getItem(STORE)) ?? [];
  } catch {
    return [];
  }
}

export function savePanels(panels: Panel[]) {
  try {
    localStorage.setItem(STORE, JSON.stringify(panels));
  } catch {
    /* private mode: the set-up lasts for this visit */
  }
}

export const encodePanels = (panels: Panel[]) => JSON.stringify(panels);
