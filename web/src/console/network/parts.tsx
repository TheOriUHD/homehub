// The switch UI's building blocks in the console: port tiles and the port
// diagram (src/components/PortDiagram.tsx), device icons (DeviceIcon.tsx),
// the switch's front with live LEDs (the 3D model's front render, which is
// what the switch's Topology shows), and the page frame every Network page
// shares (loading, no switch, errors).
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import {
  Boxes,
  Camera,
  ChevronUp,
  CircuitBoard,
  Gamepad2,
  HardDrive,
  Laptop,
  Lightbulb,
  Monitor,
  MonitorSmartphone,
  Network,
  Phone,
  Printer,
  Router,
  Server,
  Smartphone,
  Speaker,
  Tv,
  Users,
  Wifi,
  type LucideIcon,
} from "lucide-react";
import { cn } from "@/lib/utils";
import { PageLoader } from "@/ui/misc";
import { Empty } from "../ui";
import {
  connectedIdentity,
  speedInfo,
  toMs,
  type Identity,
  type Port,
  type SwitchModel,
} from "./model";
import type { SwTraffic } from "./api";
import type { Category } from "./vendors";
import frontPng from "./assets/switch-front.webp";
import { PendingStrip } from "./writes";

// ---- device icons -----------------------------------------------------------

const ICONS: Record<Category, LucideIcon> = {
  switch: Network,
  ap: Wifi,
  gateway: Router,
  server: Server,
  vm: Boxes,
  computer: Monitor,
  phone: Smartphone,
  tv: Tv,
  printer: Printer,
  storage: HardDrive,
  iot: Lightbulb,
  speaker: Speaker,
  camera: Camera,
  console: Gamepad2,
  board: CircuitBoard,
  kvm: Laptop,
  voip: Phone,
  unknown: MonitorSmartphone,
};

export function DeviceIcon({
  category,
  size = 16,
}: {
  category: Category;
  size?: number;
}) {
  const Icon = ICONS[category] ?? MonitorSmartphone;
  return <Icon size={size} strokeWidth={1.6} aria-hidden="true" />;
}

// ---- words about a port -------------------------------------------------------

/** What is at the other end: the device, or "29 devices". */
export function connectionLabel(
  port: Port,
  model: SwitchModel,
  t: TFunction,
): string {
  const id = connectedIdentity(port, model.identify);
  if (id) return id.name;
  if (port.up && port.macs.length > 1)
    return t("console.network.devices", { count: port.macs.length });
  return "";
}

/** "Port 5 (SFP+), linked at 10 GbE, uplink, USW Pro" */
export function describePort(
  port: Port,
  model: SwitchModel,
  t: TFunction,
): string {
  const speed = speedInfo(port.speedMbps);
  const state = !port.enabled
    ? t("console.network.port.disabled")
    : port.up
      ? t("console.network.port.linkedAt", { speed: speed?.label ?? "?" })
      : t("console.network.port.notConnected");
  const what = connectionLabel(port, model, t);
  return [
    `${port.name}${port.media === "sfp" ? " (SFP+)" : ""}`,
    state,
    port.isUplink ? t("console.network.port.uplink") : "",
    what,
  ]
    .filter(Boolean)
    .join(", ");
}

// ---- port tile ----------------------------------------------------------------

export function PortSquare({
  port,
  size = "m",
  selected,
  onSelect,
  title,
}: {
  port: Port;
  size?: "l" | "m" | "s";
  selected?: boolean;
  onSelect?: (port: Port, e: React.MouseEvent) => void;
  title?: string;
}) {
  const speed = port.up && port.enabled ? speedInfo(port.speedMbps) : null;
  const state = !port.enabled ? "disabled" : port.up ? "up" : "down";
  const inner = (
    <>
      {port.isUplink && port.up && (
        <ChevronUp
          size={size === "s" ? 12 : size === "l" ? 20 : 16}
          className="nw-port__uplink"
          aria-hidden="true"
        />
      )}
      {port.media === "sfp" && !port.up && (
        <span className="nw-port__sfp">SFP</span>
      )}
      <span className="nw-port__num">{port.number}</span>
    </>
  );
  const cls = `nw-port nw-port--${size}`;
  const style = speed ? { backgroundColor: speed.color } : undefined;
  if (!onSelect)
    return (
      <span className={cls} data-state={state} style={style} aria-hidden="true">
        {inner}
      </span>
    );
  return (
    <button
      type="button"
      className={cls}
      data-state={state}
      style={style}
      aria-pressed={selected ?? false}
      aria-label={title}
      title={title}
      onClick={(e) => onSelect(port, e)}
    >
      {inner}
    </button>
  );
}

