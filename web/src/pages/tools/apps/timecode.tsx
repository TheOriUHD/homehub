import { useMemo, useState, type ReactNode } from "react";
import type { TFunction } from "i18next";
import { Calculator, Clock, Film, Hash, Info, Minus, Plus } from "lucide-react";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";
import { Badge } from "@/ui/badge";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { Switch } from "@/ui/switch";
import { CopyIconButton, ResultRow, SEGMENTS, ToolCard, segment } from "../kit";

/**
 * Timecode calculator — SMPTE HH:MM:SS:FF ⇆ frame counts at eight frame rates,
 * with correct 29.97 / 59.94 drop-frame handling. All maths is exact integer
 * arithmetic, no library.
 *
 * Timecode counts frames at an INTEGER timebase (the "nominal" rate: 24 for
 * 23.976, 30 for 29.97, 60 for 59.94). Drop-frame keeps that 30/60-per-second
 * label clock in step with the fractional real rate by renumbering — skipping
 * the first two (four at 59.94) frame LABELS at the top of every minute except
 * every tenth. No frames are lost; the forward/​reverse formulas here add those
 * skipped labels back so both directions round-trip. Verified by exhaustively
 * round-tripping every frame across two hours at both drop rates.
 */

// ── Frame-rate table ────────────────────────────────────────────────────────
type FpsId = "23.976" | "24" | "25" | "29.97" | "30" | "50" | "59.94" | "60";

interface FpsSpec {
  id: FpsId;
  label: string;
  /** Real frames per wall-clock second — drives duration. */
  actual: number;
  /** Integer timecode base — the count the FF field runs to. */
  nominal: number;
  /** Drop-frame is defined only for the 29.97 / 59.94 families. */
  dropCapable: boolean;
}

const FPS: Record<FpsId, FpsSpec> = {
  "23.976": { id: "23.976", label: "23.976", actual: 24000 / 1001, nominal: 24, dropCapable: false },
  "24": { id: "24", label: "24", actual: 24, nominal: 24, dropCapable: false },
  "25": { id: "25", label: "25", actual: 25, nominal: 25, dropCapable: false },
  "29.97": { id: "29.97", label: "29.97", actual: 30000 / 1001, nominal: 30, dropCapable: true },
  "30": { id: "30", label: "30", actual: 30, nominal: 30, dropCapable: false },
  "50": { id: "50", label: "50", actual: 50, nominal: 50, dropCapable: false },
  "59.94": { id: "59.94", label: "59.94", actual: 60000 / 1001, nominal: 60, dropCapable: true },
  "60": { id: "60", label: "60", actual: 60, nominal: 60, dropCapable: false },
};

const FPS_ORDER: FpsId[] = ["23.976", "24", "25", "29.97", "30", "50", "59.94", "60"];

/** Frames dropped per dropping-minute: 2 at 29.97, 4 at 59.94. */
const dropPerMinute = (nominal: number) => (nominal / 30) * 2;

// ── Core maths ──────────────────────────────────────────────────────────────
interface TC {
  hh: number;
  mm: number;
  ss: number;
  ff: number;
}

/** Timecode → non-negative frame index. `tc` must be non-negative. */
function tcToFrames(tc: TC, spec: FpsSpec, drop: boolean): number {
  const { nominal } = spec;
  const naive = nominal * (3600 * tc.hh + 60 * tc.mm + tc.ss) + tc.ff;
  if (!drop) return naive;
  const dc = dropPerMinute(nominal);
  const totalMinutes = 60 * tc.hh + tc.mm;
  return naive - dc * (totalMinutes - Math.floor(totalMinutes / 10));
}

/** Frame index → timecode. `n` must be non-negative (sign is the caller's job). */
function framesToTc(n: number, spec: FpsSpec, drop: boolean): TC {
  const { nominal } = spec;
  let label: number;
  if (!drop) {
    label = n;
  } else {
    const dc = dropPerMinute(nominal);
    const per10Min = nominal * 600 - 9 * dc; // real frames in a 10-minute block
    const perMin = nominal * 60 - dc; // real frames in a dropping minute
    const blocks = Math.floor(n / per10Min);
    const within = n - blocks * per10Min;
    // The first minute of each block is exempt (no drops); later minutes each
    // skip `dc` labels. Add every skipped label back to recover the label index.
    const dropped = within < nominal * 60 ? 0 : dc * (Math.floor((within - nominal * 60) / perMin) + 1);
    label = n + blocks * 9 * dc + dropped;
  }
  const ff = label % nominal;
  const totalSec = Math.floor(label / nominal);
  return { hh: Math.floor(totalSec / 3600), mm: Math.floor(totalSec / 60) % 60, ss: totalSec % 60, ff };
}

