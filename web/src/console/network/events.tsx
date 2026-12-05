// Events: the switch's log as HomeHub keeps it, laid out like UniFi's Logs
// (console screenshot 31): search, range, severity and type filters on the
// left, one dense table, problems first when asked. The lines are the switch
// UI's own wording (events-model.tsx). A row opens its side panel.
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { RefreshCw } from "lucide-react";
import { cn } from "@/lib/utils";
import {
  CheckRow,
  DetailSection,
  EmptyRow,
  InfoList,
  PageBody,
  SearchField,
  Segmented,
  SeverityBars,
  SidePanel,
  SidebarBlock,
  SidebarLinks,
  SidebarPage,
  SidebarSection,
  Table,
  Toggle,
  compactCount,
} from "../ui";
import { useEvents } from "./api";
import {
  EVENT_GROUPS,
  eventRow,
  toneClass,
  type EventGroup,
  type EventRow,
  type Level,
} from "./events-model";
import { useSwitch, type SwitchModel } from "./model";
import { PortPanel } from "./panels";
import { SwitchGate } from "./parts";

type Span = "1d" | "3d" | "1w" | "2w" | "1m";
const SPAN_S: Record<Span, number> = {
  "1d": 86400,
  "3d": 3 * 86400,
  "1w": 7 * 86400,
  "2w": 14 * 86400,
  "1m": 30 * 86400,
};

function toggle<T>(set: Set<T>, v: T, on: boolean): Set<T> {
  const next = new Set(set);
  if (on) next.add(v);
  else next.delete(v);
  return next;
}

function useStamp() {
  const { t, i18n } = useTranslation();
  return (ms: number) => {
    const d = new Date(ms);
    const now = new Date();
    const time = d.toLocaleTimeString(i18n.language, {
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
      hour12: false,
    });
    if (d.toDateString() === now.toDateString())
      return t("console.network.events.todayAt", { time });
    const sameYear = d.getFullYear() === now.getFullYear();
    return `${d.toLocaleDateString(i18n.language, { month: "short", day: "numeric", ...(sameYear ? {} : { year: "numeric" }) })}, ${time}`;
  };
}

