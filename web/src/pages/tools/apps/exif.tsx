import { useEffect, useMemo, useRef, useState } from "react";
import exifr from "exifr";
import {
  Aperture,
  Calendar,
  Camera,
  Download,
  Eraser,
  ExternalLink,
  FileImage,
  ImageUp,
  Info,
  Loader2,
  MapPin,
  Search,
  ShieldAlert,
  ShieldCheck,
  Table2,
  X,
} from "lucide-react";
import { useTranslation } from "react-i18next";
import { formatBytes } from "@/lib/file-lang";
import { cn } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { useToast } from "@/ui/toast";
import { CopyIconButton, ToolCard } from "../kit";

/**
 * EXIF viewer & stripper. `exifr.parse(file, true)` reads every metadata
 * segment (TIFF/EXIF, GPS, XMP, IPTC, ICC…) into one flat object; the viewer
 * groups the interesting fields (camera, exposure, dates, GPS) and lists the
 * raw tags. Privacy-sensitive fields — GPS coordinates and serial numbers —
 * are flagged. The stripper redraws the pixels through a <canvas> and
 * re-encodes with `canvas.toBlob`, which by construction drops ALL metadata,
 * then offers the clean copy for download. Everything runs in the browser;
 * the image never leaves the device.
 */

type Tags = Record<string, unknown>;
type Row = { label: string; value: string; sensitive?: boolean };
type Fmt = "image/jpeg" | "image/png" | "image/webp";

const FORMATS: { id: Fmt; label: string; ext: string; lossy: boolean }[] = [
  { id: "image/jpeg", label: "JPEG", ext: "jpg", lossy: true },
  { id: "image/png", label: "PNG", ext: "png", lossy: false },
  { id: "image/webp", label: "WebP", ext: "webp", lossy: true },
];

/** Keys whose presence leaks who/where — highlighted and summarized. */
const isSensitiveKey = (k: string) =>
  /^gps/i.test(k) || k === "latitude" || k === "longitude" || /serial/i.test(k);

// ---- value formatters -----------------------------------------------------

/** Best-effort human string for an arbitrary tag value (raw-table + copy). */
function fmtRaw(v: unknown): string {
  if (v == null) return "";
  if (v instanceof Date) return Number.isNaN(v.getTime()) ? String(v) : v.toLocaleString();
  if (v instanceof Uint8Array) return `[binary · ${v.length} bytes]`;
  if (Array.isArray(v)) return v.map(fmtRaw).join(", ");
  if (typeof v === "number") return Number.isInteger(v) ? String(v) : String(Math.round(v * 1e6) / 1e6);
  if (typeof v === "object") {
    try {
      return JSON.stringify(v);
    } catch {
      return String(v);
    }
  }
  return String(v);
}

const num = (v: unknown): number | undefined => (typeof v === "number" && Number.isFinite(v) ? v : undefined);

const shutter = (t: unknown) => {
  const s = num(t);
  if (s == null || s <= 0) return undefined;
  return s >= 1 || Math.round(1 / s) < 2 ? `${Math.round(s * 10) / 10} s` : `1/${Math.round(1 / s)} s`;
};
const aperture = (f: unknown) => {
  const n = num(f);
  return n == null ? undefined : `ƒ/${Math.round(n * 10) / 10}`;
};
const focal = (mm: unknown, eq: unknown) => {
  const n = num(mm);
  if (n == null) return undefined;
  const e = num(eq);
  const base = `${Math.round(n * 10) / 10} mm`;
  return e != null && Math.round(e) !== Math.round(n) ? `${base} (${Math.round(e)} mm eq.)` : base;
};
const isoStr = (v: unknown) => {
  const n = Array.isArray(v) ? num(v[0]) : num(v);
  return n == null ? undefined : `ISO ${n}`;
};
const evComp = (v: unknown) => {
  const n = num(v);
  if (n == null) return undefined;
  const r = Math.round(n * 100) / 100;
  return `${r > 0 ? "+" : ""}${r} EV`;
};

