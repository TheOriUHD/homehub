// The public landing page in the console look: a UniFi OS header without the
// rail, then the dashboard composition of screenshots 1 and 2. A summary
// card shaped like Site Manager's site card (outlined, 12px green hour bar),
// a "Needs Attention" card, the availability panel with the ISP-style hour
// bar, and one dense table of the published tiles.
//
// It shows only what GET /public/landing publishes: no addresses, ports or
// secrets, and no write controls. Layout editing stays in the signed-in app.
import { useMemo, type ReactNode } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Link, Navigate, useRouter } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { CheckCircle2 } from "lucide-react";
import { systemWebUrl } from "@/components/open-system";
import { LogoMark } from "@/components/logo";
import { api, unwrap, type Integration } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { landingIcon } from "@/lib/landing-icons";
import { useIntegrations } from "@/lib/systems";
import { cn } from "@/lib/utils";
import { PageLoader } from "@/ui/misc";
import { httpUrl, statText, tileTargets, type PublicTile, type Targets } from "@/pages/landing/tile";
import { Pill, StatusDot, type Tone } from "../ui";

const REFRESH_MS = 30_000;

type Detail = PublicTile["detail"];
const detailTone: Record<Detail, Tone> = { online: "ok", degraded: "warn", offline: "bad", disabled: "off", pending: "off" };
const toneText: Record<Tone, string> = { ok: "text-online", warn: "text-warn", bad: "text-danger", off: "text-fg-faint", info: "text-brand" };

/** UniFi's hour-bar colours: measured #38bb5d green on screenshot 1, amber and red from the palette. */
function barColor(percent: number | null | undefined): string {
  if (percent == null) return "bg-ink-650";
  if (percent >= 99.5) return "bg-[#38bb5d]";
  if (percent >= 90) return "bg-warn";
  return "bg-danger";
}

const lang = () => document.documentElement.lang || undefined;

/** 99.96 must not round up to a clean 100. */
function percent(value: number | null | undefined): string {
  if (value == null) return "-";
  return `${(Math.floor(value * 10) / 10).toLocaleString(lang(), { maximumFractionDigits: 1 })}%`;
}

function mean(values: number[]): number | null {
  return values.length === 0 ? null : values.reduce((s, v) => s + v, 0) / values.length;
}

/** The whole fleet hour by hour: the mean of every tile with data that hour. */
function fleetHours(tiles: PublicTile[]): (number | null)[] {
  return Array.from({ length: 24 }, (_, hour) =>
    mean(tiles.flatMap((tile) => (tile.history?.[hour] == null ? [] : [tile.history[hour] as number]))),
  );
}

type Section = { title?: string; tiles: PublicTile[] };