export function NetworkEventsPage() {
  const { t } = useTranslation();
  const state = useSwitch();
  const stamp = useStamp();
  const [span, setSpan] = useState<Span>("1w");
  const [since, setSince] = useState(
    () => Math.floor(Date.now() / 1000) - SPAN_S["1w"],
  );
  const [query, setQuery] = useState("");
  const [levels, setLevels] = useState<Set<Level>>(new Set());
  const [groups, setGroups] = useState<Set<EventGroup>>(new Set());
  const [problemsFirst, setProblemsFirst] = useState(true);
  const [open, setOpen] = useState<string | null>(null);
  const [port, setPort] = useState<number | null>(null);
  const events = useEvents(state.id, since, { limit: 500, refetchMs: 15_000 });

  const pickSpan = (s: Span) => {
    setSpan(s);
    setSince(Math.floor(Date.now() / 1000) - SPAN_S[s]);
    setOpen(null);
  };

  const rows = useMemo(
    () =>
      (events.data?.pages.flatMap((p) => p.entries) ?? []).map((e, i) =>
        eventRow(e, i, state.model, t),
      ),
    [events.data, state.model, t],
  );

  return <SwitchGate state={state}>{(model) => body(model)}</SwitchGate>;

  function body(model: SwitchModel) {
    const q = query.trim().toLowerCase();
    const searched = rows.filter(
      (r) =>
        !q ||
        [r.title, r.text, t(`console.network.events.group.${r.category}`)].some(
          (s) => s.toLowerCase().includes(q),
        ),
    );
    // Each filter's counts ignore that filter, so a box never reads zero because it is off.
    const levelCounts = { 1: 0, 2: 0, 3: 0, 4: 0 } as Record<Level, number>;
    for (const r of searched)
      if (!groups.size || r.groups.some((g) => groups.has(g)))
        levelCounts[r.level]++;
    const groupCounts = Object.fromEntries(
      EVENT_GROUPS.map((g) => [g, 0]),
    ) as Record<EventGroup, number>;
    for (const r of searched)
      if (!levels.size || levels.has(r.level))
        for (const g of r.groups) groupCounts[g]++;
    const shown = searched
      .filter(
        (r) =>
          (!levels.size || levels.has(r.level)) &&
          (!groups.size || r.groups.some((g) => groups.has(g))),
      )
      .sort(
        (a, b) =>
          (problemsFirst ? Number(b.problem) - Number(a.problem) : 0) ||
          b.t - a.t,
      );
    const filtered = Boolean(q || levels.size || groups.size);
    const current = rows.find((r) => r.key === open);

    const sidebar = (
      <>
        <SidebarBlock className="space-y-3">
          <div className="flex items-center gap-1.5">
            <SearchField
              value={query}
              onChange={setQuery}
              className="min-w-0 flex-1"
            />
            <button
              type="button"
              className="u-btn-icon"
              aria-label={t("console.network.events.refresh")}
              title={t("console.network.events.refresh")}
              onClick={() => void events.refetch()}
            >
              <RefreshCw
                className={cn("size-4", events.isFetching && "animate-spin")}
              />
            </button>
          </div>
          <Segmented
            full
            value={span}
            onChange={pickSpan}
            options={(Object.keys(SPAN_S) as Span[]).map((s) => ({
              value: s,
              label: s.toUpperCase(),
            }))}
          />
          <div className="grid grid-cols-4 gap-1">
            {([1, 2, 3, 4] as Level[]).map((l) => (
              <button
                key={l}
                type="button"
                aria-pressed={levels.has(l)}
                title={`${t(`console.network.events.level${l}`)} (${levelCounts[l]})`}
                onClick={() => setLevels(toggle(levels, l, !levels.has(l)))}
                className={cn(
                  "grid h-[26px] cursor-pointer place-items-center rounded-md border transition-colors",
                  levels.has(l)
                    ? "border-brand bg-brand/10"
                    : "border-line-strong hover:border-[#3a3e43]",
                )}
              >
                <SeverityBars level={l} />
              </button>
            ))}
          </div>
          <label className="text-fg/90 flex h-8 items-center justify-between px-1 text-sm">
            {t("console.network.events.problemsFirst")}
            <Toggle
              checked={problemsFirst}
              onChange={setProblemsFirst}
              label={t("console.network.events.problemsFirst")}
            />
          </label>
        </SidebarBlock>
        <SidebarSection title={t("console.network.events.types")}>
          {EVENT_GROUPS.map((g) => (
            <CheckRow
              key={g}
              checked={groups.has(g)}
              onChange={(v) => setGroups(toggle(groups, g, v))}
              label={t(`console.network.events.group.${g}`)}
              count={groupCounts[g]}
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
              setQuery("");
              setLevels(new Set());
              setGroups(new Set());
            }}
          >
            {t("console.network.clearFilters")}
          </button>
        </SidebarLinks>
      </>
    );

    return (
      <SidebarPage sidebar={sidebar} storageKey="network-events">
        <PageBody className="pt-2">
          <Table
            minWidth={980}
            head={
              <>
                <th>{t("console.network.events.category")}</th>
                <th>{t("console.network.events.event")}</th>
                <th>{t("console.network.events.description")}</th>
                <th>{t("console.network.events.severity")}</th>
                <th>{t("console.network.events.dateTime")}</th>
              </>
            }
          >
            {events.isLoading && (
              <EmptyRow colSpan={5} title={t("console.network.loading")} />
            )}
            {events.error && (
              <EmptyRow colSpan={5} title={t("console.network.events.error")}>
                {events.error instanceof Error ? events.error.message : null}
              </EmptyRow>
            )}
            {!events.isLoading && !events.error && shown.length === 0 && (
              <EmptyRow
                colSpan={5}
                title={
                  rows.length
                    ? t("console.network.events.noMatch")
                    : t("console.network.events.none")
                }
              />
            )}
            {shown.map((r) => (
              <tr
                key={r.key}
                className={cn(open === r.key && "is-selected")}
                onClick={() => setOpen(r.key)}
              >
                <td>{t(`console.network.events.group.${r.category}`)}</td>
                <td>
                  <span className="inline-flex items-center gap-2">
                    <span className={cn("[&_svg]:size-3.5", toneClass[r.tone])}>
                      {r.icon}
                    </span>
                    {r.title}
                  </span>
                </td>
                <td className="max-w-[640px] truncate" title={r.text}>
                  {r.text}
                </td>
                <td>
                  <SeverityBars level={r.level} />
                </td>
                <td className="u-num">{stamp(r.t)}</td>
              </tr>
            ))}
          </Table>
          {events.hasNextPage && (
            <div className="py-4 text-center">
              <button
                type="button"
                className="u-btn-ghost"
                disabled={events.isFetchingNextPage}
                onClick={() => void events.fetchNextPage()}
              >
                {t("console.network.events.more")}
              </button>
            </div>
          )}
          {rows.length > 0 && (
            <p className="text-fg-faint py-3 text-xs">
              {t("console.network.events.total", {
                count: rows.length,
                n: compactCount(rows.length),
              })}
            </p>
          )}
        </PageBody>
        {current && (
          <EventPanel
            row={current}
            model={model}
            stamp={stamp}
            onClose={() => setOpen(null)}
            onPort={(n) => {
              setOpen(null);
              setPort(n);
            }}
          />
        )}
        {port != null && (
          <PortPanel
            swId={state.id!}
            model={model}
            port={model.ports.find((p) => p.number === port)}
            onClose={() => setPort(null)}
          />
        )}
      </SidebarPage>
    );
  }
}

const HIDDEN = new Set(["t", "type", "id", "port", "portNumber"]);

function EventPanel({
  row,
  model,
  stamp,
  onClose,
  onPort,
}: {
  row: EventRow;
  model: SwitchModel;
  stamp: (ms: number) => string;
  onClose: () => void;
  onPort: (n: number) => void;
}) {
  const { t } = useTranslation();
  const port = row.port
    ? model.ports.find((p) => p.number === row.port)
    : undefined;
  const extra = Object.entries(row.entry).filter(
    ([k, v]) =>
      !HIDDEN.has(k) && v != null && v !== "" && typeof v !== "object",
  );
  return (
    <SidePanel open onClose={onClose} title={row.title}>
      <DetailSection
        title={t("console.network.panel.overview")}
        collapsible={false}
      >
        <p className="text-fg mb-4 text-sm leading-relaxed">{row.text}</p>
        <InfoList
          rows={[
            {
              label: t("console.network.events.category"),
              value:
                row.groups
                  .map((g) => t(`console.network.events.group.${g}`))
                  .join(", ") || "–",
            },
            {
              label: t("console.network.events.severity"),
              value: <SeverityBars level={row.level} />,
            },
            {
              label: t("console.network.events.dateTime"),
              value: stamp(row.t),
            },
            ...(port
              ? [{ label: t("console.network.clients.port"), value: port.name }]
              : []),
          ]}
        />
        {port && (
          <button
            type="button"
            className="u-btn-outline mt-4 w-full"
            onClick={() => onPort(port.number)}
          >
            {t("console.network.events.openPort", { port: port.name })}
          </button>
        )}
      </DetailSection>
      {extra.length > 0 && (
        <DetailSection title={t("console.network.events.details")}>
          <InfoList
            rows={extra.map(([k, v]) => ({
              label: <span className="nw-num">{k}</span>,
              value: <span title={String(v)}>{String(v)}</span>,
            }))}
          />
        </DetailSection>
      )}
    </SidePanel>
  );
}