/** Serialize tags to JSON, coercing Date / binary into readable placeholders. */
function tagsToJson(tags: Tags): string {
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(tags)) {
    if (v instanceof Uint8Array) out[k] = `[binary · ${v.length} bytes]`;
    else if (v instanceof Date) out[k] = Number.isNaN(v.getTime()) ? null : v.toISOString();
    else out[k] = v;
  }
  return JSON.stringify(out, null, 2);
}

const cleanName = (orig: string, ext: string) => `${orig.replace(/\.[^.]+$/, "") || "image"}-clean.${ext}`;

// ---- small presentational bits --------------------------------------------

/** A labelled metadata value with an optional privacy flag and copy button. */
function DetailRow({ label, value, sensitive }: { label: string; value: string; sensitive?: boolean }) {
  return (
    <div className="flex items-center gap-2 py-1">
      <span className="text-fg-muted flex w-36 shrink-0 items-center gap-1.5 text-xs">
        {sensitive && <ShieldAlert className="text-warning size-4 shrink-0" />}
        {label}
      </span>
      <span className="text-fg min-w-0 flex-1 truncate font-mono text-xs">{value || "—"}</span>
      {value.length > 0 && <CopyIconButton value={value} />}
    </div>
  );
}

/** A metadata group card — renders nothing when it has no populated rows. */
function GroupCard({ icon: Icon, title, rows }: { icon: typeof Camera; title: string; rows: Row[] }) {
  if (rows.length === 0) return null;
  return (
    <ToolCard
      title={
        <span className="flex items-center gap-2">
          <Icon className="text-fg-subtle size-4" />
          {title}
        </span>
      }
    >
      <div className="divide-edge divide-y">
        {rows.map((r) => (
          <DetailRow key={r.label} label={r.label} value={r.value} sensitive={r.sensitive} />
        ))}
      </div>
    </ToolCard>
  );
}

// ---- component ------------------------------------------------------------

