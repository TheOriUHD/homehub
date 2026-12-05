// The console's layout primitives, ported from Aperture's Layout.tsx (which
// measured them off UniFi Protect) and checked against the owner's UniFi
// Network screenshots. They encode one layout: a collapsible filter sidebar on
// the left, a full-width table, a side panel from the right, collapsible
// outlined sections, and two-column label/control rows in settings.
//
// Every page in the console builds from these; a page that needs something
// not here adds it here, so the next page gets it too.
import {
  useEffect,
  useState,
  useSyncExternalStore,
  type ReactNode,
} from "react";
import { useTranslation } from "react-i18next";
import {
  ChevronDown,
  ChevronUp,
  PanelLeftClose,
  PanelLeftOpen,
  Search,
  SlidersHorizontal,
  X,
  type LucideIcon,
} from "lucide-react";
import { cn } from "@/lib/utils";

// ---- media ------------------------------------------------------------------

export function useMediaQuery(query: string): boolean {
  return useSyncExternalStore(
    (cb) => {
      const m = window.matchMedia(query);
      m.addEventListener("change", cb);
      return () => m.removeEventListener("change", cb);
    },
    () => window.matchMedia(query).matches,
  );
}

export const useDesktop = () => useMediaQuery("(min-width: 1024px)");

function useEscape(active: boolean, onEscape: () => void) {
  useEffect(() => {
    if (!active) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") onEscape();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [active, onEscape]);
}

// ---- page with a filter sidebar ---------------------------------------------

/**
 * SidebarPage lays out a left filter sidebar beside the page. On desktop the
 * sidebar collapses to nothing (its toggle stays on the edge); on a phone it
 * opens as a full-screen sheet from a "Filters" button. The page owns its
 * scrolling: children should be a column that scrolls itself (see PageBody).
 */
export function SidebarPage({
  sidebar,
  children,
  storageKey,
  width = 306,
}: {
  sidebar: ReactNode;
  children: ReactNode;
  storageKey?: string;
  width?: number;
}) {
  const { t } = useTranslation();
  const desktop = useDesktop();
  const [open, setOpen] = useState(() => {
    if (!storageKey) return true;
    try {
      return localStorage.getItem(`hh.sidebar.${storageKey}`) !== "closed";
    } catch {
      return true;
    }
  });
  const toggle = () =>
    setOpen((o) => {
      try {
        if (storageKey)
          localStorage.setItem(
            `hh.sidebar.${storageKey}`,
            o ? "closed" : "open",
          );
      } catch {
        /* private mode */
      }
      return !o;
    });

  if (!desktop)
    return <MobileSidebarPage sidebar={sidebar}>{children}</MobileSidebarPage>;
  return (
    <div className="flex h-full min-h-0">
      <aside
        className={cn(
          "border-line relative shrink-0 border-r transition-[width] duration-200",
          !open && "w-0 border-r-0",
        )}
        style={open ? { width } : undefined}
      >
        <div
          className={cn(
            "flex h-full flex-col overflow-x-hidden overflow-y-auto px-3.5 py-3",
            !open && "hidden",
          )}
        >
          {sidebar}
        </div>
        <button
          type="button"
          onClick={toggle}
          aria-label={
            open ? t("console.ui.hideFilters") : t("console.ui.showFilters")
          }
          className="border-line bg-ink-900 text-fg-faint hover:text-fg absolute top-3 -right-3 z-20 grid h-7 w-6 cursor-pointer place-items-center rounded-md border"
        >
          {open ? (
            <PanelLeftClose className="size-3.5" />
          ) : (
            <PanelLeftOpen className="size-3.5" />
          )}
        </button>
      </aside>
      <div className="relative flex min-w-0 flex-1 flex-col overflow-hidden">
        {children}
      </div>
    </div>
  );
}

function MobileSidebarPage({
  sidebar,
  children,
}: {
  sidebar: ReactNode;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const [sheet, setSheet] = useState(false);
  useEscape(sheet, () => setSheet(false));
  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="border-line flex shrink-0 items-center gap-2 border-b px-4 py-2">
        <button
          type="button"
          className="u-btn-ghost"
          onClick={() => setSheet(true)}
        >
          <SlidersHorizontal className="size-4" />
          {t("console.ui.filters")}
        </button>
      </div>
      <div className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        {children}
      </div>
      {sheet && (
        <div className="bg-ink-900 fixed inset-0 z-50 flex flex-col">
          <div className="border-line flex h-12 shrink-0 items-center justify-between border-b px-4">
            <span className="text-fg text-sm font-semibold">
              {t("console.ui.filters")}
            </span>
            <button
              type="button"
              className="u-link text-sm font-medium"
              onClick={() => setSheet(false)}
            >
              {t("console.ui.done")}
            </button>
          </div>
          <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
            {sidebar}
          </div>
        </div>
      )}
    </div>
  );
}

/** The scrolling content column beside a filter sidebar. */
export function PageBody({
  children,
  className,
}: {
  children: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "min-h-0 flex-1 overflow-auto px-4 pb-6 lg:px-5",
        className,
      )}
    >
      {children}
    </div>
  );
}

