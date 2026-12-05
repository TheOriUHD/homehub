// Devices: every connected system as one dense table beside a filter
// sidebar, after UniFi Network's Devices page (screenshot 4).
import { Fragment, useMemo, useState } from "react";
import { Link, useSearch } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Binoculars, Boxes } from "lucide-react";
import type { Integration } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { SYSTEMS_RES, SYSTEM_TYPES, systemTypeIcon, systemTypeLabel, useIntegrations } from "@/lib/systems";
import { cn, formatDateTime, formatRelative } from "@/lib/utils";
import { PageLoader } from "@/ui/misc";
import {
  CheckRow,
  Empty,
  EmptyRow,
  PageBody,
  SearchField,
  SidebarBlock,
  SidebarLinks,
  SidebarPage,
  SidebarSection,
  SidePanel,
  StatusDot,
  Toggle,
  statusTone,
} from "../ui";
import { SortTh, compare, modulePath, systemAddress, useSort } from "./common";
import { Facts, Note, OpenButton, PanelHeader, STATS_TAB_ICON, StatsTab, usePanelId, usePanelTab, useResourceSeries } from "./panel";

type Status = Integration["status"];
const STATUSES: Status[] = ["connected", "degraded", "connecting", "pending", "unreachable", "disabled"];

/** A system's status as the table shows it: a switched-off system is "disabled" whatever it last reported. */
const statusOf = (row: Integration): Status => (row.enabled ? row.status : "disabled");

type SortKey = "type" | "name" | "status" | "address" | "changed";

