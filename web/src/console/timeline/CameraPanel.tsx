// A camera on the Timeline. Following live, it plays the live stream through
// the NVR module's engine (WebRTC, MSE fallback, shared warm pool). Anywhere
// in the past it shows the recorded frame under the playhead, fetched from the
// NVR at one-second resolution, and keeps following while the clock plays or
// is scrubbed. Cameras that never record say so instead of showing nothing.
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { AlertTriangle, Cctv, Loader2, VideoOff } from "lucide-react";
import { api, ApiFailure, isApiError, unwrap, type ApertureCamera, type ApiError } from "@/lib/api";
import { acquireLive, releaseLive, type LiveState } from "@/pages/nvr/live-engine";
import type { ScrubClock } from "./clock";
import { inRanges, nvrBase, useSegments, type NvrRange } from "./data";
import { DAY_MS, fmtStamp, RecordedPlayer, type RecordedPlayerHandle } from "../protect/timeline";
import { PanelFrame } from "./PanelFrame";

export function CameraPanel({
  nvr,
  nvrName,
  cameraId,
  camera,
  camerasLoading,
  camerasError,
  coverage,
  coverageError,
  clock,
  dayStart,
  today,
  onRemove,
  grip,
}: {
  grip?: React.ReactNode;
  nvr: string;
  nvrName: string;
  dayStart: number;
  today: boolean;
  cameraId: string;
  camera: ApertureCamera | undefined;
  camerasLoading: boolean;
  camerasError: unknown;
  coverage: NvrRange[] | undefined;
  coverageError: unknown;
  clock: ScrubClock;
  onRemove: () => void;
}) {
  const { t } = useTranslation();
  const name = camera?.name ?? cameraId;
  const live = clock.following;
  const records = camera?.recordingExpected !== false;

  let body: React.ReactNode;
  if (camerasLoading) {
    body = <Center><Loader2 className="text-fg-faint size-4 animate-spin" /></Center>;
  } else if (camerasError) {
    body = <Problem text={errText(camerasError, t)} />;
  } else if (!camera) {
    body = <Problem text={t("console.timeline.camera.gone", { name: nvrName })} />;
  } else if (live) {
    body = <LiveView nvr={nvr} camera={camera} />;
  } else if (!records) {
    body = (
      <Center>
        <VideoOff className="text-fg-faint size-5" />
        <p className="text-fg-muted max-w-xs text-sm">{t("console.timeline.camera.noRecord")}</p>
      </Center>
    );
  } else if (coverageError) {
    body = <Problem text={errText(coverageError, t)} />;
  } else {
    body = <RecordedView nvr={nvr} cameraId={camera.id} coverage={coverage} clock={clock} dayStart={dayStart} today={today} />;
  }

  const stampMs = live ? clock.nowMs : clock.selectedMs;
  return (
    <PanelFrame icon={Cctv} grip={grip} title={name} sub={nvrName} onRemove={onRemove}>
      <div className="relative aspect-video bg-black sm:aspect-auto sm:min-h-0 sm:flex-1" data-testid="camera-view">
        {body}
        {camera && (live || records) && (
          <span className="u-osd-stamp pointer-events-none z-10">
            {fmtStamp(stampMs)} | {name}
          </span>
        )}
        {live && camera && (
          <span className="u-osd-chip pointer-events-none absolute top-2 right-2 z-10 h-6 px-2 text-[11px] font-semibold tracking-wide">
            <span className="bg-rec u-rec-pulse size-1.5 rounded-full" />
            {t("console.timeline.live")}
          </span>
        )}
      </div>
    </PanelFrame>
  );
}

function errText(err: unknown, t: (k: string) => string) {
  return isApiError(err) || err instanceof Error ? err.message : t("common.unknownError");
}

function Center({ children }: { children: React.ReactNode }) {
  return <div className="absolute inset-0 flex flex-col items-center justify-center gap-2 px-6 text-center">{children}</div>;
}

function Problem({ text }: { text: string }) {
  return (
    <Center>
      <AlertTriangle className="text-warn size-5" />
      <p className="text-fg max-w-sm text-sm">{text}</p>
    </Center>
  );
}

function LiveView({ nvr, camera }: { nvr: string; camera: ApertureCamera }) {
  const { t } = useTranslation();
  const ref = useRef<HTMLDivElement>(null);
  const [state, setState] = useState<LiveState>({ phase: "connecting" });
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const key = `${nvr}/${camera.id}/sub`;
    const engine = acquireLive(
      key,
      el,
      async (useSub) => {
        const grant = unwrap(
          await api.POST("/nvr/{id}/cameras/{cameraId}/stream-token", { params: { path: { id: nvr, cameraId: camera.id } } }),
        );
        return useSub && grant.hasSub ? `${grant.wsUrl}&q=sub` : grant.wsUrl;
      },
      true,
    );
    const off = engine.onState(setState);
    return () => {
      off();
      releaseLive(key);
    };
  }, [nvr, camera.id]);
  return (
    <>
      <div ref={ref} className="absolute inset-0" />
      {state.phase === "connecting" && (
        <Center>
          <Loader2 className="text-fg-faint size-4 animate-spin" />
          <p className="text-fg-muted text-xs">{t("console.timeline.camera.connecting")}</p>
        </Center>
      )}
      {state.phase === "error" && (
        <Center>
          <AlertTriangle className="text-warn size-5" />
          <p className="text-fg text-xs">{state.reason}</p>
          <p className="text-fg-muted text-xs">{t("console.timeline.camera.retrying", { seconds: Math.round(state.retryInMs / 1000) })}</p>
        </Center>
      )}
    </>
  );
}

