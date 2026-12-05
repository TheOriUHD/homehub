// Ports, ported from the switch UI's Port Manager (src/pages/Ports.tsx,
// ports-page.css; owner screenshot switch-60): the filter sidebar with
// Main / SFP, the port diagram with its legend, and the table. A row or a
// port opens the port's side panel. Read-only: no checkboxes, profiles or
// settings, because HomeHub never writes to the switch.
import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Cable, LayoutGrid, Lock, Network, Users } from "lucide-react";
import { portLock, useCanWrite } from "./writes";
import { cn } from "@/lib/utils";
import {
  CheckRow,
  EmptyRow,
  PageBody,
  SidebarBlock,
  SidebarLinks,
  SidebarPage,
  SidebarSection,
  TabBar,
  Table,
  Toggle,
} from "../ui";
import {
  connectedIdentity,
  formatBps,
  formatBytes,
  formatCount,
  speedInfo,
  useSwitch,
  type Port,
  type SwitchModel,
} from "./model";
import { PortPanel } from "./panels";
import {
  DeviceIcon,
  PortDiagram,
  PortSquare,
  SwitchGate,
  connectionLabel,
} from "./parts";

type Tab = "main" | "sfp";
type SortKey =
  | "port"
  | "name"
  | "speed"
  | "clients"
  | "txRate"
  | "rxRate"
  | "txSum"
  | "rxSum"
  | "errors";

function toggle<T>(set: Set<T>, v: T, on: boolean): Set<T> {
  const next = new Set(set);
  if (on) next.add(v);
  else next.delete(v);
  return next;
}

function SortTh({
  k,
  sort,
  onSort,
  children,
  right,
}: {
  k: SortKey;
  sort: { key: SortKey; dir: 1 | -1 };
  onSort: (k: SortKey) => void;
  children: ReactNode;
  right?: boolean;
}) {
  const active = sort.key === k;
  return (
    <th
      aria-sort={
        active ? (sort.dir === 1 ? "ascending" : "descending") : undefined
      }
      className={right ? "text-right" : undefined}
    >
      <button
        type="button"
        className={cn("cursor-pointer", active && "text-brand")}
        onClick={() => onSort(k)}
      >
        {children}
      </button>
    </th>
  );
}

function ConnectionCell({ port, model }: { port: Port; model: SwitchModel }) {
  const { t } = useTranslation();
  const label = connectionLabel(port, model, t);
  if (!port.up || !label) return <span className="text-fg-faint">–</span>;
  const id = connectedIdentity(port, model.identify);
  return (
    <span className="inline-flex max-w-[320px] items-center gap-2">
      <span className="text-fg-muted shrink-0">
        {id ? (
          <DeviceIcon category={id.category} size={15} />
        ) : (
          <Users size={15} strokeWidth={1.6} aria-hidden="true" />
        )}
      </span>
      <span className="truncate">{label}</span>
    </span>
  );
}

function SpeedCell({ port }: { port: Port }) {
  const { t } = useTranslation();
  if (!port.enabled)
    return (
      <span className="text-fg-faint">
        {t("console.network.port.disabledWord")}
      </span>
    );
  const speed = port.up ? speedInfo(port.speedMbps) : null;
  return speed ? (
    <span style={{ color: speed.color }}>{speed.label}</span>
  ) : (
    <span className="text-fg-faint">{t("console.network.port.auto")}</span>
  );
}

