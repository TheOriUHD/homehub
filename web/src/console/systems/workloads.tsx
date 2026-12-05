// Workloads: every Docker container and every Proxmox guest in one table,
// after UniFi Network's Clients page (screenshot 5).
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { Binoculars, Box, Container, Monitor } from "lucide-react";
import type { DockerContainer, Integration, PveGuest } from "@/lib/api";
import { useIntegrations } from "@/lib/systems";
import { cn, formatBytes, formatDateTime, formatDuration } from "@/lib/utils";
import { PageLoader } from "@/ui/misc";
import { formatPorts } from "@/pages/docker/containers";
import {
  CheckRow,
  Empty,
  EmptyRow,
  Notice,
  PageBody,
  SearchField,
  SidebarBlock,
  SidebarLinks,
  SidebarPage,
  SidebarSection,
  SidePanel,
  StatusDot,
  type Tone,
} from "../ui";
import { SortTh, compare, pct, useDockerContainers, usePveGuests, useSort } from "./common";
import { Facts, OpenButton, PanelHeader, STATS_TAB_ICON, StatsTab, usePanelId, usePanelTab, useResourceSeries } from "./panel";

type Kind = "container" | "qemu" | "lxc";
const KINDS: Kind[] = ["container", "qemu", "lxc"];
const KIND_ICON = { container: Container, qemu: Monitor, lxc: Box } as const;

/** One row: a container or a guest, flattened to the columns both share. */
type Workload = {
  key: string;
  kind: Kind;
  name: string;
  /** The system it runs on, and for guests the node. */
  system: Integration;
  host: string;
  state: string;
  detail: string;
  cpu: number | null;
  memUsed: number | null;
  memMax: number | null;
  uptime: string;
  ports: string;
  to: string;
  /** The metrics resource it records under. */
  resource: string;
  project: string;
  created: string;
  cores: number | null;
};

/** Docker and Proxmox name their states differently; the filter speaks one language. */
function stateGroup(state: string): "running" | "stopped" | "paused" | "other" {
  if (state === "running") return "running";
  if (state === "exited" || state === "stopped" || state === "created" || state === "dead") return "stopped";
  if (state === "paused" || state === "suspended") return "paused";
  return "other";
}

const stateTone = (state: string): Tone => {
  const g = stateGroup(state);
  if (state === "dead") return "bad";
  return g === "running" ? "ok" : g === "paused" || state === "restarting" ? "warn" : "off";
};

type SortKey = "name" | "kind" | "host" | "state" | "cpu" | "mem";