export function DevicesPage() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const [openId, setOpenId] = usePanelId();
  const search = useSearch({ strict: false }) as { type?: string; status?: string };
  const integrations = useIntegrations();
  const rows = useMemo(() => integrations.data ?? [], [integrations.data]);

  const [query, setQuery] = useState("");
  const [grouped, setGrouped] = useState(false);
  const [statuses, setStatuses] = useState<Set<string>>(() => new Set(search.status ? [search.status] : []));
  const [types, setTypes] = useState<Set<string>>(() => new Set(search.type ? [search.type] : []));
  const { sort, toggle } = useSort<SortKey>("type");

  const typeLabel = (type: string) => systemTypeLabel(t, type);
  const typeOrder = (type: string) => {
    const i = (SYSTEM_TYPES as readonly string[]).indexOf(type);
    return i < 0 ? 999 : i;
  };

  // Counts follow the other filter, as UniFi's do: picking a type narrows the status counts.
  const needle = query.trim().toLowerCase();
  const matchesQuery = (row: Integration) =>
    !needle ||
    row.name.toLowerCase().includes(needle) ||
    typeLabel(row.type).toLowerCase().includes(needle) ||
    systemAddress(row).toLowerCase().includes(needle);
  const byQuery = rows.filter(matchesQuery);
  const statusCounts = countBy(byQuery.filter((r) => types.size === 0 || types.has(r.type)), statusOf);
  const typeCounts = countBy(byQuery.filter((r) => statuses.size === 0 || statuses.has(statusOf(r))), (r) => r.type);
  const allTypes = [...new Set(rows.map((r) => r.type))].sort((a, b) => typeOrder(a) - typeOrder(b) || a.localeCompare(b));
  const allStatuses = STATUSES.filter((s) => rows.some((r) => statusOf(r) === s));

  const visible = (() => {
    const key = (row: Integration): string | number => {
      switch (sort.key) {
        case "type":
          return typeOrder(row.type);
        case "name":
          return row.name;
        case "status":
          return STATUSES.indexOf(statusOf(row));
        case "address":
          return systemAddress(row) || "￿";
        case "changed":
          return -new Date(row.statusChangedAt).getTime();
      }
    };
    return byQuery
      .filter((r) => (statuses.size === 0 || statuses.has(statusOf(r))) && (types.size === 0 || types.has(r.type)))
      .sort((a, b) => sort.dir * compare(key(a), key(b)) || a.name.localeCompare(b.name));
  })();

  const filtered = query !== "" || statuses.size > 0 || types.size > 0;
  const clear = () => {
    setQuery("");
    setStatuses(new Set());
    setTypes(new Set());
  };
  const flip = (set: Set<string>, value: string, on: boolean) => {
    const next = new Set(set);
    if (on) next.add(value);
    else next.delete(value);
    return next;
  };

  const sidebar = (
    <>
      <SidebarBlock>
        <SearchField value={query} onChange={setQuery} />
      </SidebarBlock>
      <SidebarBlock>
        <label className="text-fg flex h-[34px] cursor-pointer items-center justify-between text-[13px] font-semibold">
          {t("console.systems.devices.groupByType")}
          <Toggle checked={grouped} onChange={setGrouped} label={t("console.systems.devices.groupByType")} />
        </label>
      </SidebarBlock>
      {allStatuses.length > 0 && (
        <SidebarSection title={t("console.systems.devices.status")}>
          {allStatuses.map((s) => (
            <CheckRow
              key={s}
              checked={statuses.has(s)}
              onChange={(on) => setStatuses((prev) => flip(prev, s, on))}
              label={t(`integrations.status.${s}`)}
              count={statusCounts.get(s) ?? 0}
            />
          ))}
        </SidebarSection>
      )}
      {allTypes.length > 0 && (
        <SidebarSection title={t("console.systems.devices.type")}>
          {allTypes.map((type) => (
            <CheckRow
              key={type}
              checked={types.has(type)}
              onChange={(on) => setTypes((prev) => flip(prev, type, on))}
              label={typeLabel(type)}
              count={typeCounts.get(type) ?? 0}
            />
          ))}
        </SidebarSection>
      )}
      <SidebarLinks>
        <button type="button" className="u-link" onClick={clear} aria-disabled={!filtered}>
          {t("console.ui.clearFilters")}
        </button>
        {can(SYSTEMS_RES, "configure") && (
          <Link to="/systems" className="u-link">
            {t("console.systems.devices.manage")}
          </Link>
        )}
      </SidebarLinks>
    </>
  );

  if (integrations.isLoading) return <PageLoader />;

  const groups = grouped
    ? allTypes.map((type) => ({ type, rows: visible.filter((r) => r.type === type) })).filter((g) => g.rows.length > 0)
    : [{ type: "", rows: visible }];
  const COLS = 8;

  return (
    <SidebarPage sidebar={sidebar} storageKey="devices">
      <PageBody className="pt-3">
        {rows.length === 0 ? (
          <Empty icon={Boxes} title={t("console.systems.devices.emptyTitle")}>
            {t("console.systems.devices.emptyBody")}
          </Empty>
        ) : (
          <table className="u-tbl u-tbl-hover" style={{ minWidth: 900 }}>
            <thead>
              <tr>
                <th className="w-[18px] pr-0" aria-hidden />
                <SortTh k="type" sort={sort} onSort={toggle} className="w-[64px]">
                  {t("console.systems.devices.cols.type")}
                </SortTh>
                <SortTh k="name" sort={sort} onSort={toggle}>
                  {t("console.systems.devices.cols.name")}
                </SortTh>
                <th>{t("console.systems.devices.cols.application")}</th>
                <SortTh k="status" sort={sort} onSort={toggle}>
                  {t("console.systems.devices.cols.status")}
                </SortTh>
                <SortTh k="address" sort={sort} onSort={toggle}>
                  {t("console.systems.devices.cols.address")}
                </SortTh>
                <SortTh k="changed" sort={sort} onSort={toggle}>
                  {t("console.systems.devices.cols.since")}
                </SortTh>
                <th className="w-full">{t("console.systems.devices.cols.message")}</th>
              </tr>
            </thead>
            <tbody>
              {visible.length === 0 && (
                <EmptyRow colSpan={COLS} title={t("console.systems.devices.noMatchTitle")}>
                  {t("console.systems.devices.noMatchBody")}
                </EmptyRow>
              )}
              {groups.map((g) => (
                <Fragment key={g.type || "all"}>
                  {grouped && (
                    <tr className="hover:bg-transparent">
                      <td colSpan={COLS} className="text-fg pt-3 text-[13px] font-semibold">
                        {typeLabel(g.type)} <span className="text-fg-faint font-normal">({g.rows.length})</span>
                      </td>
                    </tr>
                  )}
                  {g.rows.map((row) => (
                    <DeviceRow key={row.id} row={row} selected={row.id === openId} onOpen={() => setOpenId(row.id)} />
                  ))}
                </Fragment>
              ))}
            </tbody>
          </table>
        )}
      </PageBody>
      <DevicePanel row={rows.find((r) => r.id === openId)} onClose={() => setOpenId(undefined)} />
    </SidebarPage>
  );
}

