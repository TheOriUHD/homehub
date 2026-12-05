import { lazy, type ComponentType, type LazyExoticComponent } from "react";
import {
  Binary,
  Braces,
  CalendarClock,
  Globe,
  Radar,
  SendHorizontal,
  ShieldCheck,
  Zap,
  Clapperboard,
  Clock,
  FileImage,
  GitCompareArrows,
  Gauge,
  Hash,
  KeyRound,
  Network,
  Palette,
  QrCode,
  Regex,
  ScanSearch,
  type LucideIcon,
} from "lucide-react";

export type ToolCategory = "network" | "dev" | "media" | "qol";

export type ToolDef = {
  id: string;
  category: ToolCategory;
  icon: LucideIcon;
  Component: LazyExoticComponent<ComponentType>;
  /** The tool fills the pane height and scrolls its own inner area (e.g. a
   *  results list) — the workbench body must NOT add a scroller of its own. */
  fill?: boolean;
};

export const CATEGORY_ORDER: ToolCategory[] = ["network", "dev", "media", "qol"];

/**
 * Every self-contained (client-side) utility. A tool is one file under
 * ./apps that default-exports its body component; the dynamic /tools/$toolId
 * route wraps it in the shared ToolLayout chrome. Adding a tool is an entry
 * here, its file, and tools.utility.<id>.title and .desc in the locales;
 * category names are tools.categories.<category>.
 */
export const TOOLS: ToolDef[] = [
  // ---- Network ----
  {
    id: "qr",
    category: "network",
    icon: QrCode,
    Component: lazy(() => import("./apps/qr")),
  },
  {
    id: "subnet",
    category: "network",
    icon: Network,
    Component: lazy(() => import("./apps/subnet")),
  },
  {
    id: "ssl",
    category: "network",
    icon: ShieldCheck,
    Component: lazy(() => import("./apps/ssl")),
  },
  {
    id: "dns",
    category: "network",
    icon: Globe,
    Component: lazy(() => import("./apps/dns")),
  },
  {
    id: "reachability",
    category: "network",
    icon: Radar,
    Component: lazy(() => import("./apps/reachability")),
  },
  {
    id: "ipscan",
    category: "network",
    icon: ScanSearch,
    Component: lazy(() => import("./apps/ipscan")),
    fill: true,
  },
  {
    id: "wol",
    category: "network",
    icon: Zap,
    Component: lazy(() => import("./apps/wol")),
  },
  // ---- Dev & Data ----
  {
    id: "json-yaml",
    category: "dev",
    icon: Braces,
    Component: lazy(() => import("./apps/json-yaml")),
  },
  {
    id: "cron",
    category: "dev",
    icon: CalendarClock,
    Component: lazy(() => import("./apps/cron")),
  },
  {
    id: "timestamp",
    category: "dev",
    icon: Clock,
    Component: lazy(() => import("./apps/timestamp")),
  },
  {
    id: "diff",
    category: "dev",
    icon: GitCompareArrows,
    Component: lazy(() => import("./apps/diff")),
  },
  {
    id: "hash",
    category: "dev",
    icon: Hash,
    Component: lazy(() => import("./apps/hash")),
  },
  {
    id: "http",
    category: "dev",
    icon: SendHorizontal,
    Component: lazy(() => import("./apps/http")),
  },
  {
    id: "regex",
    category: "dev",
    icon: Regex,
    Component: lazy(() => import("./apps/regex")),
  },
  // ---- Media ----
  {
    id: "bitrate",
    category: "media",
    icon: Gauge,
    Component: lazy(() => import("./apps/bitrate")),
  },
  {
    id: "timecode",
    category: "media",
    icon: Clapperboard,
    Component: lazy(() => import("./apps/timecode")),
  },
  {
    id: "exif",
    category: "media",
    icon: FileImage,
    Component: lazy(() => import("./apps/exif")),
  },
  // ---- Quick tools ----
  {
    id: "password",
    category: "qol",
    icon: KeyRound,
    Component: lazy(() => import("./apps/password")),
  },
  {
    id: "base64",
    category: "qol",
    icon: Binary,
    Component: lazy(() => import("./apps/base64")),
  },
  {
    id: "color",
    category: "qol",
    icon: Palette,
    Component: lazy(() => import("./apps/color")),
  },
];

export function toolById(id: string | undefined): ToolDef | undefined {
  return TOOLS.find((t) => t.id === id);
}
