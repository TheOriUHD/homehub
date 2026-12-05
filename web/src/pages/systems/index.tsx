import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import {
  Boxes,
  ChevronRight,
  MoreVertical,
  Pencil,
  Plus,
  Power,
  RefreshCw,
  RotateCw,
  Trash2,
} from "lucide-react";
import { api, unwrap, isApiError, type Integration, type TestConnectionResult } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useLiveInvalidate } from "@/lib/live";
import {
  SYSTEM_TYPES,
  SYSTEMS_RES,
  isMonitorType,
  monitorPath,
  statusTone,
  systemTypeIcon,
  systemTypeLabel,
  useIntegrations,
} from "@/lib/systems";
import { cn, formatRelative } from "@/lib/utils";
import { Card } from "@/ui/card";
import { Button } from "@/ui/button";
import { StatusDot, StatusText } from "@/ui/badge";
import { ConfirmDialog } from "@/ui/confirm";
import {
  Dropdown,
  DropdownContent,
  DropdownItem,
  DropdownSeparator,
  DropdownTrigger,
} from "@/ui/dropdown";
import { PageHeader } from "@/ui/page-header";
import { EmptyState, ErrorState } from "@/ui/states";
import { SkeletonRows } from "@/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useToast } from "@/ui/toast";
import { AddSystemWizard, EditSystemDialog } from "./editor";

/**
 * The Systems page owns viewing, adding, editing, and removing every system
 * HomeHub is connected to. It's a compact status board: a health summary up
 * top, then collapsible per-type groups — a healthy group stays a single row
 * (with at-a-glance status dots) and only expands to its dense tiles when it
 * has an issue or the operator opens it, so the page never becomes a long
 * scroll. Per-system actions live in each tile's menu so it stays scannable.
 * Visibility is server-filtered; mutations are gated on system/integrations.
 */
