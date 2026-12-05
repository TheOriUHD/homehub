// The switch's log entries as lines a person reads, ported from the switch
// UI's Events page (src/pages/Events.tsx, logRow and deviceRow): an icon, a
// tone, one sentence, plus the UniFi Logs columns (category, event, severity).
import type { ReactNode } from "react";
import type { TFunction } from "i18next";
import {
  Activity,
  AlertTriangle,
  Download,
  Fan,
  KeyRound,
  Link,
  Lock,
  MonitorSmartphone,
  Power,
  RotateCcw,
  SlidersHorizontal,
  Thermometer,
  Unlink,
  Wrench,
} from "lucide-react";
import type { SwLogEntry } from "./api";
import { portNumberOf, speedInfo, toMs, type SwitchModel } from "./model";

export type EventGroup =
  "changes" | "problems" | "ports" | "devices" | "signins";
export const EVENT_GROUPS: EventGroup[] = [
  "problems",
  "changes",
  "ports",
  "devices",
  "signins",
];

const GROUPS: Record<string, EventGroup[]> = {
  config: ["changes"],
  firmware: ["changes"],
  repair: ["changes"],
  certificate: ["changes"],
  wake: ["devices"],
  backup: ["changes"],
  password: ["changes", "signins"],
  boot: ["ports"],
  start: ["ports"],
  "link-up": ["ports"],
  "link-down": ["ports"],
  "link-flap": ["ports", "problems"],
  errors: ["ports", "problems"],
  "temp-high": ["problems"],
  "temp-ok": ["problems"],
  "fan-stopped": ["problems"],
  "fan-ok": ["problems"],
  signin: ["signins"],
  "signin-denied": ["signins", "problems"],
  "device-new": ["devices"],
  "device-seen": ["devices"],
  "device-gone": ["devices"],
  "device-moved": ["devices"],
};

export type Tone = "ok" | "warn" | "accent" | "muted";
export type Level = 1 | 2 | 3 | 4;

export interface EventRow {
  key: string;
  t: number;
  type: string;
  tone: Tone;
  level: Level;
  icon: ReactNode;
  title: string;
  text: string;
  groups: EventGroup[];
  /** The one group the Category column shows: Problems wins for a problem. */
  category: EventGroup | "other";
  /** A problem in the switch UI's sense: something that wants a look. */
  problem: boolean;
  port?: number;
  entry: SwLogEntry;
}

const ICON = "size-4";
const str = (v: unknown) => (v == null ? "" : String(v));
const num = (v: unknown) => (typeof v === "number" ? v : Number(v) || 0);

