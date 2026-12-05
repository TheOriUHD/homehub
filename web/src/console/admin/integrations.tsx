import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { BookText, ChartNoAxesColumn, ExternalLink, Info } from "lucide-react";
import { api, isApiError, unwrap, type Integration, type TestConnectionResult } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useLiveInvalidate } from "@/lib/live";
import { SYSTEM_TYPES, SYSTEMS_RES, systemTypeIcon, systemTypeLabel, useIntegrations } from "@/lib/systems";
import { cn } from "@/lib/utils";
import { ConfirmDialog } from "@/ui/confirm";
import { useToast } from "@/ui/toast";
import { AddSystemWizard, EditSystemDialog } from "@/pages/systems/editor";
import { OpenModuleLink } from "@/pages/systems/index";
import { RES } from "@/lib/perms";
import { Link } from "@tanstack/react-router";
import { ActivityTab, PanelDanger, PanelTitle, usePanelId } from "./activity";
import {
  CheckRow,
  DetailSection,
  EmptyRow,
  InfoList,
  LinkBar,
  PageBody,
  SearchField,
  SidePanel,
  SidebarBlock,
  SidebarLinks,
  SidebarPage,
  SidebarSection,
  StatusDot,
  Table,
  statusTone,
  type Tone,
} from "../ui";
import { DASH, useDay, useShortStamp } from "./parts";

/** The four states the Status filter offers; the transient ones fold into Degraded. */
type Health = "connected" | "degraded" | "unreachable" | "disabled";
function health(row: Integration): Health {
  if (!row.enabled || row.status === "disabled") return "disabled";
  if (row.status === "connected") return "connected";
  if (row.status === "unreachable") return "unreachable";
  return "degraded";
}

/** Where a system is reached, from whichever field its type stores it in. */
export function addressOf(row: Integration): string {
  const c = row.config as Record<string, unknown>;
  const str = (k: string) => (typeof c[k] === "string" && c[k] ? (c[k] as string) : "");
  if (row.type === "docker" && str("transport") === "socket") return str("socketPath") || DASH;
  return str("host") || str("baseUrl") || str("url") || str("server") || str("sshHost") || str("tailnet") || row.webUrl || DASH;
}

/**
 * Integrations (screenshot 32): every system HomeHub is connected to and how,
 * with UniFi's type and status filters. Add, edit, test, reconnect and remove
 * open the same editor the classic Systems page uses.
 */