export function WorkloadsPage() {
  const { t } = useTranslation();
  const [openId, setOpenId] = usePanelId();
  const integrations = useIntegrations();
  const all = useMemo(() => (integrations.data ?? []).filter((r) => r.enabled), [integrations.data]);
  const dockerHosts = useMemo(() => all.filter((r) => r.type === "docker").sort((a, b) => a.name.localeCompare(b.name)), [all]);
  const pveSystems = useMemo(() => all.filter((r) => r.type === "proxmox").sort((a, b) => a.name.localeCompare(b.name)), [all]);
  const containers = useDockerContainers(dockerHosts);
  const guests = usePveGuests(pveSystems);

  const [query, setQuery] = useState("");
  const [kinds, setKinds] = useState<Set<string>>(new Set());
  const [states, setStates] = useState<Set<string>>(new Set());
  const [hosts, setHosts] = useState<Set<string>>(new Set());
  const { sort, toggle } = useSort<SortKey>("name");

  const workloads = useMemo(() => {
    const out: Workload[] = [];
    dockerHosts.forEach((host, i) => {
      for (const c of (containers[i]?.data ?? []) as DockerContainer[]) {
        out.push({
          key: `d/${host.id}/${c.name}`,
          kind: "container",
          name: c.name,
          system: host,
          host: host.name,
          state: c.state,
          detail: c.image,
          cpu: null,
          memUsed: null,
          memMax: null,
          uptime: c.state === "running" ? c.status : "",
          ports: c.ports?.length ? formatPorts(c.ports) : "",
          to: `/docker/${host.id}/containers/${encodeURIComponent(c.name)}`,
          resource: `docker/${host.id}/container/${c.name}`,
          project: c.composeProject ?? "",
          created: c.created,
          cores: null,
        });
      }
    });
    pveSystems.forEach((pve, i) => {
      for (const g of (guests[i]?.data ?? []) as PveGuest[]) {
        if (g.template) continue;
        const running = g.status === "running";
        out.push({
          key: `p/${pve.id}/${g.vmid}`,
          kind: g.kind,
          name: g.name || String(g.vmid),
          system: pve,
          host: pveSystems.length > 1 ? `${pve.name} / ${g.node}` : g.node,
          state: g.status,
          detail: `${g.vmid}`,
          cpu: running ? g.cpu : null,
          memUsed: running ? g.memBytes : null,
          memMax: g.maxMemBytes || null,
          uptime: running && g.uptimeSeconds > 0 ? formatDuration(g.uptimeSeconds) : "",
          ports: "",
          to: `/pve/${pve.id}/guests/${g.vmid}`,
          resource: `proxmox/${pve.id}/guest/${g.vmid}`,
          project: "",
          created: "",
          cores: g.maxCpu || null,
        });
      }
    });
    return out;
  }, [dockerHosts, containers, pveSystems, guests]);

  const loading = integrations.isLoading || [...containers, ...guests].some((q) => q.isLoading);
  const failed = [
    ...dockerHosts.filter((_, i) => containers[i]?.isError),
    ...pveSystems.filter((_, i) => guests[i]?.isError),
  ];

  const kindLabel = (k: Kind) => t(`console.systems.workloads.kind.${k}`);
  const stateLabel = (s: string) => t(`console.systems.workloads.state.${s}`);

  const needle = query.trim().toLowerCase();
  const byQuery = workloads.filter(
    (w) =>
      !needle ||
      w.name.toLowerCase().includes(needle) ||
      w.detail.toLowerCase().includes(needle) ||
      w.host.toLowerCase().includes(needle),
  );
  const pass = (w: Workload, skip: "kind" | "state" | "host" | "") =>
    (skip === "kind" || kinds.size === 0 || kinds.has(w.kind)) &&
    (skip === "state" || states.size === 0 || states.has(stateGroup(w.state))) &&
    (skip === "host" || hosts.size === 0 || hosts.has(w.host));
  const count = (skip: "kind" | "state" | "host", key: (w: Workload) => string) => {
    const m = new Map<string, number>();
    for (const w of byQuery) if (pass(w, skip)) m.set(key(w), (m.get(key(w)) ?? 0) + 1);
    return m;
  };
  const kindCounts = count("kind", (w) => w.kind);
  const stateCounts = count("state", (w) => stateGroup(w.state));
  const hostCounts = count("host", (w) => w.host);
  const presentKinds = KINDS.filter((k) => workloads.some((w) => w.kind === k));
  const presentStates = (["running", "stopped", "paused", "other"] as const).filter((s) => workloads.some((w) => stateGroup(w.state) === s));
  const presentHosts = [...new Set(workloads.map((w) => w.host))].sort((a, b) => a.localeCompare(b));

  const visible = byQuery
    .filter((w) => pass(w, ""))
    .sort((a, b) => {
      const v = (w: Workload): string | number => {
        switch (sort.key) {
          case "name":
            return w.name;
          case "kind":
            return KINDS.indexOf(w.kind);
          case "host":
            return w.host;
          case "state":
            return ["running", "paused", "other", "stopped"].indexOf(stateGroup(w.state));
          case "cpu":
            return w.cpu ?? -1;
          case "mem":
            return w.memUsed ?? -1;
        }
      };
      return sort.dir * compare(v(a), v(b)) || a.name.localeCompare(b.name);
    });

  const flip = (set: Set<string>, value: string, on: boolean) => {
    const next = new Set(set);
    if (on) next.add(value);
    else next.delete(value);
    return next;
  };
  const filtered = query !== "" || kinds.size + states.size + hosts.size > 0;

  const sidebar = (
    <>
      <SidebarBlock>
        <SearchField value={query} onChange={setQuery} />
      </SidebarBlock>
      {presentKinds.length > 0 && (
        <SidebarSection title={t("console.systems.workloads.kindTitle")}>
          {presentKinds.map((k) => (
            <CheckRow
              key={k}
              checked={kinds.has(k)}
              onChange={(on) => setKinds((p) => flip(p, k, on))}
              label={kindLabel(k)}
              count={kindCounts.get(k) ?? 0}
            />
          ))}
        </SidebarSection>
      )}
      {presentStates.length > 0 && (
        <SidebarSection title={t("console.systems.workloads.stateTitle")}>
          {presentStates.map((s) => (
            <CheckRow
              key={s}
              checked={states.has(s)}
              onChange={(on) => setStates((p) => flip(p, s, on))}
              label={stateLabel(s)}
              count={stateCounts.get(s) ?? 0}
            />
          ))}
        </SidebarSection>
      )}
      {presentHosts.length > 1 && (
        <SidebarSection title={t("console.systems.workloads.hostTitle")}>
          {presentHosts.map((h) => (
            <CheckRow
              key={h}
              checked={hosts.has(h)}
              onChange={(on) => setHosts((p) => flip(p, h, on))}
              label={h}
              count={hostCounts.get(h) ?? 0}
            />
          ))}
        </SidebarSection>
      )}
      <SidebarLinks>
        <button
          type="button"
          className="u-link"
          aria-disabled={!filtered}
          onClick={() => {
            setQuery("");
            setKinds(new Set());
            setStates(new Set());
            setHosts(new Set());
          }}
        >
          {t("console.ui.clearFilters")}
        </button>
      </SidebarLinks>
    </>
  );

  if (loading && workloads.length === 0) return <PageLoader />;

  const COLS = 10;
  return (
    <SidebarPage sidebar={sidebar} storageKey="workloads">
      <PageBody className="pt-3">
        {failed.length > 0 && (
          <Notice tone="warn" className="my-3">
            {t("console.systems.workloads.unreachable", { names: failed.map((f) => f.name).join(", ") })}
          </Notice>
        )}
        {dockerHosts.length + pveSystems.length === 0 ? (
          <Empty icon={Container} title={t("console.systems.workloads.emptyTitle")}>
            {t("console.systems.workloads.emptyBody")}
          </Empty>
        ) : (
          <table className="u-tbl u-tbl-hover" style={{ minWidth: 1000 }}>
            <thead>
              <tr>
                <th className="w-[18px] pr-0" aria-hidden />
                <SortTh k="name" sort={sort} onSort={toggle}>
                  {t("console.systems.workloads.cols.name")}
                </SortTh>
                <SortTh k="kind" sort={sort} onSort={toggle}>
                  {t("console.systems.workloads.cols.kind")}
                </SortTh>
                <SortTh k="host" sort={sort} onSort={toggle}>
                  {t("console.systems.workloads.cols.host")}
                </SortTh>
                <SortTh k="state" sort={sort} onSort={toggle}>
                  {t("console.systems.workloads.cols.state")}
                </SortTh>
                <th>{t("console.systems.workloads.cols.detail")}</th>
                <SortTh k="cpu" sort={sort} onSort={toggle}>
                  {t("console.systems.workloads.cols.cpu")}
                </SortTh>
                <SortTh k="mem" sort={sort} onSort={toggle}>
                  {t("console.systems.workloads.cols.memory")}
                </SortTh>
                <th>{t("console.systems.workloads.cols.uptime")}</th>
                <th className="w-full">{t("console.systems.workloads.cols.ports")}</th>
              </tr>
            </thead>
            <tbody>
              {visible.length === 0 && (
                <EmptyRow colSpan={COLS} title={t("console.systems.workloads.noMatchTitle")}>
                  {t("console.systems.workloads.noMatchBody")}
                </EmptyRow>
              )}
              {visible.map((w) => {
                const Icon = KIND_ICON[w.kind];
                const tone = stateTone(w.state);
                const open = () => setOpenId(w.key);
                return (
                  <tr key={w.key} className={cn(tone === "off" && "is-faded", w.key === openId && "is-selected")} onClick={open} tabIndex={0} onKeyDown={(e) => e.key === "Enter" && open()}>
                    <td className="pr-0">
                      <StatusDot tone={tone} />
                    </td>
                    <td className="text-fg/90 max-w-[220px] truncate">
                      <span className="flex items-center gap-2.5">
                        <Icon className="text-fg-muted size-4 shrink-0" />
                        <span className="truncate">{w.name}</span>
                      </span>
                    </td>
                    <td>{kindLabel(w.kind)}</td>
                    <td className="max-w-[170px] truncate" title={w.host}>{w.host}</td>
                    <td className={cn(tone === "bad" && "text-danger", tone === "warn" && "text-warn")}>
                      {w.kind === "container" ? t(`docker.containers.state.${w.state}`, { defaultValue: w.state }) : t(`pve.guests.status.${w.state}`, { defaultValue: w.state })}
                    </td>
                    <td className="max-w-[220px] truncate" title={w.detail}>
                      {w.kind === "container" ? w.detail : t("console.systems.workloads.vmid", { id: w.detail })}
                    </td>
                    <td className="u-num">{w.cpu === null ? "-" : pct(w.cpu)}</td>
                    <td className="u-num">{w.memUsed === null ? "-" : w.memMax ? `${formatBytes(w.memUsed)} / ${formatBytes(w.memMax)}` : formatBytes(w.memUsed)}</td>
                    <td className="max-w-[130px] truncate" title={w.uptime || undefined}>{w.uptime || "-"}</td>
                    <td className="max-w-0 truncate" title={w.ports || undefined}>
                      {w.ports || "-"}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </PageBody>
      {workloads.length > 0 && (
        <div className="border-line text-fg-muted flex h-12 shrink-0 items-center border-t px-5 text-xs tabular-nums">
          {t("console.systems.workloads.footer", { shown: visible.length, total: workloads.length })}
        </div>
      )}
      <WorkloadPanel w={workloads.find((x) => x.key === openId)} onClose={() => setOpenId(undefined)} />
    </SidebarPage>
  );
}

/** The panel a row opens: the workload at a glance, its series, and the way to its detail page. */
function WorkloadPanel({ w, onClose }: { w: Workload | undefined; onClose: () => void }) {
  const { t } = useTranslation();
  const series = useResourceSeries((r) => r === w?.resource, !!w);
  const tabs = [
    { id: "overview", icon: Binoculars, label: t("console.systems.panel.overview") },
    ...(series.length > 0 ? [{ id: "stats", icon: STATS_TAB_ICON, label: t("console.systems.panel.stats") }] : []),
  ];
  const [tab, setTab] = usePanelTab(tabs);
  if (!w) return null;
  const tone = stateTone(w.state);
  const state = w.kind === "container" ? t(`docker.containers.state.${w.state}`, { defaultValue: w.state }) : t(`pve.guests.status.${w.state}`, { defaultValue: w.state });
  const kind = t(`console.systems.workloads.kind.${w.kind}`);
  return (
    <SidePanel open onClose={onClose} title={w.name} subtitle={kind} tabs={tabs} tab={tab} onTab={setTab}>
      {tab === "stats" ? (
        <StatsTab series={series} base={w.resource} />
      ) : (
        <>
          <PanelHeader
            icon={KIND_ICON[w.kind]}
            name={w.name}
            status={state}
            tone={tone}
            sub={t("console.systems.panel.runsOn", { host: w.host })}
          >
            <OpenButton to={w.to}>
              {w.kind === "container" ? t("console.systems.panel.openContainer") : t("console.systems.panel.openGuest")}
            </OpenButton>
          </PanelHeader>
          <Facts
            rows={[
              { label: t("console.systems.workloads.cols.kind"), value: kind },
              { label: t("console.systems.workloads.cols.host"), value: w.host, title: w.host },
              { label: t("console.systems.workloads.cols.state"), value: state },
              w.kind === "container"
                ? { label: t("console.systems.panel.image"), value: w.detail, title: w.detail }
                : { label: t("console.systems.panel.vmid"), value: w.detail },
              !!w.project && { label: t("console.systems.panel.project"), value: w.project },
              !!w.ports && { label: t("console.systems.workloads.cols.ports"), value: w.ports, title: w.ports },
              !!w.uptime && { label: t("console.systems.workloads.cols.uptime"), value: w.uptime },
              w.cpu !== null && { label: t("console.systems.workloads.cols.cpu"), value: w.cores ? t("console.systems.panel.cpuOfCores", { value: pct(w.cpu), count: w.cores }) : pct(w.cpu) },
              w.memUsed !== null && {
                label: t("console.systems.workloads.cols.memory"),
                value: w.memMax ? `${formatBytes(w.memUsed)} / ${formatBytes(w.memMax)}` : formatBytes(w.memUsed),
              },
              w.memUsed === null && !!w.memMax && { label: t("console.systems.panel.memLimit"), value: formatBytes(w.memMax) },
              !!w.created && { label: t("console.systems.panel.created"), value: formatDateTime(w.created) },
            ]}
          />
        </>
      )}
    </SidePanel>
  );
}
