// Small pieces the console-level pages (Settings, Logs, Alarm Manager,
// Integrations, Admins) share, measured off the owner's UniFi screenshots.
// Candidates for ../ui.tsx once a second area needs them.
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Info, type LucideIcon } from "lucide-react";
import { cn } from "@/lib/utils";
import { Tooltip } from "@/ui/tooltip";

/** UniFi writes a missing value as a plain hyphen. */
export const DASH = "-";

// ---- severity -----------------------------------------------------------------

export type Level = 1 | 2 | 3 | 4;

// Sampled from screenshot 45: green, yellow, orange, red; the idle bar #3b3f42.
const LEVEL_COLOR: Record<Level, string> = {
  1: "#4ba46a",
  2: "#dbc534",
  3: "#d89829",
  4: "#d36f71",
};

/**
 * The four-bar severity meter of UniFi's logs: 9px bars, 2px apart, 3px tall.
 * (The shared SeverityBars draws levels 2 and 3 in one amber; UniFi tells
 * them apart, yellow and orange.)
 */
export function SevMeter({ level, className }: { level: Level; className?: string }) {
  return (
    <span className={cn("inline-flex items-center gap-[2px]", className)} aria-label={`${level}/4`}>
      {[1, 2, 3, 4].map((i) => (
        <span
          key={i}
          className="h-[3px] w-[9px] rounded-full"
          style={{ background: i <= level ? LEVEL_COLOR[level] : "#3b3f42" }}
        />
      ))}
    </span>
  );
}

/** The four outlined severity boxes under the range control (66x26, 4px apart). */
export function SevFilter({ value, onChange, counts }: { value: Set<Level>; onChange: (v: Set<Level>) => void; counts?: Record<Level, number> }) {
  const { t } = useTranslation();
  const levels: Level[] = [1, 2, 3, 4];
  return (
    <div className="grid grid-cols-4 gap-1">
      {levels.map((l) => {
        const on = value.has(l);
        return (
          <button
            key={l}
            type="button"
            aria-pressed={on}
            title={t(`console.admin.logs.level${l}`) + (counts ? ` (${counts[l]})` : "")}
            onClick={() => {
              const next = new Set(value);
              if (on) next.delete(l);
              else next.add(l);
              onChange(next);
            }}
            className={cn(
              "grid h-[26px] cursor-pointer place-items-center rounded-md border transition-colors",
              on ? "border-brand bg-brand/10" : "border-line-strong hover:border-[#3a3e43]",
            )}
          >
            <SevMeter level={l} />
          </button>
        );
      })}
    </div>
  );
}

// ---- time -------------------------------------------------------------------

