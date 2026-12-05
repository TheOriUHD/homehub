import { lazy, Suspense, useState } from "react";
import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { Link, Navigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Bell, CalendarDays, ChartSpline, FolderOpen, MessageCircle, Pencil } from "lucide-react";
import { systemWebUrl } from "@/components/open-system";
import { LogoMark } from "@/components/logo";
import { api, unwrap, type Integration } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { RES } from "@/lib/perms";
import { useIntegrations } from "@/lib/systems";
import { Button } from "@/ui/button";
import { PageLoader } from "@/ui/misc";
import { ErrorState } from "@/ui/states";
import { Tooltip } from "@/ui/tooltip";
import { cn } from "@/lib/utils";
import { Availability, Attention, Figures, Greeting } from "./board";
import { BOARD_GRID, Divider, httpUrl, Tile, tileTargets, type PublicTile } from "./tile";
import "./glass.css";
import { Pane, SCENE } from "./pane";
import { CONSOLE } from "@/lib/look";
import { ConsoleLandingPage } from "@/console/landing";

// Edit mode is the only part that needs drag and drop, and most visits never
// open it.
const LandingEditor = lazy(() => import("./editor"));

const REFRESH_MS = 30_000;
const MAIN = "mx-auto w-full max-w-[1800px] px-4 sm:px-6";

const RAIL = [
  { to: "/calendar", key: "nav.calendar", icon: CalendarDays },
  { to: "/alerts", key: "nav.alerts", icon: Bell },
  { to: "/history", key: "nav.history", icon: ChartSpline },
  { to: "/tools/files", key: "tools.files.title", icon: FolderOpen },
  { to: "/assistant", key: "nav.assistant", icon: MessageCircle },
] as const;

/**
 * The page everyone lands on. What it shows is the same for every visitor; only
 * what a click does depends on who is looking, which is decided here from the
 * session and never asked of the public endpoint.
 */
