// Side panels of the Network app, in the console's SidePanel (a row click
// opens one; the page never changes). The port panel is the switch UI's port
// drawer (src/components/PortPanel.tsx, PortStats.tsx), its Settings tab in
// settings.tsx for people who may configure the port. The client panel is new: the switch UI
// opened the client's port instead; here the client comes first, its port
// below.
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  ArrowDown,
  ArrowUp,
  BarChart3,
  Cable,
  Info,
  MonitorSmartphone,
  Settings2,
  Users,
} from "lucide-react";
import { ClientActions, PortSettings } from "./settings";
import { useCanWrite } from "./writes";
import { DetailSection, InfoList, SidePanel } from "../ui";
import { useTraffic } from "./api";
import { UniChart } from "./chart";
import {
  formatBps,
  formatBpsAxis,
  formatBytes,
  formatCount,
  formatDuration,
  speedInfo,
  useNow,
  type ClientEntry,
  type Port,
  type SwitchModel,
} from "./model";
import {
  DeviceIcon,
  IdentityName,
  PortSquare,
  connectionLabel,
  trafficTable,
} from "./parts";

function SpeedText({ port }: { port: Port }) {
  const { t } = useTranslation();
  const speed = speedInfo(port.speedMbps);
  if (!port.enabled)
    return (
      <span className="text-fg-faint">
        {t("console.network.port.disabledWord")}
      </span>
    );
  if (!speed)
    return (
      <span className="text-fg-faint">{t("console.network.port.auto")}</span>
    );
  return <span style={{ color: speed.color }}>{speed.label}</span>;
}

/** The port's rates now and its last hour, Received aqua and Sent purple. */
function PortTraffic({ swId, port }: { swId: string; port: Port }) {
  const { t } = useTranslation();
  const traffic = useTraffic(swId, "1h", port.number);
  const table = useMemo(() => trafficTable(traffic.data), [traffic.data]);
  const row = table.byPort.get(port.number) ?? table.total;
  return (
    <>
      <div className="mb-3 flex gap-6 text-sm">
        <span className="inline-flex items-center gap-1.5">
          <ArrowDown className="size-3.5" style={{ color: "var(--nw-rx)" }} />
          <span className="text-fg-muted">{t("console.network.rx")}</span>
          <span className="text-fg nw-num">{formatBps(port.rate?.rx)}</span>
        </span>
        <span className="inline-flex items-center gap-1.5">
          <ArrowUp className="size-3.5" style={{ color: "var(--nw-tx)" }} />
          <span className="text-fg-muted">{t("console.network.tx")}</span>
          <span className="text-fg nw-num">{formatBps(port.rate?.tx)}</span>
        </span>
      </div>
      <UniChart
        height={150}
        times={table.times}
        series={[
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
        ]}
        leftUnit="bps"
        leftFormat={formatBps}
        leftTick={formatBpsAxis}
        waiting={
          traffic.isLoading
            ? t("console.network.loading")
            : t("console.network.chart.collecting")
        }
      />
    </>
  );
}