const inCoverage = inRanges;

/**
 * Recorded mode: Protect's player as a follower of the clock. While the clock
 * is scrubbed, or until the video shows the clock's moment, the recorded
 * stills under the playhead stand in, so scrubbing shows pictures at once.
 */
function RecordedView({
  nvr,
  cameraId,
  coverage,
  clock,
  dayStart,
  today,
}: {
  nvr: string;
  cameraId: string;
  coverage: NvrRange[] | undefined;
  clock: ScrubClock;
  dayStart: number;
  today: boolean;
}) {
  const { t } = useTranslation();
  const segs = useSegments(nvr, cameraId, dayStart, true, today);
  const player = useRef<RecordedPlayerHandle>(null);
  const [ready, setReady] = useState(false);
  const clockRef = useRef(clock);
  clockRef.current = clock;

  // The video "shows the moment" once it is within 3.5 s of the clock, the
  // drift a follower is allowed before it re-seeks (RecordedPlayer).
  useEffect(() => {
    const v = player.current?.video();
    if (!v) return;
    const check = () => {
      const c = clockRef.current;
      const wall = player.current?.currentWall() ?? null;
      setReady(!v.seeking && v.readyState >= 2 && wall !== null && Math.abs(wall - c.selectedRef.current) <= 3500);
    };
    const evs = ["seeked", "seeking", "playing", "waiting", "canplay", "timeupdate", "emptied"] as const;
    evs.forEach((e) => v.addEventListener(e, check));
    check();
    return () => evs.forEach((e) => v.removeEventListener(e, check));
  }, [segs.data]);

  const stills = !ready || clock.scrubbing.current || !inRanges(coverage, clock.selectedMs);
  return (
    <>
      {segs.data && (
        <RecordedPlayer
          ref={player}
          nvr={nvr}
          cameraId={cameraId}
          from={dayStart}
          to={dayStart + DAY_MS}
          segments={segs.data}
          clock={clock}
          follow
        />
      )}
      {segs.error && (
        <span className="u-osd-chip absolute bottom-2 left-2 z-20 h-7 max-w-[90%] text-xs">
          <AlertTriangle className="text-warn size-3.5 shrink-0" />
          <span className="truncate">{errText(segs.error, t)}</span>
        </span>
      )}
      <div className={stills ? "absolute inset-0" : "invisible absolute inset-0"} data-testid={stills ? "stills" : undefined}>
        <RecordedFrame nvr={nvr} cameraId={cameraId} coverage={coverage} clock={clock} active={stills} />
      </div>
    </>
  );
}

/**
 * The recorded frame at the playhead. One request in flight at a time, always
 * for the newest second the clock has reached, so a fast scrub costs as many
 * frames as the NVR can serve and never queues stale ones. The previous frame
 * stays up until the next one has loaded.
 */
function RecordedFrame({
  nvr,
  cameraId,
  coverage,
  clock,
  active,
}: {
  nvr: string;
  cameraId: string;
  coverage: NvrRange[] | undefined;
  clock: ScrubClock;
  active: boolean;
}) {
  const { t } = useTranslation();
  const second = Math.floor(clock.selectedMs / 1000) * 1000;
  const has = inCoverage(coverage, second);
  const [shown, setShown] = useState<{ url: string; ms: number } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const want = useRef(second);
  want.current = second;
  const busy = useRef(false);
  const activeRef = useRef(active);
  activeRef.current = active;
  const alive = useRef(true);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  useEffect(() => () => {
    if (shown) URL.revokeObjectURL(shown.url);
  }, [shown]);

  useEffect(() => {
    if (!active || !has || busy.current) return;
    if (shown?.ms === second) return;
    const load = async (ms: number) => {
      busy.current = true;
      try {
        const r = await fetch(`${nvrBase(nvr, cameraId)}/frame.jpg?t=${ms}`, { credentials: "same-origin" });
        if (!r.ok) {
          let body: ApiError | undefined;
          try {
            body = (await r.json()) as ApiError;
          } catch {
            body = undefined;
          }
          throw new ApiFailure(r.status, body);
        }
        const url = URL.createObjectURL(await r.blob());
        if (!alive.current) {
          URL.revokeObjectURL(url);
          return;
        }
        setShown({ url, ms });
        setError(null);
      } catch (e) {
        if (alive.current) setError(e instanceof Error ? e.message : String(e));
      } finally {
        busy.current = false;
      }
      // The clock moved on while this one loaded: fetch where it is now.
      if (alive.current && activeRef.current && want.current !== ms && inCoverage(coverage, want.current)) void load(want.current);
    };
    void load(second);
    // `shown` is deliberately left out: a new frame must not trigger a fetch.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [second, has, active, nvr, cameraId]);

  return (
    <>
      {shown && <img src={shown.url} alt="" className={has ? "size-full object-contain" : "size-full object-contain opacity-30"} draggable={false} />}
      {!has && (
        <Center>
          <VideoOff className="text-fg-faint size-5" />
          <p className="text-fg-muted text-sm">{coverage ? t("console.timeline.camera.noFootage") : t("console.timeline.camera.loading")}</p>
        </Center>
      )}
      {has && error && (
        <span className="u-osd-chip absolute bottom-2 left-2 z-10 h-7 max-w-[90%] text-xs">
          <AlertTriangle className="text-warn size-3.5 shrink-0" />
          <span className="truncate">{error}</span>
        </span>
      )}
      {has && !shown && !error && (
        <Center>
          <Loader2 className="text-fg-faint size-4 animate-spin" />
        </Center>
      )}
    </>
  );
}
