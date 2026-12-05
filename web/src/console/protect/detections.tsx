// Detections (screenshot 36): a grid of event thumbnails with the camera and
// time top left, the type icon bottom left and the confidence bottom right,
// beside a filter sidebar: camera, time range, Smart / Basic / All, object
// types, a confidence threshold and which labels to overlay. A click opens
// Playback at the event.
import { useEffect, useMemo, useRef, useState } from "react";
import { useInfiniteQuery } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { ScanSearch } from "lucide-react";
import { isApiError } from "@/lib/api";
import { cn } from "@/lib/utils";
import { CheckRow, Empty, PageBody, RadioRow, RangeSeg, RANGE_MS, SidebarBlock, SidebarLinks, SidebarPage, SidebarSection, type Range } from "../ui";
import { CATEGORY_ICON, confidenceOf, detTime, errorText, fetchEvents, iconFor, isSmart, useOverview, useProtectNvr, type ProtectEvent, go } from "./data";
import { ApertureNotice, NoNvr } from "./parts";

type Grade = "smart" | "basic" | "all";
type Kind = "person" | "vehicle" | "animal" | "package";
const KINDS: Kind[] = ["person", "vehicle", "animal", "package"];
type Overlay = "camera" | "time" | "type" | "confidence";
const OVERLAYS: Overlay[] = ["camera", "time", "type", "confidence"];
const OVERLAY_KEY = "hh.protect.detections.overlay";

function readOverlay(): Record<Overlay, boolean> {
  const all = { camera: true, time: true, type: true, confidence: true };
  try {
    const raw = JSON.parse(localStorage.getItem(OVERLAY_KEY) ?? "null") as Partial<Record<Overlay, boolean>> | null;
    return raw ? { ...all, ...raw } : all;
  } catch {
    return all;
  }
}

export function DetectionsPage() {
  const { t, i18n } = useTranslation();
  const navigate = useNavigate();
  const { nvr, isLoading } = useProtectNvr();
  const overview = useOverview(nvr?.id, 60_000);
  const cameras = overview.data?.cameras ?? [];

  const search = useSearch({ strict: false }) as { camera?: string };
  const [camera, setCamera] = useState(() => search.camera ?? "");
  const [range, setRange] = useState<Range>("1d");
  const [grade, setGrade] = useState<Grade>("smart");
  const [kinds, setKinds] = useState<Kind[]>([]);
  const [threshold, setThreshold] = useState(0);
  const [overlay, setOverlay] = useState(readOverlay);

  const setOverlayKey = (k: Overlay, v: boolean) =>
    setOverlay((o) => {
      const next = { ...o, [k]: v };
      try {
        localStorage.setItem(OVERLAY_KEY, JSON.stringify(next));
      } catch {
        /* private mode */
      }
      return next;
    });

  // The window is bucketed to the minute so the query key holds still.
  const to = Math.floor(Date.now() / 60_000) * 60_000 + 60_000;
  const from = to - RANGE_MS[range];
  // Smart narrows on the server; Basic and the threshold filter here.
  const types = grade === "smart" ? (kinds.length ? kinds : KINDS) : undefined;
  const query = useInfiniteQuery({
    queryKey: ["protect-detections", nvr?.id, camera, from, to, types?.join(",") ?? ""],
    queryFn: ({ pageParam }) =>
      fetchEvents(nvr!.id, { cameras: camera ? [camera] : undefined, from, to, types, limit: 120, cursor: pageParam || undefined }),
    initialPageParam: "",
    getNextPageParam: (last) => last.nextCursor ?? undefined,
    enabled: !!nvr,
    refetchInterval: 60_000,
    retry: (n, err) => !isApiError(err, "aperture_scope") && n < 1,
  });

  const events = useMemo(() => {
    const all = (query.data?.pages ?? []).flatMap((p) => p.events);
    return all.filter((e) => {
      if (grade === "basic" && isSmart(e)) return false;
      if (grade === "all" && kinds.length && isSmart(e) && !kinds.includes(e.category as Kind)) return false;
      if (threshold > 0 && (confidenceOf(e) ?? 0) * 100 < threshold) return false;
      return true;
    });
  }, [query.data, grade, kinds, threshold]);

  // Load the next page when the end of the grid scrolls into view.
  const sentinel = useRef<HTMLDivElement>(null);
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = query;
  useEffect(() => {
    const el = sentinel.current;
    if (!el || !hasNextPage) return;
    const io = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting) && !isFetchingNextPage) void fetchNextPage();
    });
    io.observe(el);
    return () => io.disconnect();
  }, [hasNextPage, isFetchingNextPage, fetchNextPage, events.length]);

  if (isLoading) return null;
  if (!nvr) return <NoNvr />;

  const nameOf = (id: string) => cameras.find((c) => c.id === id)?.name ?? id.slice(0, 6);
  const filtered = camera !== "" || range !== "1d" || grade !== "smart" || kinds.length > 0 || threshold > 0;
  const clear = () => {
    setCamera("");
    setRange("1d");
    setGrade("smart");
    setKinds([]);
    setThreshold(0);
  };
  const count = events.length;

  const sidebar = (
    <>
      <SidebarBlock className="space-y-2.5">
        <select className="u-input cursor-pointer" value={camera} onChange={(e) => setCamera(e.target.value)} aria-label={t("console.protect.detections.camera")}>
          <option value="">{t("console.protect.detections.allCameras")}</option>
          {cameras.map((c) => (
            <option key={c.id} value={c.id}>
              {c.name}
            </option>
          ))}
        </select>
        <RangeSeg value={range} onChange={setRange} ranges={["1h", "1d", "1w", "1m"]} />
      </SidebarBlock>
      <SidebarBlock>
        <div className="flex items-center gap-1">
          {(["smart", "basic", "all"] as Grade[]).map((g) => (
            <div key={g} className="flex-1">
              <RadioRow name="grade" checked={grade === g} onChange={() => setGrade(g)} label={t(`console.protect.detections.grade.${g}`)} />
            </div>
          ))}
        </div>
        {grade !== "basic" && (
          <div className="mt-1 grid grid-cols-2">
            {KINDS.map((k) => (
              <CheckRow
                key={k}
                checked={kinds.includes(k)}
                onChange={(v) => setKinds((ks) => (v ? [...ks, k] : ks.filter((x) => x !== k)))}
                label={t(`console.protect.kind.${k}`)}
                icon={CATEGORY_ICON[k]}
              />
            ))}
          </div>
        )}
      </SidebarBlock>
      <SidebarSection title={t("console.protect.detections.threshold")}>
        <input
          type="range"
          min={0}
          max={100}
          step={5}
          value={threshold}
          onChange={(e) => setThreshold(Number(e.target.value))}
          className="protect-range w-full cursor-pointer"
          style={{ ["--fill" as string]: `${threshold}%` }}
          aria-label={t("console.protect.detections.threshold")}
        />
        <div className="text-fg-muted mt-1 flex justify-between text-xs tabular-nums">
          <span>{hasNextPage ? t("console.protect.detections.resultsMore", { count }) : t("console.protect.detections.results", { count })}</span>
          <span>{threshold}%</span>
        </div>
      </SidebarSection>
      <SidebarSection title={t("console.protect.detections.overlay")}>
        {OVERLAYS.map((k) => (
          <CheckRow key={k} checked={overlay[k]} onChange={(v) => setOverlayKey(k, v)} label={t(`console.protect.detections.overlays.${k}`)} />
        ))}
      </SidebarSection>
      <SidebarLinks>
        <button type="button" className="u-link" onClick={clear} disabled={!filtered}>
          {t("console.protect.clearFilters")}
        </button>
      </SidebarLinks>
    </>
  );

  return (
    <SidebarPage sidebar={sidebar} storageKey="protect-detections" width={290}>
      <PageBody className="pt-3 lg:px-3.5">
        {query.isError ? (
          <ApertureNotice message={errorText(query.error, t)} />
        ) : query.isLoading ? null : events.length === 0 ? (
          <Empty icon={ScanSearch} title={t("console.protect.detections.emptyTitle")}>
            {t("console.protect.detections.emptyBody")}
          </Empty>
        ) : (
          <div className="grid grid-cols-2 gap-[9px] sm:grid-cols-[repeat(auto-fill,minmax(200px,1fr))]">
            {events.map((e) => (
              <DetectionCard
                key={e.id}
                e={e}
                camera={nameOf(e.cameraId)}
                when={detTime(e.start, t, i18n.language)}
                overlay={overlay}
                onOpen={() => void navigate(go("/protect/playback", { nvr: nvr.id, camera: e.cameraId, t: String(e.start) }))}
              />
            ))}
          </div>
        )}
        <div ref={sentinel} className="h-8" />
      </PageBody>
    </SidebarPage>
  );
}

