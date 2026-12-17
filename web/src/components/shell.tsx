import { forwardRef, useEffect, useState, type AnchorHTMLAttributes } from "react";
import { Glass, TabBar } from "glisse";
import { Link, Navigate, Outlet, useRouterState } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Activity, BellRing, Boxes, CalendarDays, Cctv, ChartSpline, Container, Database, DatabaseBackup, Eye, FileClock, Gamepad2, HardDrive, Home, House, KeyRound, LogOut, Menu, Moon, Network, Pickaxe, Printer, Radio, Search, Server, ServerCog, Settings, Shield, ShieldCheck, Sparkles, Sun, Users, Waypoints, Wrench, X } from "lucide-react";
import { cn } from "@/lib/utils";
import { GLASS } from "@/lib/look";
import { useTheme } from "@/lib/theme";
import { useAuth } from "@/lib/auth";
import { useAgentLive } from "@/lib/live";
import { loginPath } from "@/lib/next";
import { RES } from "@/lib/perms";
import { AssistantWidget } from "./assistant-widget";
import { UnreadCount } from "./assistant-inbox";
import { useProactiveUnread } from "@/lib/assistant-inbox";
import { api, unwrap } from "@/lib/api";
import { MONITOR_TYPES, SYSTEMS_RES, monitorHome, systemTypeIcon, systemTypeLabel, useIntegrations, worstStatus } from "@/lib/systems";
import { useBackupsVisible } from "@/pages/backups/shared";
import { LogoMark, Wordmark } from "./logo";
import { NotificationsBell } from "./notifications";
import { LanguagePrompt, languagePromptPending } from "./language";
import { CommandPalette } from "./command-palette";
import { unlockBodyScrollHard } from "@/ui/dialog";
import { Avatar } from "@/ui/avatar";
import { StatusDot } from "@/ui/badge";
import { Kbd, PageLoader } from "@/ui/misc";
import { Button } from "@/ui/button";
import {
  Dropdown,
  DropdownContent,
  DropdownItem,
  DropdownSeparator,
  DropdownTrigger,
} from "@/ui/dropdown";

type NavItem = {
  to: string;
  label: string;
  icon: typeof Home;
  requires?: string;
  /** Unread count shown at the end of the entry. */
  badge?: number;
};