function DeviceRow({ row, selected, onOpen }: { row: Integration; selected: boolean; onOpen: () => void }) {
  const { t } = useTranslation();
  const Icon = systemTypeIcon(row.type);
  const status = statusOf(row);
  const tone = statusTone(status);
  const address = systemAddress(row);
  const problem = row.enabled && row.status !== "connected" ? row.statusMessage : "";
  return (
    <tr
      className={cn(!row.enabled && "is-faded", selected && "is-selected")}
      onClick={onOpen}
      tabIndex={0}
      onKeyDown={(e) => e.key === "Enter" && onOpen()}
    >
      <td className="pr-0">
        <StatusDot tone={tone} />
      </td>
      <td>
        <Icon className="text-fg-muted size-[18px]" />
      </td>
      <td className="text-fg/90">{row.name}</td>
      <td>{systemTypeLabel(t, row.type)}</td>
      <td className={cn(tone === "bad" && "text-danger", tone === "warn" && "text-warn")}>{t(`integrations.status.${status}`)}</td>
      <td className="u-num">{address || "-"}</td>
      <td title={new Date(row.statusChangedAt).toLocaleString()}>{formatRelative(row.statusChangedAt)}</td>
      <td className="text-fg-faint max-w-0 truncate" title={problem || undefined}>
        {problem || "-"}
      </td>
    </tr>
  );
}

function countBy<T>(items: T[], key: (item: T) => string): Map<string, number> {
  const out = new Map<string, number>();
  for (const item of items) out.set(key(item), (out.get(key(item)) ?? 0) + 1);
  return out;
}

/** The panel a row opens: the system at a glance, its recorded series, and the way to its own page. */
function DevicePanel({ row, onClose }: { row: Integration | undefined; onClose: () => void }) {
  const { t } = useTranslation();
  const base = row ? `${row.type}/${row.id}` : "";
  // The system's own series and its parts (nodes, pools, disks); not every container or guest under it.
  const series = useResourceSeries(
    (r) => r === base || (r.startsWith(`${base}/`) && !/\/(container|guest)\//.test(r)),
    !!row,
  );
  const tabs = [
    { id: "overview", icon: Binoculars, label: t("console.systems.panel.overview") },
    ...(series.length > 0 ? [{ id: "stats", icon: STATS_TAB_ICON, label: t("console.systems.panel.stats") }] : []),
  ];
  const [tab, setTab] = usePanelTab(tabs);
  if (!row) return null;
  const status = statusOf(row);
  const tone = statusTone(status);
  const to = modulePath(row);
  const address = systemAddress(row);
  const type = systemTypeLabel(t, row.type);
  return (
    <SidePanel open onClose={onClose} title={row.name} subtitle={type} tabs={tabs} tab={tab} onTab={setTab}>
      {tab === "stats" ? (
        <StatsTab series={series} base={base} />
      ) : (
        <>
          <PanelHeader icon={systemTypeIcon(row.type)} name={row.name} status={t(`integrations.status.${status}`)} tone={tone} sub={address || type}>
            {to && <OpenButton to={to}>{t("console.systems.panel.openSystem", { name: type })}</OpenButton>}
          </PanelHeader>
          <Facts
            rows={[
              { label: t("console.systems.panel.type"), value: type },
              { label: t("console.systems.panel.status"), value: t(`integrations.status.${status}`), tone: tone === "ok" ? "ok" : tone === "off" ? undefined : tone },
              { label: t("console.systems.panel.since"), value: formatRelative(row.statusChangedAt), title: formatDateTime(row.statusChangedAt) },
              !!address && { label: t("console.systems.panel.address"), value: address },
              !!row.webUrl && {
                label: t("console.systems.panel.webUrl"),
                value: (
                  <a href={row.webUrl} target="_blank" rel="noreferrer" className="u-link">
                    {row.webUrl.replace(/^https?:\/\//, "")}
                  </a>
                ),
              },
              { label: t("console.systems.panel.added"), value: formatDateTime(row.createdAt) },
            ]}
          />
          {row.enabled && row.status !== "connected" && row.statusMessage && (
            <Note label={t("console.systems.panel.message")} tone={tone === "bad" ? "bad" : "warn"}>
              {row.statusMessage}
            </Note>
          )}
        </>
      )}
    </SidePanel>
  );
}
