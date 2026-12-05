// Protect's dashboard (screenshot 35, Aperture's Dashboard): the overview
// column on the left and the live wall beside it. Tiles are 16:9, abut with
// no gap and no radius, and the column count is whichever gives the biggest
// tiles (a short last row is centred). The view bar floats over the bottom
// of the wall and shows only while the pointer is near it.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useNavigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Camera as CameraIcon, Check, LayoutGrid, ListChecks, Maximize, Minimize, MoreVertical, PanelLeftClose, PanelLeftOpen, Play } from "lucide-react";
import { cn } from "@/lib/utils";
import { Empty, useDesktop } from "../ui";
import { errorText, snapshotUrl, useNow, useOverview, useProtectNvr, type ProtectCamera, go } from "./data";
import { OverviewColumn } from "./overview";
import { LiveVideo, NoNvr } from "./parts";
import { fmtStamp } from "./timeline/format";

const SIDEBAR_KEY = "hh.protect.overview";
const VIEW_KEY = "hh.protect.view";
const QUALITY_KEY = "hh.protect.quality";
const BAR_ZONE = 120;
const MIN_TILE_W = 260;

const readLS = (k: string, d: string) => {
  try {
    return localStorage.getItem(k) ?? d;
  } catch {
    return d;
  }
};
const writeLS = (k: string, v: string) => {
  try {
    localStorage.setItem(k, v);
  } catch {
    /* private mode */
  }
};

/** Aperture's fitWall: the column count giving the widest 16:9 tile. */
export function fitWall(n: number, w: number, h: number) {
  let cols = 1;
  let tileW = 0;
  for (let c = 1; c <= Math.max(1, n); c++) {
    const tw = Math.min(w / c, (h / Math.ceil(n / c)) * (16 / 9));
    if (tw > tileW + 0.5) {
      tileW = tw;
      cols = c;
    }
  }
  const scroll = tileW < MIN_TILE_W && w > 0;
  if (scroll) {
    cols = Math.max(1, Math.floor(w / MIN_TILE_W));
    tileW = Math.max(MIN_TILE_W, w / cols);
  }
  return { cols, tileW, tileH: (tileW * 9) / 16, scroll };
}

/**
 * UniFi's wall (screenshot 35): rows from fitWall, then the height shared out
 * so a short last row grows. Each row is capped by its width (k tiles of
 * 16:9 across the wall); the rest of the height is split evenly among the
 * rows that can still grow. Three cameras give two tiles over one larger one.
 */
export function layoutWall(n: number, w: number, h: number): { rows: { count: number; tileW: number; tileH: number }[]; scroll: boolean } {
  const fit = fitWall(n, w, h);
  const counts: number[] = [];
  for (let left = n; left > 0; left -= fit.cols) counts.push(Math.min(fit.cols, left));
  if (fit.scroll) return { rows: counts.map((count) => ({ count, tileW: fit.tileW, tileH: fit.tileH })), scroll: true };
  const cap = counts.map((k) => (w / k) * (9 / 16));
  const height = counts.map(() => 0);
  let open = counts.map((_, i) => i);
  let left = h;
  while (open.length > 0) {
    const share = left / open.length;
    const capped = open.filter((i) => cap[i] <= share);
    if (capped.length === 0) {
      for (const i of open) height[i] = share;
      break;
    }
    for (const i of capped) {
      height[i] = cap[i];
      left -= cap[i];
    }
    open = open.filter((i) => cap[i] > share);
  }
  return { rows: counts.map((count, i) => ({ count, tileH: height[i], tileW: (height[i] * 16) / 9 })), scroll: false };
}

export function ProtectLivePage() {
  const { t } = useTranslation();
  const { nvr, isLoading } = useProtectNvr();
  const overview = useOverview(nvr?.id);
  const desktop = useDesktop();
  const [sidebar, setSidebar] = useState(() => readLS(SIDEBAR_KEY, "open") !== "closed");

  if (isLoading) return null;
  if (!nvr) return <NoNvr />;
  if (overview.isError) {
    return (
      <Empty icon={LayoutGrid} title={t("console.protect.errors.overview")}>
        {errorText(overview.error, t)}
      </Empty>
    );
  }
  if (!overview.data) return null;
  const data = overview.data;

  const toggle = () =>
    setSidebar((o) => {
      writeLS(SIDEBAR_KEY, o ? "closed" : "open");
      return !o;
    });

  return (
    <div className="flex h-full min-h-0">
      {desktop && sidebar && (
        <aside className="relative w-[324px] shrink-0 overflow-y-auto py-3 pl-3.5">
          <OverviewColumn nvr={nvr} data={data} />
        </aside>
      )}
      <div className="relative flex min-w-0 flex-1 flex-col">
        {desktop && (
          <button
            type="button"
            onClick={toggle}
            title={sidebar ? t("console.protect.wall.hideOverview") : t("console.protect.wall.showOverview")}
            aria-label={sidebar ? t("console.protect.wall.hideOverview") : t("console.protect.wall.showOverview")}
            className="border-line bg-ink-900 text-fg-faint hover:text-fg absolute top-[108px] left-0 z-10 grid h-7 w-3.5 cursor-pointer place-items-center rounded-r-md border border-l-0"
          >
            {sidebar ? <PanelLeftClose className="size-3.5" /> : <PanelLeftOpen className="size-3.5" />}
          </button>
        )}
        <Wall nvr={nvr.id} cameras={data.cameras} />
      </div>
    </div>
  );
}

