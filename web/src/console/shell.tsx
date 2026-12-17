import { useEffect, useState } from "react";
import { Link, Navigate, Outlet, useRouterState } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { ChevronDown, KeyRound, LogOut, Menu, Search, X } from "lucide-react";
import { cn } from "@/lib/utils";
import { useAuth } from "@/lib/auth";
import { useAgentLive } from "@/lib/live";
import { RES } from "@/lib/perms";
import { api, unwrap } from "@/lib/api";
import { SYSTEMS_RES, useIntegrations, worstStatus } from "@/lib/systems";
import { useBackupsVisible } from "@/pages/backups/shared";
import { AssistantWidget } from "@/components/assistant-widget";
import { useProactiveUnread } from "@/lib/assistant-inbox";
import { NotificationsBell } from "@/components/notifications";
import { LanguagePrompt, languagePromptPending } from "@/components/language";
import { CommandPalette } from "@/components/command-palette";
import { LoginBounce, ViewAsBanner } from "@/components/shell";
import { unlockBodyScrollHard } from "@/ui/dialog";
import { PageLoader } from "@/ui/misc";
import { Tooltip } from "@/ui/tooltip";
import {
  Dropdown,
  DropdownContent,
  DropdownItem,
  DropdownSeparator,
  DropdownTrigger,
} from "@/ui/dropdown";
import {
  APPS,
  CONSOLE_RAIL,
  appFor,
  railActive,
  type AppId,
  type RailGates,
  type RailItem,
} from "./apps";
import { StatusDot } from "./ui";

const LAST_APP = "hh-console-app";

/** Pages that lay themselves out edge to edge (filter sidebars, video walls). */
const BARE = [
  "/overview",
  "/devices",
  "/workloads",
  "/updates",
  "/logs",
  "/alerts",
  "/systems",
  "/admin/users",
  "/admin/roles",
  "/admin/settings",
  "/protect",
  "/network",
];

function isBare(pathname: string) {
  return BARE.some((p) => pathname === p || pathname.startsWith(p + "/"));
}

/**
 * ConsoleShell is HomeHub as a UniFi OS console: a 56px header with the
 * console name and the app switcher, a 56px icon rail with the app's pages on
 * top and the console's own pages at the foot, and the page beside it.
 *
 * It keeps every duty of the classic shell: sign-in gate, password change,
 * language prompt, view-as banner, command palette, assistant and live updates.
 */