export function AppShell() {
  const { t } = useTranslation();
  const { me, loading, can, signOut } = useAuth();
  const [theme, setTheme] = useTheme();
  const [mobileNav, setMobileNav] = useState(false);
  // One-time language prompt for accounts that never picked (shown in
  // English; choosing applies instantly).
  const [langPrompt, setLangPrompt] = useState(languagePromptPending);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const pathname = useRouterState({ select: (s) => s.location.pathname });

  // Whatever the assistant just did lands on the page you are looking at,
  // whichever page that is — see useAgentLive.
  useAgentLive();

  // Close the mobile drawer on navigation.
  useEffect(() => setMobileNav(false), [pathname]);

  // Failsafe: a dialog that unmounted without releasing the scroll lock (or
  // any third-party lock that leaked) must never leave the app unscrollable.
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

  // Every hook must run on every render — these sit above the loading/auth
  // returns (Rules of Hooks) and gate their fetches on a signed-in session
  // instead of being skipped.
  // Backups has no client-side grant shortcut — the entry hides when the
  // server answers the targets probe with a 403.
  const backupsVisible = useBackupsVisible(!!me);
  const assistantState = useQuery({
    queryKey: ["assistant"],
    queryFn: async () => unwrap(await api.GET("/assistant")),
    enabled: !!me,
  });
  const assistantVisible = Boolean(
    assistantState.data && (assistantState.data.enabled || assistantState.data.canConfigure),
  );
  // Messages the assistant started that are still unread.
  const assistantUnread = useProactiveUnread(Boolean(me && assistantState.data?.enabled));
  // Connected systems the user may see — the server filters by permission.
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

  const mainNav: NavItem[] = [
    { to: "/overview", label: t("nav.overview"), icon: Home },
    // The assistant entry appears when it's enabled, or for admins who
    // could enable it.
    ...(assistantVisible ? [{ to: "/assistant", label: t("nav.assistant"), icon: Sparkles, badge: assistantUnread }] : []),
    { to: "/health", label: t("nav.health"), icon: Activity, requires: RES.health },
    // Signals are a shared stream, but an admin can hide the surface for a role
    // or a specific user; hidden accounts don't get the nav entry.
    ...(me?.signalsHidden ? [] : [{ to: "/signals", label: t("nav.signals"), icon: Radio }]),
    { to: "/calendar", label: t("nav.calendar"), icon: CalendarDays },
    { to: "/tools", label: t("nav.tools"), icon: Wrench },
    // History and Alerts are visible to everyone — their contents are already
    // permission-filtered server-side.
    { to: "/history", label: t("nav.history"), icon: ChartSpline },
    { to: "/alerts", label: t("nav.alerts"), icon: BellRing },
    ...(backupsVisible
      ? [{ to: "/backups", label: t("nav.backups"), icon: DatabaseBackup }]
      : []),
  ];
  const adminNav: NavItem[] = [
    { to: "/admin/users", label: t("nav.users"), icon: Users, requires: RES.users },
    { to: "/admin/roles", label: t("nav.roles"), icon: Shield, requires: RES.roles },
    { to: "/admin/audit", label: t("nav.audit"), icon: FileClock, requires: RES.audit },
    { to: "/admin/settings", label: t("nav.settings"), icon: Settings, requires: RES.settings },
  ];

  const visible = (items: NavItem[]) => items.filter((i) => !i.requires || can(i.requires));
  const adminVisible = visible(adminNav);

  // One SYSTEMS entry per type present — the dot aggregates the worst
  // instance status. Types with no unified module link straight to the
  // instance when there is exactly one, else to the per-type landing.
  const rows = (integrations.data ?? []).filter((row) => row.enabled);
  const pveRows = rows.filter((row) => row.type === "proxmox");
  const dockerRows = rows.filter((row) => row.type === "docker");
  const dnsRows = rows.filter((row) => row.type === "pihole" || row.type === "adguard");
  const dbRows = rows.filter((row) => row.type === "mysql" || row.type === "mongodb");
  const haRows = rows.filter((row) => row.type === "homeassistant");
  const mcRows = rows.filter((row) => row.type === "minecraft");
  const ampRows = rows.filter((row) => row.type === "amp");
  const tsRows = rows.filter((row) => row.type === "tailscale");
  const caddyRows = rows.filter((row) => row.type === "caddy");
  const nvrRows = rows.filter((row) => row.type === "aperture");
  const moonrakerRows = rows.filter((row) => row.type === "moonraker");
  const truenasRows = rows.filter((row) => row.type === "truenas");
  const ppRows = rows.filter((row) => row.type === "patchpilot");
  const systemsVisible = (integrations.data ?? []).length > 0 || can(SYSTEMS_RES, "configure");
  const sshVisible = can("system/ssh", "view");

  type TypeEntry = NavItem & { status: string; prefix: string };
  const typeEntries: TypeEntry[] = [
    ...(pveRows.length > 0
      ? [{
          to: pveRows.length === 1 ? `/pve/${pveRows[0].id}` : "/pve",
          label: t("systems.types.proxmox"),
          icon: Server,
          status: worstStatus(pveRows),
          prefix: "/pve",
        }]
      : []),
    ...(dockerRows.length > 0
      ? [{
          to: "/docker",
          label: t("systems.types.docker"),
          icon: Container,
          status: worstStatus(dockerRows),
          prefix: "/docker",
        }]
      : []),
    ...(dnsRows.length > 0
      ? [{
          to: "/dns",
          label: t("dns.title"),
          icon: ShieldCheck,
          status: worstStatus(dnsRows),
          prefix: "/dns",
        }]
      : []),
    ...(dbRows.length > 0
      ? [{
          to: "/db",
          label: t("db.title"),
          icon: Database,
          status: worstStatus(dbRows),
          prefix: "/db",
        }]
      : []),
    ...(haRows.length > 0
      ? [{
          to: haRows.length === 1 ? `/ha/${haRows[0].id}` : "/ha",
          label: t("systems.types.homeassistant"),
          icon: House,
          status: worstStatus(haRows),
          prefix: "/ha",
        }]
      : []),
    ...(mcRows.length > 0
      ? [{
          to: mcRows.length === 1 ? `/mc/${mcRows[0].id}` : "/mc",
          label: t("systems.types.minecraft"),
          icon: Pickaxe,
          status: worstStatus(mcRows),
          prefix: "/mc",
        }]
      : []),
    ...(ampRows.length > 0
      ? [{
          to: ampRows.length === 1 ? `/amp/${ampRows[0].id}` : "/amp",
          label: t("systems.types.amp"),
          icon: Gamepad2,
          status: worstStatus(ampRows),
          prefix: "/amp",
        }]
      : []),
    ...(tsRows.length > 0
      ? [{
          to: tsRows.length === 1 ? `/ts/${tsRows[0].id}` : "/ts",
          label: t("systems.types.tailscale"),
          icon: Network,
          status: worstStatus(tsRows),
          prefix: "/ts",
        }]
      : []),
    ...(caddyRows.length > 0
      ? [{
          to: caddyRows.length === 1 ? `/caddy/${caddyRows[0].id}` : "/caddy",
          label: t("systems.types.caddy"),
          icon: Waypoints,
          status: worstStatus(caddyRows),
          prefix: "/caddy",
        }]
      : []),
    ...(nvrRows.length > 0
      ? [{
          to: nvrRows.length === 1 ? `/nvr/${nvrRows[0].id}` : "/nvr",
          label: t("systems.types.aperture"),
          icon: Cctv,
          status: worstStatus(nvrRows),
          prefix: "/nvr",
        }]
      : []),
    ...(moonrakerRows.length > 0
      ? [{
          to: moonrakerRows.length === 1 ? `/moonraker/${moonrakerRows[0].id}` : "/moonraker",
          label: t("systems.types.moonraker"),
          icon: Printer,
          status: worstStatus(moonrakerRows),
          prefix: "/moonraker",
        }]
      : []),
    ...(truenasRows.length > 0
      ? [{
          to: truenasRows.length === 1 ? `/truenas/${truenasRows[0].id}` : "/truenas",
          label: t("systems.types.truenas"),
          icon: HardDrive,
          status: worstStatus(truenasRows),
          prefix: "/truenas",
        }]
      : []),
    ...(ppRows.length > 0
      ? [{
          to: ppRows.length === 1 ? `/patchpilot/${ppRows[0].id}` : "/patchpilot",
          label: t("systems.types.patchpilot"),
          icon: ServerCog,
          status: worstStatus(ppRows),
          prefix: "/patchpilot",
        }]
      : []),
    ...MONITOR_TYPES.flatMap((type) => {
      const list = rows.filter((row) => row.type === type);
      if (list.length === 0) return [];
      return [{
        to: monitorHome(type, list),
        label: systemTypeLabel(t, type),
        icon: systemTypeIcon(type),
        status: worstStatus(list),
        prefix: `/${type}`,
      }];
    }),
  ];

  const initials = me.user.displayName
    .split(/\s+/)
    .map((w) => w[0])
    .slice(0, 2)
    .join("")
    .toUpperCase();

  const sidebar = (
    <div className="flex h-full flex-col">
      <Link to="/" className="flex h-12 items-center gap-2 px-4">
        <LogoMark />
        <Wordmark />
      </Link>

      <nav className="flex-1 space-y-4 overflow-y-auto px-2 py-2">
        <div className="space-y-px">
          {visible(mainNav).map((item) => (
            <SidebarLink
              key={item.to}
              item={item}
              // Stay highlighted on sub-routes too (e.g. /tools/subnet keeps
              // Utilities lit).
              active={pathname === item.to || pathname.startsWith(item.to + "/")}
            />
          ))}
        </div>
        {typeEntries.length > 0 && (
          <div>
            <p className="text-fg-subtle mb-1 px-2 text-xs">{t("nav.systems")}</p>
            <div className="space-y-px">
              {typeEntries.map((entry) => (
                <SidebarLink
                  key={entry.prefix}
                  item={entry}
                  active={pathname.startsWith(entry.prefix)}
                  status={entry.status}
                />
              ))}
            </div>
          </div>
        )}
        {(adminVisible.length > 0 || systemsVisible) && (
          <div>
            <p className="text-fg-subtle mb-1 px-2 text-xs">{t("nav.administration")}</p>
            <div className="space-y-px">
              {systemsVisible && (
                <SidebarLink
                  item={{ to: "/systems", label: t("nav.systems"), icon: Boxes }}
                  active={pathname.startsWith("/systems")}
                />
              )}
              {sshVisible && (
                <SidebarLink
                  item={{ to: "/ssh-hosts", label: t("nav.sshHosts"), icon: ServerCog }}
                  active={pathname.startsWith("/ssh-hosts")}
                />
              )}
              {adminVisible.map((item) => (
                <SidebarLink key={item.to} item={item} active={pathname.startsWith(item.to)} />
              ))}
            </div>
          </div>
        )}
      </nav>

      <div className="border-edge border-t p-2">
        <Dropdown>
          <DropdownTrigger asChild>
            <button className="hover:bg-surface-hover flex w-full cursor-pointer items-center gap-2 rounded-md p-1 text-left transition-colors">
              <Avatar initials={initials || "?"} />
              <span className="min-w-0 flex-1">
                <span className="text-fg block truncate text-sm font-medium">{me.user.displayName}</span>
                <span className="text-fg-subtle block truncate text-xs">{me.user.username}</span>
              </span>
            </button>
          </DropdownTrigger>
          <DropdownContent side="top" align="start" className="w-56">
            <DropdownItem asChild>
              <Link to="/account">
                <KeyRound className="size-4" />
                {t("nav.account")}
              </Link>
            </DropdownItem>
            {/* Liquid Glass is dark only. */}
            {!GLASS && (
              <DropdownItem onSelect={() => setTheme(theme === "dark" ? "light" : "dark")}>
                {theme === "dark" ? <Sun className="size-4" /> : <Moon className="size-4" />}
                {theme === "dark" ? t("theme.light") : t("theme.dark")}
              </DropdownItem>
            )}
            <DropdownSeparator />
            <DropdownItem destructive onSelect={() => void signOut()}>
              <LogOut className="size-4" />
              {t("nav.signOut")}
            </DropdownItem>
          </DropdownContent>
        </Dropdown>
      </div>
    </div>
  );

  return (
    <div className="bg-bg flex h-full">
      {/* Desktop sidebar */}
      {GLASS ? (
        <Glass role="complementary" className="hh-sidebar fixed inset-y-0 left-0 z-30 hidden w-56 lg:block">
          {sidebar}
        </Glass>
      ) : (
        <aside className="border-edge bg-surface fixed inset-y-0 left-0 z-30 hidden w-56 border-r lg:block">{sidebar}</aside>
      )}

      {/* Mobile drawer */}
      {mobileNav && (
        <div className="fixed inset-0 z-40 lg:hidden">
          <div
            className="bg-scrim absolute inset-0 animate-[hh-fade-in_120ms_var(--ease-out-quick)]"
            onClick={() => setMobileNav(false)}
          />
          <Pane
            role="complementary"
            className={cn(
              GLASS ? "hh-drawer" : "bg-surface",
              "shadow-overlay absolute inset-y-0 left-0 w-64 animate-[hh-slide-up_120ms_var(--ease-out-quick)]",
            )}
          >
            <button
              className="interactive-muted absolute top-2.5 right-2 flex size-7 cursor-pointer items-center justify-center"
              onClick={() => setMobileNav(false)}
              aria-label={t("common.close")}
            >
              <X className="size-4" />
            </button>
            {sidebar}
          </Pane>
        </div>
      )}

      <div className="flex h-full min-h-0 w-full flex-col lg:pl-56">
        {me.viewAsRoleId && <ViewAsBanner roleId={me.viewAsRoleId} />}

        <Pane
          role="banner"
          className={cn(
            GLASS ? "hh-topbar" : "border-edge bg-bg border-b",
            "sticky top-0 z-20 flex h-12 shrink-0 items-center gap-2 px-4",
          )}
        >
          <button
            className="interactive-muted flex size-8 cursor-pointer items-center justify-center lg:hidden"
            onClick={() => setMobileNav(true)}
            aria-label={t("nav.menu")}
          >
            <Menu className="size-4" />
          </button>

          <button
            onClick={() => setPaletteOpen(true)}
            className="hh-field border-edge bg-surface text-fg-subtle hover:border-edge-strong hover:text-fg-muted ml-auto flex h-8 w-full max-w-64 cursor-pointer items-center gap-2 rounded-md border px-2.5 text-sm transition-colors"
          >
            <Search className="size-4" />
            <span className="flex-1 text-left">{t("common.search")}</span>
            <Kbd>⌘K</Kbd>
          </button>

          <NotificationsBell />
        </Pane>

        {/* The app owns its scroll container instead of relying on document
            scroll: that kept breaking in ways that survived a reload, and a
            dedicated container is deterministic (and lets dialogs freeze the
            background by locking exactly this element). */}
        <main data-app-scroll className={cn("min-h-0 w-full flex-1 overflow-y-auto p-4 sm:px-6", GLASS && "pb-24 lg:pb-4")}>
          <Outlet />
          <AssistantWidget />
        </main>
      </div>

      {GLASS && <MobileTabs />}

      <CommandPalette open={paletteOpen} onOpenChange={setPaletteOpen} />
    </div>
  );
}

