// Pieces shared by the Protect pages: the live picture, the "no NVR" state
// and the notice that explains a missing Aperture scope.
import { useEffect, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Cctv, VideoOff } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { cn } from "@/lib/utils";
import { acquireLive, releaseLive, type LiveState } from "@/pages/nvr/live-engine";
import { Empty, Notice } from "../ui";
import { snapshotUrl, type ProtectCamera } from "./data";

/**
 * One camera live: the browser talks to Aperture's WebSocket directly with a
 * five-minute stream token HomeHub mints (live video is never proxied). The
 * NVR module's engine pools connections, so moving between pages reuses the
 * running stream; an idle one is released after a few minutes.
 */
export function LiveVideo({
  nvr,
  camera,
  quality,
  fit,
  onState,
}: {
  nvr: string;
  camera: ProtectCamera;
  quality: "sub" | "main";
  fit: "cover" | "contain";
  onState?: (s: LiveState) => void;
}) {
  const { t } = useTranslation();
  const containerRef = useRef<HTMLDivElement>(null);
  const [live, setLive] = useState<LiveState>({ phase: "connecting" });
  const [snapOk, setSnapOk] = useState(true);
  const onStateRef = useRef(onState);
  onStateRef.current = onState;
  const enabled = camera.enabled;

  useEffect(() => {
    const container = containerRef.current;
    if (!container || !enabled) return;
    const key = `${nvr}/${camera.id}/${quality}`;
    const engine = acquireLive(
      key,
      container,
      async (useSub) => {
        const grant = unwrap(
          await api.POST("/nvr/{id}/cameras/{cameraId}/stream-token", { params: { path: { id: nvr, cameraId: camera.id } } }),
        );
        return useSub && grant.hasSub ? `${grant.wsUrl}&q=sub` : grant.wsUrl;
      },
      quality === "sub",
    );
    engine.video.className = cn("size-full", fit === "cover" ? "object-cover" : "object-contain");
    const off = engine.onState((s) => {
      setLive(s);
      onStateRef.current?.(s);
    });
    return () => {
      off();
      releaseLive(key);
    };
  }, [nvr, camera.id, quality, fit, enabled]);

  const playing = live.phase === "playing";
  return (
    <div className="bg-ink-950 absolute inset-0">
      {enabled && snapOk && !playing && (
        <img
          src={snapshotUrl(nvr, camera.id)}
          alt=""
          className={cn("absolute inset-0 h-full w-full", fit === "cover" ? "object-cover" : "object-contain")}
          onError={() => setSnapOk(false)}
        />
      )}
      <div ref={containerRef} className="absolute inset-0" />
      {!enabled ? (
        <Overlay>{t("console.protect.tile.disabled")}</Overlay>
      ) : camera.online === false ? (
        <Overlay dim>{t("console.protect.tile.offline")}</Overlay>
      ) : live.phase === "error" ? (
        <Overlay dim title={live.reason}>
          {t("console.protect.tile.noSignal")}
        </Overlay>
      ) : live.phase === "connecting" && !snapOk ? (
        <div className="pointer-events-none absolute inset-0 grid place-items-center" aria-label={t("console.protect.tile.connecting")}>
          <span className="flex gap-1.5">
            {[0, 160, 320].map((d) => (
              <span key={d} className="u-rec-pulse size-2 rounded-full bg-white/80" style={{ animationDelay: `${d}ms` }} />
            ))}
          </span>
        </div>
      ) : null}
    </div>
  );
}

function Overlay({ children, dim, title }: { children: React.ReactNode; dim?: boolean; title?: string }) {
  return (
    <div className={cn("pointer-events-none absolute inset-0 grid place-items-center", dim && "bg-black/60")} title={title}>
      <div className="flex flex-col items-center gap-1.5 text-white/80">
        <VideoOff className="size-6" />
        <span className="text-xs font-medium">{children}</span>
      </div>
    </div>
  );
}

/** No Aperture instance is connected (or none is visible to this person). */
export function NoNvr() {
  const { t } = useTranslation();
  return (
    <Empty icon={Cctv} title={t("console.protect.noNvr.title")}>
      {t("console.protect.noNvr.body")}{" "}
      <Link to="/systems" className="u-link">
        {t("console.protect.noNvr.link")}
      </Link>
    </Empty>
  );
}

/** Aperture refused: usually HomeHub's token lacks a scope; the server's sentence names it. */
export function ApertureNotice({ message, className }: { message: string; className?: string }) {
  return (
    <Notice tone="warn" className={className}>
      {message}
    </Notice>
  );
}