export function ConsoleLandingPage() {
  const { t } = useTranslation();
  const { me, loading } = useAuth();
  const setup = useQuery({
    queryKey: ["setup-status"],
    queryFn: async () => unwrap(await api.GET("/setup/status")),
    staleTime: 0,
  });
  const page = useQuery({
    queryKey: ["public-landing"],
    queryFn: async () => unwrap(await api.GET("/public/landing", { cache: "no-cache" })),
    refetchInterval: REFRESH_MS,
    placeholderData: keepPreviousData,
    staleTime: 0,
    retry: false,
  });
  const integrations = useIntegrations(!!me);

  // Groups and dividers become titled sections of the one table.
  const sections = useMemo(() => {
    const out: Section[] = [{ tiles: [] }];
    for (const item of page.data?.items ?? []) {
      if (item.type === "tile" && item.tile) out[out.length - 1].tiles.push(item.tile);
      else if (item.type === "divider") out.push({ title: item.title, tiles: [] });
      else if (item.type === "group") {
        out.push({ title: item.title, tiles: item.tiles ?? [] });
        out.push({ tiles: [] });
      }
    }
    return out.filter((s) => s.tiles.length > 0);
  }, [page.data]);
  const tiles = useMemo(() => sections.flatMap((s) => s.tiles), [sections]);

  if (setup.data?.needsSetup) return <Navigate to="/setup" replace />;

  const appName = page.data?.appName ?? t("common.appName");
  const settled = !loading && !setup.isLoading && !page.isLoading && !(me && integrations.isLoading);
  const counted = tiles.filter((x) => x.status !== "unknown");
  const up = counted.filter((x) => x.status === "up").length;
  const health: Tone = counted.length === 0 ? "off" : up === counted.length ? "ok" : up === 0 ? "bad" : "warn";

  const body = () => {
    if (!settled) return <PageLoader className="py-16" />;
    if (!page.data) {
      return (
        <div className="px-4 py-16 text-center">
          <p className="text-fg text-sm font-semibold">{t("console.landing.errorTitle")}</p>
          <button type="button" className="u-link mt-2 text-sm" onClick={() => void page.refetch()}>
            {t("console.landing.retry")}
          </button>
        </div>
      );
    }
    if (tiles.length === 0) return <p className="text-fg-muted px-4 py-16 text-center text-sm">{t("landing.empty")}</p>;
    return (
      <div className="flex flex-col gap-2.5 p-3.5 lg:flex-row lg:items-start">
        <div className="flex w-full shrink-0 flex-col gap-2.5 lg:w-[310px]">
          <SummaryCard appName={appName} tiles={tiles} up={up} total={counted.length} health={health} generatedAt={page.data.generatedAt} />
          <AttentionCard tiles={tiles} />
        </div>
        <div className="flex min-w-0 flex-1 flex-col gap-2.5">
          <AvailabilityPanel tiles={tiles} generatedAt={page.data.generatedAt} />
          <TilesPanel sections={sections} signedIn={!!me} rows={integrations.data ?? []} />
        </div>
      </div>
    );
  };

  return (
    <div data-app-scroll className="bg-ink-900 h-full overflow-y-auto">
      <header className="bg-ink-700 sticky top-0 z-10 flex h-14 items-stretch pr-3">
        <Link to="/" className="border-ink-650 text-fg flex items-center gap-2 border-r px-4 text-[13px] lg:pl-5">
          <StatusDot tone={health} />
          <span className="max-w-[40vw] truncate">{appName}</span>
        </Link>
        <span className="text-fg/40 pointer-events-none absolute inset-x-0 top-0 hidden h-14 items-center justify-center gap-2 text-[15px] font-semibold tracking-[0.02em] md:flex">
          <LogoMark className="size-4 opacity-60" />
          {appName}
        </span>
        {!loading && (
          <div className="relative ml-auto flex items-center">
            {me ? (
              <Link to="/overview" className="u-btn-primary">
                {t("landing.open", { app: appName })}
              </Link>
            ) : (
              <Link to="/login" className="u-btn-primary">
                {t("console.landing.signIn")}
              </Link>
            )}
          </div>
        )}
      </header>
      <main>{body()}</main>
    </div>
  );
}

// ---- left column ------------------------------------------------------------

function Card({ children, className }: { children: ReactNode; className?: string }) {
  return <section className={cn("border-line rounded-lg border px-[15px] py-3", className)}>{children}</section>;
}

function Row({ label, children, tone }: { label: ReactNode; children: ReactNode; tone?: Tone }) {
  return (
    <div className="flex h-[31px] items-center justify-between gap-3 text-sm">
      <span className="text-fg/90 min-w-0 truncate">{label}</span>
      <span className={cn("shrink-0 tabular-nums", tone ? toneText[tone] : "text-fg/90")}>{children}</span>
    </div>
  );
}

/** Site Manager's site card: name, a status line with a pill, the 12px hour bar, then the figures. */
function SummaryCard({
  appName,
  tiles,
  up,
  total,
  health,
  generatedAt,
}: {
  appName: string;
  tiles: PublicTile[];
  up: number;
  total: number;
  health: Tone;
  generatedAt: string;
}) {
  const { t } = useTranslation();
  const hours = fleetHours(tiles);
  const day = mean(tiles.flatMap((x) => (x.uptime24h == null ? [] : [x.uptime24h])));
  const week = mean(tiles.flatMap((x) => (x.uptime7d == null ? [] : [x.uptime7d])));
  const pill = health === "ok" ? "green" : health === "warn" ? "orange" : health === "bad" ? "red" : "gray";
  const time = new Date(generatedAt).toLocaleTimeString(lang(), { hour: "2-digit", minute: "2-digit" });
  return (
    <Card className="pb-[14px]">
      <div className="flex h-[30px] items-center gap-2.5">
        <LogoMark className="size-5 shrink-0" />
        <span className="text-fg min-w-0 flex-1 truncate text-sm font-semibold">{appName}</span>
      </div>
      <div className="flex h-[26px] items-center gap-2 text-[13px]">
        <StatusDot tone={health} />
        <span className="text-fg/90 min-w-0 flex-1 truncate">{t("console.landing.onlineOf", { up, total })}</span>
        <Pill tone={pill}>{t(`console.landing.health.${health}`)}</Pill>
      </div>
      <HourBar hours={hours} generatedAt={generatedAt} height="h-3" className="mt-2.5" />
      <div className="border-line mt-3 border-t pt-1">
        <Row label={t("console.landing.day")} tone={day != null && day < 99.5 ? "warn" : undefined}>
          {percent(day)}
        </Row>
        <Row label={t("console.landing.week")} tone={week != null && week < 99.5 ? "warn" : undefined}>
          {percent(week)}
        </Row>
        <Row label={t("console.landing.updated")}>{time}</Row>
      </div>
    </Card>
  );
}

