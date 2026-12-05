import { useEffect, useMemo, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { ChartNoAxesColumn, KeyRound, MonitorSmartphone, ShieldCheck, User as UserIcon, UserCog } from "lucide-react";
import { api, isApiError, unwrap, type CreateUserResult, type Role } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { RES } from "@/lib/perms";
import { formatDateTime } from "@/lib/utils";
import { ConfirmDialog } from "@/ui/confirm";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Button } from "@/ui/button";
import { Secret } from "@/ui/misc";
import { useToast } from "@/ui/toast";
import { Initials, SidePanel } from "../ui";
import { ActivityTab, PanelBlock, PanelDanger, PanelTitle } from "./activity";
import { Check, DASH, useAgo } from "./parts";

/** A filled block with an icon and a title row, as "Admin Privileges" in screenshot 49. */
function Block({ icon: Icon, title, aside, children }: { icon?: typeof UserIcon; title?: ReactNode; aside?: ReactNode; children: ReactNode }) {
  return (
    <PanelBlock className="px-3 py-3">
      {title && (
        <div className="mb-2 flex min-h-7 items-center gap-2 px-1">
          {Icon && <Icon className="text-fg-muted size-[18px] shrink-0" strokeWidth={1.6} />}
          <h3 className="text-fg min-w-0 flex-1 text-sm">{title}</h3>
          {aside}
        </div>
      )}
      {children}
    </PanelBlock>
  );
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="block px-1 pb-2.5 last:pb-0">
      <span className="text-fg-muted mb-1 block text-[13px]">{label}</span>
      {children}
    </label>
  );
}

/**
 * The admin side panel (screenshots 49 and 50): Account (everything the
 * classic user page lets an admin change, with the same API calls) and
 * Activity (the person's audit entries). Per-user permission overrides keep
 * their full page, one button away.
 */
export function AdminPanel({ userId, roles, onClose }: { userId: string; roles: Role[]; onClose: () => void }) {
  const { t } = useTranslation();
  const [tab, setTab] = useState("account");
  const user = useQuery({
    queryKey: ["users", userId],
    queryFn: async () => unwrap(await api.GET("/users/{id}", { params: { path: { id: userId } } })),
  });
  const u = user.data;
  return (
    <SidePanel
      open
      onClose={onClose}
      title={u ? <PanelTitle lead={<Initials name={u.displayName || u.username} className="size-5 text-[9px]" />}>{u.displayName}</PanelTitle> : DASH}
      tabs={[
        { id: "account", icon: UserIcon, label: t("console.admin.admins.account") },
        { id: "activity", icon: ChartNoAxesColumn, label: t("console.admin.activity.title") },
      ]}
      tab={tab}
      onTab={setTab}
    >
      {user.isError ? (
        <p className="text-danger text-sm">{isApiError(user.error) ? user.error.message : t("console.admin.loadFailed")}</p>
      ) : !u ? (
        <p className="text-fg-faint py-10 text-center text-sm">{t("common.loading")}</p>
      ) : tab === "activity" ? (
        <ActivityTab actorId={u.id} />
      ) : (
        <AccountTab key={u.id} userId={userId} roles={roles} onGone={onClose} />
      )}
    </SidePanel>
  );
}