/** A Glisse pane in the glass look; a plain box in the classic one. */
const Pane = GLASS ? Glass : "div";

// TabBar links by href; the router links by `to`.
const RouterLink = forwardRef<HTMLAnchorElement, AnchorHTMLAttributes<HTMLAnchorElement>>(({ href, ...props }, ref) => (
  <Link ref={ref} to={href ?? "/"} {...props} />
));
RouterLink.displayName = "RouterLink";

/** On a phone the four places people go most sit in an iOS tab bar. */
function MobileTabs() {
  const { t } = useTranslation();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const tabs = [
    { value: "/overview", label: t("nav.overview"), icon: <Home className="size-5" /> },
    { value: "/systems", label: t("nav.systems"), icon: <Boxes className="size-5" /> },
    { value: "/signals", label: t("nav.signals"), icon: <Radio className="size-5" /> },
    { value: "/tools", label: t("nav.tools"), icon: <Wrench className="size-5" /> },
  ];
  const current = tabs.find((tab) => pathname === tab.value || pathname.startsWith(`${tab.value}/`))?.value ?? null;
  return (
    <nav aria-label={t("nav.menu")} className="hh-tabs fixed inset-x-0 bottom-3 z-30 flex justify-center lg:hidden">
      <TabBar aria-label={t("nav.menu")} value={current} link={RouterLink} items={tabs.map((tab) => ({ ...tab, href: tab.value }))} />
    </nav>
  );
}

