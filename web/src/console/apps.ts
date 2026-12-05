import {
  Activity,
  BellRing,
  Boxes,
  CalendarDays,
  Cctv,
  ChartSpline,
  CircleArrowUp,
  Clock3,
  Container,
  DatabaseBackup,
  Gamepad2,
  Gauge,
  Layers,
  MonitorSmartphone,
  Network,
  Workflow,
  House,
  LayoutDashboard,
  LayoutGrid,
  Pickaxe,
  Play,
  Plug,
  Printer,
  ScanSearch,
  ScrollText,
  Settings,
  Sparkles,
  Users,
  Wrench,
  type LucideIcon,
} from "lucide-react";

/**
 * The console's map: which app owns which addresses, and what each app's
 * rail shows. One place, so the top bar, the rail and the page titles agree.
 *
 * Addresses stay the ones HomeHub always had (bookmarks and links in
 * notifications keep working); only the grouping is new.
 */

export type AppId = "systems" | "network" | "protect" | "home";

export type RailItem = {
  to: string;
  /** i18n key under console.shell.rail */
  label: string;
  icon: LucideIcon;
  /** Extra prefixes that light this item, besides `to` itself. */
  match?: string[];
  /** Only when the server says the person may see it (a permission or a probe). */
  when?: keyof RailGates;
};

/** Runtime facts that hide rail items; computed once in the shell. */
export type RailGates = {
  assistant: boolean;
  backups: boolean;
  health: boolean;
  homeassistant: boolean;
  moonraker: boolean;
  minecraft: boolean;
  amp: boolean;
  aperture: boolean;
  switchui: boolean;
  settings: boolean;
  users: boolean;
  audit: boolean;
  systems: boolean;
  signals: boolean;
};

export type ConsoleApp = {
  id: AppId;
  /** i18n key under console.shell.apps */
  label: string;
  icon: LucideIcon;
  home: string;
  /** Address prefixes that belong to this app. */
  prefixes: string[];
  rail: RailItem[];
};

export const APPS: ConsoleApp[] = [
  {
    id: "systems",
    label: "systems",
    icon: Boxes,
    home: "/overview",
    prefixes: [],
    rail: [
      { to: "/overview", label: "dashboard", icon: LayoutDashboard },
      {
        to: "/devices",
        label: "devices",
        icon: Boxes,
        // Every system's own pages count as Devices: they are opened from it.
        match: [
          "/pve", "/docker", "/dns", "/db", "/ts", "/caddy", "/truenas", "/patchpilot",
          "/pbs", "/postgresql", "/unraid", "/forgejo", "/prometheus", "/grafana",
          "/uptimekuma", "/ntfy", "/pocketid", "/cloudflared",
        ],
      },
      { to: "/workloads", label: "workloads", icon: Container },
      { to: "/health", label: "health", icon: Activity, when: "health" },
      { to: "/updates", label: "updates", icon: CircleArrowUp },
      { to: "/history", label: "history", icon: ChartSpline },
      { to: "/tools", label: "tools", icon: Wrench, match: ["/ssh-hosts"] },
      { to: "/backups", label: "backups", icon: DatabaseBackup, when: "backups" },
      { to: "/assistant", label: "assistant", icon: Sparkles, when: "assistant" },
    ],
  },
  {
    id: "network",
    label: "network",
    icon: Network,
    home: "/network",
    prefixes: ["/network"],
    rail: [
      { to: "/network", label: "dashboard", icon: Gauge },
      { to: "/network/topology", label: "topology", icon: Workflow },
      { to: "/network/ports", label: "ports", icon: LayoutGrid },
      { to: "/network/clients", label: "clients", icon: MonitorSmartphone },
      { to: "/network/vlans", label: "networks", icon: Layers },
      { to: "/network/events", label: "events", icon: ScrollText },
    ],
  },
  {
    id: "protect",
    label: "protect",
    icon: Cctv,
    home: "/protect",
    prefixes: ["/protect", "/nvr"],
    rail: [
      { to: "/protect", label: "liveView", icon: LayoutGrid },
      { to: "/protect/detections", label: "detections", icon: ScanSearch },
      { to: "/protect/devices", label: "cameras", icon: Cctv, match: ["/nvr"] },
      { to: "/protect/playback", label: "playback", icon: Play },
      { to: "/protect/timeline", label: "timeline", icon: Clock3 },
    ],
  },
  {
    id: "home",
    label: "home",
    icon: House,
    home: "/ha",
    prefixes: ["/ha", "/calendar", "/moonraker", "/mc", "/amp"],
    rail: [
      { to: "/ha", label: "homeAssistant", icon: House, when: "homeassistant" },
      { to: "/calendar", label: "calendar", icon: CalendarDays },
      { to: "/moonraker", label: "printer", icon: Printer, when: "moonraker" },
      { to: "/mc", label: "minecraft", icon: Pickaxe, when: "minecraft" },
      { to: "/amp", label: "gameServers", icon: Gamepad2, when: "amp" },
    ],
  },
];

/** The console's own pages, at the foot of every app's rail, as in UniFi OS. */
export const CONSOLE_RAIL: RailItem[] = [
  {
    to: "/admin/settings",
    label: "settings",
    icon: Settings,
    when: "settings",
    match: ["/admin/settings", "/notice-policy", "/ssh-host-keys", "/account"],
  },
  { to: "/logs", label: "logs", icon: ScrollText, match: ["/signals", "/admin/audit"] },
  { to: "/alerts", label: "alarms", icon: BellRing },
  { to: "/systems", label: "integrations", icon: Plug, when: "systems" },
  { to: "/admin/users", label: "admins", icon: Users, when: "users", match: ["/admin/roles"] },
];

export const CONSOLE_PREFIXES = [
  "/admin", "/logs", "/signals", "/alerts", "/systems", "/account", "/notice-policy", "/ssh-host-keys",
];

function under(pathname: string, prefix: string): boolean {
  return pathname === prefix || pathname.startsWith(prefix + "/");
}

/** The app an address belongs to, or null for the console's own pages. */
export function appFor(pathname: string): AppId | null {
  if (CONSOLE_PREFIXES.some((p) => under(pathname, p))) return null;
  for (const app of APPS) if (app.prefixes.some((p) => under(pathname, p))) return app.id;
  return "systems";
}

export function railActive(item: RailItem, pathname: string): boolean {
  // An app's home lights only on itself, or every page below it would light it.
  if (item.to === "/protect" || item.to === "/network") return pathname === item.to;
  return [item.to, ...(item.match ?? [])].some((p) => under(pathname, p));
}
