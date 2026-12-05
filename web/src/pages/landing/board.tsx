import { useTranslation } from "react-i18next";
import { Activity, Bot, Boxes, Container, Cpu, Gamepad2, MemoryStick, Network, Package, Search, type LucideIcon } from "lucide-react";
import { formatBytes } from "@/lib/utils";
import { StatusText } from "@/ui/badge";
import { statText, type PublicTile, type TileStat } from "./tile";
import { ink, Pane } from "./pane";

function numberText(value: number, digits = 1): string {
  return value.toLocaleString(document.documentElement.lang || undefined, { maximumFractionDigits: digits });
}

/** 99.96 must not round up to a clean 100. */
function floorPercent(value: number): string {
  return numberText(Math.floor(value * 10) / 10);
}

function mean(values: number[]): number | null {
  return values.length === 0 ? null : values.reduce((sum, v) => sum + v, 0) / values.length;
}

/** The whole fleet's hour by hour: the mean of every system with data that hour. */
function fleetHours(tiles: PublicTile[]): (number | null)[] {
  return Array.from({ length: 24 }, (_, hour) =>
    mean(tiles.flatMap((tile) => {
      const value = tile.history?.[hour];
      return value == null ? [] : [value];
    })),
  );
}

function partOfDay(hour: number): string {
  if (hour < 5 || hour >= 22) return "night";
  if (hour < 12) return "morning";
  if (hour < 18) return "afternoon";
  return "evening";
}

/** The greeting, then the state of the whole page in one line. */
export function Greeting({ tiles, generatedAt, name }: { tiles: PublicTile[]; generatedAt: string; name?: string }) {
  const { t } = useTranslation();
  const counted = tiles.filter((x) => x.status !== "unknown");
  const up = counted.filter((x) => x.status === "up").length;
  const down = counted.length - up;
  const greeting = t(`landing.greeting.${partOfDay(new Date().getHours())}`);
  const time = new Date(generatedAt).toLocaleTimeString(document.documentElement.lang || undefined, { timeStyle: "short" });
  return (
    <div className="flex flex-wrap items-end justify-between gap-x-4 gap-y-1 px-1 pt-2">
      <div className="min-w-0">
        <h1 className={`text-2xl font-semibold ${ink.strong}`}>{name ? t("landing.greeting.named", { greeting, name }) : greeting}</h1>
        <p className={`truncate text-sm ${ink.soft}`}>
          {down === 0 ? t("landing.board.allUp", { count: counted.length }) : t("landing.board.someUp", { up, total: counted.length })}
        </p>
      </div>
      <p className={`text-xs ${ink.faint} tabular-nums`}>{t("landing.board.updated", { time })}</p>
    </div>
  );
}

const statIcons: Record<string, LucideIcon> = {
  cpu: Cpu, memory: MemoryStick, guests: Boxes, containers: Container, players: Gamepad2,
  devices: Network, queries: Search, updates: Package,
};

/** The figures worth seeing first, added up across systems of the same kind. */
function overallFigures(tiles: PublicTile[]): TileStat[] {
  const stats = tiles.flatMap((tile) => tile.stats ?? []);
  const merged: TileStat[] = [];
  for (const key of ["cpu", "memory", "guests", "containers", "players", "devices", "queries", "updates"]) {
    const found = stats.filter((stat) => stat.key === key);
    if (found.length === 0) continue;
    if (key === "cpu" || key === "memory") {
      // The cluster's figure, not a sum with the containers running inside it.
      const host = tiles.find((tile) => tile.stats?.some((stat) => stat.key === "nodes"));
      const own = host?.stats?.find((stat) => stat.key === key);
      if (own) merged.push(own);
      continue;
    }
    const value = found.reduce((sum, stat) => sum + stat.value, 0);
    const total = found.every((stat) => stat.total != null)
      ? found.reduce((sum, stat) => sum + (stat.total ?? 0), 0)
      : undefined;
    merged.push({ ...found[0]!, value, total });
  }
  return merged;
}

