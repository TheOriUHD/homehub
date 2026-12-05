import { useMemo, useState } from "react";
import { useInfiniteQuery, useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { RefreshCw, ScrollText } from "lucide-react";
import { api, isApiError, unwrap, type AuditEntry, type Signal } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { RES } from "@/lib/perms";
import { systemTypeLabel } from "@/lib/systems";
import { cn } from "@/lib/utils";
import { ConfirmDialog } from "@/ui/confirm";
import { useToast } from "@/ui/toast";
import { DetailView, useSignals } from "@/pages/signals";
import {
  CheckRow,
  DetailSection,
  Empty,
  EmptyRow,
  InfoList,
  PageBody,
  RadioRow,
  SearchField,
  Segmented,
  SidePanel,
  SidebarBlock,
  SidebarLinks,
  SidebarPage,
  SidebarSection,
  Table,
  compactCount,
} from "../ui";
import { DASH, SevFilter, SevMeter, useStamp, type Level } from "./parts";
import { PanelDanger, PanelTitle, usePanelId } from "./activity";

type Mode = "general" | "audit";
type Span = "1d" | "3d" | "1w" | "2w" | "1m";
const SPAN_MS: Record<Span, number> = {
  "1d": 86_400_000,
  "3d": 3 * 86_400_000,
  "1w": 7 * 86_400_000,
  "2w": 14 * 86_400_000,
  "1m": 30 * 86_400_000,
};

/** One line of the log, whichever stream it came from. */
type Row = {
  key: string;
  category: string;
  categoryLabel: string;
  event: string;
  who: string;
  text: string;
  level: Level;
  ts: string;
  signal?: Signal;
  audit?: AuditEntry;
};

const SIGNAL_LEVEL: Record<string, Level> = { recovered: 1, info: 2, warning: 3, critical: 4 };
const AUDIT_LEVEL: Record<string, Level> = { success: 1, denied: 3, failure: 4 };

const titleCase = (s: string) => (s ? s[0].toUpperCase() + s.slice(1) : s);

/**
 * Logs: UniFi's log viewer (screenshots 31 and 45) over HomeHub's two
 * streams. General is the signal stream (what the monitors see), Audit the
 * audit log (who changed what). Filters on the left, one dense table.
 */
export function LogsPage() {
  const { t } = useTranslation();
  const { me, can } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const stamp = useStamp();

  const canGeneral = !me?.signalsHidden;
  const canAudit = can(RES.audit);
  const [mode, setMode] = useState<Mode>(canGeneral ? "general" : "audit");
  const [span, setSpan] = useState<Span>("1m");
  const [search, setSearch] = useState("");
  const [levels, setLevels] = useState<Set<Level>>(new Set());
  const [cats, setCats] = useState<Set<string>>(new Set());
  const [openKey, setOpenKey] = usePanelId();
  const [confirming, setConfirming] = useState<Signal | null>(null);

  // The range is taken when it changes, not on every render, so the audit
  // query key stays put between renders.
  const [since, setSince] = useState(() => Date.now() - SPAN_MS["1m"]);
  const pickSpan = (s: Span) => {
    setSpan(s);
    setSince(Date.now() - SPAN_MS[s]);
  };

  const signals = useSignals(500);
  const audit = useInfiniteQuery({
    queryKey: ["audit", "console-logs", since],
    queryFn: async ({ pageParam }) =>
      unwrap(
        await api.GET("/audit", {
          params: { query: { from: new Date(since).toISOString(), before: pageParam ?? undefined, limit: 200 } },
        }),
      ),
    initialPageParam: null as number | null,
    getNextPageParam: (last) => last.nextBefore ?? null,
    enabled: canAudit,
  });

  const dismiss = useMutation({
    mutationFn: async (ids: number[]) => unwrap(await api.POST("/signals/dismiss", { body: { ids } })),
    onSuccess: () => {
      setConfirming(null);
      setOpenKey(null);
      void qc.invalidateQueries({ queryKey: ["signals"] });
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  const generalRows = useMemo<Row[]>(
    () =>
      (signals.data?.items ?? [])
        .filter((s) => +new Date(s.lastSeen) >= since)
        .map((s) => ({
          key: `s${s.id}`,
          category: s.sourceType || "system",
          categoryLabel: !s.sourceType || s.sourceType === "system" ? t("signals.system") : systemTypeLabel(t, s.sourceType),
          event: s.title,
          who: s.sourceName,
          text: s.body,
          level: SIGNAL_LEVEL[s.severity] ?? 2,
          ts: s.lastSeen,
          signal: s,
        })),
    [signals.data, since, t],
  );

  const auditRows = useMemo<Row[]>(
    () =>
      (audit.data?.pages.flatMap((p) => p.entries) ?? []).map((e) => {
        const cat = e.action.split(".")[0] || e.action;
        return {
          key: `a${e.id}`,
          category: cat,
          categoryLabel: titleCase(cat),
          event: e.action,
          who: e.actorName || e.actorKind,
          text: e.resource,
          level: AUDIT_LEVEL[e.outcome] ?? 1,
          ts: e.ts,
          audit: e,
        };
      }),
    [audit.data],
  );

  const all = mode === "general" ? generalRows : auditRows;
  const open = all.find((r) => r.key === openKey) ?? null;
  const q = search.trim().toLowerCase();
  const matchesSearch = (r: Row) =>
    !q || [r.categoryLabel, r.event, r.who, r.text].some((s) => s?.toLowerCase().includes(q));

  // Counts follow the range and the search, as UniFi's do; each filter's own
  // counts ignore that filter so a box never reads zero just because it is off.
  const searched = all.filter(matchesSearch);
  const levelCounts = { 1: 0, 2: 0, 3: 0, 4: 0 } as Record<Level, number>;
  for (const r of searched) if (cats.size === 0 || cats.has(r.category)) levelCounts[r.level]++;
  const catCounts = new Map<string, { label: string; n: number }>();
  for (const r of searched) {
    if (levels.size > 0 && !levels.has(r.level)) continue;
    const c = catCounts.get(r.category) ?? { label: r.categoryLabel, n: 0 };
    c.n++;
    catCounts.set(r.category, c);
  }
  // Every category that exists in the range keeps its row, even at zero.
  for (const r of all) if (!catCounts.has(r.category)) catCounts.set(r.category, { label: r.categoryLabel, n: 0 });
  const categories = [...catCounts.entries()].sort((a, b) => a[1].label.localeCompare(b[1].label));

  const rows = searched.filter((r) => (levels.size === 0 || levels.has(r.level)) && (cats.size === 0 || cats.has(r.category)));
  const filtered = Boolean(q) || levels.size > 0 || cats.size > 0;

  const auditCount = auditRows.length + (audit.hasNextPage ? "+" : "");
  const loading = mode === "general" ? signals.isLoading : audit.isLoading;
  const error = mode === "general" ? signals.error : audit.error;

  const switchMode = (m: Mode) => {
    setMode(m);
    setCats(new Set());
    setOpenKey(null);
  };

  const exportUrl = `/api/audit/export?from=${encodeURIComponent(new Date(since).toISOString())}`;

  const sidebar = (
    <>
      <SidebarBlock className="space-y-3">
        <div className="flex items-center gap-1.5">
          <SearchField value={search} onChange={setSearch} className="min-w-0 flex-1" />
          <button
            type="button"
            className="u-btn-icon"
            aria-label={t("console.admin.refresh")}
            title={t("console.admin.refresh")}
            onClick={() => void (mode === "general" ? signals.refetch() : audit.refetch())}
          >
            <RefreshCw className={cn("size-4", (signals.isFetching || audit.isFetching) && "animate-spin")} />
          </button>
        </div>
        <Segmented
          full
          value={span}
          onChange={pickSpan}
          options={(["1d", "3d", "1w", "2w", "1m"] as Span[]).map((s) => ({ value: s, label: s.toUpperCase() }))}
        />
        <SevFilter value={levels} onChange={setLevels} counts={levelCounts} />
        <div className="flex flex-wrap gap-x-4">
          {canGeneral && (
            <RadioRow
              name="log-stream"
              checked={mode === "general"}
              onChange={() => switchMode("general")}
              label={`${t("console.admin.logs.general")} (${compactCount(generalRows.length)})`}
            />
          )}
          {canAudit && (
            <RadioRow
              name="log-stream"
              checked={mode === "audit"}
              onChange={() => switchMode("audit")}
              label={`${t("console.admin.logs.audit")} (${auditCount})`}
            />
          )}
        </div>
      </SidebarBlock>
      <SidebarSection title={mode === "general" ? t("console.admin.logs.sources") : t("console.admin.logs.actions")}>
        {categories.length === 0 ? (
          <p className="text-fg-faint px-1 text-sm">{t("console.admin.logs.noCategories")}</p>
        ) : (
          categories.map(([key, c]) => (
            <CheckRow
              key={key}
              checked={cats.has(key)}
              count={c.n}
              label={c.label}
              onChange={(v) =>
                setCats((prev) => {
                  const next = new Set(prev);
                  if (v) next.add(key);
                  else next.delete(key);
                  return next;
                })
              }
            />
          ))
        )}
      </SidebarSection>
      <SidebarLinks>
        <button
          type="button"
          className="u-link"
          aria-disabled={!filtered}
          onClick={() => {
            setSearch("");
            setLevels(new Set());
            setCats(new Set());
          }}
        >
          {t("console.ui.clearFilters")}
        </button>
        {can(RES.settings) && (
          <Link to="/admin/settings" search={{ section: "notifications" } as never} className="u-link">
            {t("console.admin.logs.notificationSettings")}
          </Link>
        )}
        {mode === "audit" && (
          <a href={exportUrl} target="_blank" rel="noreferrer" className="u-link">
            {t("audit.export")}
          </a>
        )}
      </SidebarLinks>
    </>
  );

  if (!canGeneral && !canAudit) {
    return <Empty icon={ScrollText} title={t("console.admin.logs.nothing")} />;
  }

  return (
    <SidebarPage sidebar={sidebar} storageKey="logs">
      <div className="h-3 shrink-0" />
      <PageBody className="lg:px-2.5">
        <Table
          minWidth={900}
          className="table-fixed [&_td]:h-[26px] [&_th]:h-[31px]"
          head={
            <>
              <th className="w-[150px]">{t("console.admin.logs.category")}</th>
              <th className="w-[230px]">{t("console.admin.logs.event")}</th>
              <th>{t("console.admin.logs.description")}</th>
              <th className="w-[110px]">{t("console.admin.logs.severity")}</th>
              <th className="w-[170px]">{t("console.admin.logs.dateTime")}</th>
            </>
          }
        >
          {loading ? (
            <EmptyRow colSpan={5} title={t("common.loading")} />
          ) : error ? (
            <EmptyRow colSpan={5} title={t("console.admin.loadFailed")}>
              {isApiError(error) ? error.message : String(error)}
            </EmptyRow>
          ) : rows.length === 0 ? (
            <EmptyRow colSpan={5} title={t("console.admin.logs.empty")}>
              {filtered ? t("console.admin.logs.emptyFiltered") : undefined}
            </EmptyRow>
          ) : (
            rows.map((r) => (
              <tr key={r.key} className={cn(openKey === r.key && "is-selected")} onClick={() => setOpenKey(r.key)}>
                <td className="truncate">{r.categoryLabel}</td>
                <td className="truncate">{r.event}</td>
                <td className="truncate">
                  {r.who && <span className="text-brand">{r.who}</span>}
                  {r.who && r.text ? " " : ""}
                  {r.text}
                  {r.signal && r.signal.count > 1 && (
                    <span className="text-fg-faint"> {t("console.admin.logs.times", { count: r.signal.count })}</span>
                  )}
                </td>
                <td>
                  <SevMeter level={r.level} />
                </td>
                <td className="u-num">{stamp(r.ts)}</td>
              </tr>
            ))
          )}
          {mode === "audit" && audit.hasNextPage && !loading && (
            <tr className="hover:bg-transparent">
              <td colSpan={5} className="border-b-0">
                <button type="button" className="u-link text-sm" disabled={audit.isFetchingNextPage} onClick={() => void audit.fetchNextPage()}>
                  {audit.isFetchingNextPage ? t("common.loading") : t("audit.loadMore")}
                </button>
              </td>
            </tr>
          )}
        </Table>
      </PageBody>

      <SidePanel
        open={open !== null}
        onClose={() => setOpenKey(null)}
        title={open ? <PanelTitle lead={<SevMeter level={open.level} />}>{open.event}</PanelTitle> : ""}
        wide={Boolean(open?.signal?.detail)}
      >
        {open?.signal && <SignalInfo s={open.signal} category={open.categoryLabel} stamp={stamp} />}
        {open?.audit && <AuditInfo e={open.audit} stamp={stamp} />}
        {open?.signal && (
          <PanelDanger>
            <button
              type="button"
              disabled={dismiss.isPending}
              onClick={() => {
                const s = open.signal!;
                if (s.severity === "warning" || s.severity === "critical") setConfirming(s);
                else dismiss.mutate([s.id]);
              }}
            >
              {t("signals.dismiss")}
            </button>
          </PanelDanger>
        )}
      </SidePanel>

      <ConfirmDialog
        open={confirming !== null}
        onOpenChange={(o) => !o && setConfirming(null)}
        title={t("signals.confirmTitle", { count: 1 })}
        body={t("signals.confirmBody")}
        confirmLabel={t("signals.dismiss")}
        loading={dismiss.isPending}
        onConfirm={() => confirming && dismiss.mutate([confirming.id])}
      />
    </SidebarPage>
  );
}

function SignalInfo({ s, category, stamp }: { s: Signal; category: string; stamp: (iso: string | null | undefined) => string }) {
  const { t } = useTranslation();
  return (
    <>
      <DetailSection title={t("console.admin.overview")} collapsible={false}>
        {s.body && <p className="text-fg/90 mb-3 text-sm">{s.body}</p>}
        <InfoList
          rows={[
            { label: t("console.admin.logs.category"), value: category },
            { label: t("console.admin.logs.source"), value: s.sourceName || DASH },
            {
              label: t("console.admin.logs.severity"),
              value: (
                <span className="inline-flex items-center gap-2">
                  {t(`signals.sev.${s.severity}`)}
                  <SevMeter level={SIGNAL_LEVEL[s.severity] ?? 2} />
                </span>
              ),
            },
            { label: t("console.admin.logs.firstSeen"), value: stamp(s.firstSeen) },
            { label: t("console.admin.logs.lastSeen"), value: stamp(s.lastSeen) },
            { label: t("console.admin.logs.occurrences"), value: String(s.count) },
            ...(s.resolvedAt ? [{ label: t("console.admin.logs.resolved"), value: stamp(s.resolvedAt), tone: "ok" as const }] : []),
          ]}
        />
      </DetailSection>
      {s.detail !== undefined && s.detail !== null && (
        <DetailSection title={t("signals.detail")}>
          <DetailView value={s.detail} />
        </DetailSection>
      )}
    </>
  );
}

function AuditInfo({ e, stamp }: { e: AuditEntry; stamp: (iso: string | null | undefined) => string }) {
  const { t } = useTranslation();
  const hasDetail = e.detail && Object.keys(e.detail).length > 0;
  return (
    <>
      <DetailSection title={t("console.admin.overview")} collapsible={false}>
        <InfoList
          rows={[
            { label: t("audit.columns.actor"), value: e.actorKind === "user" ? e.actorName || DASH : `${e.actorName || DASH} (${e.actorKind})` },
            { label: t("audit.columns.action"), value: <code className="font-mono text-[13px]">{e.action}</code> },
            { label: t("audit.columns.resource"), value: <code className="font-mono text-[13px]">{e.resource || DASH}</code> },
            {
              label: t("audit.columns.outcome"),
              value: t(`audit.outcome.${e.outcome}`),
              tone: e.outcome === "success" ? "ok" : e.outcome === "denied" ? "warn" : "bad",
            },
            { label: t("audit.columns.ip"), value: e.ip || DASH },
            { label: t("console.admin.logs.dateTime"), value: stamp(e.ts) },
          ]}
        />
      </DetailSection>
      {hasDetail && (
        <DetailSection title={t("audit.detail")}>
          <pre className="text-fg/80 overflow-x-auto font-mono text-xs">{JSON.stringify(e.detail, null, 2)}</pre>
        </DetailSection>
      )}
    </>
  );
}
