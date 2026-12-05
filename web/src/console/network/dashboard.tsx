// Network dashboard, ported from the switch UI's (src/pages/Dashboard.tsx,
// dashboard.css; owner screenshot switch-58): a 280px column of device cards,
// the traffic chart, tile rows, port utilisation and health, temperatures.
// Every number comes from HomeHub's relay: overview, clients, traffic, events.
import { Fragment, useMemo, useState, type ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import {
  ArrowDown,
  ArrowUp,
  Cable,
  Check,
  ChevronRight,
  Cpu,
  EthernetPort,
  Layers,
  LayoutGrid,
  MemoryStick,
  MonitorSmartphone,
  Network,
  ShieldCheck,
  Thermometer,
  TriangleAlert,
} from "lucide-react";
import { cn } from "@/lib/utils";
import { Segmented } from "../ui";
import { useEvents, useTraffic, type TrafficRange } from "./api";
import { LiveThroughput, UniChart, type ChartSeries } from "./chart";
import { ago, eventRow, toneClass } from "./events-model";
import {
  formatBps,
  formatBpsAxis,
  formatBytes,
  formatDuration,
  speedInfo,
  tempLimit,
  useNow,
  useSwitch,
  type ClientEntry,
  type Port,
  type SwitchModel,
} from "./model";
import { ClientPanel, PortPanel } from "./panels";
import { FanButton, LocateButton } from "./settings";
import { DeviceIcon, PortSquare, SwitchGate, go, trafficTable } from "./parts";
import type { Category } from "./vendors";
import thumb from "./assets/switch-thumb.webp";

const PORT_COLORS = [
  "#63bde3",
  "#b47cde",
  "#37be5f",
  "#e79913",
  "#ee6368",
  "#4797ff",
];
const COPPER_SPEEDS = [100, 1000, 2500, 5000, 10000];
const SFP_SPEEDS = [1000, 10000];
const speedText = (mbps: number) =>
  mbps >= 1000 ? `${mbps / 1000}G` : `${mbps}M`;

type Open =
  { kind: "port"; n: number } | { kind: "client"; key: string } | null;

function Card({
  className,
  children,
  label,
}: {
  className?: string;
  children: ReactNode;
  label?: string;
}) {
  return (
    <section className={cn("nw-card", className)} aria-label={label}>
      {children}
    </section>
  );
}

function Row({ label, children }: { label: ReactNode; children: ReactNode }) {
  return (
    <div className="nw-row">
      <span className="nw-row__label">{label}</span>
      <span className="nw-row__value">{children}</span>
    </div>
  );
}

// ---- left column ---------------------------------------------------------------

function DeviceCard({
  swId,
  model,
  live,
  day,
  onPort,
}: {
  swId: string;
  model: SwitchModel;
  live: { t: number; rx: number; tx: number }[];
  day: number | null;
  onPort: (n: number) => void;
}) {
  const { t } = useTranslation();
  const now = useNow(1000);
  const s = model.status;
  // The relay's snapshot time plus the time since, so uptime ticks between polls.
  const uptime =
    s?.uptime != null
      ? s.uptime + Math.max(0, now - (model.fetchedAt ?? now)) / 1000
      : undefined;
  const ports = model.ports;
  const uplink = model.uplink?.up ? model.uplink : undefined;
  const latest = live[live.length - 1];
  const rx = latest
    ? latest.rx
    : ports.reduce((a, p) => a + (p.rate?.rx ?? 0), 0);
  const tx = latest
    ? latest.tx
    : ports.reduce((a, p) => a + (p.rate?.tx ?? 0), 0);
  const hottest = model.temperatures.length
    ? Math.max(...model.temperatures.map((x) => x.celsius))
    : null;
  const networks =
    new Set(model.clients.map((c) => c.vlan)).size || model.vlans.length;
  const strip = [
    {
      icon: Cable,
      count: ports.filter((p) => p.isUplink).length,
      label: t("console.network.dash.uplinks"),
      to: "/network/topology",
    },
    {
      icon: EthernetPort,
      count: ports.filter((p) => p.up).length,
      label: t("console.network.dash.portsInUse"),
      to: "/network/ports",
    },
    {
      icon: Network,
      count: ports.filter((p) => p.neighbor).length,
      label: t("console.network.dash.neighbours"),
      to: "/network/topology",
    },
    {
      icon: Layers,
      count: networks,
      label: t("console.network.dash.networksInUse"),
      to: "/network/vlans",
    },
    {
      icon: MonitorSmartphone,
      count: model.clients.length,
      label: t("console.network.dash.clientDevices"),
      to: "/network/clients",
    },
  ];
  return (
    <Card className="gap-0" label={t("console.network.dash.switch")}>
      <header className="nw-device__head">
        <span className="nw-device__thumb" aria-hidden="true">
          <img src={thumb} alt="" />
        </span>
        <p className="text-fg min-w-0 flex-1 truncate text-sm">
          {model.hostname || t("console.network.dash.switch")}
        </p>
        <Link
          {...go("/network/topology")}
          className="nw-round"
          aria-label={t("console.network.rail.topology")}
          title={t("console.network.rail.topology")}
        >
          <Network size={14} aria-hidden="true" />
        </Link>
      </header>

      <div className="nw-strip">
        {strip.map((x, i) => (
          <Fragment key={x.label}>
            {i > 0 && (
              <span
                className={cn(
                  "nw-strip__link",
                  i === 1 && "nw-strip__link--solid",
                )}
                aria-hidden="true"
              />
            )}
            <Link
              {...go(x.to)}
              className="nw-strip__item"
              title={x.label}
              aria-label={`${x.label}: ${x.count}`}
            >
              <x.icon size={20} strokeWidth={1.5} aria-hidden="true" />
              <span>{x.count}</span>
            </Link>
          </Fragment>
        ))}
      </div>

      <div className="nw-rows">
        <Row label={t("console.network.dash.managementIp")}>
          {model.ip || "–"}
        </Row>
        <Row label={t("console.network.dash.uptime")}>
          {uptime != null ? formatDuration(uptime) : "–"}
        </Row>
        <Row label="OpenWrt">{model.firmware || "–"}</Row>
        <Row label={t("console.network.dash.model")}>SL510S-4T2XS</Row>
      </div>

      <div className="nw-rows nw-rows--gap">
        <Row
          label={
            uplink ? (
              <button
                type="button"
                className="nw-link"
                onClick={() => onPort(uplink.number)}
              >
                <Cable size={16} aria-hidden="true" />
                <span className="truncate">
                  {uplink.neighbor?.name || t("console.network.dash.uplink")}
                </span>
              </button>
            ) : (
              <Link {...go("/network/topology")} className="nw-link">
                <Cable size={16} aria-hidden="true" />
                <span className="truncate">
                  {t("console.network.dash.noUplink")}
                </span>
              </Link>
            )
          }
        >
          {uplink ? (
            <span className="text-online">
              {speedInfo(uplink.speedMbps)?.label ??
                t("console.network.dash.up")}
            </span>
          ) : (
            "–"
          )}
        </Row>
        <Row label={t("console.network.dash.uplinkPort")}>
          {uplink ? uplink.name : "–"}
        </Row>
        <Row label={t("console.network.dash.data24h")}>
          {day != null ? formatBytes(day) : "–"}
        </Row>
        <Row label={t("console.network.dash.throughput")}>
          <span className="nw-throughput">
            <span style={{ color: "var(--nw-rx)" }}>
              <ArrowDown size={12} aria-hidden="true" /> {formatBps(rx)}
            </span>
            <span style={{ color: "var(--nw-tx)" }}>
              <ArrowUp size={12} aria-hidden="true" /> {formatBps(tx)}
            </span>
          </span>
        </Row>
      </div>

      <LiveThroughput
        points={live}
        windowMs={2 * 60_000}
        title={t("console.network.dash.liveTitle")}
      />

      <div className="nw-chips">
        <span className="nw-chip" title={t("console.network.dash.cpu")}>
          <Cpu size={16} aria-hidden="true" />{" "}
          {s?.cpu != null ? `${Math.round(s.cpu)}%` : "–"}
        </span>
        <span className="nw-chip" title={t("console.network.dash.memory")}>
          <MemoryStick size={16} aria-hidden="true" />{" "}
          {s?.memory != null ? `${Math.round(s.memory)}%` : "–"}
        </span>
        <span className="nw-chip" title={t("console.network.dash.hottest")}>
          <Thermometer size={16} aria-hidden="true" />{" "}
          {hottest != null ? `${Math.round(hottest)} °C` : "–"}
        </span>
      </div>

      <div className="flex flex-col gap-2">
        <Link {...go("/network/ports")} className="u-btn-outline w-full">
          <LayoutGrid size={16} aria-hidden="true" />{" "}
          {t("console.network.dash.portManager")}
        </Link>
        <Link {...go("/network/clients")} className="u-btn-outline w-full">
          <MonitorSmartphone size={16} aria-hidden="true" />{" "}
          {t("console.network.dash.clientDevicesButton")}
        </Link>
        <LocateButton swId={swId} name={model.hostname || "SL510S-4T2XS"} />
      </div>
    </Card>
  );
}

function SpeedsCard({ model }: { model: SwitchModel }) {
  const { t } = useTranslation();
  const active = (media: "rj45" | "sfp") =>
    new Set(
      model.ports
        .filter((p) => p.up && p.media === media)
        .map((p) => p.speedMbps),
    );
  const copper = active("rj45");
  const sfp = active("sfp");
  return (
    <Card label={t("console.network.dash.linkSpeeds")}>
      <Link {...go("/network/ports")} className="nw-head">
        <span>{t("console.network.dash.linkSpeeds")}</span>
        <ChevronRight size={16} aria-hidden="true" />
      </Link>
      <p className="nw-caption">{t("console.network.dash.negotiated")}</p>
      <div className="nw-speeds">
        <span className="nw-caption">{t("console.network.dash.copper")}</span>
        {COPPER_SPEEDS.map((x) => (
          <span key={x} className={cn("nw-caption", copper.has(x) && "is-on")}>
            {speedText(x)}
          </span>
        ))}
        <span className="nw-caption nw-speeds__gap">SFP+</span>
        {SFP_SPEEDS.map((x) => (
          <span key={x} className={cn("nw-caption", sfp.has(x) && "is-on")}>
            {speedText(x)}
          </span>
        ))}
      </div>
    </Card>
  );
}

function NetworksCard({ model }: { model: SwitchModel }) {
  const { t } = useTranslation();
  return (
    <Card label={t("console.network.dash.networks")}>
      <div className="nw-head">
        <span>{t("console.network.dash.networks")}</span>
        <Link {...go("/network/vlans")} className="nw-head__link">
          {t("console.network.dash.view")}
        </Link>
      </div>
      <div className="nw-smalltiles">
        {model.vlans.slice(0, 6).map((v) => (
          <Link
            key={v.id}
            {...go("/network/vlans")}
            className="nw-smalltile nw-num"
            title={`${model.vlanName(v.id)} (VLAN ${v.id})`}
          >
            {v.id}
          </Link>
        ))}
        {!model.vlans.length && (
          <span className="nw-caption">
            {t("console.network.dash.noVlans")}
          </span>
        )}
      </div>
    </Card>
  );
}

/** Loop protection on OpenWrt is spanning tree: its real state, not the stock text. */
function LoopCard({ model }: { model: SwitchModel }) {
  const { t } = useTranslation();
  const stp = model.stp;
  const blocking = model.ports.filter((p) => p.stpState === "blocking").length;
  const rootPort =
    stp?.rootPort != null && stp.rootPort !== 0 && stp.rootPort !== "0"
      ? model.ports.find(
          (p) => p.number === Number(stp.rootPort) || p.lan === stp.rootPort,
        )
      : undefined;
  const isRoot =
    stp?.bridgeId && stp.rootId ? stp.bridgeId === stp.rootId : !rootPort;
  const lines = !stp
    ? [t("console.network.dash.stpUnknown")]
    : !stp.enabled
      ? [t("console.network.dash.stpOff"), t("console.network.dash.stpOffHint")]
      : [
          t("console.network.dash.stpOn"),
          isRoot
            ? t("console.network.dash.stpRoot")
            : t("console.network.dash.stpRootVia", {
                port: rootPort?.name ?? String(stp.rootPort),
              }),
          blocking
            ? t("console.network.dash.stpBlocking", { count: blocking })
            : t("console.network.dash.stpNoBlocking"),
        ];
  return (
    <Card label={t("console.network.dash.loop")}>
      <div className="nw-head">
        <span className="nw-head__title">
          <ShieldCheck size={16} aria-hidden="true" />
          {t("console.network.dash.loop")}
        </span>
        {stp && (
          <span
            className={cn(
              "text-xs",
              stp.enabled ? "text-online" : "text-fg-faint",
            )}
          >
            {stp.enabled
              ? t("console.network.dash.on")
              : t("console.network.dash.off")}
          </span>
        )}
      </div>
      <ul className="nw-bullets">
        {lines.map((l) => (
          <li key={l}>{l}</li>
        ))}
      </ul>
    </Card>
  );
}

function EventsCard({ swId, model }: { swId: string; model: SwitchModel }) {
  const { t } = useTranslation();
  const [since] = useState(() => Math.floor(Date.now() / 1000) - 7 * 86400);
  const events = useEvents(swId, since, { limit: 200 });
  const all = useMemo(
    () =>
      (events.data?.pages.flatMap((p) => p.entries) ?? [])
        .map((e, i) => eventRow(e, i, model, t))
        .sort((a, b) => b.t - a.t),
    [events.data, model, t],
  );
  // Self-check problems the switch reports now count as problems too.
  const selfCheck = (model.overview.health?.health?.items ?? []).filter(
    (i) => i.state === "problem",
  );
  const problems =
    all.filter((r) => r.problem && Date.now() - r.t < 86_400_000).length +
    selfCheck.length;
  return (
    <Card label={t("console.network.dash.recentEvents")}>
      <Link {...go("/network/events")} className="nw-head">
        <span className={cn("nw-status", problems && "nw-status--warn")}>
          {problems ? (
            <TriangleAlert aria-hidden="true" />
          ) : (
            <Check strokeWidth={3} aria-hidden="true" />
          )}
          {problems
            ? t("console.network.dash.problemsToday", { count: problems })
            : t("console.network.dash.events")}
        </span>
        <ChevronRight size={16} aria-hidden="true" />
      </Link>
      {selfCheck.map((i) => (
        <p key={i.id} className="nw-tone-warn text-xs" title={i.detail}>
          {t("console.network.dash.selfCheck", { title: i.title })}
        </p>
      ))}
      {all.length ? (
        <ul className="nw-events">
          {all.slice(0, 5).map((r) => (
            <li key={r.key}>
              <span
                className={cn(
                  "grid place-items-center [&_svg]:size-3.5",
                  toneClass[r.tone],
                )}
                aria-hidden="true"
              >
                {r.icon}
              </span>
              <span className="nw-events__text" title={r.text}>
                {r.text}
              </span>
              <span className="nw-caption">{ago(r.t, t)}</span>
            </li>
          ))}
        </ul>
      ) : (
        <p className="nw-caption">
          {events.isLoading
            ? t("console.network.loading")
            : events.error
              ? t("console.network.dash.eventsError")
              : t("console.network.dash.nothingLogged")}
        </p>
      )}
    </Card>
  );
}

// ---- main column -----------------------------------------------------------------

type Tab = "traffic" | "ports";

function ChartCard({
  swId,
  model,
  onPort,
}: {
  swId: string;
  model: SwitchModel;
  onPort: (n: number) => void;
}) {
  const { t } = useTranslation();
  const [tab, setTab] = useState<Tab>("traffic");
  const [range, setRange] = useState<TrafficRange>("1h");
  const [port, setPort] = useState<number | "all">("all");
  const [hidden, setHidden] = useState<Record<string, boolean>>({});
  const traffic = useTraffic(swId, range, tab === "traffic" ? port : "all");
  const table = useMemo(() => trafficTable(traffic.data), [traffic.data]);

  const series: ChartSeries[] = useMemo(() => {
    if (tab === "traffic") {
      const row =
        port === "all" ? table.total : (table.byPort.get(port) ?? table.total);
      return [
        {
          key: "rx",
          label: t("console.network.received"),
          color: "var(--nw-rx)",
          values: row.rx,
        },
        {
          key: "tx",
          label: t("console.network.sent"),
          color: "var(--nw-tx)",
          values: row.tx,
        },
      ];
    }
    return model.ports.map((p) => {
      const row = table.byPort.get(p.number);
      return {
        key: `p${p.number}`,
        label: p.name,
        color: PORT_COLORS[p.index % PORT_COLORS.length],
        values: row
          ? row.rx.map((v, i) =>
              v == null && row.tx[i] == null
                ? null
                : (v ?? 0) + (row.tx[i] ?? 0),
            )
          : table.times.map(() => null),
      };
    });
  }, [tab, port, table, model.ports, t]);

  const shown = series.filter((s) => !hidden[s.key]);
  const legend =
    tab === "ports"
      ? series.filter(
          (s) => model.ports.find((p) => `p${p.number}` === s.key)?.up,
        )
      : series;
  const uplink = model.uplink;
  const tabs: { value: Tab; label: string }[] = [
    { value: "traffic", label: t("console.network.dash.traffic") },
    { value: "ports", label: t("console.network.dash.ports") },
  ];

  return (
    <Card label={t("console.network.dash.chart")}>
      <div className="nw-chart-head">
        <Segmented value={tab} onChange={setTab} options={tabs} />
        {tab === "traffic" && (
          <label className="nw-select">
            <span className="sr-only">{t("console.network.clients.port")}</span>
            <select
              value={String(port)}
              onChange={(e) =>
                setPort(
                  e.target.value === "all" ? "all" : Number(e.target.value),
                )
              }
            >
              <option value="all">{t("console.network.dash.allPorts")}</option>
              {model.ports.map((p) => (
                <option key={p.number} value={p.number}>
                  {p.name}
                </option>
              ))}
            </select>
          </label>
        )}
        <span className="nw-chart-head__spacer" />
        {legend.map((s) => (
          <label key={s.key} className="nw-legend-toggle">
            <input
              type="checkbox"
              checked={!hidden[s.key]}
              onChange={() => setHidden({ ...hidden, [s.key]: !hidden[s.key] })}
            />
            <span
              className={cn(
                "nw-legend-toggle__mark",
                s.dashed && "nw-legend-toggle__mark--dots",
              )}
              style={{
                background: s.dashed ? undefined : s.color,
                color: s.color,
              }}
            />
            {s.label}
          </label>
        ))}
        <Segmented
          value={range}
          onChange={setRange}
          options={[
            { value: "15m", label: "15m" },
            { value: "1h", label: "1h" },
            { value: "1d", label: "1D" },
          ]}
        />
      </div>

      <UniChart
        height={290}
        times={table.times}
        series={shown}
        leftUnit="bps"
        leftFormat={formatBps}
        leftTick={formatBpsAxis}
        waiting={
          traffic.isLoading
            ? t("console.network.loading")
            : traffic.error
              ? t("console.network.chart.error")
              : t("console.network.chart.collecting")
        }
      />

      {uplink && (
        <button
          type="button"
          className="nw-uplinkbar"
          onClick={() => onPort(uplink.number)}
          title={t("console.network.dash.uplinkState")}
        >
          <EthernetPort size={16} aria-hidden="true" />
          <span className="nw-uplinkbar__bar">
            <span
              style={{
                width: uplink.up ? "100%" : "0%",
                background: "var(--nw-ok-deep)",
              }}
            />
          </span>
          <ChevronRight size={16} aria-hidden="true" />
        </button>
      )}
    </Card>
  );
}

function TopCard({
  model,
  onPort,
  onClient,
}: {
  model: SwitchModel;
  onPort: (n: number) => void;
  onClient: (c: ClientEntry) => void;
}) {
  const { t } = useTranslation();
  const total = (p: Port) => (p.rate?.rx ?? 0) + (p.rate?.tx ?? 0);
  const busiest = model.ports
    .filter((p) => p.up)
    .sort((a, b) => total(b) - total(a));
  // The switch cannot see per-device traffic; devices on the busiest ports come first.
  const rank = new Map(busiest.map((p, i) => [p.number, i]));
  const clients = model.clients
    .filter((c) => !model.ports.find((p) => p.number === c.port)?.isUplink)
    .sort(
      (a, b) => (rank.get(a.port ?? 0) ?? 99) - (rank.get(b.port ?? 0) ?? 99),
    )
    .slice(0, 10);
  const networks = useMemo(() => {
    const counts = new Map<number, number>();
    for (const c of model.clients)
      counts.set(c.vlan, (counts.get(c.vlan) ?? 0) + 1);
    return [...counts.entries()].sort((a, b) => b[1] - a[1]);
  }, [model.clients]);
  return (
    <Card label={t("console.network.dash.top")}>
      <div className="nw-tops">
        <div className="nw-top">
          <p className="nw-top__title">{t("console.network.dash.topPorts")}</p>
          <div className="nw-tiles">
            {busiest.slice(0, 6).map((p) => (
              <button
                key={p.number}
                type="button"
                className="nw-tile"
                onClick={() => onPort(p.number)}
                title={`${p.name}: ${formatBps(total(p))}`}
              >
                <span className="nw-tile__box nw-tile__box--ring">
                  <PortSquare port={p} />
                </span>
                <span className="nw-tile__label">{p.name}</span>
              </button>
            ))}
            {!busiest.length && (
              <span className="nw-caption">
                {t("console.network.dash.noLink")}
              </span>
            )}
          </div>
        </div>
        <div className="nw-top nw-top--grow">
          <p className="nw-top__title">
            {t("console.network.dash.topClients")}
          </p>
          <div className="nw-tiles">
            {clients.map((c) => {
              const id = model.identify(c.mac);
              return (
                <button
                  key={`${c.mac}-${c.vlan}`}
                  type="button"
                  className="nw-tile"
                  onClick={() => onClient(c)}
                  title={id.name}
                >
                  <span className="nw-tile__box">
                    <DeviceIcon category={id.category} size={20} />
                  </span>
                  <span className="nw-tile__label">{id.name}</span>
                </button>
              );
            })}
            {!clients.length && (
              <span className="nw-caption">
                {t("console.network.dash.noDevices")}
              </span>
            )}
          </div>
        </div>
        <div className="nw-top">
          <p className="nw-top__title">
            {t("console.network.dash.topNetworks")}
          </p>
          <div className="nw-tiles">
            {networks.slice(0, 4).map(([vlan, n]) => (
              <Link
                key={vlan}
                {...go("/network/vlans")}
                className="nw-tile"
                title={t("console.network.dash.networkDevices", {
                  name: model.vlanName(vlan),
                  count: n,
                })}
              >
                <span className="nw-tile__box nw-tile__box--text nw-num">
                  {vlan}
                </span>
                <span className="nw-tile__label">{model.vlanName(vlan)}</span>
              </Link>
            ))}
          </div>
        </div>
      </div>
    </Card>
  );
}

const CATEGORY_ORDER: Category[] = [
  "switch",
  "ap",
  "gateway",
  "server",
  "vm",
  "computer",
  "phone",
  "tv",
  "printer",
  "storage",
  "iot",
  "speaker",
  "camera",
  "console",
  "board",
  "kvm",
  "voip",
  "unknown",
];

function CommonDevicesCard({ model }: { model: SwitchModel }) {
  const { t } = useTranslation();
  const groups = useMemo(() => {
    const counts = new Map<Category, number>();
    const seen = new Set<string>();
    for (const c of model.clients) {
      if (seen.has(c.mac)) continue;
      seen.add(c.mac);
      const cat = model.identify(c.mac).category;
      counts.set(cat, (counts.get(cat) ?? 0) + 1);
    }
    return [...counts.entries()].sort(
      (a, b) =>
        b[1] - a[1] ||
        CATEGORY_ORDER.indexOf(a[0]) - CATEGORY_ORDER.indexOf(b[0]),
    );
  }, [model]);
  return (
    <Card label={t("console.network.dash.commonDevices")}>
      <p className="nw-top__title">{t("console.network.dash.commonDevices")}</p>
      <div className="nw-tiles">
        {groups.map(([c, n]) => (
          <Link
            key={c}
            {...go("/network/clients")}
            className="nw-tile nw-tile--count"
            title={`${t(`console.network.categories.${c}`)}: ${n}`}
          >
            <span className="nw-tile__count nw-num">{n}</span>
            <span className="nw-tile__box">
              <DeviceIcon category={c} size={20} />
            </span>
            <span className="nw-tile__label">
              {t(`console.network.categories.${c}`)}
            </span>
          </Link>
        ))}
        {!groups.length && (
          <span className="nw-caption">
            {t("console.network.dash.noDevices")}
          </span>
        )}
      </div>
    </Card>
  );
}

function HealthCard({ model }: { model: SwitchModel }) {
  const { t } = useTranslation();
  const [media, setMedia] = useState<"rj45" | "sfp">("rj45");
  const scale = [100, 50, 25, 10, 5, 1, 0];
  const util = (p: Port) => {
    const cap = (p.speedMbps ?? 0) * 1e6;
    return cap
      ? (((p.rate?.rx ?? 0) + (p.rate?.tx ?? 0)) / (2 * cap)) * 100
      : 0;
  };
  const bucket = (u: number) => scale.findIndex((s) => u >= s);
  const inMedia = model.ports.filter((p) => p.media === media && p.up);
  const ports = model.ports;
  const up = ports.filter((p) => p.up);
  const errors = up.reduce((a, p) => a + p.errors, 0);
  const packets = up.reduce(
    (a, p) => a + (p.stats.rx_packets ?? 0) + (p.stats.tx_packets ?? 0),
    0,
  );
  const pct = (bad: number, all: number) =>
    all > 0 ? Math.max(0, 100 - (bad / all) * 100) : 100;
  const checks = [
    {
      label: t("console.network.dash.checkLinks"),
      value: up.length
        ? (up.filter((p) => p.duplexFull !== false).length / up.length) * 100
        : 100,
      title: t("console.network.dash.checkLinksHint"),
    },
    {
      label: t("console.network.dash.checkErrors"),
      value: pct(errors, packets),
      title: t("console.network.dash.checkErrorsHint"),
    },
    {
      label: t("console.network.dash.checkLoops"),
      value: pct(
        ports.filter((p) => p.stpState === "blocking").length,
        ports.length,
      ),
      title: t("console.network.dash.checkLoopsHint"),
    },
    {
      label: t("console.network.dash.uplink"),
      value: ports.some((p) => p.isUplink && p.up) ? 100 : 0,
      title: t("console.network.dash.checkUplinkHint"),
    },
  ];
  const overall = Math.min(...checks.map((c) => c.value));
  return (
    <Card label={t("console.network.dash.portHealth")}>
      <div className="nw-healthgrid">
        <Segmented
          value={media}
          onChange={setMedia}
          options={[
            { value: "rj45", label: t("console.network.dash.copper") },
            { value: "sfp", label: "SFP+" },
          ]}
        />
        <div className="nw-util">
          <Link {...go("/network/ports")} className="nw-head">
            <span>{t("console.network.dash.portUtilization")}</span>
            <ChevronRight size={16} aria-hidden="true" />
          </Link>
          <div className="nw-util__bars">
            {scale.map((s, i) => {
              const here = inMedia.filter((p) => bucket(util(p)) === i);
              return (
                <div key={s} className="nw-util__col">
                  <span
                    className={cn("nw-util__bar", here.length && "is-on")}
                    data-level={i < 2 ? "high" : i < 4 ? "mid" : "low"}
                  >
                    {here.map((p) => p.number).join(" ")}
                  </span>
                  <span className="nw-caption">{s}%</span>
                </div>
              );
            })}
          </div>
        </div>
        <div className="nw-success">
          <Link {...go("/network/ports")} className="nw-head">
            <span>
              {t("console.network.dash.portHealth")}
              <span className="nw-success__score">
                {t("console.network.dash.success", {
                  pct: Math.round(overall),
                })}
              </span>
            </span>
            <ChevronRight size={16} aria-hidden="true" />
          </Link>
          <div className="nw-success__bars">
            {checks.map((c) => (
              <div key={c.label} className="nw-success__col" title={c.title}>
                <span
                  className={cn("nw-success__bar", c.value < 99.5 && "is-warn")}
                >
                  {c.label}
                </span>
                <span
                  className={cn(
                    "nw-caption nw-success__pct",
                    c.value < 99.5 && "is-warn",
                  )}
                >
                  {c.value >= 99.95 ? "100%" : `${c.value.toFixed(1)}%`}
                </span>
              </div>
            ))}
          </div>
        </div>
      </div>
    </Card>
  );
}

function TemperatureCard({
  swId,
  model,
}: {
  swId: string;
  model: SwitchModel;
}) {
  const { t } = useTranslation();
  const temps = model.temperatures;
  const MIN = 30;
  const MAX = 90;
  const good = temps.every((x) => x.celsius < tempLimit(x));
  const pos = (c: number) =>
    `${Math.min(100, Math.max(0, ((c - MIN) / (MAX - MIN)) * 100))}%`;
  const fan = model.overview.fan;
  return (
    <Card label={t("console.network.dash.temperature")}>
      <div className="nw-head">
        <span
          className={cn(
            "nw-status",
            !good && "nw-status--warn",
            !temps.length && "text-fg-muted",
          )}
        >
          {temps.length > 0 &&
            (good ? (
              <Check strokeWidth={3} aria-hidden="true" />
            ) : (
              <TriangleAlert aria-hidden="true" />
            ))}
          {!temps.length
            ? t("console.network.dash.tempNone")
            : good
              ? t("console.network.dash.tempGood")
              : t("console.network.dash.tempHigh")}
        </span>
        <span className="flex items-center gap-3">
          {fan?.present && fan.state?.duty != null && (
            <span className="nw-caption">
              {t("console.network.dash.fan", {
                duty: Math.round(fan.state.duty),
              })}
            </span>
          )}
          <FanButton swId={swId} model={model} />
        </span>
      </div>
      <div className="nw-temp">
        <span className="nw-temp__track" />
        {temps.map((x) => (
          <span
            key={x.name}
            className={cn(
              "nw-temp__dot",
              x.celsius >= tempLimit(x) && "nw-temp__dot--warn",
            )}
            style={{ left: pos(x.celsius) }}
            title={t("console.network.dash.tempDot", {
              name: x.name,
              c: x.celsius.toFixed(1),
              limit: tempLimit(x),
            })}
          />
        ))}
      </div>
      <div className="nw-temp__scale">
        {Array.from({ length: 7 }, (_, i) => MIN + i * 10).map((c) => (
          <span key={c} className="nw-caption">
            {c} °C
          </span>
        ))}
      </div>
    </Card>
  );
}

export function NetworkDashboardPage() {
  const state = useSwitch();
  const [open, setOpen] = useState<Open>(null);
  const day = useTraffic(state.id, "1d", "all");
  return (
    <SwitchGate state={state}>
      {(model) => {
        const table15 = trafficTable(state.traffic15);
        const live = table15.times.map((tt, i) => ({
          t: tt,
          rx: table15.total.rx[i] ?? 0,
          tx: table15.total.tx[i] ?? 0,
        }));
        // Bytes over the last day, from the relay's 1D series (bits/s over each step).
        const dayTable = trafficTable(day.data);
        let bytes: number | null = null;
        if (dayTable.times.length > 1) {
          bytes = 0;
          for (let i = 1; i < dayTable.times.length; i++) {
            const dt = (dayTable.times[i] - dayTable.times[i - 1]) / 1000;
            bytes +=
              (((dayTable.total.rx[i] ?? 0) + (dayTable.total.tx[i] ?? 0)) *
                dt) /
              8;
          }
        }
        const onPort = (n: number) => setOpen({ kind: "port", n });
        const onClient = (c: ClientEntry) =>
          setOpen({ kind: "client", key: `${c.mac}-${c.vlan}` });
        return (
          <div className="h-full overflow-auto">
            <div className="nw-dash">
              <div className="nw-dash__side">
                <DeviceCard
                  swId={state.id!}
                  model={model}
                  live={live}
                  day={bytes}
                  onPort={onPort}
                />
                <SpeedsCard model={model} />
                <NetworksCard model={model} />
                <LoopCard model={model} />
                <EventsCard swId={state.id!} model={model} />
              </div>
              <div className="nw-dash__main">
                <ChartCard swId={state.id!} model={model} onPort={onPort} />
                <TopCard model={model} onPort={onPort} onClient={onClient} />
                <CommonDevicesCard model={model} />
                <HealthCard model={model} />
                <TemperatureCard swId={state.id!} model={model} />
              </div>
            </div>
            {open?.kind === "port" && (
              <PortPanel
                swId={state.id!}
                model={model}
                port={model.ports.find((p) => p.number === open.n)}
                onClose={() => setOpen(null)}
              />
            )}
            {open?.kind === "client" && (
              <ClientPanel
                swId={state.id!}
                model={model}
                client={model.clients.find(
                  (c) => `${c.mac}-${c.vlan}` === open.key,
                )}
                onClose={() => setOpen(null)}
              />
            )}
          </div>
        );
      }}
    </SwitchGate>
  );
}