export function ConsoleShell() {
  const { t } = useTranslation();
  const { me, loading, can } = useAuth();
  const [langPrompt, setLangPrompt] = useState(languagePromptPending);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [sheetOpen, setSheetOpen] = useState(false);
  const pathname = useRouterState({ select: (s) => s.location.pathname });

  useAgentLive();

  useEffect(() => {
    unlockBodyScrollHard();
  }, [pathname]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setPaletteOpen((v) => !v);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  // The console's own pages keep the rail of the app you came from, as UniFi does.
  const routeApp = appFor(pathname);
  const [lastApp, setLastApp] = useState<AppId>(() => {
    try {
      const v = sessionStorage.getItem(LAST_APP);
      return v === "protect" || v === "home" || v === "network" ? v : "systems";
    } catch {
      return "systems";
    }
  });
  useEffect(() => {
    if (!routeApp) return;
    setLastApp(routeApp);
    try {
      sessionStorage.setItem(LAST_APP, routeApp);
    } catch {
      /* private mode */
    }
  }, [routeApp]);
  const appId = routeApp ?? lastApp;

  const backupsVisible = useBackupsVisible(!!me);
  const assistantState = useQuery({
    queryKey: ["assistant"],
    queryFn: async () => unwrap(await api.GET("/assistant")),
    enabled: !!me,
  });
  const integrations = useIntegrations(!!me);

  if (loading) {
    return (
      <div className="bg-bg flex min-h-full items-center justify-center">
        <PageLoader />
      </div>
    );
  }
  if (!me) return <LoginBounce />;
  if (me.user.mustChangePassword) return <Navigate to="/change-password" />;
  if (langPrompt) {
    return (
      <div className="bg-bg min-h-full">
        <LanguagePrompt onDone={() => setLangPrompt(false)} />
      </div>
    );
  }

  const rows = (integrations.data ?? []).filter((row) => row.enabled);
  const has = (type: string) => rows.some((row) => row.type === type);
  const gates: RailGates = {
    assistant: Boolean(
      assistantState.data &&
      (assistantState.data.enabled || assistantState.data.canConfigure),
    ),
    backups: backupsVisible,
    health: can(RES.health),
    homeassistant: has("homeassistant"),
    moonraker: has("moonraker"),
    minecraft: has("minecraft"),
    amp: has("amp"),
    aperture: has("aperture"),
    switchui: has("switchui"),
    settings: can(RES.settings),
    users: can(RES.users),
    audit: can(RES.audit),
    systems:
      (integrations.data ?? []).length > 0 || can(SYSTEMS_RES, "configure"),
    signals: !me.signalsHidden,
  };
  const visible = (items: RailItem[]) =>
    items.filter((i) => !i.when || gates[i.when]);
  const app = APPS.find((a) => a.id === appId) ?? APPS[0];
  const health = worstStatus(rows);
  // What the phone header names: the page you are on, else the app.
  const here = [...visible(app.rail), ...visible(CONSOLE_RAIL)].find((i) =>
    railActive(i, pathname),
  );
  const hereLabel = here
    ? t(`console.shell.rail.${here.label}`)
    : t(`console.shell.apps.${app.label}`);

  return (
    <div className="bg-ink-900 flex h-full flex-col">
      <header className="bg-ink-700 relative flex h-14 shrink-0 items-stretch pr-2 sm:pr-3">
        <ConsoleSwitcher status={health} />
        {/* Phones: the page's name, a tap opens every page and app. The app
            icons are in that sheet; four unlabeled icons said nothing. */}
        <button
          type="button"
          onClick={() => setSheetOpen((v) => !v)}
          aria-expanded={sheetOpen}
          className="text-fg flex min-w-0 cursor-pointer items-center gap-1.5 px-3 text-[15px] font-semibold sm:hidden"
        >
          <span className="truncate">{hereLabel}</span>
          <ChevronDown
            className={cn(
              "text-fg-faint size-4 shrink-0 transition-transform",
              sheetOpen && "rotate-180",
            )}
          />
        </button>
        <nav
          aria-label={t("console.shell.apps.label")}
          className="flex items-stretch max-sm:hidden"
        >
          {APPS.filter(
            (a) =>
              (a.id !== "protect" || gates.aperture) &&
              (a.id !== "network" || gates.switchui),
          ).map((a) => {
            const Icon = a.icon;
            const active = a.id === appId;
            if (active) {
              return (
                <Link
                  key={a.id}
                  to={a.home}
                  aria-current="page"
                  aria-label={t(`console.shell.apps.${a.label}`)}
                  className="bg-ink-900 text-brand flex items-center gap-2 px-3 text-[15px] font-medium sm:px-4 lg:px-5"
                >
                  <Icon className="size-5" />
                  <span className="max-sm:hidden">
                    {t(`console.shell.apps.${a.label}`)}
                  </span>
                </Link>
              );
            }
            return (
              <Tooltip
                key={a.id}
                label={t(`console.shell.apps.${a.label}`)}
                side="bottom"
              >
                <Link
                  to={a.home}
                  aria-label={t(`console.shell.apps.${a.label}`)}
                  className="text-fg-muted hover:text-fg flex w-11 items-center justify-center transition-colors sm:w-12"
                >
                  <Icon className="size-5" />
                </Link>
              </Tooltip>
            );
          })}
        </nav>
        <span className="text-fg/40 pointer-events-none absolute inset-x-0 top-0 hidden h-14 items-center justify-center text-[15px] font-semibold tracking-[0.02em] md:flex">
          HomeHub
        </span>
        <div className="relative ml-auto flex items-center gap-1 sm:gap-2">
          <button
            type="button"
            onClick={() => setPaletteOpen(true)}
            aria-label={t("common.search")}
            className="text-fg-muted hover:text-fg flex size-8 cursor-pointer items-center justify-center rounded-md transition-colors hover:bg-white/[0.06]"
          >
            <Search className="size-[18px]" />
          </button>
          <NotificationsBell />
          <AccountMenu />
        </div>
      </header>

      {me.viewAsRoleId && <ViewAsBanner roleId={me.viewAsRoleId} />}

      <div className="flex min-h-0 flex-1">
        <nav
          aria-label={t("console.shell.rail.label")}
          className="border-line hidden w-14 shrink-0 flex-col items-center gap-3 border-r py-3 lg:flex"
        >
          {visible(app.rail).map((item) => (
            <RailLink
              key={item.to}
              item={item}
              active={railActive(item, pathname)}
            />
          ))}
          <div className="mt-auto flex flex-col items-center gap-3">
            <span className="bg-line mb-1 h-px w-6" />
            {visible(CONSOLE_RAIL).map((item) => (
              <RailLink
                key={item.to}
                item={item}
                active={railActive(item, pathname)}
              />
            ))}
          </div>
        </nav>

        <main
          data-app-scroll
          className={cn(
            "min-h-0 min-w-0 flex-1 overflow-y-auto",
            !isBare(pathname) && "px-4 py-4 lg:px-5",
            // Last, so a page's own padding cannot undo it: the end of every
            // page stays clear of the bottom bar on phones.
            !isBare(pathname)
              ? "pb-[calc(3.5rem+1rem+env(safe-area-inset-bottom))] lg:pb-4"
              : "pb-[calc(3.5rem+env(safe-area-inset-bottom))] lg:pb-0",
          )}
        >
          <Outlet />
          <AssistantWidget />
        </main>
      </div>

      <MobileBar
        items={visible(app.rail)}
        console={visible(CONSOLE_RAIL)}
        apps={APPS.filter(
          (a) =>
            (a.id !== "protect" || gates.aperture) &&
            (a.id !== "network" || gates.switchui),
        )}
        appId={appId}
        pathname={pathname}
        open={sheetOpen}
        setOpen={setSheetOpen}
      />
      <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} />
    </div>
  );
}

