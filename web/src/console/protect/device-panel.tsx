// The side panel a device row opens (screenshot 51): for a camera, a still
// that turns live on the play button, a model and status card, and the
// whitelisted facts Aperture gives; for the NVR, storage, version and cameras.
// Read-only: HomeHub never writes to Aperture (DESIGN.md 5.7), so there is no
// settings tab, only a link to the camera in Aperture's own UI.
import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Cctv, ExternalLink, LayoutDashboard, Play, ScanSearch, Server } from "lucide-react";
import type { Integration } from "@/lib/api";
import { formatBytes } from "@/lib/utils";
import { DetailSection, InfoList, Pill, SidePanel } from "../ui";
import { go, humanAge, snapshotUrl, type ProtectCamera } from "./data";
import { LiveVideo } from "./parts";

const TABS = (label: string) => [{ id: "overview", icon: LayoutDashboard, label }];

function resolutionText(h: number | undefined, native: string) {
  if (!h) return native;
  const tier = h >= 2160 ? "4K" : h >= 1440 ? "2K" : h >= 1080 ? "1080p" : `${h}p`;
  return tier.endsWith("p") ? tier : `${tier} (${h}p)`;
}

export function CameraPanel({
  nvr,
  baseUrl,
  camera,
  lastEvent,
  ago,
  onClose,
}: {
  nvr: string;
  baseUrl?: string;
  camera: ProtectCamera;
  lastEvent: number | null | undefined;
  ago: (ms: number) => string;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [live, setLive] = useState(false);
  const yesNo = (v: boolean | undefined) => (v === undefined ? "-" : v ? t("console.protect.panel.yes") : t("console.protect.panel.no"));
  const status = !camera.enabled ? "disabled" : camera.online === false ? "offline" : "online";
  const recording = camera.recordMode !== "never";
  const vendor = camera.vendor ? camera.vendor.charAt(0).toUpperCase() + camera.vendor.slice(1) : t("console.protect.devices.kinds.camera");

  const rows = [
    { label: t("console.protect.panel.connection"), value: t(`console.protect.devices.statuses.${status}`), tone: status === "online" ? ("ok" as const) : undefined },
    { label: t("console.protect.panel.recordingNow"), value: recording ? yesNo(camera.recordingNow ?? camera.recordingOk) : "-" },
    { label: t("console.protect.devices.cols.mode"), value: t(`console.protect.modes.${camera.recordMode}`, { defaultValue: camera.recordMode }) },
    { label: t("console.protect.devices.cols.resolution"), value: recording ? resolutionText(camera.recordHeight, t("console.protect.devices.native")) : "-" },
    { label: t("console.protect.panel.fps"), value: recording ? (camera.recordFps ? String(camera.recordFps) : t("console.protect.devices.native")) : "-" },
    { label: t("console.protect.panel.retention"), value: recording && camera.retentionDays ? t("console.protect.panel.days", { count: camera.retentionDays }) : "-" },
    { label: t("console.protect.panel.motion"), value: yesNo(camera.motionDetection) },
    { label: t("console.protect.panel.audio"), value: yesNo(camera.audioDetection) },
    {
      label: t("console.protect.panel.lastMotion"),
      value: lastEvent ? ago(lastEvent) : lastEvent === null ? t("console.protect.devices.noEvents") : "-",
    },
  ];

  return (
    <SidePanel
      open
      onClose={onClose}
      title={camera.name}
      subtitle={camera.vendor ? vendor : undefined}
      tabs={TABS(t("console.protect.panel.overview"))}
      tab="overview"
      footer={
        baseUrl ? (
          <a href={`${baseUrl}/cameras?camera=${encodeURIComponent(camera.id)}`} target="_blank" rel="noopener noreferrer" className="u-link inline-flex items-center gap-1.5 text-sm">
            <ExternalLink className="size-3.5" />
            {t("console.protect.panel.manage")}
          </a>
        ) : undefined
      }
    >
      <div className="bg-ink-950 relative aspect-video overflow-hidden rounded-md">
        {live ? (
          <LiveVideo nvr={nvr} camera={camera} quality="sub" fit="cover" />
        ) : (
          <>
            {camera.enabled && (
              <img
                src={snapshotUrl(nvr, camera.id)}
                alt=""
                className="h-full w-full object-cover"
                onError={(e) => {
                  e.currentTarget.style.visibility = "hidden";
                }}
              />
            )}
            {camera.enabled && (
              <button
                type="button"
                onClick={() => setLive(true)}
                aria-label={t("console.protect.panel.watchLive")}
                title={t("console.protect.panel.watchLive")}
                className="absolute top-1/2 left-1/2 grid size-12 -translate-x-1/2 -translate-y-1/2 cursor-pointer place-items-center rounded-full bg-black/45 text-white backdrop-blur-sm hover:bg-black/60"
              >
                <Play className="ml-0.5 size-5" fill="currentColor" strokeWidth={0} />
              </button>
            )}
          </>
        )}
      </div>

      <div className="bg-ink-800 flex items-center gap-3 rounded-lg px-4 py-3">
        <Cctv className="text-fg size-8 shrink-0" strokeWidth={1.5} />
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <span className="text-fg truncate text-sm font-semibold">{vendor}</span>
            <Pill tone={status === "online" ? "green" : status === "offline" ? "red" : "gray"}>{t(`console.protect.devices.statuses.${status}`)}</Pill>
          </div>
          <div className="text-fg-muted mt-0.5 truncate text-sm">{t("console.protect.panel.connectedTo", { name: "Aperture" })}</div>
        </div>
      </div>

      <DetailSection collapsible={false}>
        <InfoList rows={rows} />
      </DetailSection>

      <div className="flex gap-2">
        <Link {...go("/protect/playback", { nvr, camera: camera.id })} className="u-btn-outline flex-1">
          <Play className="size-4" />
          {t("console.protect.panel.playback")}
        </Link>
        <Link {...go("/protect/detections", { nvr, camera: camera.id })} className="u-btn-outline flex-1">
          <ScanSearch className="size-4" />
          {t("console.protect.panel.detections")}
        </Link>
      </div>
    </SidePanel>
  );
}

export function NvrPanel({
  nvr,
  version,
  baseUrl,
  cameras,
  capBytes,
  onClose,
}: {
  nvr: Integration;
  version?: string;
  baseUrl?: string;
  cameras: ProtectCamera[];
  capBytes?: number;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const used = cameras.reduce((s, c) => s + (c.storageBytes ?? 0), 0);
  const online = cameras.filter((c) => c.enabled && c.online !== false).length;
  const oldest = Math.min(...cameras.map((c) => c.oldestTs ?? Infinity));
  const status = t(`console.protect.status.${nvr.status}`, { defaultValue: nvr.status });
  const rows = [
    { label: t("console.protect.devices.cols.status"), value: status, tone: nvr.status === "connected" ? ("ok" as const) : undefined },
    { label: t("console.protect.panel.version"), value: version ?? "-" },
    { label: t("console.protect.panel.storage"), value: capBytes ? `${formatBytes(used)} / ${formatBytes(capBytes)}` : formatBytes(used) },
    { label: t("console.protect.overview.oldest"), value: Number.isFinite(oldest) ? humanAge(oldest) : "-" },
    { label: t("console.protect.panel.cameras"), value: t("console.protect.panel.camerasOnline", { online, total: cameras.length }) },
  ];
  return (
    <SidePanel
      open
      onClose={onClose}
      title={nvr.name}
      subtitle={nvr.name === "Aperture" ? undefined : "Aperture"}
      tabs={TABS(t("console.protect.panel.overview"))}
      tab="overview"
      footer={
        baseUrl ? (
          <a href={baseUrl} target="_blank" rel="noopener noreferrer" className="u-link inline-flex items-center gap-1.5 text-sm">
            <ExternalLink className="size-3.5" />
            {t("console.protect.panel.openAperture")}
          </a>
        ) : undefined
      }
    >
      <div className="bg-ink-800 flex items-center gap-3 rounded-lg px-4 py-3">
        <Server className="text-fg size-8 shrink-0" strokeWidth={1.5} />
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <span className="text-fg truncate text-sm font-semibold">Aperture</span>
            <Pill tone={nvr.status === "connected" ? "green" : nvr.status === "degraded" ? "orange" : "red"}>{status}</Pill>
          </div>
          {version && <div className="text-fg-muted mt-0.5 truncate text-sm">{version}</div>}
        </div>
      </div>
      <DetailSection collapsible={false}>
        <InfoList rows={rows} />
      </DetailSection>
    </SidePanel>
  );
}