export function eventRow(
  e: SwLogEntry,
  i: number,
  model: SwitchModel | undefined,
  t: TFunction,
): EventRow {
  const k = (s: string, o?: Record<string, unknown>) =>
    t(`console.network.events.text.${s}`, o);
  const portNo =
    e.portNumber ?? portNumberOf(e.port as string | number | null | undefined);
  const portName = (n: number | undefined, raw?: unknown) =>
    n
      ? (model?.ports.find((p) => p.number === n)?.name ??
        t("console.network.portN", { n }))
      : str(raw) || "–";
  const port = portName(portNo, e.port);
  const nameOf = (mac: unknown) =>
    mac && model
      ? model.identify(String(mac)).name
      : str(mac) || t("console.network.events.aDevice");
  const times = num(e.count) > 1 ? k("times", { count: num(e.count) }) : "";
  let tone: Tone = "accent";
  let icon: ReactNode = <SlidersHorizontal className={ICON} />;
  let text = "";
  let critical = false;
  switch (e.type) {
    case "boot":
      icon = <Power className={ICON} />;
      text = k("boot");
      break;
    case "start":
      tone = "muted";
      icon = <Power className={ICON} />;
      text = k("start");
      break;
    case "config": {
      const source = str(e.source) || "outside";
      tone = source === "rollback" ? "warn" : "accent";
      critical = source === "rollback";
      icon =
        source === "restore" || source === "rollback" ? (
          <RotateCcw className={ICON} />
        ) : (
          <SlidersHorizontal className={ICON} />
        );
      const head = t(`console.network.events.source.${source}`, {
        defaultValue: t("console.network.events.source.outside"),
      });
      text = e.what ? `${head}: ${str(e.what)}` : head;
      break;
    }
    case "link-up": {
      tone = "ok";
      icon = <Link className={ICON} />;
      const speed = speedInfo(num(e.speed));
      text = speed
        ? k("linkUpAt", { port, speed: speed.label })
        : k("linkUp", { port });
      break;
    }
    case "link-down":
      tone = "muted";
      icon = <Unlink className={ICON} />;
      text = k("linkDown", { port });
      break;
    case "link-flap":
      tone = "warn";
      critical = true;
      icon = <Activity className={ICON} />;
      text = k("linkFlap", {
        port,
        count: num(e.count),
        minutes: num(e.minutes),
      });
      break;
    case "errors":
      tone = "warn";
      icon = <AlertTriangle className={ICON} />;
      text = k("errors", {
        port,
        count: num(e.damaged) + num(e.dropped),
        minutes: num(e.minutes),
        damaged: num(e.damaged),
        dropped: num(e.dropped),
      });
      break;
    case "temp-high":
      tone = "warn";
      critical = true;
      icon = <Thermometer className={ICON} />;
      text = k("tempHigh", {
        sensor: str(e.sensor),
        celsius: num(e.celsius).toFixed(1),
        limit: num(e.limit),
      });
      break;
    case "temp-ok":
      tone = "ok";
      icon = <Thermometer className={ICON} />;
      text = k("tempOk", {
        sensor: str(e.sensor),
        celsius: num(e.celsius).toFixed(1),
      });
      break;
    case "fan-stopped":
      tone = "warn";
      critical = true;
      icon = <Fan className={ICON} />;
      text = k("fanStopped", { fan: str(e.fan) });
      break;
    case "fan-ok":
      tone = "ok";
      icon = <Fan className={ICON} />;
      text = e.rpm
        ? k("fanOkRpm", { fan: str(e.fan), rpm: num(e.rpm) })
        : k("fanOk", { fan: str(e.fan) });
      break;
    case "signin": {
      tone = "muted";
      icon = <KeyRound className={ICON} />;
      const o = { user: str(e.user), from: str(e.from) };
      text =
        e.method === "apikey"
          ? k(e.via === "mcp" ? "signinKeyMcp" : "signinKey", o)
          : e.method === "sso"
            ? k("signinSso", o)
            : k("signinSsh", o);
      text += times;
      break;
    }
    case "signin-denied":
      tone = "warn";
      icon = <KeyRound className={ICON} />;
      text =
        (e.method === "apikey"
          ? k("deniedKey", { from: str(e.from) })
          : k("deniedSso", { user: str(e.user), from: str(e.from) })) + times;
      break;
    case "password":
      icon = <KeyRound className={ICON} />;
      text = k("password", { user: str(e.user) });
      break;
    case "device-new":
      icon = <MonitorSmartphone className={ICON} />;
      text = k("deviceNew", { name: nameOf(e.mac), port, vlan: str(e.vlan) });
      break;
    case "device-seen":
      tone = "muted";
      icon = <MonitorSmartphone className={ICON} />;
      text = k("deviceSeen", { name: nameOf(e.mac), port });
      break;
    case "device-gone":
      tone = "muted";
      icon = <MonitorSmartphone className={ICON} />;
      text = k("deviceGone", { name: nameOf(e.mac), port });
      break;
    case "device-moved":
      icon = <MonitorSmartphone className={ICON} />;
      text = k("deviceMoved", {
        name: nameOf(e.mac),
        from: portName(
          portNumberOf(e.from as string | number | undefined),
          e.from,
        ),
        port,
      });
      break;
    case "firmware":
      icon = <Download className={ICON} />;
      text = k("firmware", { from: str(e.from), to: str(e.to) });
      break;
    case "repair":
      icon = <Wrench className={ICON} />;
      text = k("repair", { what: str(e.what) });
      break;
    case "wake":
      icon = <Power className={ICON} />;
      text = k("wake", { name: nameOf(e.mac) });
      break;
    case "backup":
      if (e.what === "failed") {
        tone = "warn";
        icon = <AlertTriangle className={ICON} />;
        text = k("backupFailed", { error: str(e.error) || "–" });
      } else {
        tone = "ok";
        icon = <Download className={ICON} />;
        text = k("backupOk");
      }
      break;
    case "certificate":
      icon = <Lock className={ICON} />;
      if (e.what === "failed") {
        tone = "warn";
        text = k("certFailed", { domain: str(e.domain) });
      } else {
        tone = "ok";
        text = k("certOk", { domain: str(e.domain) });
      }
      break;
    default:
      tone = "muted";
      text = e.type;
  }
  const groups = GROUPS[e.type] ?? [];
  const problem = tone === "warn";
  const level: Level = critical ? 4 : problem ? 3 : tone === "accent" ? 2 : 1;
  return {
    key: `${e.id ?? `${e.t}-${e.type}-${str(e.port)}-${str(e.mac)}-${i}`}`,
    t: toMs(e.t) ?? 0,
    type: e.type,
    tone,
    level,
    icon,
    title: t(`console.network.events.type.${e.type}`, { defaultValue: e.type }),
    text,
    groups,
    category:
      problem && groups.includes("problems")
        ? "problems"
        : (groups[0] ?? "other"),
    problem,
    port: portNo,
    entry: e,
  };
}

export const toneClass: Record<Tone, string> = {
  ok: "nw-tone-ok",
  warn: "nw-tone-warn",
  accent: "nw-tone-accent",
  muted: "nw-tone-muted",
};

/** "now", "5 min", "3 h", "2 d", as the switch's events card says it. */
export function ago(ms: number, t: TFunction) {
  const s = Math.max(0, (Date.now() - ms) / 1000);
  if (s < 60) return t("console.network.ago.now");
  if (s < 3600) return t("console.network.ago.min", { n: Math.round(s / 60) });
  if (s < 86400) return t("console.network.ago.h", { n: Math.round(s / 3600) });
  return t("console.network.ago.d", { n: Math.round(s / 86400) });
}
