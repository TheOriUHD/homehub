import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Bell, BellRing, Users } from "lucide-react";
import {
  api,
  isApiError,
  unwrap,
  type AlertRule,
  type AlertRuleInput,
  type NotificationPrefs,
} from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { formatMetricValue } from "@/lib/metrics";
import { systemTypeLabel, useIntegrations } from "@/lib/systems";
import { cn } from "@/lib/utils";
import { ConfirmDialog } from "@/ui/confirm";
import { useToast } from "@/ui/toast";
import { AlertRuleEditor } from "@/pages/alerts";
import { channelTypeIcon } from "@/pages/app-settings";
import {
  CheckRow,
  DetailSection,
  EmptyRow,
  InfoList,
  PageBody,
  Pill,
  SearchField,
  Segmented,
  SidePanel,
  SidebarBlock,
  SidebarLinks,
  SidebarPage,
  SidebarSection,
  StatusDot,
  Table,
  Tag,
  Toggle,
  type Tone,
} from "../ui";
import { IconToggle, SidebarButtons, useShortStamp } from "./parts";
import { PanelDanger, PanelTitle, usePanelId } from "./activity";

type Since = "5m" | "30m" | "1h" | "1d" | "1w" | "1m";
const SINCE_MS: Record<Since, number> = {
  "5m": 300_000,
  "30m": 1_800_000,
  "1h": 3_600_000,
  "1d": 86_400_000,
  "1w": 7 * 86_400_000,
  "1m": 30 * 86_400_000,
};
const SINCE_LABEL: Record<Since, string> = {
  "5m": "5m",
  "30m": "30m",
  "1h": "1h",
  "1d": "1D",
  "1w": "1W",
  "1m": "1M",
};

const STATE_TONE: Record<AlertRule["state"], Tone> = {
  firing: "bad",
  ok: "ok",
  unknown: "off",
};
const SEV_PILL = { info: "blue", warning: "orange", error: "red" } as const;

function sustainedLabel(seconds: number): string {
  if (seconds % 3600 === 0) return `${seconds / 3600}h`;
  if (seconds % 60 === 0) return `${seconds / 60}m`;
  return `${seconds}s`;
}

function ruleInput(rule: AlertRule): AlertRuleInput {
  const {
    name,
    resource,
    metric,
    operator,
    threshold,
    sustainedSeconds,
    severity,
    enabled,
  } = rule;
  return {
    name,
    resource,
    metric,
    operator,
    threshold,
    sustainedSeconds,
    severity,
    enabled,
  };
}

type Toggles = Record<string, Set<string>>;

/**
 * Alarm Manager (screenshots 33 and 46): HomeHub's metric alert rules as
 * UniFi's alarm table. Every rule notifies the people who can see its
 * resource, through each person's own notification choices; the sidebar
 * holds the viewer's own choices for alarms.
 */