function DetectionCard({
  e,
  camera,
  when,
  overlay,
  onOpen,
}: {
  e: ProtectEvent;
  camera: string;
  when: string;
  overlay: Record<Overlay, boolean>;
  onOpen: () => void;
}) {
  const { t } = useTranslation();
  const Icon = iconFor(e.category);
  const conf = confidenceOf(e);
  const label = t(`console.protect.kind.${e.category}`, { defaultValue: e.category });
  return (
    <button
      type="button"
      onClick={onOpen}
      title={`${camera}, ${when}, ${label}`}
      className="group bg-ink-950 focus-visible:ring-brand/60 relative aspect-square cursor-pointer overflow-hidden rounded text-left focus-visible:ring-2 focus-visible:outline-none"
    >
      {e.thumbUrl ? (
        <img src={e.thumbUrl} alt="" loading="lazy" className="h-full w-full object-cover transition-[filter] group-hover:brightness-110" />
      ) : (
        <div className="text-fg-faint grid h-full w-full place-items-center">
          <Icon className="size-6" strokeWidth={1.5} />
        </div>
      )}
      {(overlay.camera || overlay.time) && (
        <span className="absolute top-1.5 left-1.5 rounded bg-black/45 px-1.5 py-1 text-[12px] leading-tight text-white">
          {overlay.camera && <span className="block font-medium">{camera}</span>}
          {overlay.time && <span className="block text-white/85">{when}</span>}
        </span>
      )}
      {overlay.type && (
        <span className={cn("absolute bottom-1.5 left-1.5 grid size-6 place-items-center rounded text-white", isSmart(e) ? "bg-black/35" : "bg-black/45")} title={label}>
          <Icon className="size-4" />
        </span>
      )}
      {overlay.confidence && conf !== null && (
        <span className="absolute right-1.5 bottom-1.5 rounded bg-black/45 px-1.5 py-1 text-[12px] leading-none text-white tabular-nums">
          {Math.round(conf * 100)}%
        </span>
      )}
      {e.end === null && (
        <span className="u-pill u-pill-red absolute top-1.5 right-1.5">
          <span className="bg-rec u-rec-pulse size-1.5 rounded-full" />
          {t("console.protect.ongoing")}
        </span>
      )}
    </button>
  );
}