export function IntegrationsPage() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const day = useDay();
  const short = useShortStamp();

  const integrations = useIntegrations();
  useLiveInvalidate("integrations", [["integrations"]]);

  const canConfigure = can(SYSTEMS_RES, "configure");
  const canDelete = can(SYSTEMS_RES, "delete");

  const [search, setSearch] = useState("");
  const [types, setTypes] = useState<Set<string>>(new Set());
  const [states, setStates] = useState<Set<Health>>(new Set());
  const [openId, setOpenId] = usePanelId();
  const [tab, setTab] = useState("overview");
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<Integration | null>(null);
  const [deleting, setDeleting] = useState<Integration | null>(null);
  const [tests, setTests] = useState<Record<string, TestConnectionResult>>({});

  const err = (e: unknown) => toast("error", isApiError(e) ? e.message : t("common.unknownError"));
  const remove = useMutation({
    mutationFn: async (id: string) => unwrap(await api.DELETE("/integrations/{id}", { params: { path: { id } } })),
    onSuccess: () => {
      setDeleting(null);
      setOpenId(null);
      toast("success", t("systems.removed"));
      void qc.invalidateQueries({ queryKey: ["integrations"] });
    },
    onError: err,
  });
  const toggle = useMutation({
    mutationFn: async (row: Integration) =>
      unwrap(await api.PATCH("/integrations/{id}", { params: { path: { id: row.id } }, body: { enabled: !row.enabled } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["integrations"] }),
    onError: err,
  });
  const reload = useMutation({
    mutationFn: async (row: Integration) => unwrap(await api.POST("/integrations/{id}/reload", { params: { path: { id: row.id } } })),
    onSuccess: (_, row) => {
      toast("success", t("systems.reloadStarted", { name: row.name }));
      void qc.invalidateQueries({ queryKey: ["integrations"] });
    },
    onError: err,
  });
  const test = useMutation({
    mutationFn: async (id: string) => unwrap(await api.POST("/integrations/{id}/test", { params: { path: { id } } })),
    onSuccess: (result, id) => {
      setTests((p) => ({ ...p, [id]: result }));
      void qc.invalidateQueries({ queryKey: ["integrations"] });
    },
    onError: (e, id) => setTests((p) => ({ ...p, [id]: { ok: false, message: isApiError(e) ? e.message : t("common.unknownError") } })),
  });

  const all = integrations.data ?? [];
  const q = search.trim().toLowerCase();
  const bySearch = all.filter(
    (r) => !q || [r.name, r.type, systemTypeLabel(t, r.type), addressOf(r)].some((s) => s.toLowerCase().includes(q)),
  );
  const rows = bySearch
    .filter((r) => (types.size === 0 || types.has(r.type)) && (states.size === 0 || states.has(health(r))))
    .sort((a, b) => a.name.localeCompare(b.name));
  const typeList = [
    ...SYSTEM_TYPES.filter((ty) => all.some((r) => r.type === ty)),
    ...[...new Set(all.map((r) => r.type))].filter((ty) => !(SYSTEM_TYPES as readonly string[]).includes(ty)),
  ];
  const open = all.find((r) => r.id === openId) ?? null;
  const flip = <T,>(set: (fn: (s: Set<T>) => Set<T>) => void, v: T, on: boolean) =>
    set((prev) => {
      const next = new Set(prev);
      if (on) next.add(v);
      else next.delete(v);
      return next;
    });

  const healthTone: Record<Health, Tone> = { connected: "ok", degraded: "warn", unreachable: "bad", disabled: "off" };
  const statusText = (r: Integration) => (r.enabled ? t(`integrations.status.${r.status}`) : t("systems.disabledLabel"));

  const sidebar = (
    <>
      <SidebarBlock>
        <SearchField value={search} onChange={setSearch} />
      </SidebarBlock>
      <SidebarSection title={t("console.admin.integrations.types")}>
        {typeList.length === 0 ? (
          <p className="text-fg-faint px-1 text-sm">{t("systems.empty.title")}</p>
        ) : (
          typeList.map((ty) => (
            <CheckRow
              key={ty}
              icon={systemTypeIcon(ty)}
              checked={types.has(ty)}
              onChange={(on) => flip(setTypes, ty, on)}
              label={systemTypeLabel(t, ty)}
              count={bySearch.filter((r) => r.type === ty && (states.size === 0 || states.has(health(r)))).length}
            />
          ))
        )}
      </SidebarSection>
      <SidebarSection title={t("console.admin.status")}>
        {(["connected", "degraded", "unreachable", "disabled"] as Health[]).map((h) => (
          <CheckRow
            key={h}
            checked={states.has(h)}
            onChange={(on) => flip(setStates, h, on)}
            label={h === "disabled" ? t("systems.disabledLabel") : t(`integrations.status.${h}`)}
            count={bySearch.filter((r) => health(r) === h && (types.size === 0 || types.has(r.type))).length}
          />
        ))}
      </SidebarSection>
      <SidebarLinks>
        <button
          type="button"
          className="u-link"
          aria-disabled={!q && types.size === 0 && states.size === 0}
          onClick={() => {
            setSearch("");
            setTypes(new Set());
            setStates(new Set());
          }}
        >
          {t("console.ui.clearFilters")}
        </button>
      </SidebarLinks>
    </>
  );

  return (
    <SidebarPage sidebar={sidebar} storageKey="integrations">
      <div className="h-3 shrink-0" />
      <PageBody className="lg:px-2.5">
        <Table
          minWidth={980}
          className="[&_td]:h-[35px] [&_th]:h-[37px]"
          head={
            <>
              <th className="pl-[38px]">{t("common.name")}</th>
              <th>{t("console.admin.integrations.type")}</th>
              <th>{t("console.admin.status")}</th>
              <th>{t("console.admin.integrations.address")}</th>
              <th>{t("console.admin.integrations.lastChange")}</th>
              <th>{t("console.admin.integrations.createdOn")}</th>
            </>
          }
        >
          {integrations.isLoading ? (
            <EmptyRow colSpan={6} title={t("common.loading")} />
          ) : integrations.isError ? (
            <EmptyRow colSpan={6} title={t("console.admin.loadFailed")}>
              {isApiError(integrations.error) ? integrations.error.message : String(integrations.error)}
            </EmptyRow>
          ) : rows.length === 0 ? (
            <EmptyRow colSpan={6} title={all.length === 0 ? t("systems.empty.title") : t("console.admin.noMatch")} />
          ) : (
            rows.map((r) => {
              const Icon = systemTypeIcon(r.type);
              return (
                <tr key={r.id} className={cn(openId === r.id && "is-selected", !r.enabled && "is-faded")} onClick={() => setOpenId(r.id)}>
                  <td>
                    <span className="flex items-center gap-2.5">
                      <StatusDot tone={r.enabled ? statusTone(r.status) : "off"} />
                      <Icon className="text-fg-muted size-4 shrink-0" />
                      <span className="text-fg truncate">{r.name}</span>
                    </span>
                  </td>
                  <td>{systemTypeLabel(t, r.type)}</td>
                  <td>{statusText(r)}</td>
                  <td className="max-w-[280px] truncate">{addressOf(r)}</td>
                  <td className="u-num">{short(r.statusChangedAt)}</td>
                  <td className="u-num">{day(r.createdAt)}</td>
                </tr>
              );
            })
          )}
        </Table>
        {canConfigure && (
          <div className="py-3 pl-3">
            <LinkBar>
              <button type="button" className="u-link" onClick={() => setAdding(true)}>
                {t("console.admin.integrations.add")}
              </button>
            </LinkBar>
          </div>
        )}
        <section className="u-panel mt-1 px-5 py-4">
          <h2 className="text-fg flex items-center gap-2 text-sm font-semibold">
            <BookText className="text-fg-muted size-4" />
            {t("console.admin.integrations.docs")}
          </h2>
          <div className="mt-3 flex flex-wrap gap-x-5 gap-y-1 text-sm">
            <a href="/api/openapi.json" target="_blank" rel="noreferrer" className="u-link">
              {t("console.admin.integrations.apiSpec")}
            </a>
          </div>
        </section>
      </PageBody>

      <SidePanel
        open={open !== null}
        onClose={() => setOpenId(null)}
        title={open ? <PanelTitle lead={<OpenIcon type={open.type} />}>{open.name}</PanelTitle> : ""}
        tabs={[
          { id: "overview", icon: Info, label: t("console.admin.overview") },
          ...(can(RES.audit) ? [{ id: "activity", icon: ChartNoAxesColumn, label: t("console.admin.activity.title") }] : []),
        ]}
        tab={tab}
        onTab={setTab}
      >
        {open && tab === "activity" && <ActivityTab key={open.id} resource={`${open.type}/${open.id}`} />}
        {open && tab !== "activity" && (
          <>
            {open.enabled && <OpenSystem row={open} />}
            <DetailSection title={t("console.admin.overview")} collapsible={false}>
              <InfoList
                rows={[
                  { label: t("console.admin.status"), value: statusText(open), tone: healthTone[health(open)] },
                  { label: t("console.admin.integrations.type"), value: systemTypeLabel(t, open.type) },
                  { label: t("console.admin.integrations.address"), value: addressOf(open) },
                  { label: t("console.admin.integrations.lastChange"), value: short(open.statusChangedAt) },
                  { label: t("console.admin.integrations.createdOn"), value: day(open.createdAt) },
                ]}
              />
              {open.enabled && open.status !== "connected" && open.statusMessage && (
                <p className="text-danger mt-3 text-sm break-words">{open.statusMessage}</p>
              )}
            </DetailSection>
            <DetailSection title={t("console.admin.integrations.actions")} collapsible={false}>
              <div className="flex flex-col items-start gap-2.5 text-sm">
                {open.webUrl && (
                  <a href={open.webUrl} target="_blank" rel="noreferrer" className="u-link inline-flex items-center gap-1.5">
                    {t("console.admin.integrations.openWeb")}
                    <ExternalLink className="size-3.5" />
                  </a>
                )}
                {canConfigure && (
                  <button type="button" className="u-link" onClick={() => setEditing(open)}>
                    {t("common.edit")}
                  </button>
                )}
                {canConfigure && (
                  <button type="button" className="u-link" disabled={test.isPending} onClick={() => test.mutate(open.id)}>
                    {test.isPending && test.variables === open.id ? t("systems.testing") : t("systems.test")}
                  </button>
                )}
                {can(`${open.type}/${open.id}`, "control") && open.enabled && (
                  <button type="button" className="u-link" disabled={reload.isPending} onClick={() => reload.mutate(open)}>
                    {t("systems.reload")}
                  </button>
                )}
                {canConfigure && (
                  <button type="button" className="u-link" disabled={toggle.isPending} onClick={() => toggle.mutate(open)}>
                    {open.enabled ? t("systems.disable") : t("systems.enable")}
                  </button>
                )}
                {tests[open.id] && (
                  <p className={cn("text-sm break-words", tests[open.id].ok ? "text-online" : "text-danger")} role="status">
                    {tests[open.id].message}
                  </p>
                )}
              </div>
            </DetailSection>
            {canDelete && (
              <PanelDanger>
                <button type="button" onClick={() => setDeleting(open)}>
                  {t("systems.remove")}
                </button>
              </PanelDanger>
            )}
          </>
        )}
      </SidePanel>

      {adding && <AddSystemWizard onClose={() => setAdding(false)} />}
      {editing && <EditSystemDialog row={editing} onClose={() => setEditing(null)} />}
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={deleting ? t("systems.deleteConfirmTitle", { name: deleting.name }) : ""}
        body={t("systems.deleteConfirmBody")}
        confirmLabel={t("common.delete")}
        loading={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
      />
    </SidebarPage>
  );
}

function OpenIcon({ type }: { type: string }) {
  const Icon = systemTypeIcon(type);
  return <Icon className="text-fg-muted size-4 shrink-0" />;
}

/**
 * The one full-page button in the panel: the system's own module. The classic
 * link covers most types; Aperture, Caddy and Moonraker are added here.
 */
function OpenSystem({ row }: { row: Integration }) {
  const { t } = useTranslation();
  const cls = "u-btn-primary w-full";
  const label = t("systems.openModule");
  if (row.type === "aperture")
    return (
      <Link to={"/protect" as never} className={cls}>
        {label}
      </Link>
    );
  if (row.type === "caddy")
    return (
      <Link to="/caddy/$instanceId" params={{ instanceId: row.id }} className={cls}>
        {label}
      </Link>
    );
  if (row.type === "moonraker")
    return (
      <Link to="/moonraker/$instanceId" params={{ instanceId: row.id }} className={cls}>
        {label}
      </Link>
    );
  return (
    <div className="[&_a]:flex [&_a]:h-8 [&_a]:w-full [&_a]:items-center [&_a]:justify-center [&_a]:rounded-md [&_a]:bg-[#006fff] [&_a]:text-sm [&_a]:font-medium [&_a]:text-white [&_a]:no-underline [&_a:hover]:bg-[#2b86ff] [&_a:hover]:no-underline">
      <OpenModuleLink row={row} />
    </div>
  );
}
