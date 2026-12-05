import type { MouseEvent, ReactNode } from "react";
import { useRouter } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import type { ApiSchemas } from "@/lib/api";
import { landingIcon } from "@/lib/landing-icons";
import { loginPath } from "@/lib/next";
import { GLASS } from "@/lib/look";
import { cn, formatBytes } from "@/lib/utils";
import { StatusDot, StatusText, type Tone } from "@/ui/badge";
import { ink, Pane } from "./pane";

export type PublicTile = ApiSchemas["PublicLandingTile"];
export type LandingStatus = ApiSchemas["LandingStatus"];

/** Fixed row height, and columns that keep their size as the page narrows. */
export const TILE_GRID = "grid grid-cols-[repeat(auto-fill,minmax(150px,1fr))] gap-2";
export const TILE_BOX = "border-edge bg-surface relative flex h-20 flex-col justify-between rounded-lg border p-3";

/** The page's own tiles: wide enough to read, and they fill the row. */
export const BOARD_GRID = "grid grid-cols-[repeat(auto-fill,minmax(min(100%,320px),1fr))] gap-4";
const BOARD_BOX = "relative flex h-full flex-col gap-2.5 rounded-xl p-4";

const statusTone: Record<LandingStatus, Tone> = { up: "success", down: "danger", unknown: "neutral" };

export function httpUrl(raw: string | null | undefined): string | null {
  return raw && /^https?:\/\//i.test(raw) ? raw : null;
}

export type Targets = { main: string | null; shift: string | null };

/**
 * tileTargets is the click table. Signed in, a click opens the module and
 * shift-click the service; signed out it is the other way round, through
 * sign-in. Without a module both go to the service, and without permission on
 * the module the service is all that is left. null means nowhere to go.
 */
export function tileTargets({
  modulePath,
  serviceUrl,
  signedIn,
  moduleAllowed,
}: {
  modulePath?: string;
  serviceUrl: string | null;
  signedIn: boolean;
  moduleAllowed: boolean;
}): Targets {
  if (!modulePath) return { main: serviceUrl, shift: serviceUrl };
  if (signedIn) {
    return moduleAllowed
      ? { main: modulePath, shift: serviceUrl ?? modulePath }
      : { main: serviceUrl, shift: serviceUrl };
  }
  const login = loginPath(modulePath);
  return { main: serviceUrl ?? login, shift: login };
}

/** The inside of a tile, shared by the page and edit mode. */
export function TileFace({
  title,
  icon,
  status,
  start,
  end,
}: {
  title: string;
  icon?: string;
  status: LandingStatus;
  start?: ReactNode;
  end?: ReactNode;
}) {
  const { t } = useTranslation();
  const Icon = landingIcon(icon);
  return (
    <>
      <span className="flex h-5 items-center gap-1.5">
        {start}
        <Icon aria-hidden className="text-fg-muted size-4 shrink-0" strokeWidth={1.5} />
        <span className="ml-auto flex items-center gap-1">{end}</span>
      </span>
      <span className="flex items-center gap-2">
        <span className="text-fg min-w-0 flex-1 truncate text-sm font-medium" title={title}>
          {title}
        </span>
        <StatusDot tone={statusTone[status]} />
        <span className="sr-only">{t(`landing.status.${status}`)}</span>
      </span>
    </>
  );
}

export type TileDetail = PublicTile["detail"];

const detailTone: Record<TileDetail, Tone> = {
  online: "success",
  degraded: "warning",
  offline: "danger",
  disabled: "neutral",
  pending: "neutral",
};

/** The address people know a service by, not the whole URL. */
function hostOf(url: string | null | undefined): string | null {
  if (!url) return null;
  try {
    return new URL(url).host;
  } catch {
    return null;
  }
}

function barTone(percent: number | null | undefined): string {
  // Not surface-hover: a hovered tile is that colour, and the bars went with it.
  if (percent == null) return ink.track;
  if (percent >= 99.5) return "bg-success";
  if (percent >= 90) return "bg-warning";
  return "bg-danger";
}

function numberText(value: number, digits = 0): string {
  return value.toLocaleString(document.documentElement.lang || undefined, { maximumFractionDigits: digits });
}

function percentText(value: number): string {
  // 99.96 must not round up to a clean 100.
  return numberText(Math.floor(value * 10) / 10, 1);
}

export type TileStat = NonNullable<PublicTile["stats"]>[number];

/** The share a figure fills, when it has one. */
function statShare(stat: TileStat): number | null {
  if (stat.unit === "percent") return stat.value;
  if (stat.unit === "bytes" && stat.total) return (stat.value / stat.total) * 100;
  return null;
}

export function statText(stat: TileStat): string {
  const share = statShare(stat);
  if (share != null) return `${numberText(share, share < 10 ? 1 : 0)} %`;
  switch (stat.unit) {
    case "bytes":
      return formatBytes(stat.value);
    case "rate":
      return `${numberText(stat.value)}/min`;
    case "persec":
      return `${numberText(stat.value, stat.value < 10 ? 1 : 0)}/s`;
    case "bps":
      return `${numberText(stat.value / 1e6, 1)} Mbit/s`;
    case "tps":
      return numberText(stat.value, 1);
    default:
      return stat.total != null ? `${numberText(stat.value)} / ${numberText(stat.total)}` : numberText(stat.value);
  }
}