export function NetworkPortsPage() {
  const { t, i18n } = useTranslation();
  const state = useSwitch();
  const canWrite = useCanWrite(state.id);
  const [tab, setTab] = useState<Tab>("main");
  const [showDiagram, setShowDiagram] = useState(true);
  const [showDevices, setShowDevices] = useState(true);
  const [status, setStatus] = useState<Set<string>>(new Set());
  const [pvids, setPvids] = useState<Set<number>>(new Set());
  const [speeds, setSpeeds] = useState<Set<string>>(new Set());
  const [media, setMedia] = useState<Set<string>>(new Set());
  const [sort, setSort] = useState<{ key: SortKey; dir: 1 | -1 }>({
    key: "port",
    dir: 1,
  });
  const [open, setOpen] = useState<number | null>(null);

  const onSort = (k: SortKey) =>
    setSort((s) =>
      s.key === k
        ? { key: k, dir: (s.dir * -1) as 1 | -1 }
        : { key: k, dir: k === "port" || k === "name" ? 1 : -1 },
    );

  return <SwitchGate state={state}>{(model) => body(model)}</SwitchGate>;

  function body(model: SwitchModel) {
    const all =
      tab === "sfp"
        ? model.ports.filter((p) => p.media === "sfp")
        : model.ports;
    const speedLabel = (p: Port) =>
      p.up ? (speedInfo(p.speedMbps)?.label ?? "") : "";
    const matches = (p: Port, skip?: string) =>
      (skip === "status" || !status.size || status.has(p.up ? "up" : "down")) &&
      (skip === "pvid" ||
        !pvids.size ||
        (p.pvid != null && pvids.has(p.pvid))) &&
      (skip === "speed" || !speeds.size || speeds.has(speedLabel(p))) &&
      (skip === "media" || tab === "sfp" || !media.size || media.has(p.media));
    const count = (skip: string, f: (p: Port) => boolean) =>
      all.filter((p) => matches(p, skip) && f(p)).length;
    const pvidList = [
      ...new Set(all.map((p) => p.pvid).filter((v): v is number => v != null)),
    ].sort((a, b) => a - b);
    const speedList = [...new Set(all.map(speedLabel).filter(Boolean))];
    const filtered = Boolean(
      status.size || pvids.size || speeds.size || media.size,
    );

    const value = (p: Port): number | string => {
      switch (sort.key) {
        case "port":
          return p.number;
        case "name":
          return p.name.toLowerCase();
        case "speed":
          return p.up ? (p.speedMbps ?? 0) : -1;
        case "clients":
          return p.macs.length;
        case "txRate":
          return p.rate?.tx ?? -1;
        case "rxRate":
          return p.rate?.rx ?? -1;
        case "txSum":
          return p.stats.tx_bytes ?? -1;
        case "rxSum":
          return p.stats.rx_bytes ?? -1;
        case "errors":
          return p.errors;
      }
    };
    const rows = all
      .filter((p) => matches(p))
      .sort((a, b) => {
        const va = value(a);
        const vb = value(b);
        return (va < vb ? -1 : va > vb ? 1 : a.number - b.number) * sort.dir;
      });
    const n = (v: number | undefined) => formatCount(v, i18n.language);
    const uplink = model.uplink;

    const sidebar = (
      <>
        <SidebarBlock className="space-y-3">
          <TabBar
            value={tab}
            onChange={(v) => {
              setTab(v);
              setMedia(new Set());
            }}
            options={[
              {
                value: "main",
                label: (
                  <>
                    <LayoutGrid className="size-4" />{" "}
                    {t("console.network.ports.main")}
                  </>
                ),
              },
              {
                value: "sfp",
                label: (
                  <>
                    <Cable className="size-4" /> SFP
                  </>
                ),
              },
            ]}
          />
          <div className="bg-ink-800 text-fg flex h-9 items-center gap-2.5 rounded-md px-3 text-sm">
            <Network className="text-fg-muted size-4 shrink-0" />
            <span className="truncate">
              {model.hostname || t("console.network.dash.switch")}
            </span>
          </div>
          <dl className="space-y-1.5 px-1 text-sm">
            <div className="flex justify-between gap-3">
              <dt className="text-fg/85">{t("console.network.dash.model")}</dt>
              <dd className="text-fg-muted">SL510S-4T2XS</dd>
            </div>
            <div className="flex justify-between gap-3">
              <dt className="text-fg/85 shrink-0">
                {t("console.network.ports.firmware")}
              </dt>
              <dd className="text-fg-muted truncate">
                {model.firmware ? `OpenWrt ${model.firmware}` : "–"}
              </dd>
            </div>
            <div className="flex justify-between gap-3">
              <dt className="text-fg/85 shrink-0">
                {t("console.network.ports.connectedTo")}
              </dt>
              <dd className="min-w-0 truncate">
                {uplink ? (
                  <button
                    type="button"
                    className="u-link max-w-full truncate"
                    onClick={() => setOpen(uplink.number)}
                  >
                    {uplink.neighbor
                      ? [
                          uplink.neighbor.name,
                          uplink.neighbor.portDescription ||
                            uplink.neighbor.portId,
                        ]
                          .filter(Boolean)
                          .join(" · ")
                      : uplink.name}
                  </button>
                ) : (
                  <span className="text-fg-faint">–</span>
                )}
              </dd>
            </div>
          </dl>
        </SidebarBlock>
        <SidebarBlock className="space-y-1">
          <label className="text-fg/90 flex h-8 items-center justify-between px-1 text-sm">
            {t("console.network.ports.diagram")}
            <Toggle
              checked={showDiagram}
              onChange={setShowDiagram}
              label={t("console.network.ports.diagram")}
            />
          </label>
          <label className="text-fg/90 flex h-8 items-center justify-between px-1 text-sm">
            {t("console.network.ports.connectedDevices")}
            <Toggle
              checked={showDevices}
              onChange={setShowDevices}
              disabled={!showDiagram}
              label={t("console.network.ports.connectedDevices")}
            />
          </label>
        </SidebarBlock>
        <SidebarSection title={t("console.network.ports.status")}>
          <CheckRow
            checked={status.has("up")}
            onChange={(v) => setStatus(toggle(status, "up", v))}
            label={t("console.network.ports.inUse")}
            count={count("status", (p) => p.up)}
          />
          <CheckRow
            checked={status.has("down")}
            onChange={(v) => setStatus(toggle(status, "down", v))}
            label={t("console.network.port.notConnectedWord")}
            count={count("status", (p) => !p.up)}
          />
        </SidebarSection>
        {pvidList.length > 0 && (
          <SidebarSection title={t("console.network.panel.nativeVlan")}>
            {pvidList.map((id) => (
              <CheckRow
                key={id}
                checked={pvids.has(id)}
                onChange={(v) => setPvids(toggle(pvids, id, v))}
                label={model.vlanName(id)}
                count={count("pvid", (p) => p.pvid === id)}
              />
            ))}
          </SidebarSection>
        )}
        {speedList.length > 0 && (
          <SidebarSection title={t("console.network.ports.linkSpeed")}>
            {speedList.map((s) => (
              <CheckRow
                key={s}
                checked={speeds.has(s)}
                onChange={(v) => setSpeeds(toggle(speeds, s, v))}
                label={s}
                count={count("speed", (p) => speedLabel(p) === s)}
              />
            ))}
          </SidebarSection>
        )}
        {tab === "main" && (
          <SidebarSection title={t("console.network.ports.media")}>
            <CheckRow
              checked={media.has("rj45")}
              onChange={(v) => setMedia(toggle(media, "rj45", v))}
              label="RJ45"
              count={count("media", (p) => p.media === "rj45")}
            />
            <CheckRow
              checked={media.has("sfp")}
              onChange={(v) => setMedia(toggle(media, "sfp", v))}
              label="SFP+"
              count={count("media", (p) => p.media === "sfp")}
            />
          </SidebarSection>
        )}
        <SidebarLinks>
          <button
            type="button"
            className={cn(
              "u-link",
              !filtered && "text-fg-faint pointer-events-none",
            )}
            disabled={!filtered}
            onClick={() => {
              setStatus(new Set());
              setPvids(new Set());
              setSpeeds(new Set());
              setMedia(new Set());
            }}
          >
            {t("console.network.clearFilters")}
          </button>
        </SidebarLinks>
      </>
    );

    const cols = 11;
    return (
      <SidebarPage sidebar={sidebar} storageKey="network-ports">
        <PageBody className="pt-4">
          {showDiagram && (
            <div className="mb-6">
              <PortDiagram
                model={model}
                showDevices={showDevices}
                selected={open != null ? [open] : []}
                onSelect={(p) => setOpen(p.number)}
              />
            </div>
          )}
          <Table
            minWidth={1000}
            head={
              tab === "main" ? (
                <>
                  <SortTh k="port" sort={sort} onSort={onSort}>
                    {t("console.network.clients.port")}
                  </SortTh>
                  <SortTh k="name" sort={sort} onSort={onSort}>
                    {t("console.network.panel.name")}
                  </SortTh>
                  <th>{t("console.network.panel.connection")}</th>
                  <th>{t("console.network.panel.nativeVlan")}</th>
                  <SortTh k="speed" sort={sort} onSort={onSort}>
                    {t("console.network.panel.speed")}
                  </SortTh>
                  <SortTh k="clients" sort={sort} onSort={onSort} right>
                    {t("console.network.panel.clients")}
                  </SortTh>
                  <SortTh k="txRate" sort={sort} onSort={onSort} right>
                    {t("console.network.ports.txRate")}
                  </SortTh>
                  <SortTh k="rxRate" sort={sort} onSort={onSort} right>
                    {t("console.network.ports.rxRate")}
                  </SortTh>
                  <SortTh k="txSum" sort={sort} onSort={onSort} right>
                    {t("console.network.ports.txSum")}
                  </SortTh>
                  <SortTh k="rxSum" sort={sort} onSort={onSort} right>
                    {t("console.network.ports.rxSum")}
                  </SortTh>
                  <SortTh k="errors" sort={sort} onSort={onSort} right>
                    {t("console.network.ports.errors")}
                  </SortTh>
                </>
              ) : (
                <>
                  <SortTh k="port" sort={sort} onSort={onSort}>
                    {t("console.network.clients.port")}
                  </SortTh>
                  <SortTh k="name" sort={sort} onSort={onSort}>
                    {t("console.network.panel.name")}
                  </SortTh>
                  <th>{t("console.network.panel.module")}</th>
                  <SortTh k="speed" sort={sort} onSort={onSort}>
                    {t("console.network.panel.speed")}
                  </SortTh>
                  <th>{t("console.network.panel.connection")}</th>
                  <th>{t("console.network.panel.nativeVlan")}</th>
                  <th className="text-right">
                    {t("console.network.ports.temperature")}
                  </th>
                  <th className="text-right">
                    {t("console.network.ports.voltage")}
                  </th>
                  <th className="text-right">
                    {t("console.network.ports.txPower")}
                  </th>
                  <th className="text-right">
                    {t("console.network.ports.rxPower")}
                  </th>
                  <th className="text-right">
                    {t("console.network.panel.vendor")}
                  </th>
                </>
              )
            }
          >
            {rows.length === 0 && (
              <EmptyRow
                colSpan={cols}
                title={t("console.network.ports.noMatch")}
              />
            )}
            {rows.map((p) => {
              const optic = p.optic;
              const diag = (v: string | undefined) =>
                optic?.present
                  ? v || (
                      <span title={t("console.network.ports.notReported")}>
                        –
                      </span>
                    )
                  : "–";
              return (
                <tr
                  key={p.number}
                  className={cn(open === p.number && "is-selected")}
                  onClick={() => setOpen(p.number)}
                >
                  <td>
                    <span className="inline-flex items-center gap-3">
                      <PortSquare port={p} size="s" />
                      <span className="nw-num">{p.number}</span>
                    </span>
                  </td>
                  <td className="text-fg">
                    <span className="inline-flex items-center gap-2">
                      {p.name}
                      {canWrite.port(p.number) && portLock(model, p, t) && (
                        <span
                          title={`${portLock(model, p, t)} ${t("console.network.write.ownUi")}`}
                        >
                          <Lock
                            className="text-fg-faint size-3.5"
                            aria-label={t("console.network.write.locked")}
                          />
                        </span>
                      )}
                    </span>
                  </td>
                  {tab === "main" ? (
                    <>
                      <td>
                        <ConnectionCell port={p} model={model} />
                      </td>
                      <td>{p.pvid != null ? model.vlanName(p.pvid) : "–"}</td>
                      <td>
                        <SpeedCell port={p} />
                      </td>
                      <td className="u-num text-right">
                        {p.up ? n(p.macs.length) : "–"}
                      </td>
                      <td className="u-num text-right">
                        {p.up ? formatBps(p.rate?.tx) : "–"}
                      </td>
                      <td className="u-num text-right">
                        {p.up ? formatBps(p.rate?.rx) : "–"}
                      </td>
                      <td
                        className="u-num text-right"
                        style={{ color: "var(--nw-tx)" }}
                      >
                        {formatBytes(p.stats.tx_bytes)}
                      </td>
                      <td className="u-num text-right">
                        {formatBytes(p.stats.rx_bytes)}
                      </td>
                      <td
                        className={cn(
                          "u-num text-right",
                          p.errors > 0 && "text-danger",
                        )}
                      >
                        {n(p.errors)}
                      </td>
                    </>
                  ) : (
                    <>
                      <td>
                        {optic?.present || p.up ? (
                          t("console.network.ports.inserted")
                        ) : (
                          <span className="text-fg-faint">
                            {t("console.network.ports.empty")}
                          </span>
                        )}
                      </td>
                      <td>
                        <SpeedCell port={p} />
                      </td>
                      <td>
                        <ConnectionCell port={p} model={model} />
                      </td>
                      <td>{p.pvid != null ? model.vlanName(p.pvid) : "–"}</td>
                      <td className="u-num text-right">
                        {diag(optic?.temperature)}
                      </td>
                      <td className="u-num text-right">
                        {diag(optic?.voltage)}
                      </td>
                      <td className="u-num text-right">
                        {diag(optic?.txPower)}
                      </td>
                      <td className="u-num text-right">
                        {diag(optic?.rxPower)}
                      </td>
                      <td className="text-right">{diag(optic?.vendor)}</td>
                    </>
                  )}
                </tr>
              );
            })}
          </Table>
        </PageBody>
        {open != null && (
          <PortPanel
            swId={state.id!}
            model={model}
            port={model.ports.find((p) => p.number === open)}
            onClose={() => setOpen(null)}
          />
        )}
      </SidebarPage>
    );
  }
}
