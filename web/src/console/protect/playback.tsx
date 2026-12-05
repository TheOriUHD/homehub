// Playback (screenshot 38, Aperture's Playback screen): the camera rail, the
// vertical timeline, the player with its control bar, and the day's events
// underneath, each in its own filled frame. One clock (useScrubClock) owns
// the playhead; the live picture comes straight from Aperture's WebSocket and
// recorded footage plays through HomeHub's HLS proxy. A camera that records
// nothing (recordMode never) stays live and says so.
import { useEffect, useMemo, useRef, useState } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import {
  Activity,
  ArrowUp,
  CalendarDays,
  Cctv,
  ChevronFirst,
  ChevronLast,
  Gauge,
  Info,
  Maximize,
  PanelBottom,
  Pause,
  Play,
  RotateCcw,
  RotateCw,
  Search,
  Sparkles,
  Volume2,
  VolumeX,
} from "lucide-react";
import { api, isApiError, unwrap } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Empty } from "../ui";
import { CATEGORY_ICON, detTime, errorText, iconFor, isSmart, snapshotUrl, useEvents, useOverview, useProtectNvr, type ProtectCamera, type ProtectEvent, go } from "./data";
import { ApertureNotice, LiveVideo, NoNvr } from "./parts";
import {
  DAY_MS,
  RecordedPlayer,
  ScrubFrames,
  frameStep,
  VerticalTimeline,
  ZOOMS,
  ZOOM_DEFAULT,
  fmtDate,
  fmtStamp,
  fmtTimeSec,
  startOfDay,
  useScrubClock,
  type RecordedPlayerHandle,
  type TLEvent,
} from "./timeline";

const RATES = [0.5, 1, 1.5, 2, 4, 8];
const EVENTS_KEY = "hh.protect.playback.events";

export function PlaybackPage() {
  const { t } = useTranslation();
  const { nvr, isLoading } = useProtectNvr();
  const overview = useOverview(nvr?.id, 60_000);
  if (isLoading) return null;
  if (!nvr) return <NoNvr />;
  if (overview.isError) {
    return (
      <Empty icon={Cctv} title={t("console.protect.errors.overview")}>
        {errorText(overview.error, t)}
      </Empty>
    );
  }
  if (!overview.data) return null;
  if (overview.data.cameras.length === 0) return <Empty icon={Cctv} title={t("console.protect.wall.noCameras")} />;
  return <PlaybackView key={nvr.id} nvr={nvr.id} cameras={overview.data.cameras} />;
}