function RailLink({ item, active }: { item: RailItem; active: boolean }) {
  const { t } = useTranslation();
  const Icon = item.icon;
  const label = t(`console.shell.rail.${item.label}`);
  return (
    <Tooltip label={label} side="right">
      <Link
        to={item.to}
        aria-label={label}
        aria-current={active ? "page" : undefined}
        className={cn("u-nav-item relative", active && "is-active")}
      >
        <Icon className="size-[19px]" />
        {item.to === "/assistant" && <AssistantUnreadDot className="top-1.5 right-1.5" />}
      </Link>
    </Tooltip>
  );
}

/** The assistant entry's mark while a message it started is unread. */
function AssistantUnreadDot({ className }: { className?: string }) {
  const { t } = useTranslation();
  const unread = useProactiveUnread();
  if (unread === 0) return null;
  return (
    <span
      role="status"
      aria-label={t("assistantHub.inbox.unread", { count: unread })}
      className={cn("bg-brand-solid ring-ink-900 absolute size-2 rounded-full ring-2", className)}
    />
  );
}

/** The console's name with its health dot, as UniFi shows the gateway. */
function ConsoleSwitcher({ status }: { status: string }) {
  const tone =
    status === "connected" || status === ""
      ? "ok"
      : status === "degraded" || status === "connecting"
        ? "warn"
        : "bad";
  return (
    <Link
      to="/"
      aria-label="HomeHub"
      className="border-ink-650 text-fg hover:bg-ink-650 flex items-center gap-2 border-r px-3 text-[13px] transition-colors sm:px-4 lg:pl-5"
    >
      <StatusDot tone={tone} />
      <span className="max-sm:hidden">HomeHub</span>
      <ChevronDown className="text-fg-faint size-3.5 max-sm:hidden" />
    </Link>
  );
}

function AccountMenu() {
  const { t } = useTranslation();
  const { me, signOut } = useAuth();
  if (!me) return null;
  const initials = me.user.displayName
    .split(/\s+/)
    .map((w) => w[0])
    .slice(0, 2)
    .join("")
    .toUpperCase();
  return (
    <Dropdown>
      <DropdownTrigger asChild>
        <button
          type="button"
          aria-label={me.user.displayName}
          className="bg-brand-solid flex size-7 cursor-pointer items-center justify-center rounded-md text-[11px] font-semibold text-white"
        >
          {initials || "?"}
        </button>
      </DropdownTrigger>
      <DropdownContent align="end" className="w-60">
        <div className="px-3 py-2">
          <p className="text-fg truncate text-sm font-medium">
            {me.user.displayName}
          </p>
          <p className="text-fg-faint truncate text-xs">{me.user.username}</p>
        </div>
        <DropdownSeparator />
        <DropdownItem asChild>
          <Link to="/account">
            <KeyRound className="size-4" />
            {t("nav.account")}
          </Link>
        </DropdownItem>
        <DropdownSeparator />
        <DropdownItem destructive onSelect={() => void signOut()}>
          <LogOut className="size-4" />
          {t("nav.signOut")}
        </DropdownItem>
      </DropdownContent>
    </Dropdown>
  );
}

/**
 * Below the desktop break the rail becomes a bottom bar, as in the UniFi apps:
 * the app's first four pages and More, which opens every page of the app, the
 * other apps and the console's own pages, so nothing is out of reach on a phone.
 */