export function AlarmManagerPage() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const short = useShortStamp();

  const rules = useQuery({
    queryKey: ["alerts"],
    queryFn: async () => unwrap(await api.GET("/alerts")),
    refetchInterval: 30_000,
  });
  const catalog = useQuery({
    queryKey: ["metrics", "series"],
    queryFn: async () => unwrap(await api.GET("/metrics/series")),
    staleTime: 60_000,
  });
  const integrations = useIntegrations();

  const [search, setSearch] = useState("");
  const [since, setSince] = useState<Since | null>(null);
  const [filters, setFilters] = useState<Toggles>({
    state: new Set(),
    cat: new Set(),
    sev: new Set(),
    status: new Set(),
  });
  const [editor, setEditor] = useState<{ rule: AlertRule | null } | null>(null);
  const [openId, setOpenId] = usePanelId();
  const [deleting, setDeleting] = useState<AlertRule | null>(null);

  const canCreate = (catalog.data ?? []).some((s) =>
    can(s.resource, "configure"),
  );

  const toggle = useMutation({
    mutationFn: async ({
      rule,
      enabled,
    }: {
      rule: AlertRule;
      enabled: boolean;
    }) =>
      unwrap(
        await api.PATCH("/alerts/{id}", {
          params: { path: { id: rule.id } },
          body: { ...ruleInput(rule), enabled },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["alerts"] }),
    onError: (err) =>
      toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });
  const remove = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.DELETE("/alerts/{id}", { params: { path: { id } } })),
    onSuccess: () => {
      setDeleting(null);
      setOpenId(null);
      toast("success", t("alerts.deleted"));
      void qc.invalidateQueries({ queryKey: ["alerts"] });
    },
    onError: (err) =>
      toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  const units = useMemo(() => {
    const m = new Map<string, string>();
    for (const s of catalog.data ?? [])
      m.set(`${s.resource}|${s.metric}`, s.unit);
    return m;
  }, [catalog.data]);
  const names = useMemo(
    () => new Map((integrations.data ?? []).map((i) => [i.id, i.name])),
    [integrations.data],
  );

  /** "proxmox/<id>/guest/101" reads "pve1 · guest/101". */
  const appliesTo = (resource: string) => {
    const [, id, ...rest] = resource.split("/");
    const name = id ? names.get(id) : undefined;
    if (!name) return resource;
    return rest.length ? `${name} · ${rest.join("/")}` : name;
  };
  const category = (resource: string) => resource.split("/")[0] || resource;
  const categoryLabel = (key: string) =>
    key === "system" ? t("signals.system") : systemTypeLabel(t, key);
  const trigger = (r: AlertRule) =>
    t(r.operator === "gt" ? "alerts.conditionAbove" : "alerts.conditionBelow", {
      metric: r.metric,
      value: formatMetricValue(
        units.get(`${r.resource}|${r.metric}`) ?? "",
        r.threshold,
      ),
      duration: sustainedLabel(r.sustainedSeconds),
    });

  const all = rules.data ?? [];
  const open = all.find((r) => r.id === openId) ?? null;
  const q = search.trim().toLowerCase();
  const facets = (r: AlertRule) => ({
    state: r.state,
    cat: category(r.resource),
    sev: r.severity,
    status: r.enabled ? "enabled" : "disabled",
  });
  const passes = (r: AlertRule, skip?: string) => {
    if (
      q &&
      ![r.name, r.metric, r.resource, appliesTo(r.resource)].some((s) =>
        s.toLowerCase().includes(q),
      )
    )
      return false;
    if (since && Date.now() - +new Date(r.stateChangedAt) > SINCE_MS[since])
      return false;
    const f = facets(r);
    return (Object.keys(filters) as (keyof typeof f)[]).every(
      (k) => k === skip || filters[k].size === 0 || filters[k].has(f[k]),
    );
  };
  const count = (facet: keyof ReturnType<typeof facets>, value: string) =>
    all.filter((r) => passes(r, facet) && facets(r)[facet] === value).length;
  const flip = (facet: string, value: string, on: boolean) =>
    setFilters((prev) => {
      const next = new Set(prev[facet]);
      if (on) next.add(value);
      else next.delete(value);
      return { ...prev, [facet]: next };
    });

  const rows = all
    .filter((r) => passes(r))
    .sort((a, b) => a.name.localeCompare(b.name));
  const cats = [...new Set(all.map((r) => category(r.resource)))].sort((a, b) =>
    categoryLabel(a).localeCompare(categoryLabel(b)),
  );
  const anyFilter =
    Boolean(q) ||
    since !== null ||
    Object.values(filters).some((s) => s.size > 0);

  const facetRows = (
    facet: keyof ReturnType<typeof facets>,
    values: { value: string; label: string }[],
  ) =>
    values.map((v) => (
      <CheckRow
        key={v.value}
        checked={filters[facet].has(v.value)}
        onChange={(on) => flip(facet, v.value, on)}
        label={v.label}
        count={count(facet, v.value)}
      />
    ));

  const sidebar = (
    <>
      <SidebarBlock>
        <SearchField value={search} onChange={setSearch} />
        {canCreate && (
          <div className="pt-3">
            <SidebarButtons>
              <button
                type="button"
                className="u-btn-outline"
                onClick={() => setEditor({ rule: null })}
              >
                <BellRing className="size-4" />
                {t("console.admin.alarms.create")}
              </button>
            </SidebarButtons>
          </div>
        )}
      </SidebarBlock>
      <MyAlarmNotifications />
      <SidebarSection title={t("console.admin.alarms.lastChange")}>
        <Segmented
          full
          value={since ?? ("" as Since)}
          onChange={(v) => setSince(since === v ? null : v)}
          options={(Object.keys(SINCE_MS) as Since[]).map((s) => ({
            value: s,
            label: SINCE_LABEL[s],
          }))}
        />
      </SidebarSection>
      <SidebarSection title={t("console.admin.alarms.state")}>
        {facetRows("state", [
          { value: "firing", label: t("alerts.state.firing") },
          { value: "ok", label: t("alerts.state.ok") },
          { value: "unknown", label: t("alerts.state.unknown") },
        ])}
      </SidebarSection>
      {cats.length > 0 && (
        <SidebarSection title={t("console.admin.alarms.category")}>
          {facetRows(
            "cat",
            cats.map((c) => ({ value: c, label: categoryLabel(c) })),
          )}
        </SidebarSection>
      )}
      <SidebarSection title={t("console.admin.alarms.severity")}>
        {facetRows("sev", [
          { value: "info", label: t("alerts.severity.info") },
          { value: "warning", label: t("alerts.severity.warning") },
          { value: "error", label: t("alerts.severity.error") },
        ])}
      </SidebarSection>
      <SidebarSection title={t("console.admin.status")}>
        {facetRows("status", [
          { value: "enabled", label: t("common.enabled") },
          { value: "disabled", label: t("console.admin.disabled") },
        ])}
      </SidebarSection>
      <SidebarLinks>
        <button
          type="button"
          className="u-link"
          aria-disabled={!anyFilter}
          onClick={() => {
            setSearch("");
            setSince(null);
            setFilters({
              state: new Set(),
              cat: new Set(),
              sev: new Set(),
              status: new Set(),
            });
          }}
        >
          {t("console.ui.clearFilters")}
        </button>
      </SidebarLinks>
    </>
  );

  return (
    <SidebarPage sidebar={sidebar} storageKey="alarms">
      <div className="h-3 shrink-0" />
      <PageBody className="lg:px-2.5">
        <Table
          minWidth={1000}
          className="[&_td]:h-[37px] [&_th]:h-[37px]"
          head={
            <>
              <th>{t("console.admin.alarms.nameTrigger")}</th>
              <th>{t("console.admin.alarms.appliesTo")}</th>
              <th>{t("console.admin.alarms.category")}</th>
              <th>{t("console.admin.alarms.trigger")}</th>
              <th>{t("console.admin.alarms.severity")}</th>
              <th>{t("console.admin.alarms.state")}</th>
              <th>{t("console.admin.alarms.lastChange")}</th>
              <th>{t("console.admin.alarms.receivers")}</th>
            </>
          }
        >
          {rules.isLoading ? (
            <EmptyRow colSpan={8} title={t("common.loading")} />
          ) : rules.isError ? (
            <EmptyRow colSpan={8} title={t("console.admin.loadFailed")}>
              {isApiError(rules.error)
                ? rules.error.message
                : String(rules.error)}
            </EmptyRow>
          ) : rows.length === 0 ? (
            <EmptyRow
              colSpan={8}
              title={
                all.length === 0
                  ? t("alerts.empty.title")
                  : t("console.admin.noMatch")
              }
            >
              {all.length === 0
                ? t("console.admin.alarms.emptyHint")
                : undefined}
            </EmptyRow>
          ) : (
            rows.map((r) => {
              return (
                <tr
                  key={r.id}
                  className={cn(
                    openId === r.id && "is-selected",
                    !r.enabled && "is-faded",
                  )}
                  onClick={() => setOpenId(r.id)}
                >
                  <td className="text-fg">{r.name}</td>
                  <td className="max-w-[260px] truncate">
                    {appliesTo(r.resource)}
                  </td>
                  <td>{categoryLabel(category(r.resource))}</td>
                  <td className="max-w-[280px] truncate">{trigger(r)}</td>
                  <td>
                    <Pill tone={SEV_PILL[r.severity]}>
                      {t(`alerts.severity.${r.severity}`)}
                    </Pill>
                  </td>
                  <td>
                    <span className="inline-flex items-center gap-2">
                      <StatusDot
                        tone={r.enabled ? STATE_TONE[r.state] : "off"}
                      />
                      {t(`alerts.state.${r.state}`)}
                    </span>
                  </td>
                  <td className="u-num">{short(r.stateChangedAt)}</td>
                  <td>
                    <Tag className="gap-1.5">
                      <Users className="size-3.5" />
                      {t("console.admin.alarms.viewers")}
                    </Tag>
                  </td>
                </tr>
              );
            })
          )}
        </Table>
      </PageBody>

      <SidePanel
        open={open !== null}
        onClose={() => setOpenId(null)}
        title={
          open ? (
            <PanelTitle
              lead={
                <StatusDot
                  tone={open.enabled ? STATE_TONE[open.state] : "off"}
                />
              }
            >
              {open.name}
            </PanelTitle>
          ) : (
            ""
          )
        }
      >
        {open && (
          <>
            <DetailSection
              title={t("console.admin.overview")}
              collapsible={false}
            >
              <InfoList
                rows={[
                  {
                    label: t("console.admin.alarms.state"),
                    value: t(`alerts.state.${open.state}`),
                    tone: open.enabled ? STATE_TONE[open.state] : "off",
                  },
                  {
                    label: t("console.admin.alarms.lastChange"),
                    value: short(open.stateChangedAt),
                  },
                  {
                    label: t("console.admin.alarms.appliesTo"),
                    value: appliesTo(open.resource),
                  },
                  {
                    label: t("alerts.editor.resource"),
                    value: (
                      <code className="font-mono text-xs">{open.resource}</code>
                    ),
                  },
                  {
                    label: t("alerts.editor.metric"),
                    value: (
                      <code className="font-mono text-xs">{open.metric}</code>
                    ),
                  },
                  {
                    label: t("console.admin.alarms.trigger"),
                    value: trigger(open),
                  },
                  {
                    label: t("console.admin.alarms.severity"),
                    value: t(`alerts.severity.${open.severity}`),
                  },
                ]}
              />
              <div className="border-line mt-3 flex items-center justify-between border-t pt-3 text-sm">
                <span className="text-fg/85">
                  {t("console.admin.alarms.enabled")}
                </span>
                <Toggle
                  checked={open.enabled}
                  disabled={
                    !can(open.resource, "configure") || toggle.isPending
                  }
                  label={t("alerts.toggleAria", { name: open.name })}
                  onChange={(enabled) => toggle.mutate({ rule: open, enabled })}
                />
              </div>
              {can(open.resource, "configure") && (
                <div className="border-line mt-3 border-t pt-3 text-sm">
                  <button
                    type="button"
                    className="u-link"
                    onClick={() => setEditor({ rule: open })}
                  >
                    {t("console.admin.alarms.edit")}
                  </button>
                </div>
              )}
            </DetailSection>
            {can(open.resource, "configure") && (
              <PanelDanger>
                <button type="button" onClick={() => setDeleting(open)}>
                  {t("console.admin.alarms.delete")}
                </button>
              </PanelDanger>
            )}
          </>
        )}
      </SidePanel>

      <AlertRuleEditor
        open={editor !== null}
        onOpenChange={(o) => !o && setEditor(null)}
        rule={editor?.rule ?? null}
        catalog={catalog.data ?? []}
      />
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={t("alerts.deleteConfirmTitle", { name: deleting?.name ?? "" })}
        body={t("alerts.deleteConfirmBody")}
        confirmLabel={t("common.delete")}
        loading={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
      />
    </SidebarPage>
  );
}