/** A small line of real history. Nothing is drawn when there is none. */
function Trend({ values }: { values: (number | null)[] }) {
  const known = values.flatMap((v, i) => (v == null ? [] : [[i, v] as const]));
  if (known.length < 2) return null;
  const low = Math.min(90, ...known.map(([, v]) => v));
  const points = known.map(([i, v]) => `${(i / 23) * 100},${28 - ((v - low) / (100 - low || 1)) * 24}`).join(" ");
  return (
    <svg viewBox="0 0 100 30" preserveAspectRatio="none" className="h-8 min-w-0 flex-1" aria-hidden>
      <polyline points={points} fill="none" stroke="var(--hh-success)" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
    </svg>
  );
}

function FigureCard({ icon: Icon, tone, label, value, sub, children }: {
  icon: LucideIcon;
  tone: number;
  label: string;
  value: string;
  sub?: string;
  children?: React.ReactNode;
}) {
  return (
    <Pane className="glass-lift min-w-0 rounded-xl p-4" title={sub}>
      <div className="mb-2 flex h-8 items-center justify-between gap-3">
        <span className={`glass-chip glass-chip-${tone} size-8`}>
          <Icon aria-hidden className="size-4" strokeWidth={1.75} />
        </span>
        {children}
      </div>
      <p className={`truncate text-sm ${ink.soft}`}>{label}</p>
      <p className={`truncate text-2xl font-semibold ${ink.strong} tabular-nums`}>{value}</p>
    </Pane>
  );
}

/** The row of big numbers: the fleet first, then what the systems report. */
export function Figures({ tiles }: { tiles: PublicTile[] }) {
  const { t } = useTranslation();
  const counted = tiles.filter((x) => x.status !== "unknown");
  const up = counted.filter((x) => x.status === "up").length;
  return (
    <div className="grid grid-cols-[repeat(auto-fit,minmax(min(100%,150px),1fr))] gap-3 sm:gap-4">
      <FigureCard icon={Activity} tone={2} label={t("landing.board.systems")} value={`${up} / ${counted.length}`}>
        <Trend values={fleetHours(tiles)} />
      </FigureCard>
      {overallFigures(tiles).map((stat, index) => {
        const share = stat.unit === "percent" ? stat.value : stat.unit === "bytes" && stat.total ? (stat.value / stat.total) * 100 : null;
        return (
          <FigureCard
            key={stat.key}
            icon={statIcons[stat.key] ?? Bot}
            tone={index % 6}
            label={t(`landing.stat.${stat.key}`)}
            value={statText(stat)}
            sub={stat.unit === "bytes" && stat.total ? `${formatBytes(stat.value)} / ${formatBytes(stat.total)}` : undefined}
          >
            {share != null && (
              <span className={`h-1 w-14 shrink-0 overflow-hidden rounded-sm ${ink.track}`} aria-hidden>
                <span
                  className={share >= 90 ? "bg-danger block h-full" : share >= 75 ? "bg-warning block h-full" : "bg-success block h-full"}
                  style={{ width: `${Math.min(share, 100)}%` }}
                />
              </span>
            )}
          </FigureCard>
        );
      })}
    </div>
  );
}

/** Colour carries the verdict; height shows how much of the hour was up. */
function columnTone(value: number | null): string {
  if (value == null) return "glass-column-empty";
  if (value >= 99.5) return "glass-column-ok";
  if (value >= 90) return "glass-column-warn";
  return "glass-column-bad";
}