function PlaybackView({ nvr, cameras }: { nvr: string; cameras: ProtectCamera[] }) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as { camera?: string; t?: string };
  const [selectedId, setSelectedId] = useState(() => cameras.find((c) => c.id === search.camera)?.id ?? cameras[0].id);
  const camera = cameras.find((c) => c.id === selectedId) ?? cameras[0];
  const canRecord = camera.recordMode !== "never";

  const [zoomIdx, setZoomIdx] = useState(ZOOM_DEFAULT);
  const windowMs = ZOOMS[zoomIdx];
  const [muted, setMuted] = useState(true);
  const [rate, setRate] = useState(1);
  const [speedOpen, setSpeedOpen] = useState(false);
  const [showEvents, setShowEvents] = useState(() => {
    try {
      return localStorage.getItem(EVENTS_KEY) !== "hidden";
    } catch {
      return true;
    }
  });
  const player = useRef<RecordedPlayerHandle>(null);
  const stageRef = useRef<HTMLDivElement>(null);

  const deepT = Number(search.t);
  const clock = useScrubClock({
    windowMs,
    initialT: deepT > 0 ? deepT : undefined,
    onSeekRecorded: (ms) => player.current?.applySeek(ms),
    onGoLive: () => setRate(1),
    canRecord,
  });

  // A live-only camera cannot leave live.
  useEffect(() => {
    if (!canRecord && !clock.following) clock.goLive();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [canRecord, selectedId]);

  const selectCamera = (id: string) => {
    setSelectedId(id);
    void navigate({ ...go("/protect/playback", { nvr, camera: id }), replace: true });
  };

  // Every query keys on the DAY, never on the playhead (rule 11).
  const dayStart = startOfDay(clock.selectedMs);
  const dayEnd = dayStart + DAY_MS;
  const today = dayStart === startOfDay(clock.nowMs);
  const refetch = today ? 15_000 : (false as const);

  const coverage = useQuery({
    queryKey: ["protect-coverage", nvr, camera.id, dayStart],
    queryFn: async () =>
      unwrap(
        await api.GET("/nvr/{id}/cameras/{cameraId}/coverage", {
          params: { path: { id: nvr, cameraId: camera.id }, query: { from: dayStart - DAY_MS, to: dayStart + 2 * DAY_MS } },
        }),
      ).ranges,
    enabled: canRecord,
    placeholderData: keepPreviousData,
    refetchInterval: refetch,
    retry: (n, err) => !isApiError(err, "aperture_scope") && n < 1,
  });
  // The playlist window and the offset math use this exact from/to.
  const segments = useQuery({
    queryKey: ["protect-segments", nvr, camera.id, dayStart],
    queryFn: async () =>
      unwrap(
        await api.GET("/nvr/{id}/cameras/{cameraId}/segments", {
          params: { path: { id: nvr, cameraId: camera.id }, query: { from: dayStart, to: dayEnd } },
        }),
      ).segments,
    enabled: canRecord,
    refetchInterval: refetch,
    retry: (n, err) => !isApiError(err, "aperture_scope") && n < 1,
  });
  const events = useEvents(nvr, { cameras: [camera.id], from: dayStart, to: dayEnd, limit: 500 }, { refetchMs: refetch });

  const dayEvents = useMemo(() => events.data?.events ?? [], [events.data]);
  const tlEvents: TLEvent[] = useMemo(
    () => dayEvents.map((e) => ({ id: e.id, start: e.start, end: e.end ?? clock.nowMs, thumbUrl: e.thumbUrl })),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [dayEvents],
  );

  const live = clock.following;
  const selectedMs = clock.selectedMs;
  const segList = segments.data ?? [];

  const findPrev = () => {
    const starts = dayEvents.map((e) => e.start).filter((s) => s < selectedMs - 1500);
    return starts.length ? Math.max(...starts) : null;
  };
  const findNext = () => {
    const starts = dayEvents.map((e) => e.start).filter((s) => s > selectedMs + 1500);
    return starts.length ? Math.min(...starts) : null;
  };
  const togglePlay = () => {
    if (!live) player.current?.togglePlay();
  };
  const fullscreen = () => {
    if (document.fullscreenElement) void document.exitFullscreen();
    else void stageRef.current?.requestFullscreen?.();
  };

  // Space plays and pauses; the arrows skip ten seconds.
  const keys = useRef({ togglePlay, seek: clock.seekToTime, selectedMs, live });
  keys.current = { togglePlay, seek: clock.seekToTime, selectedMs, live };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const el = e.target as HTMLElement | null;
      if (el && (el.tagName === "INPUT" || el.tagName === "SELECT" || el.tagName === "TEXTAREA" || el.isContentEditable)) return;
      const k = keys.current;
      if (e.key === " ") {
        e.preventDefault();
        k.togglePlay();
      } else if (e.key === "ArrowLeft") {
        k.seek(k.selectedMs - 10_000);
      } else if (e.key === "ArrowRight" && !k.live) {
        k.seek(k.selectedMs + 10_000);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const scopeError = (canRecord && (segments.error || coverage.error)) || null;

  // The recorded video "shows the moment" once it has a frame within 2 s of
  // the clock; until then, and while scrubbing, still frames stand in.
  const [videoReady, setVideoReady] = useState(false);
  const clockRef = useRef(clock);
  clockRef.current = clock;
  useEffect(() => {
    if (live) return;
    let v: HTMLVideoElement | null = null;
    let raf = 0;
    const check = () => {
      const wall = player.current?.currentWall() ?? null;
      setVideoReady(!!v && !v.seeking && v.readyState >= 2 && wall !== null && Math.abs(wall - clockRef.current.selectedRef.current) <= 2000);
    };
    const evs = ["seeked", "seeking", "playing", "waiting", "canplay", "timeupdate", "emptied"] as const;
    // The video mounts with the player, a frame after this effect.
    const attach = () => {
      v = player.current?.video() ?? null;
      if (!v) {
        raf = requestAnimationFrame(attach);
        return;
      }
      evs.forEach((e) => v!.addEventListener(e, check));
      check();
    };
    attach();
    return () => {
      cancelAnimationFrame(raf);
      if (v) evs.forEach((e) => v!.removeEventListener(e, check));
      setVideoReady(false);
    };
  }, [live, camera.id, dayStart, segments.isSuccess]);

  function renderStage() {
    if (live) return <LiveVideo key={camera.id} nvr={nvr} camera={camera} quality="main" fit="contain" />;
    if (segments.isError) {
      return (
        <div className="absolute inset-0 grid place-items-center p-6">
          <ApertureNotice className="max-w-md" message={errorText(segments.error, t)} />
        </div>
      );
    }
    if (segments.isSuccess && segList.length === 0) {
      return (
        <div className="text-fg-muted absolute inset-0 grid place-items-center p-6 text-center text-sm">{t("console.protect.playback.noFootageDay")}</div>
      );
    }
    if (!segments.isSuccess) return null;
    return (
      <>
        <RecordedPlayer
          ref={player}
          nvr={nvr}
          cameraId={camera.id}
          from={dayStart}
          to={dayEnd}
          segments={segList}
          clock={clock}
          muted={muted}
          playbackRate={rate}
        />
        <ScrubFrames
          base={`/api/nvr/${encodeURIComponent(nvr)}/cameras/${encodeURIComponent(camera.id)}`}
          ms={selectedMs}
          step={frameStep(windowMs)}
          active={clock.scrubbing.current || !videoReady}
        />
      </>
    );
  }

  return (
    <div className="flex h-full min-h-0 flex-col overflow-y-auto p-3.5 lg:overflow-hidden">
      {/* Phones get a camera picker in place of the rail, the player on top
          and the timeline under it. */}
      <select
        className="u-input mb-3 shrink-0 cursor-pointer lg:hidden"
        value={camera.id}
        onChange={(e) => selectCamera(e.target.value)}
        aria-label={t("console.protect.detections.camera")}
      >
        {cameras.map((c) => (
          <option key={c.id} value={c.id}>
            {c.name}
          </option>
        ))}
      </select>
      <div className="flex shrink-0 flex-col gap-3 lg:min-h-0 lg:flex-1 lg:shrink lg:flex-row">
        <CameraRail nvr={nvr} cameras={cameras} selectedId={camera.id} onSelect={selectCamera} />

        {/* timeline column */}
        <div className="u-frame relative order-2 flex h-[360px] w-full shrink-0 flex-col lg:order-none lg:h-auto lg:w-[196px]">
          <div className="space-y-2 px-2.5 pt-2.5 pb-1">
            <div className="flex items-center justify-between gap-1 pl-1">
              <DayPicker value={selectedMs} max={clock.nowMs} disabled={!canRecord} onPick={(ms) => clock.seekToTime(ms)} />
              <button
                type="button"
                onClick={() =>
                  setShowEvents((v) => {
                    try {
                      localStorage.setItem(EVENTS_KEY, v ? "hidden" : "shown");
                    } catch {
                      /* private mode */
                    }
                    return !v;
                  })
                }
                className={cn("u-btn-icon h-7 w-6", !showEvents && "text-brand")}
                aria-label={showEvents ? t("console.protect.playback.hideEvents") : t("console.protect.playback.showEvents")}
                title={showEvents ? t("console.protect.playback.hideEvents") : t("console.protect.playback.showEvents")}
              >
                <PanelBottom className="size-4" />
              </button>
            </div>
            <div className="flex h-7 items-center gap-2 rounded-full bg-white/[0.05] px-2.5">
              <button
                type="button"
                onClick={() => setZoomIdx((i) => Math.max(0, i - 1))}
                className="text-fg-muted hover:text-fg grid h-5 w-4 cursor-pointer place-items-center text-sm leading-none"
                aria-label={t("console.protect.playback.zoomOut")}
                title={t("console.protect.playback.zoomOut")}
              >
                −
              </button>
              <input
                type="range"
                min={0}
                max={ZOOMS.length - 1}
                step={1}
                value={zoomIdx}
                onChange={(e) => setZoomIdx(Number(e.target.value))}
                className="protect-zoom min-w-0 flex-1"
                aria-label={t("console.protect.playback.zoom")}
              />
              <button
                type="button"
                onClick={() => setZoomIdx((i) => Math.min(ZOOMS.length - 1, i + 1))}
                className="text-fg-muted hover:text-fg grid h-5 w-4 cursor-pointer place-items-center text-sm leading-none"
                aria-label={t("console.protect.playback.zoomIn")}
                title={t("console.protect.playback.zoomIn")}
              >
                +
              </button>
            </div>
          </div>

          <div className="relative min-h-0 flex-1 py-2">
            <VerticalTimeline
              selectedMs={selectedMs}
              windowMs={windowMs}
              nowMs={clock.nowMs}
              segments={canRecord ? (coverage.data ?? []) : []}
              events={tlEvents}
              live={clock.atLiveEdge}
              following={clock.following}
              onScrubTo={clock.scrubToTime}
              onScrubEnd={clock.endScrub}
              onSeekAbs={clock.seekToTime}
              onEventClick={clock.seekToTime}
            />
            <button
              type="button"
              onClick={clock.goLive}
              className={cn(
                "bg-brand-solid shadow-pop hover:bg-brand-hover absolute right-3 bottom-3 z-10 grid size-8 cursor-pointer place-items-center rounded-full text-white transition-all duration-200",
                clock.atLiveEdge ? "pointer-events-none scale-90 opacity-0" : "scale-100 opacity-100",
              )}
              aria-label={t("console.protect.playback.goLive")}
              title={t("console.protect.playback.goLive")}
            >
              <ArrowUp className="size-4" />
            </button>
          </div>
          {(!canRecord || scopeError) && (
            <div className="px-2.5 pb-2.5">
              <p className="bg-ink-750 text-fg-muted rounded-md px-2.5 py-2 text-xs leading-relaxed">
                {!canRecord ? t("console.protect.playback.liveOnly") : errorText(scopeError, t)}
              </p>
            </div>
          )}
        </div>

        {/* player frame */}
        <div className="u-frame order-1 flex min-w-0 flex-col overflow-hidden lg:order-none lg:flex-1">
          <div ref={stageRef} className="relative aspect-video min-h-0 overflow-hidden bg-black lg:aspect-auto lg:flex-1">
            {renderStage()}
            <span className="u-osd-stamp z-10 max-w-full truncate text-[13px] whitespace-nowrap">
              {fmtStamp(selectedMs)} | {camera.name}
            </span>
          </div>

          <div className="flex h-12 shrink-0 items-center gap-2 overflow-x-auto px-3">
            <div className="flex flex-1 basis-0 items-center gap-2.5 whitespace-nowrap">
              {live ? (
                <span className="u-pill u-pill-blue h-6 shrink-0 gap-1.5 px-2 font-semibold tracking-wide">
                  <span className="bg-brand size-1.5 rounded-full" />
                  {t("console.protect.live")}
                </span>
              ) : (
                <button
                  type="button"
                  onClick={clock.goLive}
                  className="text-brand hover:bg-brand/10 inline-flex h-7 shrink-0 cursor-pointer items-center gap-1 rounded-md px-2 text-xs font-medium"
                >
                  <ArrowUp className="size-3.5" />
                  {t("console.protect.playback.goLive")}
                </button>
              )}
              <span className="text-fg text-[13px] font-semibold tabular-nums">{fmtTimeSec(selectedMs)}</span>
            </div>

            <div className="flex shrink-0 items-center gap-0.5">
              <div className="relative">
                <BarBtn
                  onClick={() => !live && setSpeedOpen((o) => !o)}
                  label={t("console.protect.playback.speed")}
                  disabled={live}
                  active={!live && rate !== 1}
                >
                  {!live && rate !== 1 ? <span className="text-[11px] font-semibold tabular-nums">{rate}×</span> : <Gauge className="size-4" />}
                </BarBtn>
                {speedOpen && !live && (
                  <>
                    <div className="fixed inset-0 z-10" onClick={() => setSpeedOpen(false)} />
                    <div className="u-card shadow-pop absolute bottom-10 left-1/2 z-20 w-24 -translate-x-1/2 p-1">
                      {RATES.map((r) => (
                        <button
                          type="button"
                          key={r}
                          onClick={() => {
                            setRate(r);
                            setSpeedOpen(false);
                          }}
                          className={cn(
                            "flex h-8 w-full cursor-pointer items-center rounded px-2.5 text-[13px] tabular-nums",
                            rate === r ? "bg-brand-ink text-brand" : "text-fg/90 hover:bg-white/[0.05]",
                          )}
                        >
                          {r}×
                        </button>
                      ))}
                    </div>
                  </>
                )}
              </div>
              <BarBtn
                onClick={() => {
                  const p = findPrev();
                  if (p !== null) clock.seekToTime(p);
                }}
                label={t("console.protect.playback.prevEvent")}
                disabled={!canRecord}
              >
                <ChevronFirst className="size-4" />
              </BarBtn>
              <SkipBtn dir={-1} label={t("console.protect.playback.back10")} onClick={() => clock.seekToTime(selectedMs - 10_000)} disabled={!canRecord} />
              <BarBtn onClick={togglePlay} label={clock.paused && !live ? t("console.protect.playback.play") : t("console.protect.playback.pause")} disabled={live} strong>
                {clock.paused && !live ? <Play className="size-5" fill="currentColor" strokeWidth={0} /> : <Pause className="size-5" fill="currentColor" strokeWidth={0} />}
              </BarBtn>
              <SkipBtn dir={1} label={t("console.protect.playback.forward10")} onClick={() => clock.seekToTime(selectedMs + 10_000)} disabled={live} />
              <BarBtn
                onClick={() => {
                  const n = findNext();
                  if (n !== null) clock.seekToTime(n);
                }}
                label={t("console.protect.playback.nextEvent")}
                disabled={live}
              >
                <ChevronLast className="size-4" />
              </BarBtn>
              <BarBtn onClick={() => setMuted((m) => !m)} label={muted ? t("console.protect.playback.unmute") : t("console.protect.playback.mute")}>
                {muted ? <VolumeX className="size-4" /> : <Volume2 className="size-4" />}
              </BarBtn>
              <BarBtn onClick={fullscreen} label={t("console.protect.playback.fullscreen")}>
                <Maximize className="size-4" />
              </BarBtn>
            </div>
            <div className="flex-1 basis-0" />
          </div>
        </div>
      </div>

      {showEvents && (
        <EventStrip
          dateLabel={fmtDate(selectedMs)}
          events={dayEvents}
          error={events.isError ? errorText(events.error, t) : null}
          onSelect={(ms) => clock.seekToTime(ms)}
        />
      )}
    </div>
  );
}

function BarBtn({
  onClick,
  label,
  children,
  active,
  disabled,
  strong,
}: {
  onClick: () => void;
  label: string;
  children: React.ReactNode;
  active?: boolean;
  disabled?: boolean;
  strong?: boolean;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={label}
      title={label}
      disabled={disabled}
      className={cn(
        "grid h-8 min-w-8 place-items-center rounded-md px-1.5 transition-colors",
        disabled
          ? "text-fg-faint/50 cursor-not-allowed"
          : active
            ? "bg-brand/10 text-brand hover:bg-brand/20 cursor-pointer"
            : strong
              ? "text-fg cursor-pointer hover:bg-white/[0.06]"
              : "text-fg-muted hover:text-fg cursor-pointer hover:bg-white/[0.06]",
      )}
    >
      {children}
    </button>
  );
}

function SkipBtn({ dir, label, onClick, disabled }: { dir: 1 | -1; label: string; onClick: () => void; disabled?: boolean }) {
  const Icon = dir < 0 ? RotateCcw : RotateCw;
  return (
    <button
      type="button"
      onClick={onClick}
      disabled={disabled}
      aria-label={label}
      title={label}
      className={cn(
        "relative grid h-8 w-8 place-items-center rounded-md transition-colors",
        disabled ? "text-fg-faint/50 cursor-not-allowed" : "text-fg-muted hover:text-fg cursor-pointer hover:bg-white/[0.06]",
      )}
    >
      <Icon className="size-[18px]" />
      <span className="absolute text-[7px] leading-none font-bold">10</span>
    </button>
  );
}

/** The date above the timeline; picking a day jumps to its first footage. */
function DayPicker({ value, max, disabled, onPick }: { value: number; max: number; disabled?: boolean; onPick: (ms: number) => void }) {
  const { t } = useTranslation();
  const iso = (ms: number) => {
    const d = new Date(ms);
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
  };
  return (
    <label className={cn("relative min-w-0 truncate text-[13px] font-medium", disabled ? "text-fg-muted" : "text-fg hover:text-brand cursor-pointer")}>
      {fmtDate(value)}
      {!disabled && (
        <input
          type="date"
          className="absolute inset-0 cursor-pointer opacity-0"
          value={iso(value)}
          max={iso(max)}
          aria-label={t("console.protect.playback.pickDay")}
          onChange={(e) => {
            const [y, m, d] = e.target.value.split("-").map(Number);
            if (!y) return;
            onPick(new Date(y, m - 1, d, 0, 0, 0).getTime());
          }}
        />
      )}
    </label>
  );
}

function CameraRail({
  nvr,
  cameras,
  selectedId,
  onSelect,
}: {
  nvr: string;
  cameras: ProtectCamera[];
  selectedId: string;
  onSelect: (id: string) => void;
}) {
  const { t } = useTranslation();
  const [q, setQ] = useState("");
  const [tick, setTick] = useState(0);
  // Fresh stills every ten seconds; HomeHub serves them from its own cache.
  useEffect(() => {
    const i = window.setInterval(() => setTick((n) => n + 1), 10_000);
    return () => window.clearInterval(i);
  }, []);
  const filtered = cameras.filter((c) => c.name.toLowerCase().includes(q.toLowerCase()));
  return (
    <div className="u-frame hidden w-[212px] shrink-0 flex-col overflow-hidden lg:flex">
      <div className="px-3 pt-3 pb-2">
        <div className="relative">
          <Search className="text-fg-faint pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2" />
          <input className="u-input pl-8" placeholder={t("common.search")} aria-label={t("common.search")} value={q} onChange={(e) => setQ(e.target.value)} />
        </div>
      </div>
      <div className="flex-1 space-y-1 overflow-auto px-3 pb-3">
        {filtered.map((c) => {
          const active = c.id === selectedId;
          return (
            <button type="button" key={c.id} onClick={() => onSelect(c.id)} aria-pressed={active} className="group block w-full cursor-pointer rounded-lg text-left">
              <div className={cn("rounded-lg p-1 transition-colors", active ? "bg-ink-650" : "group-hover:bg-white/[0.05]")}>
                <div className="bg-ink-950 relative aspect-video overflow-hidden rounded-md">
                  {c.enabled ? (
                    <img
                      src={snapshotUrl(nvr, c.id, tick)}
                      alt=""
                      className="h-full w-full object-cover"
                      onError={(e) => {
                        e.currentTarget.style.visibility = "hidden";
                      }}
                    />
                  ) : null}
                  {c.recordMode === "never" && (
                    <span className="absolute right-1 bottom-1 rounded bg-black/55 px-1 py-0.5 text-[10px] leading-none text-white/85">
                      {t("console.protect.playback.liveOnlyShort")}
                    </span>
                  )}
                </div>
              </div>
              <div className="flex justify-center px-1 pt-1 pb-1.5">
                <span
                  className={cn(
                    "inline-flex max-w-full items-center gap-1 rounded-md px-1.5 py-[3px] text-xs",
                    active ? "bg-brand font-medium text-white" : "text-fg",
                  )}
                >
                  <Cctv className={cn("size-3 shrink-0", !active && "text-fg-muted")} />
                  <span className="truncate">{c.name}</span>
                </span>
              </div>
            </button>
          );
        })}
        {filtered.length === 0 && <p className="text-fg-faint px-1 py-6 text-center text-xs">{t("console.protect.playback.noMatch")}</p>}
      </div>
    </div>
  );
}

type Mode = "smart" | "basic" | "all";
type TypeFilter = "all" | "person" | "vehicle" | "animal" | "package" | "audio";

function EventStrip({
  dateLabel,
  events,
  error,
  onSelect,
}: {
  dateLabel: string;
  events: ProtectEvent[];
  error: string | null;
  onSelect: (ms: number) => void;
}) {
  const { t, i18n } = useTranslation();
  const [mode, setMode] = useState<Mode>("all");
  const [typeF, setTypeF] = useState<TypeFilter>("all");
  const filtered = events
    .filter((e) => {
      const audio = e.type === "audio";
      if (mode === "smart") return !audio && isSmart(e);
      if (mode === "basic") return !audio && !isSmart(e);
      return true;
    })
    .filter((e) => typeF === "all" || (typeF === "audio" ? e.type === "audio" : e.category === typeF))
    .sort((a, b) => b.start - a.start);
  const types: TypeFilter[] = ["all", "person", "vehicle", "animal", "package", "audio"];

  return (
    <div className="u-frame mt-3 hidden min-w-0 shrink-0 flex-col lg:flex">
      <div className="flex flex-wrap items-center gap-2 px-4 py-3">
        <span className="text-fg-muted mr-1 flex items-center gap-1.5 text-sm">
          <CalendarDays className="text-fg-faint size-4" />
          {dateLabel}
        </span>
        <div className="u-seg" role="tablist" aria-label={t("console.protect.playback.eventKind")}>
          {(["smart", "basic", "all"] as Mode[]).map((m) => (
            <button type="button" key={m} role="tab" aria-selected={mode === m} onClick={() => setMode(m)} className="u-seg-item">
              {m === "smart" && <Sparkles className="size-3.5" />}
              {t(`console.protect.detections.grade.${m}`)}
            </button>
          ))}
        </div>
        {mode !== "basic" && (
          <div className="u-seg" role="group" aria-label={t("console.protect.playback.objectType")}>
            {types.map((k) => {
              const Icon = k === "all" ? Activity : CATEGORY_ICON[k];
              const label = k === "all" ? t("console.protect.kind.allTypes") : t(`console.protect.kind.${k}`);
              return (
                <button type="button" key={k} aria-pressed={typeF === k} onClick={() => setTypeF(k)} aria-label={label} title={label} className="u-seg-item w-9 px-0">
                  <Icon className="size-4" />
                </button>
              );
            })}
          </div>
        )}
        <span className="text-fg-faint ml-auto text-xs tabular-nums">{t("console.protect.playback.eventCount", { count: filtered.length })}</span>
      </div>
      <div className="h-[152px] px-4 pb-4">
        {error ? (
          <ApertureNotice message={error} />
        ) : filtered.length === 0 ? (
          <div className="bg-ink-750 text-fg inline-flex max-w-full items-center gap-2.5 rounded-md px-3 py-2 text-sm">
            <Info className="text-brand size-4 shrink-0" />
            <span>{t("console.protect.playback.noEvents")}</span>
          </div>
        ) : (
          <div className="flex h-full items-start gap-2 overflow-x-auto">
            {filtered.map((e) => {
              const Icon = iconFor(e.category);
              return (
                <button
                  type="button"
                  key={e.id}
                  onClick={() => onSelect(e.start)}
                  className="group bg-ink-950 hover:ring-brand focus-visible:ring-brand relative aspect-square h-[136px] shrink-0 cursor-pointer overflow-hidden rounded-md ring-1 ring-white/[0.06] ring-inset hover:ring-2 focus-visible:ring-2 focus-visible:outline-none"
                >
                  {e.thumbUrl ? (
                    <img src={e.thumbUrl} alt="" loading="lazy" className="h-full w-full object-cover" />
                  ) : (
                    <div className="text-fg-faint grid h-full w-full place-items-center">
                      <Icon className="size-5" />
                    </div>
                  )}
                  <span className="absolute top-1.5 left-1.5 rounded bg-black/45 px-1.5 py-0.5 text-[11px] font-medium text-white">
                    {detTime(e.start, t, i18n.language)}
                  </span>
                  <span className="absolute bottom-1.5 left-1.5 grid size-6 place-items-center rounded bg-black/45">
                    <Icon className="size-4 text-white" />
                  </span>
                </button>
              );
            })}
          </div>
        )}
      </div>
    </div>
  );
}