const pad2 = (n: number) => String(Math.abs(n)).padStart(2, "0");

/** Render a timecode with the right separator (`;` before FF for drop-frame). */
function fmtTc(tc: TC, drop: boolean, neg = false): string {
  return `${neg ? "-" : ""}${pad2(tc.hh)}:${pad2(tc.mm)}:${pad2(tc.ss)}${drop ? ";" : ":"}${pad2(tc.ff)}`;
}

interface ParseResult {
  ok: boolean;
  tc?: TC;
  neg?: boolean;
  /** Set when a drop-frame entry landed on a skipped label and was nudged up. */
  warn?: string;
  error?: string;
}

/**
 * Parse flexible timecode text. Accepts `:`, `;`, `.` or `,` separators and a
 * leading `-`. Shorter entries right-align to the frames field (film/NLE
 * convention), so "59:29" means 00:00:59:29. Ranges are validated and
 * impossible drop-frame labels are corrected to the next existing frame.
 */
function parseTc(raw: string, spec: FpsSpec, drop: boolean, t: TFunction): ParseResult {
  let body = raw.trim();
  if (!body) return { ok: false, error: t("tools.utility.timecode.errEmpty") };
  let neg = false;
  if (body.startsWith("-")) {
    neg = true;
    body = body.slice(1).trim();
  }
  const parts = body.split(/[:;.,\s]+/).filter(Boolean);
  if (parts.length === 0) return { ok: false, error: t("tools.utility.timecode.errFormat") };
  if (parts.length > 4) return { ok: false, error: t("tools.utility.timecode.errTooMany") };
  if (parts.some((p) => !/^\d+$/.test(p))) return { ok: false, error: t("tools.utility.timecode.errWhole") };

  const nums = parts.map((p) => parseInt(p, 10));
  while (nums.length < 4) nums.unshift(0); // right-align to frames
  const [hh, mm, ss, ff] = nums;

  if (ff >= spec.nominal)
    return { ok: false, error: t("tools.utility.timecode.errFrames", { max: spec.nominal - 1, fps: spec.label }) };
  if (ss > 59) return { ok: false, error: t("tools.utility.timecode.errSeconds") };
  if (mm > 59) return { ok: false, error: t("tools.utility.timecode.errMinutes") };
  if (!Number.isSafeInteger(spec.nominal * 3600 * hh)) return { ok: false, error: t("tools.utility.timecode.errTooLarge") };

  let tc: TC = { hh, mm, ss, ff };
  let warn: string | undefined;
  if (drop) {
    const dc = dropPerMinute(spec.nominal);
    if (ss === 0 && mm % 10 !== 0 && ff < dc) {
      // These labels are skipped in drop-frame — snap to the first real frame.
      tc = { hh, mm, ss, ff: dc };
      warn = t("tools.utility.timecode.warnSkipped", { last: pad2(dc - 1), tc: fmtTc(tc, true) });
    }
  }
  return { ok: true, tc, neg, warn };
}

/** Real-time duration as H:MM:SS.mmm, sign-aware and rounding-safe. */
function fmtDuration(seconds: number): string {
  const neg = seconds < 0;
  let ms = Math.round(Math.abs(seconds) * 1000);
  const h = Math.floor(ms / 3_600_000);
  ms -= h * 3_600_000;
  const m = Math.floor(ms / 60_000);
  ms -= m * 60_000;
  const s = Math.floor(ms / 1000);
  ms -= s * 1000;
  return `${neg ? "-" : ""}${pad2(h)}:${pad2(m)}:${pad2(s)}.${String(ms).padStart(3, "0")}`;
}

const fmtSeconds = (s: number) => `${s.toFixed(3)} s`;

