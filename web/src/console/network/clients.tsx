// Client Devices, ported from the switch UI's (src/pages/Clients.tsx,
// clients.css; owner screenshot switch-61): search, hide the devices behind
// the uplink and private addresses, Port and Network filters, names and icons
// from the identity chain (model.ts), one row per device and network, and
// how long each has been seen. A row opens the client's side panel.
import { useState, type ReactNode } from "react";
import { useSearch } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { cn } from "@/lib/utils";
import {
  CheckRow,
  EmptyRow,
  PageBody,
  SearchField,
  SidebarBlock,
  SidebarLinks,
  SidebarPage,
  SidebarSection,
  Table,
  Toggle,
} from "../ui";
import {
  formatDuration,
  speedInfo,
  useNow,
  useSwitch,
  type ClientEntry,
  type SwitchModel,
} from "./model";
import { ClientPanel } from "./panels";
import { DeviceIcon, SwitchGate } from "./parts";

type SortKey = "name" | "ip" | "port" | "network" | "mac" | "seen";

const ipValue = (ip: string) =>
  ip ? ip.split(".").reduce((a, o) => a * 256 + (Number(o) || 0), 0) : Infinity;

function toggle<T>(set: Set<T>, v: T, on: boolean): Set<T> {
  const next = new Set(set);
  if (on) next.add(v);
  else next.delete(v);
  return next;
}

