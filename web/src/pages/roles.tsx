import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Eye, Pencil, Trash2 } from "lucide-react";
import { api, unwrap, isApiError, type GrantInput, type Role } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { RES } from "@/lib/perms";
import { Card } from "@/ui/card";
import { Button } from "@/ui/button";
import { Dialog, DialogContent } from "@/ui/dialog";
import { ConfirmDialog } from "@/ui/confirm";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { PageHeader } from "@/ui/page-header";
import { EmptyState, ErrorState } from "@/ui/states";
import { SkeletonRows } from "@/ui/skeleton";
import { GrantEditor } from "@/components/grant-editor";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useToast } from "@/ui/toast";
import { Tooltip } from "@/ui/tooltip";
import { Switch } from "@/ui/switch";

export function RolesPage() {
  const { t } = useTranslation();
  const { can, refresh } = useAuth();
  const toast = useToast();
  const navigate = useNavigate();
  const queryClient = useQueryClient();

  const roles = useQuery({
    queryKey: ["roles"],
    queryFn: async () => unwrap(await api.GET("/roles")),
  });

  const canConfigure = can(RES.roles, "configure");
  const canDelete = can(RES.roles, "delete");

  const [editing, setEditing] = useState<Role | "new" | null>(null);
  const [deleting, setDeleting] = useState<Role | null>(null);

  const remove = useMutation({
    mutationFn: async (id: string) => unwrap(await api.DELETE("/roles/{id}", { params: { path: { id } } })),
    onSuccess: () => {
      setDeleting(null);
      void queryClient.invalidateQueries({ queryKey: ["roles"] });
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  const toggleSignals = useMutation({
    mutationFn: async (v: { id: string; hide: boolean }) =>
      unwrap(await api.PATCH("/roles/{id}", { params: { path: { id: v.id } }, body: { hideSignals: v.hide } })),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: ["roles"] }),
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  const preview = useMutation({
    mutationFn: async (roleId: string) => unwrap(await api.PUT("/auth/view-as", { body: { roleId } })),
    onSuccess: async () => {
      await refresh();
      void navigate({ to: "/overview" });
    },
    onError: (err) => toast("error", isApiError(err) ? err.message : t("common.unknownError")),
  });

  return (
    <div className="space-y-4">
      <PageHeader
        title={t("roles.title")}
        context={t("roles.subtitle")}
        actions={
          canConfigure && (
            <Button variant="primary" onClick={() => setEditing("new")}>
              {t("roles.add")}
            </Button>
          )
        }
      />

      <Card>
        {roles.isLoading ? (
          <SkeletonRows rows={4} className="p-4" />
        ) : roles.isError ? (
          <ErrorState error={roles.error} onRetry={() => void roles.refetch()} />
        ) : (
          <>
            <Table>
              <THead>
                <TR>
                  <TH>{t("roles.columns.role")}</TH>
                  <TH className="hidden xl:table-cell">{t("roles.editor.description")}</TH>
                  <TH className="hidden text-right sm:table-cell">{t("roles.columns.members")}</TH>
                  <TH className="hidden md:table-cell">{t("roles.editor.grants")}</TH>
                  {canConfigure && <TH>{t("roles.hideSignals")}</TH>}
                  <TH className="text-right">
                    <span className="sr-only sm:not-sr-only">{t("common.actions")}</span>
                  </TH>
                </TR>
              </THead>
              <TBody>
                {roles.data!.map((role) => (
                  <TR key={role.id}>
                    <TD className="whitespace-nowrap">
                      <span className="text-fg font-medium">{role.name}</span>
                      {role.isSystem && <span className="text-fg-muted ml-2 hidden text-xs sm:inline">{t("roles.system")}</span>}
                    </TD>
                    <TD className="text-fg-muted hidden max-w-56 truncate xl:table-cell" title={role.description}>
                      {role.description}
                    </TD>
                    <TD className="hidden text-right sm:table-cell">{role.memberCount}</TD>
                    <TD className="hidden max-w-64 truncate font-mono text-xs md:table-cell xl:max-w-96">
                      {role.grants.length === 0 ? (
                        <span className="text-fg-muted font-sans">{t("roles.noGrants")}</span>
                      ) : (
                        <>
                          {role.grants.slice(0, 3).map((grant, i) => (
                            <span key={i} className={grant.effect === "deny" ? "text-danger mr-3" : "text-fg-muted mr-3"}>
                              {grant.effect === "deny" && "¬"}
                              {grant.selector}
                            </span>
                          ))}
                          {role.grants.length > 3 && <span className="text-fg-muted">+{role.grants.length - 3}</span>}
                        </>
                      )}
                    </TD>
                    {canConfigure && (
                      <TD>
                        <div className="flex">
                          <Switch
                            checked={role.hideSignals}
                            disabled={toggleSignals.isPending}
                            onCheckedChange={(v) => toggleSignals.mutate({ id: role.id, hide: v })}
                            aria-label={t("roles.hideSignals")}
                          />
                        </div>
                      </TD>
                    )}
                    <TD>
                      <div className="flex justify-end gap-1">
                        {canConfigure && (
                          <Tooltip label={t("roles.viewAs")}>
                            <Button variant="ghost" size="icon" aria-label={t("roles.viewAs")} onClick={() => preview.mutate(role.id)}>
                              <Eye className="size-4" />
                            </Button>
                          </Tooltip>
                        )}
                        {canConfigure && !role.isSystem && (
                          <Tooltip label={t("common.edit")}>
                            <Button variant="ghost" size="icon" aria-label={t("common.edit")} onClick={() => setEditing(role)}>
                              <Pencil className="size-4" />
                            </Button>
                          </Tooltip>
                        )}
                        {canDelete && !role.isSystem && (
                          <Tooltip label={t("common.delete")}>
                            <Button variant="danger-ghost" size="icon" aria-label={t("common.delete")} onClick={() => setDeleting(role)}>
                              <Trash2 className="size-4" />
                            </Button>
                          </Tooltip>
                        )}
                      </div>
                    </TD>
                  </TR>
                ))}
              </TBody>
            </Table>
            {roles.data!.every((r) => r.isSystem) && (
              <EmptyState
                className="border-edge border-t"
                title={t("roles.empty.title")}
                body={t("roles.empty.body")}
                action={
                  canConfigure ? (
                    <Button variant="secondary" onClick={() => setEditing("new")}>
                      {t("roles.add")}
                    </Button>
                  ) : undefined
                }
              />
            )}
          </>
        )}
      </Card>

      {editing !== null && (
        <RoleEditorDialog
          role={editing === "new" ? null : editing}
          onClose={() => setEditing(null)}
        />
      )}

      <ConfirmDialog
        open={deleting !== null}
        onOpenChange={(open) => !open && setDeleting(null)}
        title={deleting ? t("roles.deleteConfirmTitle", { name: deleting.name }) : ""}
        body={deleting ? t("roles.deleteConfirmBody", { count: deleting.memberCount }) : ""}
        confirmLabel={t("roles.deleteRole")}
        loading={remove.isPending}
        onConfirm={() => deleting && remove.mutate(deleting.id)}
      />
    </div>
  );
}

export function RoleEditorDialog({ role, onClose }: { role: Role | null; onClose: () => void }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();

  const [name, setName] = useState(role?.name ?? "");
  const [description, setDescription] = useState(role?.description ?? "");
  const [grants, setGrants] = useState<GrantInput[]>(
    role?.grants.map((g) => ({ selector: g.selector, levels: [...g.levels], effect: g.effect })) ?? [],
  );
  const [error, setError] = useState<string | null>(null);

  const save = useMutation({
    mutationFn: async () => {
      const body = { name, description, grants };
      if (role) {
        return unwrap(await api.PATCH("/roles/{id}", { params: { path: { id: role.id } }, body }));
      }
      return unwrap(await api.POST("/roles", { body }));
    },
    onSuccess: () => {
      void queryClient.invalidateQueries({ queryKey: ["roles"] });
      onClose();
    },
    onError: (err) => setError(isApiError(err) ? err.message : t("common.unknownError")),
  });

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        wide
        title={role ? t("roles.editor.editTitle") : t("roles.editor.createTitle")}
        description={t("roles.editor.grantsHint")}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" disabled={!name.trim()} loading={save.isPending} onClick={() => save.mutate()}>
              {role ? t("common.save") : t("common.create")}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t("roles.editor.name")} error={error}>
              {(p) => <Input {...p} autoFocus value={name} onChange={(e) => setName(e.target.value)} />}
            </Field>
            <Field label={t("roles.editor.description")} optional={t("common.optional")}>
              {(p) => <Input {...p} value={description} onChange={(e) => setDescription(e.target.value)} />}
            </Field>
          </div>
          <div>
            <p className="text-fg mb-2 text-sm font-medium">{t("roles.editor.grants")}</p>
            <GrantEditor grants={grants} onChange={setGrants} />
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}