/** The 24 hour bar, oldest left, with the clock under it as UniFi labels it. */
function HourBar({
  hours,
  generatedAt,
  height,
  className,
}: {
  hours: (number | null)[];
  generatedAt: string;
  height: string;
  className?: string;
}) {
  const { t } = useTranslation();
  const end = new Date(generatedAt).getTime();
  const clock = (hoursAgo: number) => new Date(end - hoursAgo * 3_600_000).toLocaleTimeString(lang(), { hour: "2-digit", minute: "2-digit" });
  return (
    <div className={className}>
      <div className="flex gap-px overflow-hidden rounded-[2px]" role="img" aria-label={t("console.landing.barLabel")}>
        {hours.map((v, i) => {
          const ago = hours.length - 1 - i;
          return (
            <span
              key={i}
              className={cn("min-w-0 flex-1", height, barColor(v))}
              title={v == null ? t("console.landing.hourEmpty", { time: clock(ago) }) : t("console.landing.hour", { time: clock(ago), percent: percent(v) })}
            />
          );
        })}
      </div>
      <div className="text-fg-muted mt-1 flex justify-between text-[10px] tabular-nums">
        <span>{clock(23)}</span>
        <span className="hidden sm:inline">{clock(12)}</span>
        <span>{t("console.landing.now")}</span>
      </div>
    </div>
  );
}

/** The tiles that are not fine, worst first. */
function AttentionCard({ tiles }: { tiles: PublicTile[] }) {
  const { t } = useTranslation();
  const order: Detail[] = ["offline", "degraded", "pending"];
  const bad = tiles
    .filter((x) => order.includes(x.detail))
    .sort((a, b) => order.indexOf(a.detail) - order.indexOf(b.detail) || a.title.localeCompare(b.title));
  return (
    <Card>
      <h2 className="text-fg flex h-[30px] items-center text-[15px]">{t("console.landing.attention")}</h2>
      {bad.length === 0 ? (
        <p className="text-fg/90 flex h-[31px] items-center gap-2 text-sm">
          <CheckCircle2 className="text-online size-4" />
          {t("console.landing.allGood")}
        </p>
      ) : (
        <ul>
          {bad.slice(0, 8).map((x) => (
            <li key={x.key} className="flex h-[31px] items-center gap-2 text-sm">
              <StatusDot tone={detailTone[x.detail]} />
              <span className="text-fg/90 min-w-0 flex-1 truncate">{x.title}</span>
              <span className={cn("shrink-0", toneText[detailTone[x.detail]])}>{t(`landing.detail.${x.detail}`)}</span>
            </li>
          ))}
          {bad.length > 8 && <li className="text-fg-faint h-[31px] text-sm leading-[31px]">{t("console.landing.more", { count: bad.length - 8 })}</li>}
        </ul>
      )}
    </Card>
  );
}

// ---- main column ------------------------------------------------------------

function Panel({ children, className }: { children: ReactNode; className?: string }) {
  return <section className={cn("border-line rounded-lg border px-3.5", className)}>{children}</section>;
}