function Wall({ nvr, cameras }: { nvr: string; cameras: ProtectCamera[] }) {
  const { t } = useTranslation();
  const now = useNow(1000);
  const wallRef = useRef<HTMLDivElement>(null);
  const [fullscreen, setFullscreen] = useState(false);
  const [nearBar, setNearBar] = useState(false);
  const [viewIds, setViewIds] = useState<string[] | null>(() => {
    try {
      const raw = JSON.parse(readLS(VIEW_KEY, "null")) as unknown;
      return Array.isArray(raw) ? (raw as string[]) : null;
    } catch {
      return null;
    }
  });
  const [quality, setQuality] = useState<"sub" | "main">(() => (readLS(QUALITY_KEY, "sub") === "main" ? "main" : "sub"));

  useEffect(() => {
    const on = () => setFullscreen(document.fullscreenElement === wallRef.current);
    document.addEventListener("fullscreenchange", on);
    return () => document.removeEventListener("fullscreenchange", on);
  }, []);

  const custom = useMemo(() => (viewIds ? cameras.filter((c) => viewIds.includes(c.id)) : []), [cameras, viewIds]);
  const shown = custom.length > 0 ? custom : cameras;
  const isCustom = custom.length > 0;

  const setView = (ids: string[] | null) => {
    setViewIds(ids);
    writeLS(VIEW_KEY, JSON.stringify(ids));
  };
  const toggleFullscreen = () => {
    if (document.fullscreenElement) void document.exitFullscreen();
    else void wallRef.current?.requestFullscreen?.();
  };

  return (
    <div
      ref={wallRef}
      onPointerMove={(e) => {
        if (e.pointerType === "touch") return;
        const r = e.currentTarget.getBoundingClientRect();
        setNearBar(r.bottom - e.clientY <= BAR_ZONE);
      }}
      onPointerLeave={() => setNearBar(false)}
      className={cn("relative min-h-0 flex-1", fullscreen && "bg-black")}
    >
      {cameras.length === 0 ? (
        <Empty icon={LayoutGrid} title={t("console.protect.wall.noCameras")} />
      ) : (
        <CameraWall nvr={nvr} cameras={shown} now={now} bare={fullscreen} quality={quality} />
      )}
      {cameras.length > 0 && (
        <div className={cn("pointer-events-none absolute bottom-[50px] z-20 flex justify-center", fullscreen ? "inset-x-0" : "right-6 left-5")}>
          <ViewBar
            near={nearBar}
            label={isCustom ? t("console.protect.wall.customView") : t("console.protect.wall.allCameras")}
            count={shown.length}
            cameras={cameras}
            selected={isCustom ? custom.map((c) => c.id) : null}
            onView={setView}
            quality={quality}
            onQuality={(q) => {
              setQuality(q);
              writeLS(QUALITY_KEY, q);
            }}
            fullscreen={fullscreen}
            onFullscreen={toggleFullscreen}
          />
        </div>
      )}
    </div>
  );
}

function CameraWall({
  nvr,
  cameras,
  now,
  bare,
  quality,
}: {
  nvr: string;
  cameras: ProtectCamera[];
  now: number;
  bare: boolean;
  quality: "sub" | "main";
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [box, setBox] = useState({ w: 0, h: 0 });
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => setBox({ w: el.clientWidth, h: el.clientHeight });
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    measure();
    return () => ro.disconnect();
  }, []);
  const { rows, scroll } = layoutWall(cameras.length, box.w, box.h);
  let at = 0;

  return (
    <div className={cn("absolute inset-0", bare ? "p-0" : "pt-3 pr-6 pb-3.5 pl-5", scroll ? "overflow-y-auto" : "overflow-hidden")}>
      <div ref={ref} className="h-full w-full">
        {box.w > 0 &&
          rows.map((row, r) => {
            const slice = cameras.slice(at, at + row.count);
            at += row.count;
            return (
              <div key={r} className={cn("flex", scroll ? "flex-wrap" : "justify-center")}>
                {slice.map((cam) => (
                  <div key={cam.id} style={{ width: row.tileW, height: row.tileH }}>
                    <WallTile nvr={nvr} camera={cam} now={now} quality={quality} />
                  </div>
                ))}
              </div>
            );
          })}
      </div>
    </div>
  );
}