/** A search field: the one at the top of a filter sidebar, or anywhere. */
export function SearchField({
  value,
  onChange,
  placeholder,
  className,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder?: string;
  className?: string;
}) {
  const { t } = useTranslation();
  const label = placeholder ?? t("common.search");
  return (
    <div className={cn("relative", className)}>
      <Search className="text-fg-faint pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2" />
      <input
        className="u-input pl-9"
        value={value}
        placeholder={label}
        aria-label={label}
        onChange={(e) => onChange(e.target.value)}
      />
      {value && (
        <button
          type="button"
          onClick={() => onChange("")}
          className="text-fg-faint hover:text-fg absolute top-1/2 right-2 grid size-5 -translate-y-1/2 cursor-pointer place-items-center rounded"
          aria-label={t("console.ui.clearSearch")}
        >
          <X className="size-3.5" />
        </button>
      )}
    </div>
  );
}

/** A collapsible group of filters with a bold title (13px, semibold). */
export function SidebarSection({
  title,
  children,
  defaultOpen = true,
  action,
}: {
  title: ReactNode;
  children: ReactNode;
  defaultOpen?: boolean;
  action?: ReactNode;
}) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <section className="border-line border-b py-3 last:border-b-0">
      <div className="flex items-center gap-2">
        <button
          type="button"
          onClick={() => setOpen((o) => !o)}
          className="text-fg flex flex-1 cursor-pointer items-center justify-between text-left text-[13px] font-semibold"
        >
          {title}
          {open ? (
            <ChevronUp className="text-fg-faint size-4" />
          ) : (
            <ChevronDown className="text-fg-faint size-4" />
          )}
        </button>
        {action}
      </div>
      {open && <div className="mt-2.5">{children}</div>}
    </section>
  );
}

/** A plain block in the sidebar, no title, with the same rule under it. */
export function SidebarBlock({
  children,
  className,
}: {
  children: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "border-line border-b py-3 first:pt-0 last:border-b-0",
        className,
      )}
    >
      {children}
    </div>
  );
}

/** The links at the foot of a filter sidebar: "Clear Filters", "Customize Columns". */
export function SidebarLinks({ children }: { children: ReactNode }) {
  return (
    <div className="mt-auto flex flex-col items-start gap-2 pt-4 text-sm">
      {children}
    </div>
  );
}

/** One checkbox filter: label, optional icon and count (UniFi writes "Online (69)"). */
export function CheckRow({
  checked,
  onChange,
  label,
  count,
  icon: Icon,
  disabled,
  countStyle = "paren",
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  label: ReactNode;
  count?: number;
  icon?: LucideIcon;
  disabled?: boolean;
  /** "paren": "Online (69)" after the label, as Network does; "end": right-aligned. */
  countStyle?: "paren" | "end";
}) {
  return (
    <label
      className={cn(
        "text-fg/90 flex h-8 cursor-pointer items-center gap-2.5 rounded-md px-1 text-sm hover:bg-white/[0.03]",
        (disabled || count === 0) && "opacity-40",
        disabled && "pointer-events-none",
      )}
    >
      <input
        type="checkbox"
        className="size-4"
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
        disabled={disabled}
      />
      {Icon && <Icon className="text-fg-muted size-4 shrink-0" />}
      <span className="min-w-0 flex-1 truncate">
        {label}
        {count !== undefined && countStyle === "paren" && (
          <span className="tabular-nums"> ({count})</span>
        )}
      </span>
      {count !== undefined && countStyle === "end" && (
        <span className="text-fg-faint text-xs tabular-nums">({count})</span>
      )}
    </label>
  );
}