/** Screenshot 2's ISP strip: one 8px bar across the panel, the figures above it. */
function AvailabilityPanel({ tiles, generatedAt }: { tiles: PublicTile[]; generatedAt: string }) {
  const { t } = useTranslation();
  const hours = fleetHours(tiles);
  const known = hours.filter((v): v is number => v != null);
  const day = mean(tiles.flatMap((x) => (x.uptime24h == null ? [] : [x.uptime24h])));
  const week = mean(tiles.flatMap((x) => (x.uptime7d == null ? [] : [x.uptime7d])));
  return (
    <Panel className="hidden pt-[13px] pb-3 lg:block">
      <div className="flex flex-wrap items-center gap-x-5 gap-y-1 text-[13px] leading-[18px]">
        <span className="text-fg/90">{t("console.landing.availability")}</span>
        <span className="text-fg-muted">
          {t("console.landing.day")} <span className={day != null && day < 99.5 ? "text-warn" : "text-online"}>{percent(day)}</span>
        </span>
        <span className="text-fg-muted">
          {t("console.landing.week")} <span className={week != null && week < 99.5 ? "text-warn" : "text-online"}>{percent(week)}</span>
        </span>
        <span className="text-fg-faint ml-auto hidden text-xs sm:inline">{t("console.landing.legend")}</span>
      </div>
      {known.length === 0 ? (
        <p className="text-fg-muted py-3 text-sm">{t("console.landing.noHistory")}</p>
      ) : (
        <HourBar hours={hours} generatedAt={generatedAt} height="h-2" className="mt-3" />
      )}
    </Panel>
  );
}

/** One dense table of the published tiles; groups and dividers title its sections. */
function TilesPanel({ sections, signedIn, rows }: { sections: Section[]; signedIn: boolean; rows: Integration[] }) {
  const { t } = useTranslation();
  const targetsOf = (tile: PublicTile): Targets => {
    // Same rules as the classic tile: the integrations list is what this person may open.
    const id = tile.key.startsWith("integration:") ? tile.key.slice("integration:".length) : null;
    const row = id ? rows.find((r) => r.id === id) : undefined;
    const serviceUrl = httpUrl(tile.serviceUrl) ?? (row ? httpUrl(systemWebUrl(row)) : null);
    return tileTargets({ modulePath: tile.modulePath, serviceUrl, signedIn, moduleAllowed: !!row });
  };
  return (
    <Panel className="px-0 pb-1">
      {/* Desktop: the UniFi table. */}
      <div className="hidden overflow-x-auto md:block">
        <table className="u-tbl u-tbl-hover" style={{ minWidth: 820 }}>
          <thead>
            <tr>
              <th className="w-[30px] pr-0 pl-3.5" aria-hidden />
              <th className="w-[44px] px-0" aria-hidden />
              <th>{t("console.landing.cols.name")}</th>
              <th>{t("console.landing.cols.kind")}</th>
              <th>{t("console.landing.cols.status")}</th>
              <th>{t("console.landing.cols.figures")}</th>
              <th className="w-[230px]">{t("console.landing.cols.history")}</th>
              <th className="pr-3.5 text-right">{t("console.landing.cols.uptime")}</th>
            </tr>
          </thead>
          <tbody>
            {sections.map((s, i) => (
              <SectionRows key={i} section={s} targetsOf={targetsOf} />
            ))}
          </tbody>
        </table>
      </div>
      {/* Phone: one line per tile, the strip under it. */}
      <ul className="md:hidden">
        {sections.map((s, i) => (
          <li key={i}>
            {s.title && <p className="text-fg px-3.5 pt-3 pb-1 text-[13px] font-semibold">{s.title}</p>}
            <ul>
              {s.tiles.map((tile) => (
                <MobileRow key={tile.key} tile={tile} targets={targetsOf(tile)} />
              ))}
            </ul>
          </li>
        ))}
      </ul>
    </Panel>
  );
}

/**
 * The click table from the classic tile: a click goes to the main target,
 * shift-click to the other one, and Ctrl, Cmd and middle-click open the main
 * target in a new tab as a link would.
 */
function useOpen(targets: Targets) {
  const router = useRouter();
  return (e: { shiftKey: boolean; ctrlKey: boolean; metaKey: boolean; button: number }) => {
    if (!targets.main) return;
    const target = e.shiftKey ? (targets.shift ?? targets.main) : targets.main;
    if (e.ctrlKey || e.metaKey || e.button === 1) {
      window.open(targets.main, "_blank", "noreferrer");
      return;
    }
    if (target.startsWith("/")) router.history.push(target);
    else window.location.assign(target);
  };
}

function SectionRows({ section, targetsOf }: { section: Section; targetsOf: (tile: PublicTile) => Targets }) {
  return (
    <>
      {section.title && (
        <tr className="hover:bg-transparent">
          <td colSpan={8} className="text-fg pt-3 pl-3.5 text-[13px] font-semibold">
            {section.title}
          </td>
        </tr>
      )}
      {section.tiles.map((tile) => (
        <TileRow key={tile.key} tile={tile} targets={targetsOf(tile)} />
      ))}
    </>
  );
}