export default function Tool() {
  const { t } = useTranslation();
  const toast = useToast();
  const inputRef = useRef<HTMLInputElement>(null);
  const stripRef = useRef<HTMLDivElement>(null);

  const [file, setFile] = useState<File | null>(null);
  const [imgUrl, setImgUrl] = useState<string | null>(null);
  const [img, setImg] = useState<HTMLImageElement | null>(null);
  const [dims, setDims] = useState<{ w: number; h: number } | null>(null);
  const [decodable, setDecodable] = useState<boolean | null>(null);
  const [tags, setTags] = useState<Tags | null>(null);
  const [parsing, setParsing] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [dragOver, setDragOver] = useState(false);
  const [filter, setFilter] = useState("");

  // strip settings + result
  const [format, setFormat] = useState<Fmt>("image/jpeg");
  const [quality, setQuality] = useState(0.92);
  const [stripped, setStripped] = useState<{ url: string; size: number } | null>(null);
  const [stripError, setStripError] = useState<"encode" | "tooLarge" | null>(null);

  // Revoke object URLs when they are replaced or the tool unmounts.
  useEffect(() => () => void (imgUrl && URL.revokeObjectURL(imgUrl)), [imgUrl]);
  useEffect(() => () => void (stripped && URL.revokeObjectURL(stripped.url)), [stripped]);

  const reset = () => {
    setFile(null);
    setImgUrl(null);
    setImg(null);
    setDims(null);
    setDecodable(null);
    setTags(null);
    setError(null);
    setStripped(null);
    setStripError(null);
    setFilter("");
  };

  async function load(f: File) {
    if (!f.type.startsWith("image/")) {
      toast("error", t("tools.utility.exif.notImage", { name: f.name }));
      return;
    }
    reset();
    setFile(f);
    setError(null);
    setParsing(true);

    // Default the output format to the source when it is canvas-encodable.
    setFormat(FORMATS.some((x) => x.id === f.type) ? (f.type as Fmt) : "image/jpeg");

    // Decode into an <img> for the preview + canvas source.
    const url = URL.createObjectURL(f);
    setImgUrl(url);
    const image = new Image();
    image.onload = () => {
      setImg(image);
      setDims({ w: image.naturalWidth, h: image.naturalHeight });
      setDecodable(true);
    };
    image.onerror = () => setDecodable(false);
    image.src = url;

    // Read every metadata segment. Missing/anonymous metadata is not an error.
    try {
      const parsed = (await exifr.parse(f, true)) as Tags | undefined;
      setTags(parsed && Object.keys(parsed).length ? parsed : null);
    } catch {
      setTags(null);
    } finally {
      setParsing(false);
    }
  }

  const onPick = (list: FileList | null) => {
    const f = list?.[0];
    if (f) void load(f);
  };

  // Re-encode through a canvas whenever the source or export settings change.
  // Drawing to a canvas and reading it back drops every metadata segment.
  useEffect(() => {
    if (!img || !dims) {
      setStripped(null);
      return;
    }
    let alive = true;
    setStripError(null);
    try {
      const canvas = document.createElement("canvas");
      canvas.width = dims.w;
      canvas.height = dims.h;
      const ctx = canvas.getContext("2d");
      if (!ctx) throw new Error("no 2d context");
      // JPEG has no alpha — flatten transparency onto white instead of black.
      if (format === "image/jpeg") {
        ctx.fillStyle = "#ffffff";
        ctx.fillRect(0, 0, dims.w, dims.h);
      }
      ctx.drawImage(img, 0, 0);
      const q = format === "image/png" ? undefined : quality;
      canvas.toBlob(
        (blob) => {
          if (!alive) return;
          if (!blob) {
            setStripError("encode");
            setStripped(null);
            return;
          }
          setStripped({ url: URL.createObjectURL(blob), size: blob.size });
        },
        format,
        q,
      );
    } catch {
      setStripError("tooLarge");
      setStripped(null);
    }
    return () => {
      alive = false;
    };
  }, [img, dims, format, quality]);

  // ---- derived metadata groups --------------------------------------------

  const groups = useMemo(() => {
    if (!tags) return null;
    const g = (arr: Row[], label: string, value: string | undefined, sensitive?: boolean) => {
      if (value) arr.push({ label, value, sensitive });
    };

    const camera: Row[] = [];
    g(camera, t("tools.utility.exif.tag.make"), fmtRaw(tags.Make));
    g(camera, t("tools.utility.exif.tag.model"), fmtRaw(tags.Model));
    g(camera, t("tools.utility.exif.tag.lens"), fmtRaw(tags.LensModel ?? tags.Lens ?? tags.LensID));
    g(camera, t("tools.utility.exif.tag.lensMaker"), fmtRaw(tags.LensMake));
    g(camera, t("tools.utility.exif.tag.software"), fmtRaw(tags.Software));
    g(
      camera,
      t("tools.utility.exif.tag.cameraSerial"),
      fmtRaw(tags.SerialNumber ?? tags.BodySerialNumber ?? tags.InternalSerialNumber ?? tags.CameraSerialNumber),
      true,
    );
    g(camera, t("tools.utility.exif.tag.lensSerial"), fmtRaw(tags.LensSerialNumber), true);
    g(camera, t("tools.utility.exif.tag.owner"), fmtRaw(tags.OwnerName ?? tags.CameraOwnerName), true);
    g(camera, t("tools.utility.exif.tag.artist"), fmtRaw(tags.Artist));
    g(camera, t("tools.utility.exif.tag.copyright"), fmtRaw(tags.Copyright));

    const exposure: Row[] = [];
    g(exposure, "ISO", isoStr(tags.ISO ?? tags.ISOSpeedRatings ?? tags.PhotographicSensitivity));
    g(exposure, t("tools.utility.exif.tag.aperture"), aperture(tags.FNumber));
    g(exposure, t("tools.utility.exif.tag.shutter"), shutter(tags.ExposureTime));
    g(exposure, t("tools.utility.exif.tag.focalLength"), focal(tags.FocalLength, tags.FocalLengthIn35mmFormat));
    g(exposure, t("tools.utility.exif.tag.exposureComp"), evComp(tags.ExposureCompensation ?? tags.ExposureBiasValue));
    g(exposure, t("tools.utility.exif.tag.program"), fmtRaw(tags.ExposureProgram));
    g(exposure, t("tools.utility.exif.tag.metering"), fmtRaw(tags.MeteringMode));
    g(exposure, t("tools.utility.exif.tag.flash"), fmtRaw(tags.Flash));
    g(exposure, t("tools.utility.exif.tag.whiteBalance"), fmtRaw(tags.WhiteBalance));

    const dates: Row[] = [];
    g(dates, t("tools.utility.exif.tag.taken"), fmtRaw(tags.DateTimeOriginal));
    g(dates, t("tools.utility.exif.tag.digitized"), fmtRaw(tags.CreateDate ?? tags.DateTimeDigitized));
    g(dates, t("tools.utility.exif.tag.modified"), fmtRaw(tags.ModifyDate ?? tags.DateTime));

    const lat = num(tags.latitude);
    const lng = num(tags.longitude);
    const gps: Row[] = [];
    if (lat != null && lng != null) {
      g(gps, t("tools.utility.exif.tag.latitude"), `${lat.toFixed(6)}°`, true);
      g(gps, t("tools.utility.exif.tag.longitude"), `${lng.toFixed(6)}°`, true);
    }
    g(gps, t("tools.utility.exif.tag.altitude"), num(tags.GPSAltitude) != null ? `${Math.round(num(tags.GPSAltitude)!)} m` : undefined, true);
    g(gps, t("tools.utility.exif.tag.heading"), num(tags.GPSImgDirection) != null ? `${Math.round(num(tags.GPSImgDirection)!)}°` : undefined);

    return { camera, exposure, dates, gps, lat, lng };
  }, [tags, t]);

  const sensitiveHits = useMemo(() => {
    if (!tags) return [] as string[];
    const hits: string[] = [];
    if (num(tags.latitude) != null && num(tags.longitude) != null) hits.push(t("tools.utility.exif.hit.gps"));
    if (tags.SerialNumber ?? tags.BodySerialNumber ?? tags.InternalSerialNumber ?? tags.CameraSerialNumber)
      hits.push(t("tools.utility.exif.hit.cameraSerial"));
    if (tags.LensSerialNumber) hits.push(t("tools.utility.exif.hit.lensSerial"));
    if (tags.OwnerName ?? tags.CameraOwnerName) hits.push(t("tools.utility.exif.hit.owner"));
    return hits;
  }, [tags, t]);

  const rawRows = useMemo(() => {
    if (!tags) return [] as Row[];
    const q = filter.trim().toLowerCase();
    return Object.entries(tags)
      .map(([k, v]) => ({ label: k, value: fmtRaw(v), sensitive: isSensitiveKey(k) }))
      .filter((r) => r.value !== "")
      .filter((r) => !q || r.label.toLowerCase().includes(q) || r.value.toLowerCase().includes(q))
      .sort((a, b) => a.label.localeCompare(b.label));
  }, [tags, filter]);

  const rawJson = useMemo(() => (tags ? tagsToJson(tags) : ""), [tags]);

  const activeFmt = FORMATS.find((f) => f.id === format)!;
  const delta = file && stripped ? stripped.size - file.size : 0;
  const deltaPct = file && stripped && file.size > 0 ? Math.round((delta / file.size) * 100) : 0;

  const download = () => {
    if (!stripped || !file) return;
    const a = document.createElement("a");
    a.href = stripped.url;
    a.download = cleanName(file.name, activeFmt.ext);
    document.body.appendChild(a);
    a.click();
    a.remove();
    toast("success", t("tools.utility.exif.saved"));
  };

  // ---- render --------------------------------------------------------------

  return (
    <div className="space-y-4">
      <input
        ref={inputRef}
        type="file"
        accept="image/*"
        className="hidden"
        onChange={(e) => {
          onPick(e.target.files);
          e.target.value = "";
        }}
      />

      {/* Drop zone / loaded-file header */}
      {!file ? (
        <button
          type="button"
          onClick={() => inputRef.current?.click()}
          onDragOver={(e) => {
            e.preventDefault();
            setDragOver(true);
          }}
          onDragLeave={() => setDragOver(false)}
          onDrop={(e) => {
            e.preventDefault();
            setDragOver(false);
            onPick(e.dataTransfer.files);
          }}
          className={cn(
            "border-edge bg-surface hover:border-edge-strong flex w-full cursor-pointer flex-col items-center justify-center gap-2 rounded-lg border border-dashed px-4 py-8 text-center transition-colors",
            dragOver && "border-accent bg-accent-soft",
          )}
        >
          <ImageUp className="text-fg-muted size-4" />
          <span className="text-fg text-sm font-medium">{t("tools.utility.exif.dropTitle")}</span>
          <span className="text-fg-subtle text-xs">{t("tools.utility.exif.dropHint")}</span>
          {error && <span className="bg-danger-soft text-danger-soft-fg mt-1 rounded-md px-3 py-1 text-sm">{error}</span>}
        </button>
      ) : (
        <ToolCard>
          <div className="flex flex-wrap items-center gap-3">
            <FileImage className="text-fg-muted size-4 shrink-0" />
            <div className="min-w-0 flex-1">
              <p className="text-fg truncate text-base font-semibold">{file.name}</p>
              <p className="text-fg-subtle flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs">
                <span>{file.type || t("tools.utility.exif.image")}</span>
                <span aria-hidden>·</span>
                <span>{formatBytes(file.size)}</span>
                {dims && (
                  <>
                    <span aria-hidden>·</span>
                    <span>
                      {dims.w} × {dims.h}
                    </span>
                  </>
                )}
                {parsing && (
                  <>
                    <span aria-hidden>·</span>
                    <span className="inline-flex items-center gap-1">
                      <Loader2 className="size-4 animate-spin" /> {t("tools.utility.exif.reading")}
                    </span>
                  </>
                )}
              </p>
            </div>
            <Button variant="ghost" size="sm" onClick={() => inputRef.current?.click()}>
              <ImageUp className="size-4" />
              {t("tools.utility.exif.replaceImage")}
            </Button>
            <Button variant="ghost" size="sm" onClick={reset}>
              <X className="size-4" />
              {t("tools.utility.exif.clearImage")}
            </Button>
          </div>
        </ToolCard>
      )}

      {file && (
        <>
          {/* Privacy summary */}
          {!parsing && tags && sensitiveHits.length > 0 && (
            <div className="bg-warning-soft flex flex-wrap items-center gap-3 rounded-lg px-4 py-3">
              <ShieldAlert className="text-warning size-4 shrink-0" />
              <div className="min-w-0 flex-1">
                <p className="text-fg text-sm font-medium">{t("tools.utility.exif.sensitiveTitle")}</p>
                <div className="mt-1 flex flex-wrap gap-1">
                  {sensitiveHits.map((h) => (
                    <Badge key={h} tone="warning">
                      {h}
                    </Badge>
                  ))}
                </div>
              </div>
              <Button size="sm" onClick={() => stripRef.current?.scrollIntoView({ behavior: "smooth", block: "center" })}>
                <Eraser className="size-4" />
                {t("tools.utility.exif.stripMetadata")}
              </Button>
            </div>
          )}
          {!parsing && tags && sensitiveHits.length === 0 && (
            <div className="bg-success-soft text-success-soft-fg flex items-center gap-2 rounded-lg px-4 py-2 text-sm">
              <ShieldCheck className="size-4 shrink-0" />
              {t("tools.utility.exif.noSensitive")}
            </div>
          )}

          <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
            {/* Left: grouped metadata */}
            <div className="space-y-4">
              {!parsing && !tags && (
                <ToolCard>
                  <div className="text-fg-muted flex items-start gap-2 text-sm">
                    <Info className="mt-0.5 size-4 shrink-0" />
                    <span>{t("tools.utility.exif.noMetadata")}</span>
                  </div>
                </ToolCard>
              )}
              {groups && (
                <>
                  <GroupCard icon={Camera} title={t("tools.utility.exif.cameraLens")} rows={groups.camera} />
                  <GroupCard icon={Aperture} title={t("tools.utility.exif.exposure")} rows={groups.exposure} />
                  <GroupCard icon={Calendar} title={t("tools.utility.exif.dates")} rows={groups.dates} />
                  {groups.gps.length > 0 && (
                    <ToolCard
                      title={
                        <span className="flex items-center gap-2">
                          <MapPin className="text-fg-subtle size-4" />
                          {t("tools.utility.exif.location")}
                          <Badge tone="warning">{t("tools.utility.exif.sensitive")}</Badge>
                        </span>
                      }
                    >
                      <div className="divide-edge divide-y">
                        {groups.gps.map((r) => (
                          <DetailRow key={r.label} label={r.label} value={r.value} sensitive={r.sensitive} />
                        ))}
                      </div>
                      {groups.lat != null && groups.lng != null && (
                        <a
                          href={`https://www.google.com/maps?q=${groups.lat},${groups.lng}`}
                          target="_blank"
                          rel="noreferrer"
                          className="border-edge bg-surface text-fg hover:bg-surface-hover mt-3 inline-flex h-7.5 items-center gap-1.5 rounded-md border px-2.5 text-sm font-medium"
                        >
                          <MapPin className="size-4" />
                          {t("tools.utility.exif.openMaps")}
                          <ExternalLink className="text-fg-subtle size-4" />
                        </a>
                      )}
                    </ToolCard>
                  )}
                </>
              )}
            </div>

            {/* Right: preview + stripper */}
            <div className="space-y-4">
              <ToolCard title={t("tools.utility.exif.preview")}>
                <div className="bg-bg-subtle border-edge flex items-center justify-center overflow-hidden rounded-lg border p-2">
                  {imgUrl && decodable !== false ? (
                    <img
                      src={imgUrl}
                      alt={file.name}
                      className="max-h-72 w-auto max-w-full rounded-md object-contain"
                    />
                  ) : (
                    <p className="text-fg-muted py-8 text-center text-sm">{t("tools.utility.exif.noPreview")}</p>
                  )}
                </div>
              </ToolCard>

              <div ref={stripRef}>
                <ToolCard
                  title={
                    <span className="flex items-center gap-2">
                      <Eraser className="text-fg-subtle size-4" />
                      {t("tools.utility.exif.stripMetadata")}
                    </span>
                  }
                >
                  <div className="space-y-3">
                    <p className="text-fg-subtle text-xs">{t("tools.utility.exif.stripHint")}</p>

                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <Field label={t("tools.utility.exif.outputFormat")}>
                        {(p) => (
                          <Select value={format} onValueChange={(v) => setFormat(v as Fmt)}>
                            <SelectTrigger {...p}>
                              <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                              {FORMATS.map((f) => (
                                <SelectItem key={f.id} value={f.id}>
                                  {f.lossy ? f.label : t("tools.utility.exif.lossless", { format: f.label })}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        )}
                      </Field>
                      {activeFmt.lossy && (
                        <div className="space-y-1">
                          <div className="flex items-baseline justify-between">
                            <label htmlFor="exif-quality" className="text-fg text-sm font-medium">
                              {t("tools.utility.exif.quality")}
                            </label>
                            <span className="text-fg-subtle font-mono text-xs">{Math.round(quality * 100)}%</span>
                          </div>
                          <input
                            id="exif-quality"
                            type="range"
                            min={0.4}
                            max={1}
                            step={0.01}
                            value={quality}
                            onChange={(e) => setQuality(Number(e.target.value))}
                            className="text-accent accent-current h-8 w-full cursor-pointer"
                          />
                        </div>
                      )}
                    </div>

                    {stripError ? (
                      <div className="bg-danger-soft text-danger-soft-fg rounded-lg px-3 py-2 text-sm">
                        {stripError === "encode" ? t("tools.utility.exif.errEncode") : t("tools.utility.exif.errTooLarge")}
                      </div>
                    ) : decodable === false ? (
                      <div className="bg-bg-subtle text-fg-muted rounded-lg px-3 py-2 text-sm">
                        {t("tools.utility.exif.needsCanvas")}
                      </div>
                    ) : (
                      <>
                        <div className="border-edge bg-bg-subtle grid grid-cols-3 gap-2 rounded-lg border p-3 text-center">
                          <div>
                            <p className="text-fg-muted text-xs">{t("tools.utility.exif.original")}</p>
                            <p className="text-fg mt-0.5 font-mono text-sm">
                              {file ? formatBytes(file.size) : "—"}
                            </p>
                          </div>
                          <div>
                            <p className="text-fg-muted text-xs">{t("tools.utility.exif.cleaned")}</p>
                            <p className="text-fg mt-0.5 font-mono text-sm">
                              {stripped ? formatBytes(stripped.size) : "…"}
                            </p>
                          </div>
                          <div>
                            <p className="text-fg-muted text-xs">{t("tools.utility.exif.change")}</p>
                            <p
                              className={cn(
                                "mt-0.5 font-mono text-sm",
                                delta < 0 ? "text-success" : delta > 0 ? "text-warning" : "text-fg",
                              )}
                            >
                              {stripped ? `${deltaPct > 0 ? "+" : ""}${deltaPct}%` : "…"}
                            </p>
                          </div>
                        </div>

                        <Button
                          variant="primary"
                          size="sm"
                          className="w-full"
                          disabled={!stripped}
                          onClick={download}
                        >
                          <Download className="size-4" />
                          {t("tools.utility.exif.downloadClean", { format: activeFmt.ext.toUpperCase() })}
                        </Button>
                      </>
                    )}
                  </div>
                </ToolCard>
              </div>
            </div>
          </div>

          {/* Raw tag table */}
          {tags && (
            <ToolCard
              title={
                <span className="flex items-center gap-2">
                  <Table2 className="text-fg-subtle size-4" />
                  {t("tools.utility.exif.allTags")}
                  <Badge tone="neutral">{Object.keys(tags).length}</Badge>
                </span>
              }
              right={<CopyIconButton value={rawJson} label={t("tools.utility.exif.copyTags")} />}
            >
              <div className="space-y-3">
                <div className="relative">
                  <Search className="text-fg-subtle pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2" />
                  <Input
                    value={filter}
                    onChange={(e) => setFilter(e.target.value)}
                    placeholder={t("tools.utility.exif.filterTags")}
                    className="pl-8"
                  />
                </div>
                <div className="border-edge max-h-96 overflow-auto rounded-lg border">
                  <Table className="table-fixed">
                    <THead>
                      <TR>
                        <TH className="w-1/3">{t("tools.utility.exif.tagColumn")}</TH>
                        <TH>{t("tools.utility.exif.valueColumn")}</TH>
                      </TR>
                    </THead>
                    <TBody>
                      {rawRows.map((r) => (
                        <TR key={r.label} className="group">
                          <TD className="text-fg-muted font-mono text-xs break-words">
                            <span className="flex items-center gap-1.5">
                              {r.sensitive && <ShieldAlert className="text-warning size-4 shrink-0" />}
                              <span className="min-w-0">{r.label}</span>
                            </span>
                          </TD>
                          <TD className="text-fg font-mono text-xs break-words">
                            <span className="flex items-center gap-1">
                              <span className="min-w-0 flex-1">{r.value}</span>
                              <span className="opacity-0 transition-opacity group-hover:opacity-100">
                                <CopyIconButton value={`${r.label}: ${r.value}`} />
                              </span>
                            </span>
                          </TD>
                        </TR>
                      ))}
                      {rawRows.length === 0 && (
                        <TR>
                          <TD colSpan={2} className="text-fg-muted py-4 text-center">
                            {t("tools.utility.exif.noTagMatch", { filter })}
                          </TD>
                        </TR>
                      )}
                    </TBody>
                  </Table>
                </div>
              </div>
            </ToolCard>
          )}
        </>
      )}
    </div>
  );
}