// ── Small presentational helpers ────────────────────────────────────────────
function Headline({ label, value }: { label: string; value: string }) {
  const { t } = useTranslation();
  return (
    <div className="border-edge bg-bg-subtle rounded-lg border p-3">
      <div className="text-fg-muted mb-1 text-xs font-medium">{label}</div>
      <div className="flex items-center gap-2">
        <span className="text-fg min-w-0 flex-1 truncate font-mono text-xl font-semibold tabular-nums">{value}</span>
        <CopyIconButton value={value} label={t("tools.utility.timecode.copyLabel", { label })} />
      </div>
    </div>
  );
}

function ErrorNote({ children }: { children: ReactNode }) {
  return <p className="text-fg-muted mt-3 py-4 text-center text-sm">{children}</p>;
}

function TitleWith({ icon: Icon, children }: { icon: typeof Clock; children: ReactNode }) {
  return (
    <span className="flex items-center gap-1.5">
      <Icon className="text-fg-subtle size-4" />
      {children}
    </span>
  );
}

// ── Component ────────────────────────────────────────────────────────────────
export default function TimecodeTool() {
  const { t } = useTranslation();
  const [fpsId, setFpsId] = useState<FpsId>("29.97");
  const [dropWanted, setDropWanted] = useState(true);

  const [tcA, setTcA] = useState("01:00:00;00");
  const [framesB, setFramesB] = useState("1800");
  const [tcC1, setTcC1] = useState("00:10:00;00");
  const [tcC2, setTcC2] = useState("00:02:30;00");
  const [op, setOp] = useState<"+" | "-">("+");

  const spec = FPS[fpsId];
  const drop = spec.dropCapable && dropWanted;
  const sep = drop ? ";" : ":";
  const tcPlaceholder = `01:00:00${sep}00`;

  // How far the label clock drifts from real time when unaided (fractional,
  // non-drop rates only — integer rates and drop-frame stay in sync).
  const driftPerHour = useMemo(() => {
    if (drop || spec.actual === spec.nominal) return 0;
    return 3600 * (spec.nominal / spec.actual - 1); // seconds real time gains per TC hour
  }, [drop, spec]);

  // (a) timecode → frames
  const a = useMemo(() => {
    const r = parseTc(tcA, spec, drop, t);
    if (!r.ok || !r.tc) return { ok: false as const, error: r.error ?? t("tools.utility.timecode.errInvalid") };
    const n = (r.neg ? -1 : 1) * tcToFrames(r.tc, spec, drop);
    return {
      ok: true as const,
      frames: n,
      canon: fmtTc(r.tc, drop, r.neg),
      secs: n / spec.actual,
      warn: r.warn,
    };
  }, [tcA, spec, drop, t]);

  // (b) frames → timecode
  const b = useMemo(() => {
    const s = framesB.trim();
    if (!s) return { ok: false as const, error: t("tools.utility.timecode.errFrameCount") };
    if (!/^[+-]?\d+$/.test(s)) return { ok: false as const, error: t("tools.utility.timecode.errFrameWhole") };
    const n = parseInt(s, 10);
    if (!Number.isSafeInteger(n)) return { ok: false as const, error: t("tools.utility.timecode.errNumberLarge") };
    return { ok: true as const, tc: fmtTc(framesToTc(Math.abs(n), spec, drop), drop, n < 0), secs: n / spec.actual, frames: n };
  }, [framesB, spec, drop, t]);

  // (c) timecode ± timecode
  const c = useMemo(() => {
    const r1 = parseTc(tcC1, spec, drop, t);
    const r2 = parseTc(tcC2, spec, drop, t);
    if (!r1.ok || !r1.tc) return { ok: false as const, error: t("tools.utility.timecode.errFirst", { error: r1.error }) };
    if (!r2.ok || !r2.tc) return { ok: false as const, error: t("tools.utility.timecode.errSecond", { error: r2.error }) };
    const n1 = (r1.neg ? -1 : 1) * tcToFrames(r1.tc, spec, drop);
    const n2 = (r2.neg ? -1 : 1) * tcToFrames(r2.tc, spec, drop);
    const n = op === "+" ? n1 + n2 : n1 - n2;
    return {
      ok: true as const,
      frames: n,
      tc: fmtTc(framesToTc(Math.abs(n), spec, drop), drop, n < 0),
      secs: n / spec.actual,
      a: fmtTc(r1.tc, drop, r1.neg),
      b: fmtTc(r2.tc, drop, r2.neg),
      n1,
      n2,
      warn: r1.warn ?? r2.warn,
    };
  }, [tcC1, tcC2, op, spec, drop, t]);

  return (
    <div className="space-y-4">
      {/* ── Frame rate & format ─────────────────────────────────────────── */}
      <ToolCard
        title={<TitleWith icon={Film}>{t("tools.utility.timecode.rateTitle")}</TitleWith>}
        right={
          <Badge>
            {spec.label} fps · {drop ? t("tools.utility.timecode.badgeDrop") : t("tools.utility.timecode.badgeNonDrop")}
          </Badge>
        }
      >
        <div className="grid items-start grid-cols-1 gap-4 sm:grid-cols-2">
          <Field label={t("tools.utility.timecode.fps")} hint={t("tools.utility.timecode.fpsHint", { base: spec.nominal, last: pad2(spec.nominal - 1) })}>
            {(p) => (
              <Select value={fpsId} onValueChange={(v) => setFpsId(v as FpsId)}>
                <SelectTrigger id={p.id} aria-describedby={p["aria-describedby"]}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {FPS_ORDER.map((id) => (
                    <SelectItem key={id} value={id}>
                      {FPS[id].label} fps{FPS[id].dropCapable ? ` · ${t("tools.utility.timecode.dropCapable")}` : ""}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
          </Field>

          <div className="space-y-1">
            <span className="text-fg text-sm font-medium">{t("tools.utility.timecode.dropFrame")}</span>
            <div
              className={cn(
                "border-edge bg-surface flex h-8 items-center gap-3 rounded-md border px-2.5",
                !spec.dropCapable && "opacity-55",
              )}
            >
              <Switch
                checked={drop}
                disabled={!spec.dropCapable}
                onCheckedChange={setDropWanted}
                aria-label={t("tools.utility.timecode.dropFrameLabel")}
              />
              <span className="text-fg-muted min-w-0 flex-1 truncate text-xs">
                {spec.dropCapable
                  ? drop
                    ? t("tools.utility.timecode.dropOn", { n: dropPerMinute(spec.nominal) })
                    : t("tools.utility.timecode.dropOff")
                  : t("tools.utility.timecode.dropUnavailable")}
              </span>
            </div>
          </div>
        </div>

        <div className="text-fg-muted mt-3 flex gap-2 text-xs">
          <Info className="text-fg-subtle size-4 shrink-0" />
          <p>
            {t("tools.utility.timecode.dropInfo")}{" "}
            {t("tools.utility.timecode.dropNotation")} <span className="text-fg font-mono">00:01:00;02</span>
            {driftPerHour > 0 && <> {t("tools.utility.timecode.drift", { fps: spec.label, seconds: driftPerHour.toFixed(1) })}</>}
          </p>
        </div>
      </ToolCard>

      <div className="grid items-start grid-cols-1 gap-4 lg:grid-cols-2">
        {/* ── (a) timecode → frames ─────────────────────────────────────── */}
        <ToolCard title={<TitleWith icon={Clock}>{t("tools.utility.timecode.tcToFrames")}</TitleWith>}>
          <Field
            label={t("tools.utility.timecode.timecode")}
            error={a.ok ? undefined : a.error}
            hint={a.ok ? t("tools.utility.timecode.tcHint") : undefined}
          >
            {(p) => (
              <Input
                {...p}
                value={tcA}
                onChange={(e) => setTcA(e.target.value)}
                placeholder={tcPlaceholder}
                spellCheck={false}
                autoComplete="off"
                className="font-mono tabular-nums"
              />
            )}
          </Field>

          {a.ok ? (
            <div className="mt-3 space-y-3">
              <Headline label={t("tools.utility.timecode.totalFrames")} value={String(a.frames)} />
              {a.warn && <p className="text-warning text-xs">{a.warn}</p>}
              <div className="border-edge bg-bg-subtle/40 rounded-lg border px-3 py-1.5">
                <ResultRow label={t("tools.utility.timecode.normalized")} value={a.canon} />
                <ResultRow label={t("tools.utility.timecode.durationReal")} value={fmtDuration(a.secs)} />
                <ResultRow label={t("tools.utility.timecode.secondsReal")} value={fmtSeconds(a.secs)} />
              </div>
            </div>
          ) : (
            <ErrorNote>{t("tools.utility.timecode.noteTc")}</ErrorNote>
          )}
        </ToolCard>

        {/* ── (b) frames → timecode ─────────────────────────────────────── */}
        <ToolCard title={<TitleWith icon={Hash}>{t("tools.utility.timecode.framesToTc")}</TitleWith>}>
          <Field
            label={t("tools.utility.timecode.frameCount")}
            error={b.ok ? undefined : b.error}
            hint={b.ok ? t("tools.utility.timecode.frameCountHint") : undefined}
          >
            {(p) => (
              <Input
                {...p}
                value={framesB}
                onChange={(e) => setFramesB(e.target.value)}
                inputMode="numeric"
                placeholder="1800"
                spellCheck={false}
                autoComplete="off"
                className="font-mono tabular-nums"
              />
            )}
          </Field>

          {b.ok ? (
            <div className="mt-3 space-y-3">
              <Headline label={t("tools.utility.timecode.timecode")} value={b.tc} />
              <div className="border-edge bg-bg-subtle/40 rounded-lg border px-3 py-1.5">
                <ResultRow label={t("tools.utility.timecode.durationReal")} value={fmtDuration(b.secs)} />
                <ResultRow label={t("tools.utility.timecode.secondsReal")} value={fmtSeconds(b.secs)} />
                <ResultRow label={t("tools.utility.timecode.frames")} value={String(b.frames)} />
              </div>
            </div>
          ) : (
            <ErrorNote>{t("tools.utility.timecode.noteFrames")}</ErrorNote>
          )}
        </ToolCard>
      </div>

      {/* ── (c) add / subtract ──────────────────────────────────────────── */}
      <ToolCard title={<TitleWith icon={Calculator}>{t("tools.utility.timecode.calcTitle")}</TitleWith>}>
        <div className="grid items-end gap-3 sm:grid-cols-[1fr_auto_1fr]">
          <Field label={t("tools.utility.timecode.timecodeA")}>
            {(p) => (
              <Input
                {...p}
                value={tcC1}
                onChange={(e) => setTcC1(e.target.value)}
                placeholder={tcPlaceholder}
                spellCheck={false}
                autoComplete="off"
                className="font-mono tabular-nums"
              />
            )}
          </Field>

          <div className={`${SEGMENTS} self-end`}>
            {(["+", "-"] as const).map((o) => (
              <button
                key={o}
                type="button"
                onClick={() => setOp(o)}
                aria-pressed={op === o}
                aria-label={o === "+" ? t("tools.utility.timecode.add") : t("tools.utility.timecode.subtract")}
                className={segment(op === o)}
              >
                {o === "+" ? <Plus className="size-4" /> : <Minus className="size-4" />}
              </button>
            ))}
          </div>

          <Field label={t("tools.utility.timecode.timecodeB")}>
            {(p) => (
              <Input
                {...p}
                value={tcC2}
                onChange={(e) => setTcC2(e.target.value)}
                placeholder={tcPlaceholder}
                spellCheck={false}
                autoComplete="off"
                className="font-mono tabular-nums"
              />
            )}
          </Field>
        </div>

        {c.ok ? (
          <div className="mt-3 space-y-3">
            {c.warn && <p className="text-warning text-xs">{c.warn}</p>}
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <Headline label={t("tools.utility.timecode.result", { a: c.a, op, b: c.b })} value={c.tc} />
              <Headline label={t("tools.utility.timecode.resultFrames")} value={String(c.frames)} />
            </div>
            <div className="border-edge bg-bg-subtle/40 rounded-lg border px-3 py-1.5">
              <ResultRow label={t("tools.utility.timecode.durationReal")} value={fmtDuration(c.secs)} />
              <ResultRow label={t("tools.utility.timecode.secondsReal")} value={fmtSeconds(c.secs)} />
              <ResultRow label={`A · ${c.a}`} value={t("tools.utility.timecode.nFrames", { n: c.n1 })} />
              <ResultRow label={`B · ${c.b}`} value={t("tools.utility.timecode.nFrames", { n: c.n2 })} />
            </div>
            {c.frames < 0 && (
              <p className="text-fg-subtle text-xs">{t("tools.utility.timecode.negative")}</p>
            )}
          </div>
        ) : (
          <ErrorNote>{c.error}</ErrorNote>
        )}
      </ToolCard>
    </div>
  );
}