export function PortLegend() {
  const { t } = useTranslation();
  const items: [string, string][] = [
    ["FE", "var(--nw-speed-fe)"],
    ["GbE", "var(--nw-speed-gbe)"],
    ["2.5 GbE", "var(--nw-speed-2g5)"],
    ["5 GbE", "var(--nw-speed-5g)"],
    ["10 GbE", "var(--nw-speed-10g)"],
    [t("console.network.legend.disconnected"), "var(--nw-port-off)"],
  ];
  return (
    <ul className="nw-legend" aria-label={t("console.network.legend.label")}>
      {items.map(([label, color]) => (
        <li key={label}>
          <span className="nw-legend__swatch" style={{ background: color }} />
          {label}
        </li>
      ))}
      <li>
        <span className="nw-legend__swatch nw-legend__swatch--outline" />
        {t("console.network.legend.disabled")}
      </li>
      <li>
        <ChevronUp size={13} aria-hidden="true" />
        {t("console.network.legend.uplink")}
      </li>
    </ul>
  );
}

/** The Ports page diagram: copper and SFP+ groups, the attached device above each port. */
export function PortDiagram({
  model,
  selected,
  onSelect,
  showDevices = true,
}: {
  model: SwitchModel;
  selected?: number[];
  onSelect?: (port: Port, e: React.MouseEvent) => void;
  showDevices?: boolean;
}) {
  const { t } = useTranslation();
  const column = (port: Port) => {
    const label = connectionLabel(port, model, t);
    const id = connectedIdentity(port, model.identify);
    return (
      <div className="nw-diagram__col" key={port.number}>
        {showDevices &&
          (port.up && label ? (
            <span className="nw-diagram__tile-wrap" title={label}>
              <span className="nw-diagram__label">{label}</span>
              <span className="nw-diagram__tile">
                {id ? (
                  <DeviceIcon category={id.category} size={14} />
                ) : (
                  <Users size={14} strokeWidth={1.75} aria-hidden="true" />
                )}
              </span>
              <span className="nw-diagram__wire" aria-hidden="true" />
            </span>
          ) : (
            <span
              className="nw-diagram__tile nw-diagram__tile--empty"
              aria-hidden="true"
            />
          ))}
        <PortSquare
          port={port}
          size="l"
          selected={selected?.includes(port.number)}
          onSelect={onSelect}
          title={describePort(port, model, t)}
        />
      </div>
    );
  };
  return (
    <div className="nw-diagram">
      <div className="nw-diagram__ports">
        <div className="nw-diagram__group">
          {model.ports.filter((p) => p.media === "rj45").map(column)}
        </div>
        <div className="nw-diagram__group">
          {model.ports.filter((p) => p.media === "sfp").map(column)}
        </div>
      </div>
      <PortLegend />
    </div>
  );
}

// ---- the switch's front ---------------------------------------------------------

// The render (assets/switch-front.webp) is the 3D model (DESIGN docs/3d-model,
// sl510s-4t2xs.glb) seen through an orthographic camera exactly perpendicular
// to the front face, framed to the body: x -100.65..100.60 mm, y 0..44 mm (the lid sticker left out).
// Everything on it is placed in the model's own millimetres (model.ts layout).
const BODY = { x0: -100.65, x1: 100.6, y1: 44.0 };
const mmX = (x: number) => ((x - BODY.x0) / (BODY.x1 - BODY.x0)) * 100;
const mmY = (y: number) => ((BODY.y1 - y) / BODY.y1) * 100;
/** A box centred on (x, y) mm, w by h mm. */
const at = (x: number, y: number, w: number, h: number) => ({
  left: `${mmX(x)}%`,
  top: `${mmY(y)}%`,
  width: `${(w / (BODY.x1 - BODY.x0)) * 100}%`,
  height: `${(h / BODY.y1) * 100}%`,
});
const RJ = {
  cx: -6.4,
  pitch: 15.88,
  cy: 16.15,
  jackH: 8.4,
  ledDx: 4.55,
  ledW: 2.7,
  ledH: 1.7,
};
const SFP_X = [66.4, 83.8];
const LED_YELLOW = "#f2d43a";
const LED_GREEN = "#3fdc62";

/**
 * The switch from the front, with the LEDs lit the way the hardware lights
 * them: PWR and SYS green; on copper the right LED green at 10G and the left
 * one yellow at 1G/2.5G; one LED under each SFP+ cage. They blink while
 * traffic flows. Each port is a button that opens its panel.
 */