/** "Today at 20:01:17", "Nov 13, 19:37:23": UniFi's Date / Time column. */
export function useStamp() {
  const { t, i18n } = useTranslation();
  return (iso: string | null | undefined): string => {
    if (!iso) return DASH;
    const d = new Date(iso);
    const now = new Date();
    const time = d.toLocaleTimeString(i18n.language, { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
    if (d.toDateString() === now.toDateString()) return t("console.admin.todayAt", { time });
    const sameYear = d.getFullYear() === now.getFullYear();
    const date = d.toLocaleDateString(i18n.language, { month: "short", day: "numeric", ...(sameYear ? {} : { year: "numeric" }) });
    return `${date}, ${time}`;
  };
}

/** "Nov 7, 5:38 PM": the shorter stamp of the alarm and integration tables. */
export function useShortStamp() {
  const { i18n } = useTranslation();
  return (iso: string | null | undefined): string => {
    if (!iso) return DASH;
    const d = new Date(iso);
    const sameYear = d.getFullYear() === new Date().getFullYear();
    return d.toLocaleString(i18n.language, {
      month: "short",
      day: "numeric",
      ...(sameYear ? {} : { year: "numeric" }),
      hour: "numeric",
      minute: "2-digit",
    });
  };
}

/** "Nov 11": a day without the time. */
export function useDay() {
  const { i18n } = useTranslation();
  return (iso: string | null | undefined): string => {
    if (!iso) return DASH;
    const d = new Date(iso);
    const sameYear = d.getFullYear() === new Date().getFullYear();
    return d.toLocaleDateString(i18n.language, { month: "short", day: "numeric", ...(sameYear ? {} : { year: "numeric" }) });
  };
}

/** "1 hour ago", "3 minutes ago"; a hyphen when never. */
export function useAgo() {
  const { i18n } = useTranslation();
  return (iso: string | null | undefined): string => {
    if (!iso) return DASH;
    const delta = (Date.now() - new Date(iso).getTime()) / 1000;
    const rtf = new Intl.RelativeTimeFormat(i18n.language, { numeric: "auto" });
    if (delta < 60) return rtf.format(0, "minute");
    if (delta < 3600) return rtf.format(-Math.round(delta / 60), "minute");
    if (delta < 86_400) return rtf.format(-Math.round(delta / 3600), "hour");
    if (delta < 30 * 86_400) return rtf.format(-Math.round(delta / 86_400), "day");
    return new Date(iso).toLocaleDateString(i18n.language, { month: "short", day: "numeric", year: "numeric" });
  };
}

// ---- sidebar pieces ---------------------------------------------------------

/**
 * The stepped slider of the Admins sidebar ("Last Activity": 1H 1D 3D 7D 30D
 * Any): a 2px blue track with stop dots and a white knob, labels below.
 */
export function StopSlider<T extends string>({
  value,
  onChange,
  stops,
  caption,
}: {
  value: T;
  onChange: (v: T) => void;
  stops: { value: T; label: string }[];
  caption?: ReactNode;
}) {
  const idx = Math.max(0, stops.findIndex((s) => s.value === value));
  const pct = (i: number) => (i / (stops.length - 1)) * 100;
  return (
    <div>
      {caption && <p className="text-fg-muted mb-2 text-right text-[13px]">{caption}</p>}
      <div className="relative mx-[7px] h-4">
        <div className="bg-ink-600 absolute top-1/2 right-0 left-0 h-[2px] -translate-y-1/2 rounded-full" />
        <div className="bg-brand absolute top-1/2 left-0 h-[2px] -translate-y-1/2 rounded-full" style={{ width: `${pct(idx)}%` }} />
        {stops.map((s, i) => (
          <span
            key={s.value}
            className={cn("absolute top-1/2 size-[5px] -translate-x-1/2 -translate-y-1/2 rounded-full", i <= idx ? "bg-brand" : "bg-ink-600")}
            style={{ left: `${pct(i)}%` }}
          />
        ))}
        <span
          className="pointer-events-none absolute top-1/2 size-3.5 -translate-x-1/2 -translate-y-1/2 rounded-full bg-white shadow-[0_1px_2px_rgba(0,0,0,0.4)]"
          style={{ left: `${pct(idx)}%` }}
        />
        <input
          type="range"
          min={0}
          max={stops.length - 1}
          step={1}
          value={idx}
          aria-valuetext={stops[idx]?.label}
          onChange={(e) => onChange(stops[Number(e.target.value)].value)}
          className="absolute inset-0 h-full w-full cursor-pointer opacity-0"
        />
      </div>
      <div className="text-fg-muted mt-1.5 flex justify-between text-xs">
        {stops.map((s) => (
          <span key={s.value} className="w-7 text-center first:text-left last:text-right">
            {s.label}
          </span>
        ))}
      </div>
    </div>
  );
}

/** The sidebar row of outline buttons: "Add Person | Add Role", "Create Alarm". */
export function SidebarButtons({ children }: { children: ReactNode }) {
  return <div className="flex gap-2 pb-3 [&>*]:h-[34px] [&>*]:min-w-0 [&>*]:flex-1">{children}</div>;
}

/** A toggle row inside a sidebar: "Bulk Management", "Similarity Grouping". */
export function SidebarToggleRow({ label, children }: { label: ReactNode; children: ReactNode }) {
  return (
    <div className="flex h-8 items-center justify-between gap-3">
      <span className="text-fg text-[13px] font-semibold">{label}</span>
      {children}
    </div>
  );
}

/**
 * The round icon toggles of UniFi's notification tables (bell, envelope): a
 * 28px ring in the control-border grey, the icon blue when on, light grey when off.
 */
export function IconToggle({
  icon: Icon,
  on,
  onChange,
  label,
  disabled,
}: {
  icon: LucideIcon;
  on: boolean;
  onChange: (v: boolean) => void;
  label: string;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      aria-pressed={on}
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={() => onChange(!on)}
      className={cn(
        "border-line-strong grid size-7 shrink-0 cursor-pointer place-items-center rounded-full border transition-colors disabled:cursor-not-allowed disabled:opacity-40",
        on ? "text-brand hover:bg-brand/10" : "text-fg/75 hover:text-fg hover:bg-white/[0.04]",
      )}
    >
      <Icon className="size-4" strokeWidth={1.7} />
    </button>
  );
}

/** A count in UniFi's filter style: "General (3.06K)". */
export function withCount(label: ReactNode, count: number | string): ReactNode {
  return (
    <>
      {label} <span className="tabular-nums">({count})</span>
    </>
  );
}

/** The bar that appears at the foot of a settings page once something changed. */
export function ApplyBar({
  dirty,
  saving,
  onApply,
  onReset,
  error,
}: {
  dirty: boolean;
  saving?: boolean;
  onApply: () => void;
  onReset: () => void;
  error?: string | null;
}) {
  const { t } = useTranslation();
  if (!dirty && !error) return null;
  return (
    <div className="border-line bg-ink-950 sticky bottom-0 z-10 mt-4 flex items-center gap-3 border-t py-3">
      {error && <p className="text-danger min-w-0 flex-1 truncate text-sm">{error}</p>}
      <span className={cn(!error && "flex-1")} />
      <button type="button" className="u-btn-ghost" onClick={onReset} disabled={saving}>
        {t("console.admin.reset")}
      </button>
      <button type="button" className="u-btn-primary" onClick={onApply} disabled={!dirty || saving}>
        {saving ? t("common.saving") : t("console.admin.applyChanges")}
      </button>
    </div>
  );
}

/** A labelled, small input group inside a settings row ("Frequency", "Time"). */
export function MiniField({ label, children, className }: { label: ReactNode; children: ReactNode; className?: string }) {
  return (
    <div className={className}>
      <p className="text-fg-muted mb-1 text-[13px]">{label}</p>
      {children}
    </div>
  );
}

// ---- settings rows ----------------------------------------------------------

/**
 * One settings line as UniFi draws it (screenshots 25, 27, 40): label at 17px
 * from the content edge, control at 284px after it, 44px pitch, 36px inputs.
 * (The shared SettingsRow puts the control 8px further right and uses 32px
 * inputs; this one follows the screenshots.)
 */
export function Row({
  label,
  hint,
  children,
  align = "center",
}: {
  label: ReactNode;
  hint?: ReactNode;
  children: ReactNode;
  align?: "center" | "start";
}) {
  return (
    <div
      className={cn(
        "grid min-h-[44px] gap-x-8 gap-y-1.5 py-1 md:grid-cols-[252px_minmax(0,1fr)] [&_.u-input]:h-9",
        align === "center" ? "md:items-center" : "md:items-start",
      )}
    >
      <div className={cn("text-fg/85 flex items-center gap-1.5 text-sm", align === "start" && "md:pt-2")}>
        <span>{label}</span>
        {hint && <Hint>{hint}</Hint>}
      </div>
      <div className="min-w-0">{children}</div>
    </div>
  );
}

/** The blue (i) after a label; its text shows on hover. */
export function Hint({ children }: { children: ReactNode }) {
  return (
    <Tooltip label={<span className="block max-w-72">{children}</span>}>
      <button type="button" className="text-brand grid size-4 shrink-0 cursor-help place-items-center" aria-label={typeof children === "string" ? children : undefined}>
        <Info className="size-4" strokeWidth={1.6} />
      </button>
    </Tooltip>
  );
}

/** "Advanced": a bold heading between groups of settings rows. */
export function RowHeading({ children }: { children: ReactNode }) {
  return <h3 className="text-fg pt-5 pb-1 text-sm font-semibold first:pt-0">{children}</h3>;
}

/** A native checkbox with its label, as in "[x] Auto". */
export function Check({
  checked,
  onChange,
  label,
  disabled,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label?: ReactNode;
  disabled?: boolean;
}) {
  return (
    <label className={cn("text-fg/90 inline-flex cursor-pointer items-center gap-2 text-sm", disabled && "cursor-not-allowed opacity-50")}>
      <input type="checkbox" className="size-4" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  );
}

/** A row of radio choices: "( ) 12 hours (o) 24 hours". */
export function Radios<T extends string>({
  name,
  value,
  onChange,
  options,
  disabled,
}: {
  name: string;
  value: T;
  onChange: (v: T) => void;
  options: { value: T; label: ReactNode; hint?: ReactNode }[];
  disabled?: boolean;
}) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2" role="radiogroup">
      {options.map((o) => (
        <label key={o.value} className={cn("text-fg/90 inline-flex cursor-pointer items-center gap-2 text-sm", disabled && "cursor-not-allowed opacity-50")}>
          <input type="radio" className="size-4" name={name} checked={value === o.value} disabled={disabled} onChange={() => onChange(o.value)} />
          {o.label}
          {o.hint && <Hint>{o.hint}</Hint>}
        </label>
      ))}
    </div>
  );
}