/** The fleet's last 24 hours. The newest hour is lit; bad hours take a colour. */
export function Availability({ tiles, generatedAt }: { tiles: PublicTile[]; generatedAt: string }) {
  const { t } = useTranslation();
  const hours = fleetHours(tiles);
  const day = mean(tiles.flatMap((x) => (x.uptime24h == null ? [] : [x.uptime24h])));
  const week = mean(tiles.flatMap((x) => (x.uptime7d == null ? [] : [x.uptime7d])));
  const last = new Date(generatedAt).getHours();
  const hourAt = (index: number) => String((last - (hours.length - 1 - index) + 48) % 24).padStart(2, "0");
  return (
    <Pane role="region" className="flex min-w-0 flex-col rounded-xl p-4">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div className="min-w-0">
          <h2 className={`text-base font-semibold ${ink.strong}`}>{t("landing.board.availability")}</h2>
          <p className={`text-xs ${ink.faint}`}>{t("landing.board.availabilityHint")}</p>
        </div>
        {day != null && (
          <p
            className="glass-inset text-success-soft-fg px-2.5 py-1 text-xs font-medium tabular-nums"
            title={week == null ? undefined : t("landing.board.availabilityWeek", { percent: floorPercent(week) })}
          >
            {t("landing.board.availabilityDay", { percent: floorPercent(day) })}
          </p>
        )}
      </div>
      {hours.every((v) => v == null) ? (
        <p className={`py-16 text-center text-sm ${ink.faint}`}>{t("landing.board.noHistory")}</p>
      ) : (
        <div className="mt-4 flex h-52 items-end gap-[3px] sm:gap-1.5" role="img" aria-label={t("landing.board.availabilityHint")}>
          {hours.map((value, index) => {
            // Full height means the whole hour was up. A short bar is a real dip,
            // never a missing hour: those are an empty outline at full height.
            const height = value == null ? 100 : Math.max(6, value);
            const now = index === hours.length - 1;
            return (
              <div key={index} className="flex h-full min-w-0 flex-1 flex-col items-center justify-end gap-1.5">
                <div
                  className={`${columnTone(value)}${now ? " glass-column-now" : ""} w-full max-w-9 rounded-md`}
                  style={{ height: `calc((100% - 1.25rem) * ${height / 100})` }}
                  title={
                    value == null
                      ? t("landing.board.hourEmpty", { hour: hourAt(index) })
                      : t("landing.board.hourBar", { hour: hourAt(index), percent: floorPercent(value) })
                  }
                />
                <span className={`h-3.5 text-[11px] leading-none ${ink.faint} tabular-nums`}>{index % 4 === 3 ? hourAt(index) : ""}</span>
              </div>
            );
          })}
        </div>
      )}
    </Pane>
  );
}

/** What is wrong, by name, where the eye goes after the chart. */
export function Attention({ tiles }: { tiles: PublicTile[] }) {
  const { t } = useTranslation();
  const rows = [...tiles.filter((x) => x.status === "down"), ...tiles.filter((x) => x.detail === "degraded")];
  return (
    <Pane role="region" className="flex min-h-0 min-w-0 flex-col rounded-xl p-4 lg:max-h-[19rem]">
      <h2 className={`text-base font-semibold ${ink.strong}`}>{t("landing.board.attention")}</h2>
      {rows.length === 0 ? (
        <p className={`flex flex-1 items-center justify-center py-10 text-center text-sm ${ink.soft}`}>{t("landing.board.attentionNone")}</p>
      ) : (
        <ul className="mt-3 flex min-h-0 flex-col gap-2 overflow-y-auto">
          {rows.map((tile) => (
            <li
              key={tile.key}
              className={`glass-inset flex items-center gap-2 border-l-2 px-3 py-2 ${tile.status === "down" ? "border-danger" : "border-warning"}`}
            >
              <span className="min-w-0 flex-1">
                <span className={`block truncate text-sm font-medium ${ink.strong}`}>{tile.title}</span>
                <span className={`block truncate text-xs ${ink.faint}`}>{tile.kind ?? t("landing.board.site")}</span>
              </span>
              <StatusText tone={tile.status === "down" ? "danger" : "warning"}>{t(`landing.detail.${tile.detail}`)}</StatusText>
            </li>
          ))}
        </ul>
      )}
    </Pane>
  );
}