export function SwitchFront({
  model,
  selected,
  onSelect,
}: {
  model: SwitchModel;
  selected?: number;
  onSelect?: (port: Port) => void;
}) {
  const { t } = useTranslation();
  const led = (
    key: string,
    box: ReturnType<typeof at>,
    on: boolean,
    color: string,
    round: boolean,
    blink: boolean,
  ) => (
    <span
      key={key}
      className={cn(
        "nw-front__led",
        round && "nw-front__led--round",
        on && blink && "nw-front__led--blink",
      )}
      style={{
        ...box,
        background: on ? color : "transparent",
        boxShadow: on ? `0 0 5px ${color}` : undefined,
      }}
    />
  );
  return (
    <div className="nw-front">
      <img
        src={frontPng}
        alt={t("console.network.frontAlt", { model: "SL510S-4T2XS" })}
        draggable={false}
      />
      {led("pwr", at(-61.6, 8.5, 1.9, 1.9), true, LED_GREEN, true, false)}
      {led("sys", at(-47.6, 8.5, 1.9, 1.9), true, LED_GREEN, true, false)}
      {model.ports.map((port) => {
        const lit = port.up && port.enabled;
        const ten = (port.speedMbps ?? 0) >= 10000;
        const busy = lit && (port.rate?.rx ?? 0) + (port.rate?.tx ?? 0) > 8_000;
        const copper = port.media === "rj45";
        const cx = copper
          ? RJ.cx + (port.index - 1.5) * RJ.pitch
          : SFP_X[port.index - 4];
        const ledY = RJ.cy + RJ.jackH / 2 + 1.25;
        const hit = copper
          ? at(cx, RJ.cy + 2.6, RJ.pitch - 0.6, 17)
          : at(cx, 12.6, 17, 13);
        return (
          <span key={port.number}>
            {copper ? (
              <>
                {led(
                  "y",
                  at(cx - RJ.ledDx, ledY, RJ.ledW, RJ.ledH),
                  lit && !ten,
                  LED_YELLOW,
                  false,
                  busy,
                )}
                {led(
                  "g",
                  at(cx + RJ.ledDx, ledY, RJ.ledW, RJ.ledH),
                  lit && ten,
                  LED_GREEN,
                  false,
                  busy,
                )}
              </>
            ) : (
              led(
                "s",
                at(cx, 8.7, 2.3, 2.3),
                lit,
                ten ? LED_GREEN : LED_YELLOW,
                true,
                busy,
              )
            )}
            {onSelect && (
              <button
                type="button"
                className="nw-front__hit"
                style={hit}
                data-state={port.enabled ? undefined : "disabled"}
                aria-pressed={selected === port.number}
                aria-label={describePort(port, model, t)}
                title={describePort(port, model, t)}
                onClick={() => onSelect(port)}
              />
            )}
          </span>
        );
      })}
    </div>
  );
}

// ---- traffic series -------------------------------------------------------------

export interface TrafficTable {
  times: number[];
  total: { rx: (number | null)[]; tx: (number | null)[] };
  byPort: Map<number, { rx: (number | null)[]; tx: (number | null)[] }>;
}

/** Lines up the relay's per-port series on one time axis; the total is their sum. */
export function trafficTable(traffic: SwTraffic | undefined): TrafficTable {
  const series = traffic?.series ?? [];
  const timeSet = new Set<number>();
  for (const s of series) for (const p of s.points) timeSet.add(toMs(p.t)!);
  const times = [...timeSet].sort((a, b) => a - b);
  const index = new Map(times.map((tt, i) => [tt, i]));
  const empty = () => times.map(() => null as number | null);
  const total = { rx: empty(), tx: empty() };
  const byPort = new Map<
    number,
    { rx: (number | null)[]; tx: (number | null)[] }
  >();
  for (const s of series) {
    const row = { rx: empty(), tx: empty() };
    for (const p of s.points) {
      const i = index.get(toMs(p.t)!)!;
      row.rx[i] = p.rx;
      row.tx[i] = p.tx;
      if (p.rx != null) total.rx[i] = (total.rx[i] ?? 0) + p.rx;
      if (p.tx != null) total.tx[i] = (total.tx[i] ?? 0) + p.tx;
    }
    byPort.set(s.port, row);
  }
  return { times, total, byPort };
}

// ---- page frame -------------------------------------------------------------------

/** Every Network page: waits for the switch, says so when there is none or it fails. */
export function SwitchGate({
  state,
  children,
}: {
  state: {
    sw: unknown;
    isLoading: boolean;
    error: unknown;
    model: SwitchModel | undefined;
  };
  children: (model: SwitchModel) => ReactNode;
}) {
  const { t } = useTranslation();
  if (state.isLoading)
    return (
      <div className="grid h-full place-items-center">
        <PageLoader />
      </div>
    );
  if (!state.sw)
    return (
      <Empty icon={Network} title={t("console.network.none.title")}>
        {t("console.network.none.body")}
      </Empty>
    );
  if (!state.model)
    return (
      <Empty icon={Network} title={t("console.network.error.title")}>
        {state.error instanceof Error
          ? state.error.message
          : t("console.network.error.body")}
      </Empty>
    );
  return (
    <div className="nw flex h-full min-h-0 flex-col">
      <PendingStrip />
      <div className="relative min-h-0 flex-1">{children(state.model)}</div>
    </div>
  );
}

/** "Private device 0a:1b" and raw MACs read as numbers; names read as text. */
export function IdentityName({
  id,
  className,
}: {
  id: Identity;
  className?: string;
}) {
  return (
    <span
      className={cn("truncate", id.source === "mac" && "nw-num", className)}
    >
      {id.name}
    </span>
  );
}

/** A link inside the console, with search params (the route tree types them loosely). */
export function go(
  path: string,
  search?: Record<string, string | undefined>,
): { to: never; search: never } {
  return { to: path, search } as unknown as { to: never; search: never };
}