function TileRow({ tile, targets }: { tile: PublicTile; targets: Targets }) {
  const { t } = useTranslation();
  const open = useOpen(targets);
  const Icon = landingIcon(tile.icon);
  const tone = detailTone[tile.detail];
  const stats = (tile.stats ?? []).slice(0, 2);
  return (
    <tr
      className={cn(!targets.main && "cursor-default opacity-60", tile.detail === "disabled" && "is-faded")}
      title={targets.main ? undefined : t("landing.noAccess")}
      onClick={open}
      onAuxClick={(e) => e.button === 1 && open(e)}
      tabIndex={targets.main ? 0 : undefined}
      onKeyDown={(e) => e.key === "Enter" && open({ shiftKey: e.shiftKey, ctrlKey: e.ctrlKey, metaKey: e.metaKey, button: 0 })}
      aria-disabled={!targets.main || undefined}
    >
      <td className="pr-0 pl-3.5">
        <StatusDot tone={tone} />
      </td>
      <td className="px-0">
        <Icon className="text-fg-muted size-[18px]" strokeWidth={1.75} />
      </td>
      <td className="text-fg/90 max-w-[260px] truncate">{tile.title}</td>
      <td className="max-w-[180px] truncate">{tile.kind ?? t("console.landing.site")}</td>
      <td className={cn(tone === "bad" && "text-danger", tone === "warn" && "text-warn")}>{t(`landing.detail.${tile.detail}`)}</td>
      <td className="max-w-[280px] truncate">
        {stats.length === 0 ? (
          "-"
        ) : (
          stats.map((s, i) => (
            <span key={s.key} className={cn(i > 0 && "ml-4")}>
              <span className="text-fg-muted">{t(`landing.stat.${s.key}`, { defaultValue: s.key })}</span>{" "}
              <span className="tabular-nums">{statText(s)}</span>
            </span>
          ))
        )}
      </td>
      <td>
        <Strip history={tile.history} />
      </td>
      <td className="u-num pr-3.5 text-right" title={tile.uptime7d == null ? undefined : t("console.landing.weekTip", { percent: percent(tile.uptime7d) })}>
        {percent(tile.uptime24h)}
      </td>
    </tr>
  );
}

/** A tile's last 24 hours, as small as UniFi's uplink bars. */
function Strip({ history }: { history?: (number | null)[] }) {
  const bars = history ?? Array.from({ length: 24 }, () => null);
  return (
    <span className="flex w-[206px] gap-px" aria-hidden>
      {bars.map((v, i) => (
        <span key={i} className={cn("h-2 min-w-0 flex-1 first:rounded-l-[2px] last:rounded-r-[2px]", barColor(v))} />
      ))}
    </span>
  );
}

function MobileRow({ tile, targets }: { tile: PublicTile; targets: Targets }) {
  const { t } = useTranslation();
  const open = useOpen(targets);
  const Icon = landingIcon(tile.icon);
  const tone = detailTone[tile.detail];
  return (
    <li className="border-line border-t first:border-t-0">
      <button
        type="button"
        disabled={!targets.main}
        onClick={open}
        className="flex w-full cursor-pointer flex-col gap-2 px-3.5 py-2.5 text-left hover:bg-white/[0.03] disabled:cursor-default disabled:opacity-60"
      >
        <span className="flex w-full items-center gap-2.5 text-sm">
          <StatusDot tone={tone} />
          <Icon className="text-fg-muted size-4 shrink-0" strokeWidth={1.75} />
          <span className="text-fg/90 min-w-0 flex-1 truncate">{tile.title}</span>
          <span className={cn("shrink-0", tone === "ok" ? "text-fg-muted" : toneText[tone])}>{t(`landing.detail.${tile.detail}`)}</span>
          <span className="text-fg/85 w-12 shrink-0 text-right tabular-nums">{percent(tile.uptime24h)}</span>
        </span>
        <span className="flex w-full gap-px">
          {(tile.history ?? Array.from({ length: 24 }, () => null)).map((v, i) => (
            <span key={i} className={cn("h-1.5 min-w-0 flex-1", barColor(v))} />
          ))}
        </span>
      </button>
    </li>
  );
}