export function SystemsPage() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const toast = useToast();
  const queryClient = useQueryClient();

  const integrations = useIntegrations();
  useLiveInvalidate("integrations", [["integrations"]]);

  const canConfigure = can(SYSTEMS_RES, "configure");
  const canDelete = can(SYSTEMS_RES, "delete");

  const [addOpen, setAddOpen] = useState(false);
  const [editing, setEditing] = useState<Integration | null>(null);
  const [deleting, setDeleting] = useState<Integration | null>(null);
  const [testResults, setTestResults] = useState<Record<string, TestConnectionResult>>({});
  // Per-type collapse override; unset = default (open only when the group has an
  // issue) so a healthy fleet collapses to one row per type instead of scrolling.
  const [openOverride, setOpenOverride] = useState<Record<string, boolean>>({});

  const remove = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.DELETE("/integrations/{id}", { params: { path: { id } } })),
    onSuccess: () => {
      setDeleting(null);
      toast("success", t("systems.removed"));
      void queryClient.invalidateQueries({ queryKey: ["integrations"] });
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  const toggle = useMutation({
    mutationFn: async (row: Integration) =>
      unwrap(
        await api.PATCH("/integrations/{id}", {
          params: { path: { id: row.id } },
          body: { enabled: !row.enabled },
        }),
      ),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["integrations"] }),
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  // Reload drops the connection and reopens it from the stored row, backoff
  // reset — the answer to "it's stuck". The status dot tells the rest of the
  // story live, so the toast only confirms the click.
  const reload = useMutation({
    mutationFn: async (row: Integration) =>
      unwrap(await api.POST("/integrations/{id}/reload", { params: { path: { id: row.id } } })),
    onSuccess: (_, row) => {
      toast("success", t("systems.reloadStarted", { name: row.name }));
      void queryClient.invalidateQueries({ queryKey: ["integrations"] });
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  const test = useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.POST("/integrations/{id}/test", { params: { path: { id } } })),
    onSuccess: (result, id) => {
      setTestResults((prev) => ({ ...prev, [id]: result }));
      void queryClient.invalidateQueries({ queryKey: ["integrations"] });
    },
    onError: (err, id) =>
      setTestResults((prev) => ({
        ...prev,
        [id]: { ok: false, message: isApiError(err) ? err.message : t("common.unknownError") },
      })),
  });

  const rows = integrations.data ?? [];
  const healthy = rows.filter((r) => r.enabled && r.status === "connected").length;
  const issues = rows.filter((r) => r.enabled && r.status !== "connected").length;
  const disabledCount = rows.filter((r) => !r.enabled).length;

  // In-group sort: problems first, then healthy, then disabled; name within.
  const rank = (r: Integration) => (!r.enabled ? 2 : r.status === "connected" ? 1 : 0);

  // Group cards by type, known types first in catalog order.
  const typesPresent = [
    ...SYSTEM_TYPES.filter((type) => rows.some((row) => row.type === type)),
    ...[...new Set(rows.map((row) => row.type))].filter(
      (type) => !(SYSTEM_TYPES as readonly string[]).includes(type),
    ),
  ];

  return (
    <div className="space-y-4">
      <PageHeader
        title={t("systems.title")}
        context={
          rows.length > 0
            ? [
                t("systems.summary.total", { count: rows.length }),
                t("systems.summary.healthy", { count: healthy }),
                issues > 0 ? t("systems.summary.issues", { count: issues }) : null,
                disabledCount > 0 ? t("systems.summary.disabled", { count: disabledCount }) : null,
              ]
                .filter(Boolean)
                .join(" · ")
            : t("systems.subtitle")
        }
        actions={
          canConfigure && rows.length > 0 ? (
            <Button variant="primary" size="sm" onClick={() => setAddOpen(true)}>
              <Plus className="size-4" />
              {t("systems.add")}
            </Button>
          ) : undefined
        }
      />

      {integrations.isLoading ? (
        <SkeletonRows rows={3} />
      ) : integrations.isError ? (
        <Card>
          <ErrorState error={integrations.error} onRetry={() => void integrations.refetch()} />
        </Card>
      ) : rows.length === 0 ? (
        <Card>
          <EmptyState
            icon={Boxes}
            title={t("systems.empty.title")}
            action={
              canConfigure ? (
                <Button variant="primary" size="sm" onClick={() => setAddOpen(true)}>
                  {t("systems.add")}
                </Button>
              ) : undefined
            }
          />
        </Card>
      ) : (
        <div className="space-y-2">
          {typesPresent.map((type) => {
            const TypeIcon = systemTypeIcon(type);
            const group = rows
              .filter((row) => row.type === type)
              .sort((a, b) => rank(a) - rank(b) || a.name.localeCompare(b.name));
            const groupIssues = group.filter((r) => r.enabled && r.status !== "connected").length;
            const groupDisabled = group.filter((r) => !r.enabled).length;
            const open = openOverride[type] ?? groupIssues > 0;
            return (
              <Card key={type} className="overflow-hidden">
                <button
                  type="button"
                  onClick={() => setOpenOverride((o) => ({ ...o, [type]: !open }))}
                  aria-expanded={open}
                  className="hover:bg-surface-hover flex h-9 w-full cursor-pointer items-center gap-2 px-3 text-left transition-colors"
                >
                  <ChevronRight className={cn("text-fg-subtle size-4 shrink-0 transition-transform", open && "rotate-90")} />
                  <TypeIcon className="text-fg-subtle size-4 shrink-0" />
                  <span className="text-fg text-sm font-medium">{systemTypeLabel(t, type)}</span>
                  <span className="text-fg-muted text-xs tabular-nums">{group.length}</span>
                  <div className="ml-auto flex items-center gap-3">
                    {groupIssues > 0 && (
                      <StatusText tone="danger" className="text-xs">
                        {t("systems.summary.issues", { count: groupIssues })}
                      </StatusText>
                    )}
                    {groupDisabled > 0 && (
                      <span className="text-fg-muted text-xs">{t("systems.summary.disabled", { count: groupDisabled })}</span>
                    )}
                    {/* health-at-a-glance dots (collapsed rows still show state) */}
                    <div className="hidden items-center gap-1 sm:flex">
                      {group.slice(0, 10).map((r) => (
                        <StatusDot key={r.id} tone={r.enabled ? statusTone[r.status] : "neutral"} />
                      ))}
                      {group.length > 10 && <span className="text-fg-muted text-xs">+{group.length - 10}</span>}
                    </div>
                  </div>
                </button>
                {open && (
                  <div className="border-edge border-t">
                    <Table>
                      <THead>
                        <TR>
                          <TH>{t("common.name")}</TH>
                          <TH>{t("systems.col.status")}</TH>
                          <TH>{t("systems.col.changed")}</TH>
                          <TH className="w-full">{t("systems.col.message")}</TH>
                          <TH aria-label={t("common.actions")} />
                        </TR>
                      </THead>
                      <TBody>
                        {group.map((row) => (
                          <SystemRow
                            key={row.id}
                            row={row}
                            canConfigure={canConfigure}
                            canDelete={canDelete}
                            testResult={testResults[row.id]}
                            canControl={can(`${row.type}/${row.id}`, "control")}
                            onTest={() => test.mutate(row.id)}
                            onReload={() => reload.mutate(row)}
                            onEdit={() => setEditing(row)}
                            onDelete={() => setDeleting(row)}
                            onToggle={() => toggle.mutate(row)}
                          />
                        ))}
                      </TBody>
                    </Table>
                  </div>
                )}
              </Card>
            );
          })}
        </div>
      )}

      {addOpen && <AddSystemWizard onClose={() => setAddOpen(false)} />}
      {editing && <EditSystemDialog row={editing} onClose={() => setEditing(null)} />}
      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={deleting ? t("systems.deleteConfirmTitle", { name: deleting.name }) : ""}
        body={t("systems.deleteConfirmBody")}
        confirmLabel={t("common.delete")}
        loading={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
      />
    </div>
  );
}

/** OpenModuleLink renders the typed link into a system's own module. */
export function OpenModuleLink({ row }: { row: Integration }) {
  const { t } = useTranslation();
  const className = "text-accent text-sm font-medium hover:underline";
  const label = t("systems.openModule");
  if (isMonitorType(row.type)) {
    return (
      <Link to={monitorPath(row)} className={className}>
        {label}
      </Link>
    );
  }
  switch (row.type) {
    case "proxmox":
      return (
        <Link to="/pve/$instanceId" params={{ instanceId: row.id }} className={className}>
          {label}
        </Link>
      );
    case "docker":
      return (
        <Link to="/docker/$instanceId" params={{ instanceId: row.id }} className={className}>
          {label}
        </Link>
      );
    case "homeassistant":
      return (
        <Link to="/ha/$instanceId" params={{ instanceId: row.id }} className={className}>
          {label}
        </Link>
      );
    case "minecraft":
      return (
        <Link to="/mc/$instanceId" params={{ instanceId: row.id }} className={className}>
          {label}
        </Link>
      );
    case "pihole":
    case "adguard":
      return (
        <Link to="/dns" className={className}>
          {label}
        </Link>
      );
    case "mysql":
    case "mongodb":
      return (
        <Link to="/db/$instanceId" params={{ instanceId: row.id }} className={className}>
          {label}
        </Link>
      );
    case "truenas":
      return (
        <Link to="/truenas/$instanceId" params={{ instanceId: row.id }} className={className}>
          {label}
        </Link>
      );
    case "patchpilot":
      return (
        <Link to="/patchpilot/$instanceId" params={{ instanceId: row.id }} className={className}>
          {label}
        </Link>
      );
    default:
      return null;
  }
}

function SystemRow({
  row,
  canConfigure,
  canControl,
  canDelete,
  testResult,
  onTest,
  onReload,
  onEdit,
  onDelete,
  onToggle,
}: {
  row: Integration;
  canConfigure: boolean;
  canControl: boolean;
  canDelete: boolean;
  testResult?: TestConnectionResult;
  onTest: () => void;
  onReload: () => void;
  onEdit: () => void;
  onDelete: () => void;
  onToggle: () => void;
}) {
  const { t } = useTranslation();
  const unhealthy = row.enabled && row.status !== "connected";
  const showMenu = canConfigure || canDelete || (canControl && row.enabled);
  return (
    <TR>
      <TD className="text-fg font-medium whitespace-nowrap">{row.name}</TD>
      <TD>
        {row.enabled ? (
          <StatusText tone={statusTone[row.status]}>{t(`integrations.status.${row.status}`)}</StatusText>
        ) : (
          <StatusText tone="neutral">{t("systems.disabledLabel")}</StatusText>
        )}
      </TD>
      <TD className="text-fg-muted whitespace-nowrap">{formatRelative(row.statusChangedAt)}</TD>
      <TD className="max-w-0 min-w-48">
        {testResult ? (
          <p
            className={cn("truncate text-xs", testResult.ok ? "text-success-soft-fg" : "text-danger-soft-fg")}
            role="status"
            title={testResult.message}
          >
            {testResult.message}
          </p>
        ) : unhealthy && row.statusMessage ? (
          <p className="text-danger-soft-fg truncate text-xs" title={row.statusMessage}>
            {row.statusMessage}
          </p>
        ) : null}
      </TD>
      <TD>
        <div className="flex items-center justify-end gap-2">
          {row.enabled && <OpenModuleLink row={row} />}
          {showMenu && (
            <Dropdown>
              <DropdownTrigger asChild>
                <Button variant="ghost" size="sm" aria-label={t("common.actions")}>
                  <MoreVertical className="size-4" />
                </Button>
              </DropdownTrigger>
              <DropdownContent align="end" className="w-44">
                {canControl && row.enabled && (
                  <DropdownItem onSelect={onReload}>
                    <RotateCw className="size-4" />
                    {t("systems.reload")}
                  </DropdownItem>
                )}
                {canConfigure && (
                  <>
                    <DropdownItem onSelect={onTest}>
                      <RefreshCw className="size-4" />
                      {t("systems.test")}
                    </DropdownItem>
                    <DropdownItem onSelect={onEdit}>
                      <Pencil className="size-4" />
                      {t("common.edit")}
                    </DropdownItem>
                    <DropdownItem onSelect={onToggle}>
                      <Power className="size-4" />
                      {row.enabled ? t("systems.disable") : t("systems.enable")}
                    </DropdownItem>
                  </>
                )}
                {canDelete && (
                  <>
                    {(canConfigure || (canControl && row.enabled)) && <DropdownSeparator />}
                    <DropdownItem destructive onSelect={onDelete}>
                      <Trash2 className="size-4" />
                      {t("systems.remove")}
                    </DropdownItem>
                  </>
                )}
              </DropdownContent>
            </Dropdown>
          )}
        </div>
      </TD>
    </TR>
  );
}