function MobileBar({
  items,
  console: consoleItems,
  apps,
  appId,
  pathname,
  open,
  setOpen,
}: {
  items: RailItem[];
  console: RailItem[];
  apps: typeof APPS;
  appId: AppId;
  pathname: string;
  open: boolean;
  setOpen: (v: boolean | ((v: boolean) => boolean)) => void;
}) {
  const { t } = useTranslation();
  useEffect(() => setOpen(false), [pathname, setOpen]);
  // The bar shows the app's first four pages, except that the page you are on
  // takes the fourth place when it is further down: the bar always shows
  // where you are, not just "More".
  const current = [...items, ...consoleItems].find((i) =>
    railActive(i, pathname),
  );
  const first = items.slice(0, 4);
  const shown =
    !current || first.includes(current)
      ? first
      : [...items.slice(0, 3), current];
  const moreActive = !shown.some((i) => railActive(i, pathname));
  const tile = (item: RailItem) => {
    const Icon = item.icon;
    const active = railActive(item, pathname);
    return (
      <Link
        key={item.to}
        to={item.to}
        onClick={() => setOpen(false)}
        aria-current={active ? "page" : undefined}
        className={cn(
          "flex min-h-11 items-center gap-3 rounded-md px-3 text-sm transition-colors",
          active ? "bg-brand/10 text-brand" : "text-fg hover:bg-white/[0.05]",
        )}
      >
        <Icon className="size-[18px] shrink-0" />
        <span className="truncate">
          {t(`console.shell.rail.${item.label}`)}
        </span>
      </Link>
    );
  };
  return (
    <>
      {open && (
        <div
          className="fixed inset-0 z-30 lg:hidden"
          onClick={() => setOpen(false)}
        >
          <div className="bg-scrim absolute inset-0" />
          <div
            role="dialog"
            aria-label={t("console.shell.rail.more")}
            onClick={(e) => e.stopPropagation()}
            className="bg-ink-800 border-line absolute inset-x-0 bottom-[calc(52px+env(safe-area-inset-bottom))] max-h-[calc(100dvh-52px-56px-env(safe-area-inset-bottom))] overflow-y-auto rounded-t-xl border-t px-3 pt-2 pb-3 shadow-overlay"
          >
            <div className="flex items-center justify-between px-1 py-1">
              <span className="text-fg-faint text-[11px] font-medium tracking-wide uppercase">
                {t("console.shell.rail.label")}
              </span>
              <button
                type="button"
                onClick={() => setOpen(false)}
                aria-label={t("common.close")}
                className="text-fg-muted hover:text-fg flex size-9 cursor-pointer items-center justify-center rounded-md"
              >
                <X className="size-4" />
              </button>
            </div>
            <div className="grid grid-cols-2 gap-1">{items.map(tile)}</div>
            {apps.length > 1 && (
              <>
                <p className="text-fg-faint mt-3 px-1 pb-1 text-[11px] font-medium tracking-wide uppercase">
                  {t("console.shell.apps.label")}
                </p>
                <div className="grid grid-cols-2 gap-1">
                  {apps.map((a) => {
                    const Icon = a.icon;
                    const active = a.id === appId;
                    return (
                      <Link
                        key={a.id}
                        to={a.home}
                        onClick={() => setOpen(false)}
                        className={cn(
                          "flex min-h-11 items-center gap-3 rounded-md px-3 text-sm transition-colors",
                          active
                            ? "bg-brand/10 text-brand"
                            : "text-fg hover:bg-white/[0.05]",
                        )}
                      >
                        <Icon className="size-[18px] shrink-0" />
                        <span className="truncate">
                          {t(`console.shell.apps.${a.label}`)}
                        </span>
                      </Link>
                    );
                  })}
                </div>
              </>
            )}
            {consoleItems.length > 0 && (
              <>
                <p className="text-fg-faint mt-3 px-1 pb-1 text-[11px] font-medium tracking-wide uppercase">
                  {t("console.shell.rail.console")}
                </p>
                <div className="grid grid-cols-2 gap-1">
                  {consoleItems.map(tile)}
                </div>
              </>
            )}
          </div>
        </div>
      )}
      <nav
        aria-label={t("console.shell.rail.label")}
        className="bg-ink-900 border-line fixed inset-x-0 bottom-0 z-30 flex h-[calc(52px+env(safe-area-inset-bottom))] items-stretch border-t pb-[env(safe-area-inset-bottom)] lg:hidden"
      >
        {shown.map((item) => {
          const Icon = item.icon;
          const active = !open && railActive(item, pathname);
          return (
            <Link
              key={item.to}
              to={item.to}
              className={cn(
                "flex min-w-0 flex-1 flex-col items-center justify-center gap-0.5 text-[10px]",
                active ? "text-brand" : "text-fg-muted",
              )}
            >
              <span className="relative">
                <Icon className="size-5" />
                {item.to === "/assistant" && <AssistantUnreadDot className="-top-0.5 -right-1" />}
              </span>
              <span className="max-w-full truncate px-0.5">
                {t(`console.shell.rail.${item.label}`)}
              </span>
            </Link>
          );
        })}
        <button
          type="button"
          onClick={() => setOpen((v) => !v)}
          aria-expanded={open}
          className={cn(
            "flex min-w-0 flex-1 cursor-pointer flex-col items-center justify-center gap-0.5 text-[10px]",
            open || moreActive ? "text-brand" : "text-fg-muted",
          )}
        >
          <Menu className="size-5" />
          {t("console.shell.rail.more")}
        </button>
      </nav>
    </>
  );
}