/** One figure: the number first, what it is under it, and a meter if it fills up. */
function StatBlock({ stat }: { stat: TileStat }) {
  const { t } = useTranslation();
  const share = statShare(stat);
  const title =
    stat.unit === "bytes" && stat.total ? `${formatBytes(stat.value)} / ${formatBytes(stat.total)}` : undefined;
  return (
    <span title={title} className="glass-inset flex min-w-0 flex-col gap-0.5 px-2 py-1.5">
      <span className="text-fg truncate text-sm font-semibold tabular-nums">{statText(stat)}</span>
      <span className="text-fg-muted truncate text-xs">{t(`landing.stat.${stat.key}`)}</span>
      {share != null && (
        <span className={`mt-0.5 h-0.5 overflow-hidden rounded-sm ${ink.track}`}>
          <span
            className={cn("block h-full", share >= 90 ? "bg-danger" : share >= 75 ? "bg-warning" : ink.fill)}
            style={{ width: `${Math.min(share, 100)}%` }}
          />
        </span>
      )}
    </span>
  );
}

/** A quiet line of the last 24 hours: enough to spot an outage, no more. */
function HistoryStrip({ tile }: { tile: PublicTile }) {
  const { t } = useTranslation();
  const bars = tile.history ?? Array.from({ length: 24 }, () => null);
  return (
    <span className="mt-auto flex items-center gap-2 pt-1">
      <span className="flex min-w-0 flex-1 items-center gap-px" aria-hidden>
        {bars.map((value, index) => {
          const hoursAgo = bars.length - 1 - index;
          return (
            <span
              key={index}
              title={
                value == null
                  ? t("landing.board.barEmpty", { count: hoursAgo })
                  : t("landing.board.bar", { count: hoursAgo, percent: percentText(value) })
              }
              className={cn("h-1.5 min-w-0 flex-1 rounded-[1px]", barTone(value))}
            />
          );
        })}
      </span>
      <span
        className="text-fg-muted shrink-0 text-xs tabular-nums"
        title={tile.uptime7d == null ? undefined : t("landing.board.week", { percent: percentText(tile.uptime7d) })}
      >
        {tile.uptime24h == null ? "–" : `${percentText(tile.uptime24h)} %`}
      </span>
    </span>
  );
}

/** A tile keeps its colour from one visit to the next. */
function chipTone(key: string): string {
  let sum = 0;
  for (const c of key) sum = (sum * 31 + c.charCodeAt(0)) % 997;
  return `glass-chip-${sum % 6}`;
}

/** What a tile says on the page: what it is, how it is, and the numbers that matter. */
function BoardFace({ tile }: { tile: PublicTile }) {
  const { t } = useTranslation();
  const Icon = landingIcon(tile.icon);
  const host = hostOf(tile.serviceUrl);
  const stats = tile.stats ?? [];
  return (
    <>
      <span className="flex items-start gap-2.5">
        <span className={cn("glass-chip size-9", chipTone(tile.key))}>
          <Icon aria-hidden className="size-5" strokeWidth={1.75} />
        </span>
        <span className="flex min-w-0 flex-1 flex-col">
          <span className="text-fg truncate text-base font-semibold" title={tile.title}>
            {tile.title}
          </span>
          <span className="text-fg-muted truncate text-xs">
            {host ?? tile.kind ?? t("landing.board.site")}
          </span>
        </span>
        <StatusText tone={detailTone[tile.detail]}>{t(`landing.detail.${tile.detail}`)}</StatusText>
      </span>
      {stats.length > 0 ? (
        <span className="grid auto-cols-fr grid-flow-col gap-1.5">
          {stats.map((stat) => (
            <StatBlock key={stat.key} stat={stat} />
          ))}
        </span>
      ) : (
        tile.detail !== "online" && (
          <span className="text-fg-muted text-xs">{t(`landing.board.none.${tile.detail}`)}</span>
        )
      )}
      <HistoryStrip tile={tile} />
    </>
  );
}

/**
 * Tile is a real link to its main target, so Ctrl or Cmd-click and middle-click
 * do what they do on any link. Only a shift-click, which would open a new
 * window, is taken over.
 */
export function Tile({ tile, targets }: { tile: PublicTile; targets: Targets }) {
  const { t } = useTranslation();
  const router = useRouter();
  const face = <BoardFace tile={tile} />;

  if (!targets.main) {
    return (
      <Pane aria-disabled="true" title={t("landing.noAccess")} className={cn(BOARD_BOX, "opacity-60")}>
        {face}
      </Pane>
    );
  }

  const open = (target: string) => {
    if (target.startsWith("/")) router.history.push(target);
    else window.location.assign(target);
  };
  const onClick = (e: MouseEvent<HTMLAnchorElement>) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    e.preventDefault();
    open(e.shiftKey ? (targets.shift ?? targets.main!) : targets.main!);
  };

  const link = {
    href: targets.main,
    onClick,
    rel: targets.main.startsWith("/") ? undefined : "noreferrer",
  };
  // The classic tile is the link itself; a Glisse pane sits inside one.
  if (!GLASS) {
    return (
      <a {...link} className={cn("glass", BOARD_BOX, "glass-lift")}>
        {face}
      </a>
    );
  }
  return (
    <a {...link} className="glass-lift block">
      <Pane className={BOARD_BOX}>{face}</Pane>
    </a>
  );
}

/** Divider is a quiet line, with a title when it has one. */
export function Divider({ title }: { title?: string }) {
  return (
    <div className="col-span-full flex h-6 items-center gap-2">
      {title && <span className="text-fg text-sm font-medium">{title}</span>}
      <span className="border-edge-strong flex-1 border-t" />
    </div>
  );
}