function AccountTab({ userId, roles, onGone }: { userId: string; roles: Role[]; onGone: () => void }) {
  const { t } = useTranslation();
  const { me, can } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const ago = useAgo();
  const err = (e: unknown) => toast("error", isApiError(e) ? e.message : t("common.unknownError"));

  const user = useQuery({
    queryKey: ["users", userId],
    queryFn: async () => unwrap(await api.GET("/users/{id}", { params: { path: { id: userId } } })),
  });
  const sessions = useQuery({
    queryKey: ["users", userId, "sessions"],
    queryFn: async () => unwrap(await api.GET("/users/{id}/sessions", { params: { path: { id: userId } } })),
  });
  const u = user.data!;
  const configure = can(RES.users, "configure");
  const canDelete = can(RES.users, "delete");
  const isSelf = me?.user.id === userId;

  const [username, setUsername] = useState(u.username);
  const [displayName, setDisplayName] = useState(u.displayName);
  const [email, setEmail] = useState(u.email ?? "");
  const [roleIds, setRoleIds] = useState<string[]>(u.roleIds);
  const reset = () => {
    setUsername(u.username);
    setDisplayName(u.displayName);
    setEmail(u.email ?? "");
    setRoleIds(u.roleIds);
  };
  useEffect(reset, [u]); // eslint-disable-line react-hooks/exhaustive-deps

  const dirty = useMemo(
    () =>
      username.trim() !== u.username ||
      displayName !== u.displayName ||
      email !== (u.email ?? "") ||
      roleIds.length !== u.roleIds.length ||
      roleIds.some((id) => !u.roleIds.includes(id)),
    [u, username, displayName, email, roleIds],
  );

  const invalidate = () => void qc.invalidateQueries({ queryKey: ["users"] });
  const save = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.PATCH("/users/{id}", {
          params: { path: { id: userId } },
          body: { username: username.trim(), displayName, email: email.trim() === "" ? null : email.trim(), roleIds },
        }),
      ),
    onSuccess: () => {
      invalidate();
      toast("success", t("users.detail.saved"));
    },
    onError: err,
  });
  const setStatus = useMutation({
    mutationFn: async (status: "active" | "disabled") =>
      unwrap(await api.PATCH("/users/{id}", { params: { path: { id: userId } }, body: { status } })),
    onSuccess: invalidate,
    onError: err,
  });
  const toggleSignals = useMutation({
    mutationFn: async (hide: boolean) =>
      unwrap(await api.PATCH("/users/{id}", { params: { path: { id: userId } }, body: { hideSignals: hide } })),
    onSuccess: invalidate,
    onError: err,
  });
  const [revokeOnReset, setRevokeOnReset] = useState(true);
  const [resetResult, setResetResult] = useState<CreateUserResult | null>(null);
  const resetAccess = useMutation({
    mutationFn: async (mode: "invite" | "temp_password") =>
      unwrap(await api.POST("/users/{id}/reset", { params: { path: { id: userId } }, body: { mode, revokeSessions: revokeOnReset } })),
    onSuccess: (data) => {
      setResetResult(data);
      invalidate();
    },
    onError: err,
  });
  const revokeSessions = useMutation({
    mutationFn: async () => unwrap(await api.DELETE("/users/{id}/sessions", { params: { path: { id: userId } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["users", userId, "sessions"] }),
    onError: err,
  });
  const [deleting, setDeleting] = useState(false);
  const remove = useMutation({
    mutationFn: async () => unwrap(await api.DELETE("/users/{id}", { params: { path: { id: userId } } })),
    onSuccess: () => {
      invalidate();
      onGone();
    },
    onError: (e) => {
      setDeleting(false);
      err(e);
    },
  });

  const creds = [
    u.totpEnabled ? t("users.totpOn") : null,
    u.passkeyCount > 0 ? t("users.passkeys", { count: u.passkeyCount }) : null,
    u.mustChangePassword ? t("users.mustChange") : null,
  ].filter(Boolean);

  return (
    <>
      <Block>
        <Field label={t("users.create.username")}>
          <input className="u-input h-9" disabled={!configure} value={username} onChange={(e) => setUsername(e.target.value)} />
        </Field>
        <Field label={t("users.create.displayName")}>
          <input className="u-input h-9" disabled={!configure} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
        </Field>
        <Field label={t("console.admin.admins.email")}>
          <input className="u-input h-9" type="email" disabled={!configure} value={email} onChange={(e) => setEmail(e.target.value)} />
        </Field>
      </Block>

      <Block icon={UserCog} title={t("console.admin.admins.privileges")}>
        <div className="px-1">
          {roles.length === 0 ? (
            <p className="text-fg-faint text-sm">{DASH}</p>
          ) : (
            roles.map((r) => (
              <div key={r.id} className="py-1">
                <Check
                  checked={roleIds.includes(r.id)}
                  disabled={!configure}
                  label={r.name}
                  onChange={(on) => setRoleIds((prev) => (on ? [...prev, r.id] : prev.filter((id) => id !== r.id)))}
                />
                {r.description && <p className="text-fg-faint pl-6 text-xs">{r.description}</p>}
              </div>
            ))
          )}
          {configure && <p className="text-fg-muted pt-2 text-[13px]">{t("users.detail.overridesHint")}</p>}
        </div>
        {dirty && configure && (
          <div className="flex justify-end gap-2 px-1 pt-3">
            <button type="button" className="u-btn-ghost h-8" onClick={reset} disabled={save.isPending}>
              {t("console.admin.reset")}
            </button>
            <button type="button" className="u-btn-primary h-8" onClick={() => save.mutate()} disabled={save.isPending}>
              {save.isPending ? t("common.saving") : t("console.admin.applyChanges")}
            </button>
          </div>
        )}
        {configure && (
          <div className="px-1 pt-3">
            <Link to="/admin/users/$userId" params={{ userId }} className="u-btn-ghost h-8 w-full">
              {t("console.admin.admins.overrides")}
            </Link>
          </div>
        )}
      </Block>

      {configure && (
        <Block icon={ShieldCheck} title={t("console.admin.admins.signals")}>
          <div className="px-1">
            <Check
              checked={u.hideSignals}
              disabled={toggleSignals.isPending}
              label={t("users.detail.hideSignals")}
              onChange={(v) => toggleSignals.mutate(v)}
            />
            <p className="text-fg-faint pt-1 pl-6 text-xs">{t("users.detail.hideSignalsHint")}</p>
          </div>
        </Block>
      )}

      <Block icon={KeyRound} title={t("console.admin.admins.credentials")} aside={<span className="text-fg-muted text-[13px]">{creds.length ? creds.join(", ") : DASH}</span>}>
        {configure ? (
          <div className="space-y-2 px-1">
            <p className="text-fg-muted text-[13px]">{t("users.detail.resetIntro")}</p>
            <div className="flex flex-wrap gap-x-4 gap-y-1 text-sm">
              <button type="button" className="u-link" disabled={resetAccess.isPending} onClick={() => resetAccess.mutate("invite")}>
                {t("users.detail.newInvite")}
              </button>
              <button type="button" className="u-link" disabled={resetAccess.isPending} onClick={() => resetAccess.mutate("temp_password")}>
                {t("users.detail.newTempPassword")}
              </button>
            </div>
            <Check checked={revokeOnReset} onChange={setRevokeOnReset} label={t("users.detail.alsoRevoke")} />
          </div>
        ) : null}
      </Block>

      <Block
        icon={MonitorSmartphone}
        title={`${t("users.detail.sessions")} (${sessions.data?.length ?? 0})`}
        aside={
          configure && (sessions.data?.length ?? 0) > 0 ? (
            <button type="button" className="u-link text-[13px]" disabled={revokeSessions.isPending} onClick={() => revokeSessions.mutate()}>
              {t("users.detail.revokeAll")}
            </button>
          ) : undefined
        }
      >
        {(sessions.data ?? []).length === 0 ? (
          <p className="text-fg-faint px-1 text-sm">{t("users.detail.noSessions")}</p>
        ) : (
          <ul>
            {sessions.data!.map((s) => (
              <li key={s.id} className="border-line flex items-center gap-3 border-t px-1 py-2 text-sm first:border-t-0">
                <span className="min-w-0 flex-1">
                  <span className="text-fg block">{s.ip || DASH}</span>
                  <span className="text-fg-faint block truncate text-xs" title={s.userAgent}>
                    {s.userAgent || DASH}
                  </span>
                </span>
                <span className="text-fg-muted shrink-0 text-[13px]">{ago(s.lastSeenAt)}</span>
              </li>
            ))}
          </ul>
        )}
      </Block>

      {isSelf ? (
        <p className="text-fg-muted px-1 text-[13px]">{t("console.admin.admins.selfNote")}</p>
      ) : (
        (configure || canDelete) && (
          <PanelDanger>
            {configure &&
              (u.status === "active" ? (
                <button type="button" disabled={setStatus.isPending} onClick={() => setStatus.mutate("disabled")}>
                  {t("console.admin.admins.deactivate")}
                </button>
              ) : (
                <button type="button" className="!text-brand" disabled={setStatus.isPending} onClick={() => setStatus.mutate("active")}>
                  {t("console.admin.admins.reactivate")}
                </button>
              ))}
            {canDelete && (
              <button type="button" onClick={() => setDeleting(true)}>
                {t("users.detail.deleteUser")}
              </button>
            )}
          </PanelDanger>
        )
      )}

      {resetResult && (
        <Dialog open onOpenChange={(o) => !o && setResetResult(null)}>
          <DialogContent
            title={t("users.created.title", { username: u.username })}
            description={
              resetResult.inviteUrl
                ? t("users.created.inviteIntro", { expires: resetResult.inviteExpiresAt ? formatDateTime(resetResult.inviteExpiresAt) : "" })
                : t("users.created.tempIntro")
            }
            footer={
              <Button variant="primary" onClick={() => setResetResult(null)}>
                {t("users.created.understood")}
              </Button>
            }
          >
            <Secret value={resetResult.inviteUrl ?? resetResult.tempPassword ?? ""} />
          </DialogContent>
        </Dialog>
      )}
      <ConfirmDialog
        open={deleting}
        onOpenChange={setDeleting}
        title={t("users.detail.deleteConfirmTitle", { username: u.username })}
        body={t("users.detail.deleteConfirmBody")}
        confirmLabel={t("users.detail.deleteUser")}
        loading={remove.isPending}
        onConfirm={() => remove.mutate()}
      />
    </>
  );
}