export function LandingPage() {
  if (CONSOLE) return <ConsoleLandingPage />; // The look never changes while the page is open, so the hooks below keep their order.
  const { t } = useTranslation();
  const { me, loading, can } = useAuth();
  const [editing, setEditing] = useState(false);

  const setup = useQuery({
    queryKey: ["setup-status"],
    queryFn: async () => unwrap(await api.GET("/setup/status")),
    staleTime: 0,
  });
  const page = useQuery({
    queryKey: ["public-landing"],
    // no-cache: the answer may sit in the browser's cache for 10 seconds, and
    // the page right after a save must not be that copy.
    queryFn: async () => unwrap(await api.GET("/public/landing", { cache: "no-cache" })),
    refetchInterval: REFRESH_MS,
    placeholderData: keepPreviousData,
    staleTime: 0,
    retry: false,
  });
  const integrations = useIntegrations(!!me);

  if (setup.data?.needsSetup) return <Navigate to="/setup" replace />;

  const appName = page.data?.appName ?? t("common.appName");
  const settled = !loading && !setup.isLoading && !page.isLoading && !(me && integrations.isLoading);
  const rows = integrations.data ?? [];

  const body = () => {
    if (!settled) return <PageLoader className="py-16" />;
    if (!page.data) {
      return <ErrorState error={page.error} onRetry={() => void page.refetch()} />;
    }
    if (page.data.items.length === 0) {
      return <p className="text-fg-muted py-4 text-sm">{t("landing.empty")}</p>;
    }
    const tile = (entry: PublicTile) => <ResolvedTile key={entry.key} tile={entry} signedIn={!!me} rows={rows} />;
    const all = page.data.items.flatMap((item) => (item.tile ? [item.tile] : (item.tiles ?? [])));
    return (
      <div className="flex flex-col gap-4">
        <Greeting tiles={all} generatedAt={page.data.generatedAt} name={me?.user.displayName} />
        <Figures tiles={all} />
        <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(280px,22rem)]">
          <Availability tiles={all} generatedAt={page.data.generatedAt} />
          <Attention tiles={all} />
        </div>
        <div className={BOARD_GRID}>
          {page.data.items.map((item, index) => {
            if (item.type === "tile" && item.tile) return tile(item.tile);
            if (item.type === "divider") return <Divider key={index} title={item.title} />;
            return (
              <section key={index} className="col-span-full">
                <h2 className="text-fg mb-2 text-sm font-medium">{item.title}</h2>
                <div className={BOARD_GRID}>{item.tiles?.map(tile)}</div>
              </section>
            );
          })}
        </div>
      </div>
    );
  };

  // The rail floats beside the content, so the content leaves it room.
  const railRoom = me ? "2xl:pl-20" : undefined;

  const signIn = !me ? (
    <Link to="/login" className="glass-button">
      {t("landing.signIn")}
    </Link>
  ) : (
    <>
      {can(RES.settings, "configure") && (
        <Tooltip label={t("landing.edit")}>
          <Button variant="ghost" size="icon" aria-label={t("landing.edit")} onClick={() => setEditing(true)}>
            <Pencil strokeWidth={1.5} />
          </Button>
        </Tooltip>
      )}
      <Link to="/overview" className="glass-button glass-button-primary">
        {t("landing.open", { app: appName })}
      </Link>
    </>
  );

  // Editing is work on the layout itself, so it stays on the plain app surface.
  if (editing) {
    return (
      <div data-app-scroll className="bg-bg h-full overflow-y-auto">
        <header className="border-edge border-b">
          <div className={`${MAIN} flex h-12 items-center gap-2`}>
            <LogoMark />
            <span className="text-fg truncate text-base font-semibold">{appName}</span>
          </div>
        </header>
        <Suspense fallback={<PageLoader className="py-16" />}>
          <LandingEditor wrapClass={MAIN} onClose={() => setEditing(false)} />
        </Suspense>
      </div>
    );
  }

  return (
    <div data-app-scroll className={`${SCENE} h-full overflow-y-auto`}>
      {me && (
        <Pane role="navigation" aria-label={t("landing.board.shortcuts")} className="glass-round fixed top-1/2 left-4 z-20 hidden -translate-y-1/2 flex-col gap-1 p-1.5 2xl:flex">
          {RAIL.map(({ to, key, icon: Icon }) => (
            <Tooltip key={to} label={t(key)} side="right">
              <Link to={to} aria-label={t(key)} className="glass-rail-link">
                <Icon aria-hidden className="size-4" strokeWidth={1.75} />
              </Link>
            </Tooltip>
          ))}
        </Pane>
      )}
      <div className={cn(MAIN, railRoom, "sticky top-3 z-10 mt-3")}>
        <Pane role="banner" className="glass-round flex h-12 items-center gap-2 px-3">
          <Link to="/" className="flex min-w-0 items-center gap-2">
            <LogoMark />
            <span className="text-fg truncate text-base font-semibold">{appName}</span>
          </Link>
          {me && (
            <nav aria-label={t("landing.board.shortcuts")} className="mx-auto hidden items-center gap-1 md:flex">
              <Link to="/overview" className="glass-pill">{t("nav.overview")}</Link>
              <Link to="/systems" className="glass-pill">{t("nav.systems")}</Link>
              <Link to="/signals" className="glass-pill">{t("nav.signals")}</Link>
              <Link to="/tools" className="glass-pill">{t("nav.tools")}</Link>
            </nav>
          )}
          {!loading && <div className="ml-auto flex shrink-0 items-center gap-2 md:ml-0">{signIn}</div>}
        </Pane>
      </div>
      <main className={cn(MAIN, railRoom, "py-4")}>{body()}</main>
    </div>
  );
}

/**
 * The integrations list is what the server lets this person see, by the same
 * check every module uses, so a tile's row being there is what permission on
 * the module means. It is also where a signed-in person's derived address
 * comes from: the public answer only carries a service URL set by hand.
 */
function ResolvedTile({ tile, signedIn, rows }: { tile: PublicTile; signedIn: boolean; rows: Integration[] }) {
  const id = tile.key.startsWith("integration:") ? tile.key.slice("integration:".length) : null;
  const row = id ? rows.find((r) => r.id === id) : undefined;
  const serviceUrl = httpUrl(tile.serviceUrl) ?? (row ? httpUrl(systemWebUrl(row)) : null);
  return (
    <Tile
      tile={tile}
      targets={tileTargets({ modulePath: tile.modulePath, serviceUrl, signedIn, moduleAllowed: !!row })}
    />
  );
}