function Counters({ port }: { port: Port }) {
  const { t, i18n } = useTranslation();
  const s = port.stats;
  const n = (v: number | undefined) => formatCount(v, i18n.language);
  const rows: [string, string, string][] = [
    [
      t("console.network.counters.data"),
      formatBytes(s.rx_bytes),
      formatBytes(s.tx_bytes),
    ],
    [t("console.network.counters.packets"), n(s.rx_packets), n(s.tx_packets)],
    [t("console.network.counters.multicast"), n(s.multicast), "–"],
    [t("console.network.counters.discarded"), n(s.rx_dropped), n(s.tx_dropped)],
    [
      t("console.network.counters.errors"),
      n((s.rx_errors ?? 0) + (s.rx_crc_errors ?? 0)),
      n(s.tx_errors),
    ],
  ];
  return (
    <table className="nw-pstats">
      <thead>
        <tr>
          <th />
          <th>{t("console.network.received")}</th>
          <th>{t("console.network.sent")}</th>
        </tr>
      </thead>
      <tbody>
        {rows.map(([label, rx, tx]) => (
          <tr key={label}>
            <td>{label}</td>
            <td>{rx}</td>
            <td>{tx}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function portOverviewRows(
  port: Port,
  model: SwitchModel,
  t: ReturnType<typeof useTranslation>["t"],
  now: number,
) {
  const tagged = port.vlans
    .filter((v) => v.tagged)
    .map((v) => model.vlanName(v.id));
  return [
    {
      label: t("console.network.panel.status"),
      value: !port.enabled
        ? t("console.network.port.disabledWord")
        : port.up
          ? t("console.network.port.active")
          : t("console.network.port.notConnectedWord"),
      tone: port.up ? ("ok" as const) : undefined,
    },
    {
      label: t("console.network.panel.connection"),
      value: connectionLabel(port, model, t) || "–",
    },
    {
      label: t("console.network.panel.media"),
      value: port.media === "sfp" ? "SFP+" : "RJ45",
    },
    {
      label: t("console.network.panel.speed"),
      value: <SpeedText port={port} />,
    },
    {
      label: t("console.network.panel.duplex"),
      value: port.up
        ? port.duplexFull
          ? t("console.network.panel.full")
          : t("console.network.panel.half")
        : "–",
    },
    {
      label: t("console.network.panel.nativeVlan"),
      value:
        port.pvid != null ? `${model.vlanName(port.pvid)} (${port.pvid})` : "–",
    },
    {
      label: t("console.network.panel.tagged"),
      value: tagged.length ? tagged.join(", ") : "–",
    },
    ...(port.stpState
      ? [
          {
            label: t("console.network.panel.stp"),
            value: t(`console.network.stp.state.${port.stpState}`, {
              defaultValue: port.stpState,
            }),
          },
        ]
      : []),
    ...(port.mtu ? [{ label: "MTU", value: String(port.mtu) }] : []),
    ...(port.linkSince
      ? [
          {
            label: t("console.network.panel.linkUp"),
            value: formatDuration((now - port.linkSince) / 1000),
          },
        ]
      : []),
    ...(port.isUplink
      ? [
          {
            label: t("console.network.panel.role"),
            value: t("console.network.legend.uplink"),
          },
        ]
      : []),
  ];
}

export function PortPanel({
  swId,
  model,
  port,
  onClose,
}: {
  swId: string;
  model: SwitchModel;
  port: Port | undefined;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [tab, setTab] = useState("overview");
  const now = useNow(5000);
  const can = useCanWrite(swId);
  if (!port) return null;
  const tabs = [
    { id: "overview", icon: Info, label: t("console.network.panel.overview") },
    ...(can.port(port.number)
      ? [
          {
            id: "settings",
            icon: Settings2,
            label: t("console.network.panel.settings"),
          },
        ]
      : []),
    { id: "stats", icon: BarChart3, label: t("console.network.panel.stats") },
    { id: "clients", icon: Users, label: t("console.network.panel.clients") },
    ...(port.media === "sfp"
      ? [
          {
            id: "optics",
            icon: Cable,
            label: t("console.network.panel.optics"),
          },
        ]
      : []),
  ];
  const current = tabs.some((x) => x.id === tab) ? tab : "overview";
  const neighbor = port.neighbor;
  return (
    <SidePanel
      open
      onClose={onClose}
      title={port.name}
      subtitle={port.name !== port.defaultName ? port.defaultName : undefined}
      tabs={tabs}
      tab={current}
      onTab={setTab}
    >
      <div className="flex items-center gap-3 px-1 pb-1">
        <PortSquare port={port} />
        <p className="text-fg-muted min-w-0 truncate text-sm">
          {[
            speedInfo(port.speedMbps)?.label,
            connectionLabel(port, model, t),
            port.rate ? formatBps(port.rate.rx + port.rate.tx) : "",
            port.isUplink ? t("console.network.port.uplink") : "",
          ]
            .filter(Boolean)
            .join(" · ") ||
            (port.media === "sfp"
              ? `SFP+ · ${t("console.network.port.notConnectedWord")}`
              : t("console.network.port.notConnectedWord"))}
        </p>
      </div>
      {current === "settings" && (
        <PortSettings swId={swId} model={model} port={port} />
      )}
      {current === "overview" && (
        <>
          <DetailSection
            title={t("console.network.panel.overview")}
            collapsible={false}
          >
            <InfoList rows={portOverviewRows(port, model, t, now)} />
          </DetailSection>
          {neighbor && (
            <DetailSection title={t("console.network.panel.neighbor")}>
              <InfoList
                rows={[
                  {
                    label: t("console.network.panel.name"),
                    value: neighbor.name || "–",
                  },
                  {
                    label: t("console.network.panel.remotePort"),
                    value: neighbor.portDescription || neighbor.portId || "–",
                  },
                  {
                    label: t("console.network.panel.chassis"),
                    value: <span className="nw-num">{neighbor.chassisId}</span>,
                  },
                  ...(neighbor.description
                    ? [
                        {
                          label: t("console.network.panel.description"),
                          value: (
                            <span title={neighbor.description}>
                              {neighbor.description}
                            </span>
                          ),
                        },
                      ]
                    : []),
                ]}
              />
            </DetailSection>
          )}
        </>
      )}
      {current === "stats" && (
        <>
          <DetailSection
            title={t("console.network.panel.traffic")}
            collapsible={false}
          >
            <PortTraffic swId={swId} port={port} />
          </DetailSection>
          <DetailSection title={t("console.network.panel.counters")}>
            <Counters port={port} />
            <p className="text-fg-faint mt-2 text-xs">
              {t("console.network.panel.countersHint")}
            </p>
          </DetailSection>
        </>
      )}
      {current === "clients" && <PortClients model={model} port={port} />}
      {current === "optics" && <Optics port={port} />}
    </SidePanel>
  );
}

function PortClients({ model, port }: { model: SwitchModel; port: Port }) {
  const { t } = useTranslation();
  const rows = [...port.macs]
    .map((m) => ({ m, id: model.identify(m.mac) }))
    .sort((a, b) => a.id.name.localeCompare(b.id.name));
  return (
    <DetailSection
      title={`${t("console.network.panel.clients")} (${rows.length})`}
      collapsible={false}
    >
      {rows.length === 0 ? (
        <p className="text-fg-muted text-sm">
          {t("console.network.panel.noClients")}
        </p>
      ) : (
        <ul className="divide-line-strong -my-1 divide-y">
          {rows.map(({ m, id }) => (
            <li
              key={`${m.mac}-${m.vlan}`}
              className="flex items-center gap-3 py-2 text-sm"
            >
              <span className="bg-ink-700 text-fg-muted grid size-7 shrink-0 place-items-center rounded-md">
                <DeviceIcon category={id.category} />
              </span>
              <span className="min-w-0 flex-1">
                <IdentityName id={id} className="text-fg block" />
                <span className="text-fg-faint nw-num block truncate text-xs">
                  {[id.ip, m.mac].filter(Boolean).join(" · ")}
                </span>
              </span>
              <span className="text-fg-muted shrink-0 text-xs">
                {model.vlanName(m.vlan)}
              </span>
            </li>
          ))}
        </ul>
      )}
    </DetailSection>
  );
}

function Optics({ port }: { port: Port }) {
  const { t } = useTranslation();
  const o = port.optic;
  if (!o?.present)
    return (
      <DetailSection
        title={t("console.network.panel.optics")}
        collapsible={false}
      >
        <p className="text-fg-muted text-sm">
          {t("console.network.panel.noModule")}
        </p>
      </DetailSection>
    );
  const v = (x: string | undefined) =>
    x || <span title={t("console.network.ports.notReported")}>–</span>;
  return (
    <>
      <DetailSection
        title={t("console.network.panel.module")}
        collapsible={false}
      >
        <InfoList
          rows={[
            { label: t("console.network.panel.vendor"), value: v(o.vendor) },
            { label: t("console.network.panel.part"), value: v(o.part) },
            { label: t("console.network.panel.serial"), value: v(o.serial) },
            { label: t("console.network.panel.type"), value: v(o.identifier) },
            {
              label: t("console.network.panel.connector"),
              value: v(o.connector),
            },
            {
              label: t("console.network.panel.wavelength"),
              value: v(o.wavelength),
            },
          ]}
        />
      </DetailSection>
      <DetailSection title={t("console.network.panel.diagnostics")}>
        <InfoList
          rows={[
            {
              label: t("console.network.ports.temperature"),
              value: v(o.temperature),
            },
            { label: t("console.network.ports.voltage"), value: v(o.voltage) },
            { label: t("console.network.panel.bias"), value: v(o.bias) },
            { label: t("console.network.ports.txPower"), value: v(o.txPower) },
            { label: t("console.network.ports.rxPower"), value: v(o.rxPower) },
          ]}
        />
      </DetailSection>
    </>
  );
}

/** A client: who it is, where it is, and the live state of its port. */
export function ClientPanel({
  swId,
  model,
  client,
  onClose,
}: {
  swId: string;
  model: SwitchModel;
  client: ClientEntry | undefined;
  onClose: () => void;
}) {
  const { t, i18n } = useTranslation();
  const [tab, setTab] = useState("overview");
  const now = useNow(1000);
  if (!client) return null;
  const id = model.identify(client.mac);
  const port = model.ports.find((p) => p.number === client.port);
  const at = (ms: number | undefined) =>
    ms
      ? new Date(ms).toLocaleString(i18n.language, {
          day: "numeric",
          month: "short",
          hour: "2-digit",
          minute: "2-digit",
          hourCycle: "h23",
        })
      : "–";
  const sourceKey = {
    alias: "alias",
    lldp: "lldp",
    announced: "announced",
    vendor: "vendor",
    mac: "mac",
  }[id.source];
  const tabs = [
    {
      id: "overview",
      icon: MonitorSmartphone,
      label: t("console.network.panel.overview"),
    },
    ...(port
      ? [
          {
            id: "port",
            icon: BarChart3,
            label: t("console.network.panel.portStats"),
          },
        ]
      : []),
  ];
  const current = tabs.some((x) => x.id === tab) ? tab : "overview";
  return (
    <SidePanel
      open
      onClose={onClose}
      title={id.name}
      tabs={tabs}
      tab={current}
      onTab={setTab}
    >
      <div className="flex items-center gap-3 px-1 pb-1">
        <span className="bg-ink-700 text-fg grid size-9 shrink-0 place-items-center rounded-lg">
          <DeviceIcon category={id.category} size={18} />
        </span>
        <p className="text-fg-muted min-w-0 truncate text-sm">
          {[id.model || id.vendor, t(`console.network.category.${id.category}`)]
            .filter(Boolean)
            .join(" · ")}
        </p>
      </div>
      {current === "overview" && (
        <>
          <DetailSection
            title={t("console.network.panel.overview")}
            collapsible={false}
          >
            <InfoList
              rows={[
                { label: t("console.network.clients.ip"), value: id.ip || "–" },
                {
                  label: t("console.network.clients.mac"),
                  value: <span className="nw-num">{client.mac}</span>,
                },
                {
                  label: t("console.network.panel.vendor"),
                  value:
                    id.vendor ||
                    (id.isPrivate
                      ? t("console.network.clients.privateAddress")
                      : "–"),
                },
                ...(id.model
                  ? [
                      {
                        label: t("console.network.panel.model"),
                        value: id.model,
                      },
                    ]
                  : []),
                {
                  label: t("console.network.clients.network"),
                  value: `${model.vlanName(client.vlan)} (${client.vlan})`,
                },
                {
                  label: t("console.network.clients.port"),
                  value: port
                    ? `${port.name}${port.isUplink ? ` · ${t("console.network.port.uplink")}` : ""}`
                    : "–",
                },
                {
                  label: t("console.network.clients.seenFor"),
                  value: client.first
                    ? formatDuration((now - client.first) / 1000)
                    : "–",
                },
                {
                  label: t("console.network.panel.firstSeen"),
                  value: at(client.first),
                },
                {
                  label: t("console.network.panel.lastSeen"),
                  value: at(client.last),
                },
                {
                  label: t("console.network.panel.nameFrom"),
                  value: t(`console.network.source.${sourceKey}`),
                },
              ]}
            />
          </DetailSection>
          {port && (
            <DetailSection
              title={t("console.network.panel.onPort", { port: port.name })}
            >
              <InfoList
                rows={[
                  {
                    label: t("console.network.panel.speed"),
                    value: <SpeedText port={port} />,
                  },
                  {
                    label: t("console.network.rx"),
                    value: formatBps(port.rate?.rx),
                  },
                  {
                    label: t("console.network.tx"),
                    value: formatBps(port.rate?.tx),
                  },
                  {
                    label: t("console.network.panel.sharedWith"),
                    value: t("console.network.devices", {
                      count: Math.max(0, port.macs.length - 1),
                    }),
                  },
                ]}
              />
              {port.isUplink && (
                <p className="text-fg-faint mt-3 text-xs">
                  {t("console.network.panel.behindUplink")}
                </p>
              )}
            </DetailSection>
          )}
          <ClientActions swId={swId} model={model} client={client} />
        </>
      )}
      {current === "port" && port && (
        <DetailSection title={port.name} collapsible={false}>
          <PortTraffic swId={swId} port={port} />
          <p className="text-fg-faint mt-3 text-xs">
            {t("console.network.panel.portTrafficHint")}
          </p>
        </DetailSection>
      )}
    </SidePanel>
  );
}