const ALARM_EVENTS = ["alert.firing", "alert.resolved"] as const;

/**
 * The viewer's own delivery for alarms: the bell is the in-app inbox, the
 * other icons the outbound channels they may subscribe to. Same preferences
 * as Account, saved the same way.
 */
function MyAlarmNotifications() {
  const { t } = useTranslation();
  const prefs = useNotificationPrefs();
  const data = prefs.query.data;
  if (!data) return null;
  return (
    <SidebarSection title={t("console.admin.alarms.myNotifications")}>
      <div className="space-y-1">
        {ALARM_EVENTS.filter((e) => data.eventTypes.includes(e)).map(
          (eventType) => {
            const pref = prefs.get(eventType);
            return (
              <div key={eventType} className="flex h-8 items-center gap-1 px-1">
                <span className="text-fg/90 min-w-0 flex-1 truncate text-sm">
                  {t(`notifPrefs.events.${eventType}`)}
                </span>
                <IconToggle
                  icon={Bell}
                  on={pref.inapp}
                  label={t("notifPrefs.inapp")}
                  onChange={(inapp) => prefs.put({ ...pref, inapp })}
                />
                {data.channels.map((c) => (
                  <IconToggle
                    key={c.id}
                    icon={
                      channelTypeIcon[c.type as keyof typeof channelTypeIcon] ??
                      Bell
                    }
                    on={pref.channelIds.includes(c.id)}
                    label={c.name}
                    onChange={(on) =>
                      prefs.put({
                        ...pref,
                        channelIds: on
                          ? [...pref.channelIds, c.id]
                          : pref.channelIds.filter((id) => id !== c.id),
                      })
                    }
                  />
                ))}
              </div>
            );
          },
        )}
      </div>
    </SidebarSection>
  );
}