function WallTile({ nvr, camera, now, quality }: { nvr: string; camera: ProtectCamera; now: number; quality: "sub" | "main" }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const openPlayback = () => void navigate(go("/protect/playback", { nvr, camera: camera.id }));
  const failed = camera.enabled && camera.recordingExpected && !camera.recordingOk;
  const recording = camera.recordingNow ?? (camera.recordingExpected && camera.recordingOk);

  return (
    <div className="group bg-ink-950 relative h-full w-full cursor-pointer overflow-hidden" onClick={openPlayback}>
      <LiveVideo nvr={nvr} camera={camera} quality={quality} fit="cover" />
      <span className="u-osd-stamp">
        {fmtStamp(now)} | {camera.name}
      </span>

      <div
        className="absolute top-7 left-2.5 hidden items-center gap-1.5 opacity-0 transition-opacity duration-150 group-hover:opacity-100 lg:flex [@media(hover:none)]:opacity-100"
        onClick={(e) => e.stopPropagation()}
      >
        <span className="u-osd-chip gap-0 px-1 backdrop-blur-sm">
          <TileAction label={t("console.protect.wall.playback")} onClick={openPlayback}>
            <Play className="size-4" />
          </TileAction>
          <a
            href={snapshotUrl(nvr, camera.id, now)}
            download={`${camera.name}-${fmtStamp(now).replace(/[: ]/g, "-")}.jpg`}
            title={t("console.protect.wall.snapshot")}
            aria-label={t("console.protect.wall.snapshot")}
            className="grid size-7 place-items-center rounded text-white/85 hover:bg-white/10 hover:text-white"
          >
            <CameraIcon className="size-4" />
          </a>
        </span>
      </div>

      <div className="absolute top-2 right-2.5 flex items-center gap-2">
        {failed ? (
          <span className="u-pill u-pill-red h-6 px-2" title={t("console.protect.wall.notRecordingHint")}>
            <span className="bg-danger size-1.5 rounded-full" />
            {t("console.protect.wall.notRecording")}
          </span>
        ) : recording ? (
          <span
            className="bg-rec u-rec-pulse block size-2.5 rounded-full shadow-[0_0_0_3px_rgba(0,0,0,0.35)]"
            title={t("console.protect.wall.recording")}
          />
        ) : null}
      </div>
    </div>
  );
}

function TileAction({ label, onClick, children }: { label: string; onClick: () => void; children: React.ReactNode }) {
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      onClick={onClick}
      className="grid size-7 cursor-pointer place-items-center rounded text-white/85 hover:bg-white/10 hover:text-white"
    >
      {children}
    </button>
  );
}

const barSurface = "rounded-md border border-white/[0.06] bg-[rgba(18,20,22,0.92)] shadow-pop backdrop-blur-sm";

