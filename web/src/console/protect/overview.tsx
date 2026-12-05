// The overview column beside the live wall (screenshot 35, Aperture's
// OverviewCards): the clock, the NVR with its storage, recording age, version
// and cameras; the real-time bitrate; recent detections. Only cards HomeHub
// has real data for: no Spotlights, archiving or Time Machine.
import { useEffect, useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { ChevronRight, CircleCheck, CircleAlert, Info, Server } from "lucide-react";
import type { Integration } from "@/lib/api";
import { formatBytes } from "@/lib/utils";
import { StatusDot, statusTone } from "../ui";
import { fmtTimeSec } from "./timeline/format";
import { detTime, errorText, fmtBps, fmtDuration, humanAge, iconFor, useEvents, type ProtectCamera, go } from "./data";

type Overview = {
  cameras: ProtectCamera[];
  capBytes?: number;
  serverVersion?: string;
  bitrate: { ts: number; bps: number }[];
};

export function OverviewColumn({ nvr, data }: { nvr: Integration; data: Overview }) {
  return (
    <div className="space-y-3">
      <SystemCard nvr={nvr} data={data} />
      <BitrateCard points={data.bitrate} />
      <RecentDetections nvr={nvr.id} cameras={data.cameras} />
    </div>
  );
}

function Clock() {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const i = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(i);
  }, []);
  return <span className="text-fg text-[15px] font-medium tabular-nums">{fmtTimeSec(now)}</span>;
}

function SystemCard({ nvr, data }: { nvr: Integration; data: Overview }) {
  const { t } = useTranslation();
  const cams = data.cameras;
  const used = cams.reduce((sum, c) => sum + (c.storageBytes ?? 0), 0);
  // Oldest footage of a camera that records all the time, as UniFi words it.
  const continuous = cams.filter((c) => c.recordMode === "continuous" && c.oldestTs);
  const oldestList = (continuous.length ? continuous : cams).map((c) => c.oldestTs ?? 0).filter((v) => v > 0);
  const oldest = oldestList.length ? Math.min(...oldestList) : 0;
  const online = cams.filter((c) => c.enabled && c.online !== false).length;
  const broken = cams.filter((c) => c.enabled && c.recordingExpected && (!c.recordingOk || c.watchdogStale)).length;
  const healthy = statusTone(nvr.status) === "ok" && broken === 0;

  return (
    <div className="border-line overflow-hidden rounded-lg border">
      <div className="flex items-center justify-center px-4 py-3">
        <Clock />
      </div>
      <div className="border-line border-t p-4">
        <Link
          {...go("/protect/devices", { nvr: nvr.id })}
          className="group hover:bg-ink-850 -mx-1 flex items-center gap-2.5 rounded-lg px-1 py-1"
        >
          <Server className="text-fg-muted size-6 shrink-0" strokeWidth={1.5} />
          {healthy ? <CircleCheck className="text-online size-5 shrink-0" /> : <CircleAlert className="text-warn size-5 shrink-0" />}
          <span className="flex items-baseline gap-1.5">
            <span className="text-fg text-base font-medium">{formatBytes(used)}</span>
            {data.capBytes ? <span className="text-fg-faint text-xs">/ {formatBytes(data.capBytes)}</span> : null}
          </span>
          <ChevronRight className="text-fg-faint group-hover:text-fg ml-auto size-5" />
        </Link>
        <dl className="mt-3.5 space-y-3 text-sm">
          <Row label={t("console.protect.overview.oldest")} value={oldest > 0 ? humanAge(oldest) : "-"} />
          <Row
            label={data.serverVersion ? t("console.protect.overview.version", { version: data.serverVersion }) : t("console.protect.overview.aperture")}
            value={
              <span className="inline-flex items-center gap-1.5">
                <StatusDot tone={statusTone(nvr.status)} />
                {t(`console.protect.status.${nvr.status}`, { defaultValue: nvr.status })}
              </span>
            }
          />
          <Row label={t("console.protect.overview.devices", { count: cams.length })} value={t("console.protect.overview.online", { count: online })} ok={online === cams.length} />
          {broken > 0 && <Row label={t("console.protect.overview.recording")} value={t("console.protect.overview.notRecording", { count: broken })} bad />}
        </dl>
      </div>
    </div>
  );
}

function Row({ label, value, ok, bad }: { label: string; value: React.ReactNode; ok?: boolean; bad?: boolean }) {
  return (
    <div className="flex items-center justify-between gap-3">
      <dt className="text-fg/85 truncate">{label}</dt>
      <dd className={`shrink-0 tabular-nums ${bad ? "text-danger" : ok ? "text-fg-muted" : "text-fg-muted"}`}>{value}</dd>
    </div>
  );
}