/**
 * Sends a signed-out visitor to sign in and back. The address is read once: the
 * location moves to /login while the shell is still mounted, and reading it
 * again would wrap the login page in its own next, without end.
 */
export function LoginBounce() {
  const [target] = useState(() => loginPath(window.location.pathname + window.location.search));
  return <Navigate to="/login" href={target} replace />;
}

function SidebarLink({
  item,
  active,
  status,
}: {
  item: NavItem;
  active: boolean;
  status?: string;
}) {
  const Icon = item.icon;
  return (
    <Link
      to={item.to}
      className={cn(
        "flex h-8 items-center gap-2 rounded-md px-2 text-sm transition-colors",
        active
          ? "bg-accent-soft text-accent-soft-fg font-medium"
          : "text-fg-muted hover:bg-surface-hover hover:text-fg",
      )}
    >
      <Icon className="size-4 shrink-0" />
      <span className="min-w-0 flex-1 truncate">{item.label}</span>
      <UnreadCount count={item.badge ?? 0} />
      {status && status !== "connected" && (
        <StatusDot size="sm" tone={status === "degraded" || status === "connecting" ? "warning" : "danger"} />
      )}
    </Link>
  );
}

/** Banner shown while an admin previews the app as a role. */
export function ViewAsBanner({ roleId }: { roleId: string }) {
  const { t } = useTranslation();
  const { refresh } = useAuth();
  const queryClient = useQueryClient();

  const exit = useMutation({
    mutationFn: async () => unwrap(await api.PUT("/auth/view-as", { body: { roleId: null } })),
    onSuccess: async () => {
      queryClient.clear();
      await refresh();
    },
  });

  // The role name isn't in Me; show the persisted label if the roles query is
  // cached, else a generic label. Admins arrive here from the roles page.
  const cachedRoles = queryClient.getQueryData<{ id: string; name: string }[]>(["roles"]);
  const roleName = cachedRoles?.find((r) => r.id === roleId)?.name ?? roleId.slice(0, 8);

  return (
    <div className="bg-warning-soft text-warning-soft-fg flex items-center justify-center gap-3 px-4 py-1 text-sm font-medium">
      <Eye className="size-4" />
      {t("viewAs.banner", { role: roleName })}
      <Button size="sm" variant="secondary" loading={exit.isPending} onClick={() => exit.mutate()}>
        {t("viewAs.exit")}
      </Button>
    </div>
  );
}