function ViewBar({
  near,
  label,
  count,
  cameras,
  selected,
  onView,
  quality,
  onQuality,
  fullscreen,
  onFullscreen,
}: {
  near: boolean;
  label: string;
  count: number;
  cameras: ProtectCamera[];
  selected: string[] | null;
  onView: (ids: string[] | null) => void;
  quality: "sub" | "main";
  onQuality: (q: "sub" | "main") => void;
  fullscreen: boolean;
  onFullscreen: () => void;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [picking, setPicking] = useState<string[] | null>(null);
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const onDown = (e: PointerEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) {
        setOpen(false);
        setPicking(null);
      }
    };
    document.addEventListener("pointerdown", onDown);
    return () => document.removeEventListener("pointerdown", onDown);
  }, [open]);

  const qualityLabel = quality === "main" ? t("console.protect.wall.qualityHigh") : t("console.protect.wall.qualityAuto");

  return (
    <div
      ref={ref}
      className={cn(
        "pointer-events-auto relative flex items-center gap-1.5 transition-opacity duration-150",
        open || near ? "opacity-100" : "opacity-0 has-[:focus-visible]:opacity-100 [@media(hover:none)]:opacity-100",
      )}
    >
      <button
        type="button"
        onClick={() => setOpen((o) => !o)}
        aria-haspopup="menu"
        aria-expanded={open}
        className={cn("text-brand flex h-8 cursor-pointer items-center text-[13px] hover:bg-[rgba(36,39,43,0.95)]", barSurface)}
      >
        <span className="max-w-[260px] truncate px-3 font-medium">
          {label} ({count})
        </span>
        <span className="h-4 w-px bg-white/15" />
        <span className="text-fg-muted grid h-8 w-7 place-items-center">
          <MoreVertical className="size-4" />
        </span>
      </button>
      <span className={cn("flex h-8 items-center", barSurface)}>
        <button
          type="button"
          onClick={() => onQuality(quality === "main" ? "sub" : "main")}
          title={t("console.protect.wall.quality", { quality: qualityLabel })}
          aria-label={t("console.protect.wall.quality", { quality: qualityLabel })}
          className="text-fg/85 hover:text-fg grid h-8 w-9 cursor-pointer place-items-center"
        >
          <span className="rounded-[3px] bg-current px-1 py-[2px] leading-none">
            <span className="text-ink-800 block text-[9px] leading-none font-bold">{quality === "main" ? "HD" : "Auto"}</span>
          </span>
        </button>
        <button
          type="button"
          onClick={onFullscreen}
          title={fullscreen ? t("console.protect.wall.exitFullscreen") : t("console.protect.wall.fullscreen")}
          aria-label={fullscreen ? t("console.protect.wall.exitFullscreen") : t("console.protect.wall.fullscreen")}
          className="text-fg/85 hover:text-fg grid h-8 w-9 cursor-pointer place-items-center"
        >
          {fullscreen ? <Minimize className="size-4" /> : <Maximize className="size-4" />}
        </button>
      </span>

      {open && (
        <div role="menu" className="u-card shadow-pop absolute bottom-11 left-0 z-20 max-h-[60vh] w-60 overflow-y-auto py-1.5">
          {picking === null ? (
            <>
              <MenuItem
                checked={selected === null}
                onClick={() => {
                  onView(null);
                  setOpen(false);
                }}
                label={t("console.protect.wall.allCameras")}
                count={cameras.length}
              />
              {selected && (
                <MenuItem checked onClick={() => setOpen(false)} label={t("console.protect.wall.customView")} count={selected.length} />
              )}
              <div className="bg-line mx-3 my-1.5 h-px" />
              <button
                type="button"
                role="menuitem"
                onClick={() => setPicking(selected ?? cameras.map((c) => c.id))}
                className="text-fg/90 flex w-full cursor-pointer items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-white/[0.04]"
              >
                <span className="min-w-0 flex-1 truncate">{t("console.protect.wall.chooseCameras")}</span>
                <ListChecks className="text-fg-muted size-4" />
              </button>
            </>
          ) : (
            <>
              {cameras.map((c) => (
                <label key={c.id} className="text-fg/90 flex cursor-pointer items-center gap-2.5 px-3 py-2 text-sm hover:bg-white/[0.04]">
                  <input
                    type="checkbox"
                    className="size-4"
                    checked={picking.includes(c.id)}
                    onChange={(e) => setPicking((p) => (e.target.checked ? [...(p ?? []), c.id] : (p ?? []).filter((x) => x !== c.id)))}
                  />
                  <span className="min-w-0 flex-1 truncate">{c.name}</span>
                </label>
              ))}
              <div className="bg-line mx-3 my-1.5 h-px" />
              <div className="flex justify-end gap-2 px-3 py-1">
                <button type="button" className="u-btn-ghost" onClick={() => setPicking(null)}>
                  {t("console.protect.cancel")}
                </button>
                <button
                  type="button"
                  className="u-btn-primary"
                  disabled={picking.length === 0}
                  onClick={() => {
                    // Picking every camera is just "All Cameras".
                    onView(picking.length === cameras.length ? null : cameras.filter((c) => picking.includes(c.id)).map((c) => c.id));
                    setPicking(null);
                    setOpen(false);
                  }}
                >
                  {t("console.protect.apply")}
                </button>
              </div>
            </>
          )}
        </div>
      )}
    </div>
  );
}

function MenuItem({ checked, onClick, label, count }: { checked: boolean; onClick: () => void; label: string; count: number }) {
  return (
    <button
      type="button"
      role="menuitemradio"
      aria-checked={checked}
      onClick={onClick}
      className="text-fg/90 flex w-full cursor-pointer items-center gap-2.5 px-3 py-2 text-left text-sm hover:bg-white/[0.04]"
    >
      <span className="min-w-0 flex-1 truncate">{label}</span>
      <span className="text-fg-faint text-xs tabular-nums">{count}</span>
      <Check className={cn("text-brand size-4", checked ? "opacity-100" : "opacity-0")} />
    </button>
  );
}