/** One radio choice in a sidebar ("General (3.06K)" / "Audit (457)"). */
export function RadioRow({
  checked,
  onChange,
  label,
  name,
}: {
  checked: boolean;
  onChange: () => void;
  label: ReactNode;
  name: string;
}) {
  return (
    <label className="text-fg/90 flex h-8 cursor-pointer items-center gap-2.5 rounded-md px-1 text-sm">
      <input
        type="radio"
        name={name}
        className="size-4"
        checked={checked}
        onChange={onChange}
      />
      <span className="min-w-0 flex-1 truncate">{label}</span>
    </label>
  );
}

// ---- segmented controls -----------------------------------------------------

export type SegOption<T extends string> = {
  value: T;
  label: ReactNode;
  title?: string;
  disabled?: boolean;
};

/** Outlined segmented control: All | Active | Closed, 1h | 1D | 1W | 1M. */
export function Segmented<T extends string>({
  value,
  onChange,
  options,
  className,
  full,
}: {
  value: T;
  onChange: (v: T) => void;
  options: SegOption<T>[];
  className?: string;
  full?: boolean;
}) {
  return (
    <div
      className={cn("u-seg", full && "flex w-full", className)}
      role="tablist"
    >
      {options.map((o) => (
        <button
          type="button"
          key={o.value}
          role="tab"
          aria-selected={value === o.value}
          title={o.title}
          disabled={o.disabled}
          onClick={() => onChange(o.value)}
          className={cn(
            "u-seg-item",
            o.disabled && "cursor-not-allowed opacity-40",
          )}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

/** Filled tab bar at the head of a sidebar or page: "Main | SFP", "General | Storage". */
export function TabBar<T extends string>({
  value,
  onChange,
  options,
  className,
}: {
  value: T;
  onChange: (v: T) => void;
  options: SegOption<T>[];
  className?: string;
}) {
  return (
    <div className={cn("u-tabs", className)} role="tablist">
      {options.map((o) => (
        <button
          type="button"
          key={o.value}
          role="tab"
          aria-selected={value === o.value}
          title={o.title}
          disabled={o.disabled}
          onClick={() => onChange(o.value)}
          className="u-seg-item"
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

export type Range = "1h" | "1d" | "1w" | "1m";
export const RANGE_MS: Record<Range, number> = {
  "1h": 3_600_000,
  "1d": 86_400_000,
  "1w": 7 * 86_400_000,
  "1m": 30 * 86_400_000,
};

/** The time-range control UniFi puts in sidebars: 1h | 1D | 1W | 1M. */
export function RangeSeg({
  value,
  onChange,
  ranges = ["1h", "1d", "1w", "1m"],
  full = true,
}: {
  value: Range;
  onChange: (v: Range) => void;
  ranges?: Range[];
  full?: boolean;
}) {
  const label: Record<Range, string> = {
    "1h": "1h",
    "1d": "1D",
    "1w": "1W",
    "1m": "1M",
  };
  return (
    <Segmented
      full={full}
      value={value}
      onChange={onChange}
      options={ranges.map((r) => ({ value: r, label: label[r] }))}
    />
  );
}

// ---- tables -----------------------------------------------------------------

/**
 * The console's table: 36px headers, 37px rows, hairlines, sticky header.
 * Pass rows as plain <tr>/<td>; add className "u-num" to numeric cells.
 */
export function Table({
  head,
  children,
  hover = true,
  minWidth,
  className,
}: {
  head: ReactNode;
  children: ReactNode;
  hover?: boolean;
  minWidth?: number;
  className?: string;
}) {
  return (
    <div className="u-tbl-scroll">
      <table
        className={cn("u-tbl", hover && "u-tbl-hover", className)}
        style={minWidth ? { minWidth } : undefined}
      >
        <thead>
          <tr>{head}</tr>
        </thead>
        <tbody>{children}</tbody>
      </table>
    </div>
  );
}

/** A table row that says there is nothing to show, spanning every column. */
export function EmptyRow({
  colSpan,
  title,
  children,
}: {
  colSpan: number;
  title: ReactNode;
  children?: ReactNode;
}) {
  return (
    <tr className="hover:bg-transparent">
      <td colSpan={colSpan} className="u-wrap border-b-0 py-8 pl-3">
        <p className="text-fg text-sm font-semibold">{title}</p>
        {children && <p className="text-fg/90 mt-1 text-sm">{children}</p>}
      </td>
    </tr>
  );
}

// ---- side panel -------------------------------------------------------------

export interface PanelTab {
  id: string;
  icon: LucideIcon;
  label: string;
}

/** Slides over the right edge of the page: name, icon tabs, filled sections. */
export function SidePanel({
  open,
  onClose,
  title,
  subtitle,
  tabs,
  tab,
  onTab,
  children,
  footer,
  wide,
}: {
  open: boolean;
  onClose: () => void;
  title: ReactNode;
  subtitle?: ReactNode;
  tabs?: PanelTab[];
  tab?: string;
  onTab?: (id: string) => void;
  children: ReactNode;
  footer?: ReactNode;
  wide?: boolean;
}) {
  const { t } = useTranslation();
  useEscape(open, onClose);
  if (!open) return null;
  return (
    <aside
      className={cn(
        "bg-ink-900 fixed inset-0 z-40 flex flex-col",
        "lg:border-line lg:shadow-drawer lg:absolute lg:inset-y-0 lg:right-0 lg:left-auto lg:z-20 lg:max-w-full lg:border-l",
        wide ? "lg:w-[560px]" : "lg:w-[440px]",
      )}
    >
      <div className="flex h-14 shrink-0 items-center gap-2 px-4">
        <div className="min-w-0 flex-1 text-center">
          <span className="text-fg truncate text-sm font-semibold">
            {title}
          </span>
          {subtitle && (
            <span className="text-fg-muted ml-2 truncate text-sm">
              {subtitle}
            </span>
          )}
        </div>
        <button
          type="button"
          className="u-btn-icon -mr-1.5"
          onClick={onClose}
          aria-label={t("common.close")}
        >
          <X className="size-4" />
        </button>
      </div>
      {tabs && tabs.length > 1 && (
        <div
          className="bg-ink-800 mx-4 mb-3 grid shrink-0 rounded-md p-1"
          style={{ gridTemplateColumns: `repeat(${tabs.length}, 1fr)` }}
        >
          {tabs.map((x) => (
            <button
              type="button"
              key={x.id}
              onClick={() => onTab?.(x.id)}
              title={x.label}
              aria-label={x.label}
              className={cn(
                "grid h-9 cursor-pointer place-items-center rounded transition-colors",
                tab === x.id
                  ? "bg-ink-700 text-brand"
                  : "text-fg-muted hover:text-fg",
              )}
            >
              <x.icon className="size-[18px]" />
            </button>
          ))}
        </div>
      )}
      <div className="min-h-0 flex-1 space-y-3 overflow-y-auto px-4 pb-4">
        {children}
      </div>
      {footer && (
        <div className="border-line bg-ink-900 shrink-0 border-t px-4 py-3">
          {footer}
        </div>
      )}
    </aside>
  );
}

/** A filled, collapsible block inside a side panel. */
export function DetailSection({
  title,
  children,
  collapsible = true,
  defaultOpen = true,
  className,
}: {
  title?: ReactNode;
  children: ReactNode;
  collapsible?: boolean;
  defaultOpen?: boolean;
  className?: string;
}) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <section className={cn("bg-ink-800 rounded-lg", className)}>
      {title && (
        <button
          type="button"
          disabled={!collapsible}
          onClick={() => setOpen((o) => !o)}
          className="text-fg flex w-full cursor-pointer items-center justify-between px-4 py-3.5 text-left text-sm font-semibold disabled:cursor-default"
        >
          {title}
          {collapsible &&
            (open ? (
              <ChevronUp className="text-fg-muted size-4" />
            ) : (
              <ChevronDown className="text-fg-muted size-4" />
            ))}
        </button>
      )}
      {(open || !collapsible) && (
        <div className={cn("px-4 pb-4", !title && "pt-4")}>{children}</div>
      )}
    </section>
  );
}

/** Label/value rows, the "Gateway IP ... 172.16.1.1" list. */
export function InfoList({
  rows,
}: {
  rows: { label: ReactNode; value: ReactNode; tone?: Tone }[];
}) {
  return (
    <dl className="space-y-3 text-sm">
      {rows.map((r, i) => (
        <div key={i} className="flex items-center justify-between gap-4">
          <dt className="text-fg/85">{r.label}</dt>
          <dd
            className={cn(
              "min-w-0 truncate text-right tabular-nums",
              r.tone ? toneText[r.tone] : "text-fg/85",
            )}
          >
            {r.value}
          </dd>
        </div>
      ))}
    </dl>
  );
}

// ---- outlined sections (Settings overview, Updates) -------------------------

/**
 * The outlined, collapsible section UniFi stacks on settings pages: an icon and
 * a 15px title, a table or rows, then a line of link actions.
 */
export function Section({
  icon: Icon,
  title,
  description,
  children,
  actions,
  collapsible = true,
  className,
}: {
  icon?: LucideIcon;
  title?: ReactNode;
  description?: ReactNode;
  children: ReactNode;
  actions?: ReactNode;
  collapsible?: boolean;
  className?: string;
}) {
  const [open, setOpen] = useState(true);
  return (
    <section className={cn("u-panel px-4 py-3", className)}>
      {title && (
        <div className="flex min-h-9 items-center gap-2.5">
          {Icon && <Icon className="text-brand size-[18px] shrink-0" />}
          <div className="min-w-0 flex-1">
            <h2 className="text-fg text-[15px]">{title}</h2>
            {description && (
              <p className="text-fg-muted mt-0.5 text-[13px]">{description}</p>
            )}
          </div>
          {collapsible && (
            <button
              type="button"
              onClick={() => setOpen((o) => !o)}
              className="u-btn-icon"
              aria-expanded={open}
            >
              {open ? (
                <ChevronUp className="size-4" />
              ) : (
                <ChevronDown className="size-4" />
              )}
            </button>
          )}
        </div>
      )}
      {open && (
        <>
          <div className={cn(title && "mt-2")}>{children}</div>
          {actions && <div className="mt-3 mb-1">{actions}</div>}
        </>
      )}
    </section>
  );
}

/** "Create New | Manage": UniFi's row of link actions, split by hairlines. */
export function LinkBar({ children }: { children: ReactNode }) {
  return (
    <div className="flex items-center text-sm [&>*+*]:ml-4 [&>*+*]:border-l [&>*+*]:border-line-strong [&>*+*]:pl-4">
      {children}
    </div>
  );
}

/** The blue info strip ("Optimize your 6 GHz WiFi setup with ..."). */
export function Notice({
  children,
  tone = "info",
  className,
}: {
  children: ReactNode;
  tone?: "info" | "warn" | "bad";
  className?: string;
}) {
  return (
    <div
      className={cn(
        "bg-ink-850 text-fg/90 flex items-start gap-3 rounded-md px-3 py-2.5 text-sm",
        className,
      )}
    >
      <span
        className={cn(
          "mt-0.5 grid size-4 shrink-0 place-items-center rounded-full text-[11px] font-bold text-white",
          tone === "info"
            ? "bg-brand-solid"
            : tone === "warn"
              ? "bg-warn"
              : "bg-danger",
        )}
      >
        i
      </span>
      <div className="min-w-0 flex-1">{children}</div>
    </div>
  );
}

// ---- settings rows ----------------------------------------------------------

/** The two-column settings line: label (and info hint) left, control right. */
export function SettingsRow({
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
        "grid gap-x-8 gap-y-2 py-2.5 md:grid-cols-[252px_1fr] [&_.u-input]:h-9",
        align === "center" ? "md:items-center" : "md:items-start",
      )}
    >
      <div className={cn(align === "start" && "md:pt-1.5")}>
        <div className="text-fg/85 text-sm">{label}</div>
        {hint && (
          <div className="text-fg-faint mt-0.5 text-xs leading-relaxed">
            {hint}
          </div>
        )}
      </div>
      <div className="min-w-0">{children}</div>
    </div>
  );
}

/** Starts a group of settings rows ("Advanced", "Global Switch Settings"). */
export function SettingsHeading({
  children,
  description,
}: {
  children: ReactNode;
  description?: ReactNode;
}) {
  return (
    <div className="pt-6 pb-1 first:pt-0">
      <h3 className="text-fg text-sm font-semibold">{children}</h3>
      {description && (
        <p className="text-fg-faint mt-1 text-xs leading-relaxed">
          {description}
        </p>
      )}
    </div>
  );
}

// ---- small pieces -----------------------------------------------------------

export type Tone = "ok" | "warn" | "bad" | "off" | "info";

export const toneText: Record<Tone, string> = {
  ok: "text-online",
  warn: "text-warn",
  bad: "text-danger",
  off: "text-fg-faint",
  info: "text-brand",
};

const toneBg: Record<Tone, string> = {
  ok: "bg-online",
  warn: "bg-warn",
  bad: "bg-danger",
  off: "bg-fg-faint",
  info: "bg-brand",
};

/** The small dot in front of a status or a name: green online, grey off. */
export function StatusDot({
  tone,
  className,
}: {
  tone: Tone;
  className?: string;
}) {
  return (
    <span
      className={cn(
        "inline-block size-1.5 shrink-0 rounded-full",
        toneBg[tone],
        className,
      )}
    />
  );
}

/** Maps HomeHub's integration status words to a dot. */
export function statusTone(status: string | undefined): Tone {
  if (
    status === "connected" ||
    status === "up" ||
    status === "online" ||
    status === "ok"
  )
    return "ok";
  if (status === "degraded" || status === "connecting" || status === "warning")
    return "warn";
  if (
    status === "disabled" ||
    status === "unknown" ||
    status === "pending" ||
    !status
  )
    return "off";
  return "bad";
}

/** UniFi's four-step severity meter, used in logs and flows. */
export function SeverityBars({ level }: { level: 1 | 2 | 3 | 4 }) {
  // Measured from UniFi's logs: green, yellow, orange, red; idle #3b3f42.
  const color = [
    "bg-[#4ba46a]",
    "bg-[#dbc534]",
    "bg-[#d89829]",
    "bg-[#d36f71]",
  ][level - 1];
  return (
    <span
      className="inline-flex items-center gap-[2px]"
      aria-label={`${level}/4`}
    >
      {[1, 2, 3, 4].map((i) => (
        <span
          key={i}
          className={cn(
            "h-[3px] w-[9px] rounded-full",
            i <= level ? color : "bg-[#3b3f42]",
          )}
        />
      ))}
    </span>
  );
}

export function Pill({
  tone = "gray",
  children,
  className,
}: {
  tone?: "gray" | "blue" | "green" | "orange" | "red";
  children: ReactNode;
  className?: string;
}) {
  return (
    <span
      className={cn("u-pill", tone !== "gray" && `u-pill-${tone}`, className)}
    >
      {children}
    </span>
  );
}

/** A grey chip inside a table cell ("2.4 GHz", "Default", "+7"). */
export function Tag({
  children,
  className,
}: {
  children: ReactNode;
  className?: string;
}) {
  return <span className={cn("u-tag", className)}>{children}</span>;
}

/** The square avatar UniFi draws in admin lists: initials on blue. */
export function Initials({
  name,
  className,
}: {
  name: string;
  className?: string;
}) {
  const initials = (name || "?")
    .split(/[\s@.]+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((s) => s[0]?.toUpperCase())
    .join("");
  return (
    <span
      className={cn(
        "bg-brand-solid grid size-6 shrink-0 place-items-center rounded text-[10px] font-semibold text-white",
        className,
      )}
    >
      {initials}
    </span>
  );
}

/** UniFi's toggle: 32x18, blue when on, a white knob. */
export function Toggle({
  checked,
  onChange,
  disabled,
  label,
}: {
  checked: boolean;
  onChange: (v: boolean) => void;
  disabled?: boolean;
  label?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={cn(
        "relative inline-flex h-[18px] w-8 shrink-0 cursor-pointer items-center rounded-full transition-colors disabled:cursor-not-allowed disabled:opacity-40",
        checked ? "bg-brand" : "bg-ink-600 hover:bg-[#44484e]",
      )}
    >
      <span
        className={cn(
          "block size-3.5 rounded-full bg-white shadow-[0_1px_2px_rgba(0,0,0,0.4)] transition-transform",
          checked ? "translate-x-4" : "translate-x-0.5",
        )}
      />
    </button>
  );
}

/** The centred "nothing here" block, with an icon tile. */
export function Empty({
  icon: Icon,
  title,
  children,
}: {
  icon?: LucideIcon;
  title: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className="flex flex-col items-center px-6 py-16 text-center">
      {Icon && (
        <span className="bg-ink-800 text-fg-muted mb-3 grid size-12 place-items-center rounded-lg">
          <Icon className="size-5" />
        </span>
      )}
      <p className="text-fg text-sm font-semibold">{title}</p>
      {children && (
        <div className="text-fg-muted mt-1 max-w-md text-sm">{children}</div>
      )}
    </div>
  );
}

/** Formats a count the way UniFi's filters do: 3060 → "3.06K". */
export function compactCount(n: number): string {
  if (n < 1000) return String(n);
  if (n < 1_000_000)
    return `${(n / 1000).toFixed(n < 10_000 ? 2 : 1).replace(/\.?0+$/, "")}K`;
  return `${(n / 1_000_000).toFixed(2).replace(/\.?0+$/, "")}M`;
}