function BitrateCard({ points }: { points: { ts: number; bps: number }[] }) {
  const { t } = useTranslation();
  const current = points.length ? points[points.length - 1].bps : null;
  return (
    <div className="border-line rounded-lg border p-4">
      <h3 className="text-fg text-sm font-medium">{t("console.protect.overview.bitrate")}</h3>
      <div className="mt-3 h-[68px]">
        <BitrateChart points={points} />
      </div>
      <div className="mt-3 flex items-center justify-between">
        <span className="text-fg/85 flex items-center gap-1.5 text-sm" title={t("console.protect.overview.bitrateHint")}>
          {t("console.protect.overview.currentBitrate")}
          <Info className="text-brand size-3.5" />
        </span>
        <span className="text-sm font-medium text-[#6aaed6] tabular-nums">{current !== null ? fmtBps(current) : "-"}</span>
      </div>
    </div>
  );
}

function BitrateChart({ points }: { points: { ts: number; bps: number }[] }) {
  const { t } = useTranslation();
  if (points.length < 2) {
    return <div className="text-fg-faint grid h-full place-items-center text-xs">{t("console.protect.overview.gathering")}</div>;
  }
  const max = Math.max(1, ...points.map((p) => p.bps)) * 1.15;
  const n = points.length;
  const X = (i: number) => (i / (n - 1)) * 100;
  const Y = (v: number) => 100 - (v / max) * 100;
  const line = points.map((p, i) => `${i === 0 ? "M" : "L"}${X(i).toFixed(2)},${Y(p.bps).toFixed(2)}`).join(" ");
  const area = `M0,100 ${points.map((p, i) => `L${X(i).toFixed(2)},${Y(p.bps).toFixed(2)}`).join(" ")} L100,100 Z`;
  return (
    <svg viewBox="0 0 100 100" preserveAspectRatio="none" className="h-full w-full">
      <defs>
        <linearGradient id="protect-brate" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor="rgba(64,128,155,0.6)" />
          <stop offset="100%" stopColor="rgba(64,128,155,0.1)" />
        </linearGradient>
      </defs>
      <path d={area} fill="url(#protect-brate)" />
      <path d={line} fill="none" stroke="#4f97b8" strokeWidth={1.4} vectorEffect="non-scaling-stroke" strokeLinejoin="round" />
    </svg>
  );
}

function RecentDetections({ nvr, cameras }: { nvr: string; cameras: ProtectCamera[] }) {
  const { t, i18n } = useTranslation();
  const navigate = useNavigate();
  // Two days, bucketed to the minute so the key holds still between refetches.
  const to = Math.floor(Date.now() / 60_000) * 60_000 + 60_000;
  const events = useEvents(nvr, { from: to - 2 * 86_400_000, to, limit: 6 });
  const nameOf = (id: string) => cameras.find((c) => c.id === id)?.name ?? id.slice(0, 6);
  const list = events.data?.events ?? [];

  return (
    <div className="border-line overflow-hidden rounded-lg border">
      <Link {...go("/protect/detections", { nvr })} className="hover:bg-ink-850 flex w-full items-center justify-between p-4">
        <h3 className="text-fg text-sm font-medium">{t("console.protect.overview.recent")}</h3>
        <ChevronRight className="text-fg-faint size-4" />
      </Link>
      <div className="divide-line border-line divide-y border-t">
        {events.isError ? (
          <p className="text-fg-muted p-4 text-xs leading-relaxed">{errorText(events.error, t)}</p>
        ) : events.isLoading ? (
          <p className="text-fg-faint p-4 text-xs">{t("console.protect.loading")}</p>
        ) : list.length === 0 ? (
          <p className="text-fg-faint p-4 text-xs">{t("console.protect.overview.noDetections")}</p>
        ) : (
          list.map((e) => {
            const Icon = iconFor(e.category);
            return (
              <button
                type="button"
                key={e.id}
                onClick={() => void navigate(go("/protect/playback", { nvr, camera: e.cameraId, t: String(e.start) }))}
                className="hover:bg-ink-850 flex w-full cursor-pointer items-center gap-3 px-4 py-2.5 text-left"
              >
                <div className="bg-ink-800 h-11 w-16 shrink-0 overflow-hidden rounded">
                  {e.thumbUrl ? <img src={e.thumbUrl} alt="" loading="lazy" className="h-full w-full object-cover" /> : null}
                </div>
                <div className="min-w-0 flex-1">
                  <div className="text-fg truncate text-sm">{detTime(e.start, t, i18n.language)}</div>
                  <div className="text-fg-muted mt-0.5 flex items-center gap-1.5 text-xs">
                    <Icon className="size-3.5 shrink-0" />
                    <span className="truncate">{nameOf(e.cameraId)}</span>
                  </div>
                </div>
                <span className="text-fg-faint shrink-0 text-xs tabular-nums">
                  {e.end ? fmtDuration(e.end - e.start) : t("console.protect.ongoing")}
                </span>
              </button>
            );
          })
        )}
      </div>
    </div>
  );
}