type Pref = {
  eventType: string;
  inapp: boolean;
  channelIds: string[];
  push: boolean;
};

/** The caller's notification preferences with an optimistic save, as on Account. */
export function useNotificationPrefs() {
  const { t } = useTranslation();
  const toast = useToast();
  const qc = useQueryClient();
  const query = useQuery({
    queryKey: ["notification-prefs"],
    queryFn: async () => unwrap(await api.GET("/notification-prefs")),
  });
  const mutation = useMutation({
    mutationFn: async (body: Pref) =>
      unwrap(await api.PUT("/notification-prefs", { body })),
    onMutate: async (body) => {
      await qc.cancelQueries({ queryKey: ["notification-prefs"] });
      const prev = qc.getQueryData<NotificationPrefs>(["notification-prefs"]);
      qc.setQueryData<NotificationPrefs>(["notification-prefs"], (cur) =>
        cur
          ? {
              ...cur,
              prefs: [
                ...cur.prefs.filter((p) => p.eventType !== body.eventType),
                body,
              ],
            }
          : cur,
      );
      return { prev };
    },
    onError: (err, _b, ctx) => {
      if (ctx?.prev) qc.setQueryData(["notification-prefs"], ctx.prev);
      toast("error", isApiError(err) ? err.message : t("common.unknownError"));
    },
    onSettled: () =>
      void qc.invalidateQueries({ queryKey: ["notification-prefs"] }),
  });
  return {
    query,
    get: (eventType: string): Pref =>
      query.data?.prefs.find((p) => p.eventType === eventType) ?? {
        eventType,
        inapp: true,
        channelIds: [],
        push: true,
      },
    put: (p: Pref) => mutation.mutate(p),
  };
}