export function NetworkClientsPage() {
  const { t } = useTranslation();
  const state = useSwitch();
  const search = useSearch({ strict: false }) as { port?: string };
  const [query, setQuery] = useState("");
  const [hideUplink, setHideUplink] = useState(true);
  const [hidePrivate, setHidePrivate] = useState(false);
  const [ports, setPorts] = useState<Set<number>>(
    () => new Set(search.port ? [Number(search.port)] : []),
  );
  const [vlans, setVlans] = useState<Set<number>>(new Set());
  const [sort, setSort] = useState<{ key: SortKey; dir: 1 | -1 }>({
    key: "name",
    dir: 1,
  });
  const [open, setOpen] = useState<string | null>(null);
  const now = useNow(1000);

  const onSort = (k: SortKey) =>
    setSort((s) =>
      s.key === k
        ? { key: k, dir: (s.dir * -1) as 1 | -1 }
        : { key: k, dir: k === "seen" ? -1 : 1 },
    );

  return <SwitchGate state={state}>{(model) => body(model)}</SwitchGate>;

  function body(model: SwitchModel) {
    const uplink = model.uplink;
    const all = model.clients;
    const q = query.trim().toLowerCase();
    const hex = q.replace(/[^0-9a-f]/g, "");
    const matchesSearch = (c: ClientEntry) => {
      if (!q) return true;
      const id = model.identify(c.mac);
      if (
        [id.name, id.vendor, id.ip, c.mac, id.model].some((s) =>
          s.toLowerCase().includes(q),
        )
      )
        return true;
      return hex.length >= 4 && c.mac.replace(/:/g, "").includes(hex);
    };
    // Filters are OR within a section and AND across sections; the counts use every row.
    const keep = (c: ClientEntry) =>
      (!ports.size || (c.port != null && ports.has(c.port))) &&
      (!vlans.size || vlans.has(c.vlan)) &&
      !(
        hideUplink &&
        uplink &&
        !ports.has(uplink.number) &&
        c.port === uplink.number
      ) &&
      !(hidePrivate && model.identify(c.mac).isPrivate) &&
      matchesSearch(c);
    const portCounts = new Map<number, number>();
    const vlanCounts = new Map<number, number>();
    for (const c of all) {
      if (c.port != null)
        portCounts.set(c.port, (portCounts.get(c.port) ?? 0) + 1);
      vlanCounts.set(c.vlan, (vlanCounts.get(c.vlan) ?? 0) + 1);
    }
    const value = (c: ClientEntry): number | string => {
      const id = model.identify(c.mac);
      switch (sort.key) {
        case "name":
          return `${id.source === "mac" ? "~" : ""}${id.name.toLowerCase()}`;
        case "ip":
          return ipValue(id.ip);
        case "port":
          return (c.port ?? 99) * 10000 + c.vlan;
        case "network":
          return model.vlanName(c.vlan).toLowerCase();
        case "mac":
          return c.mac;
        case "seen":
          return c.first ? now - c.first : -1;
      }
    };
    const rows = all.filter(keep).sort((a, b) => {
      const va = value(a);
      const vb = value(b);
      return (
        (va < vb ? -1 : va > vb ? 1 : a.mac.localeCompare(b.mac)) * sort.dir
      );
    });
    const filtered = Boolean(
      ports.size || vlans.size || hidePrivate || !hideUplink || q,
    );
    const openClient = open
      ? all.find((c) => `${c.mac}-${c.vlan}` === open)
      : undefined;

    const th = (k: SortKey, children: ReactNode) => (
      <th
        key={k}
        aria-sort={
          sort.key === k
            ? sort.dir === 1
              ? "ascending"
              : "descending"
            : undefined
        }
      >
        <button
          type="button"
          className={cn("cursor-pointer", sort.key === k && "text-brand")}
          onClick={() => onSort(k)}
        >
          {children}
        </button>
      </th>
    );

    const sidebar = (
      <>
        <SidebarBlock className="space-y-1">
          <label className="text-fg/90 flex min-h-8 items-center justify-between gap-3 px-1 text-sm">
            {t("console.network.clients.hideUplink")}
            <Toggle
              checked={hideUplink}
              onChange={setHideUplink}
              label={t("console.network.clients.hideUplink")}
            />
          </label>
          <label className="text-fg/90 flex min-h-8 items-center justify-between gap-3 px-1 text-sm">
            {t("console.network.clients.hidePrivate")}
            <Toggle
              checked={hidePrivate}
              onChange={setHidePrivate}
              label={t("console.network.clients.hidePrivate")}
            />
          </label>
        </SidebarBlock>
        <SidebarSection title={t("console.network.clients.port")}>
          {model.ports
            .filter((p) => portCounts.has(p.number))
            .map((p) => (
              <CheckRow
                key={p.number}
                checked={ports.has(p.number)}
                onChange={(v) => setPorts(toggle(ports, p.number, v))}
                label={
                  p.isUplink
                    ? `${p.name} · ${t("console.network.port.uplink")}`
                    : p.name
                }
                count={portCounts.get(p.number)}
              />
            ))}
        </SidebarSection>
        <SidebarSection title={t("console.network.clients.network")}>
          {[...vlanCounts.entries()]
            .sort((a, b) => a[0] - b[0])
            .map(([id, n]) => (
              <CheckRow
                key={id}
                checked={vlans.has(id)}
                onChange={(v) => setVlans(toggle(vlans, id, v))}
                label={model.vlanName(id)}
                count={n}
              />
            ))}
        </SidebarSection>
        <SidebarLinks>
          <button
            type="button"
            className={cn(
              "u-link",
              !filtered && "text-fg-faint pointer-events-none",
            )}
            disabled={!filtered}
            onClick={() => {
              setPorts(new Set());
              setVlans(new Set());
              setHidePrivate(false);
              setHideUplink(true);
              setQuery("");
            }}
          >
            {t("console.network.clearFilters")}
          </button>
        </SidebarLinks>
      </>
    );

    return (
      <SidebarPage sidebar={sidebar} storageKey="network-clients">
        <div className="flex shrink-0 items-center gap-4 px-4 pt-3 pb-2 lg:px-5">
          <SearchField
            value={query}
            onChange={setQuery}
            placeholder={t("console.network.clients.search")}
            className="w-full max-w-[380px]"
          />
          <span className="text-fg-muted text-sm whitespace-nowrap">
            {t("console.network.clients.countOf", {
              shown: rows.length,
              total: all.length,
            })}
          </span>
        </div>
        <PageBody>
          <Table
            minWidth={980}
            head={
              <>
                {th("name", t("console.network.panel.name"))}
                {th("ip", t("console.network.clients.ip"))}
                {th("port", t("console.network.clients.port"))}
                {th("network", t("console.network.clients.network"))}
                {th("mac", t("console.network.clients.mac"))}
                {th("seen", t("console.network.clients.seenFor"))}
              </>
            }
          >
            {!state.clientsLoaded && (
              <EmptyRow colSpan={6} title={t("console.network.loading")} />
            )}
            {state.clientsLoaded && all.length === 0 && (
              <EmptyRow
                colSpan={6}
                title={t("console.network.dash.noDevices")}
              />
            )}
            {state.clientsLoaded && all.length > 0 && rows.length === 0 && (
              <EmptyRow
                colSpan={6}
                title={t("console.network.clients.noMatch")}
              />
            )}
            {rows.map((c) => {
              const key = `${c.mac}-${c.vlan}`;
              const id = model.identify(c.mac);
              const port = model.ports.find((p) => p.number === c.port);
              const speed = port?.up ? speedInfo(port.speedMbps) : null;
              const sub =
                id.model ||
                (id.vendor && !id.name.startsWith(id.vendor)
                  ? id.vendor
                  : "") ||
                (id.isPrivate
                  ? t("console.network.clients.privateAddress")
                  : "");
              return (
                <tr
                  key={key}
                  className={cn(open === key && "is-selected")}
                  onClick={() => setOpen(key)}
                >
                  <td>
                    <span className="flex items-center gap-3 py-1">
                      <span className="bg-ink-700 text-fg-muted grid size-8 shrink-0 place-items-center rounded-lg">
                        <DeviceIcon category={id.category} />
                      </span>
                      <span className="min-w-0">
                        <span
                          className={cn(
                            "text-fg block truncate",
                            id.source === "mac" && "nw-num",
                          )}
                        >
                          {id.name}
                        </span>
                        {sub && (
                          <span className="text-fg-faint block truncate text-xs">
                            {sub}
                          </span>
                        )}
                      </span>
                    </span>
                  </td>
                  <td className="u-num">{id.ip || "–"}</td>
                  <td>
                    {port ? (
                      <span className="inline-flex items-center gap-2">
                        <span
                          className="size-2 rounded-[2px]"
                          style={{
                            background: speed?.color ?? "var(--nw-port-off)",
                          }}
                        />
                        {port.name}
                        {port.isUplink && (
                          <span className="u-pill">
                            {t("console.network.port.uplink")}
                          </span>
                        )}
                      </span>
                    ) : (
                      "–"
                    )}
                  </td>
                  <td>{model.vlanName(c.vlan)}</td>
                  <td className="u-num">{c.mac}</td>
                  <td className="u-num">
                    {c.first ? formatDuration((now - c.first) / 1000) : "–"}
                  </td>
                </tr>
              );
            })}
          </Table>
        </PageBody>
        <ClientPanel
          swId={state.id!}
          model={model}
          client={openClient}
          onClose={() => setOpen(null)}
        />
      </SidebarPage>
    );
  }
}
