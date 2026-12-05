import { useMemo, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { UserPlus } from "lucide-react";
import {
  api,
  unwrap,
  isApiError,
  type CreateUserResult,
  type Role,
  type User,
} from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { RES } from "@/lib/perms";
import { formatRelative } from "@/lib/utils";
import { Card } from "@/ui/card";
import { Button } from "@/ui/button";
import { Avatar } from "@/ui/avatar";
import { StatusText } from "@/ui/badge";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Field } from "@/ui/field";
import { Input } from "@/ui/input";
import { PageHeader } from "@/ui/page-header";
import { Checkbox, Secret } from "@/ui/misc";
import { EmptyState, ErrorState } from "@/ui/states";
import { SkeletonRows } from "@/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { formatDateTime } from "@/lib/utils";

export function UsersPage() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const navigate = useNavigate();

  const users = useQuery({
    queryKey: ["users"],
    queryFn: async () => unwrap(await api.GET("/users")),
  });
  const roles = useQuery({
    queryKey: ["roles"],
    queryFn: async () => unwrap(await api.GET("/roles")),
  });

  const roleName = useMemo(() => {
    const map = new Map<string, string>();
    for (const role of roles.data ?? []) map.set(role.id, role.name);
    return map;
  }, [roles.data]);

  const [createOpen, setCreateOpen] = useState(false);
  const canConfigure = can(RES.users, "configure");

  return (
    <div className="space-y-4">
      <PageHeader
        title={t("users.title")}
        context={t("users.subtitle")}
        actions={
          canConfigure && (
            <Button variant="primary" onClick={() => setCreateOpen(true)}>
              <UserPlus className="size-4" />
              {t("users.add")}
            </Button>
          )
        }
      />

      <Card>
        {users.isLoading ? (
          <SkeletonRows rows={4} className="p-4" />
        ) : users.isError ? (
          <ErrorState error={users.error} onRetry={() => void users.refetch()} />
        ) : users.data!.length <= 1 && canConfigure ? (
          <>
            <UserTable users={users.data!} roleName={roleName} onOpen={(id) => void navigate({ to: "/admin/users/$userId", params: { userId: id } })} />
            <EmptyState
              title={t("users.empty.title")}
              body={t("users.empty.body")}
              className="border-edge border-t"
              action={
                <Button variant="secondary" onClick={() => setCreateOpen(true)}>
                  {t("users.add")}
                </Button>
              }
            />
          </>
        ) : (
          <UserTable users={users.data!} roleName={roleName} onOpen={(id) => void navigate({ to: "/admin/users/$userId", params: { userId: id } })} />
        )}
      </Card>

      {createOpen && <CreateUserDialog roles={roles.data ?? []} onClose={() => setCreateOpen(false)} />}
    </div>
  );
}

function UserTable({
  users,
  roleName,
  onOpen,
}: {
  users: User[];
  roleName: Map<string, string>;
  onOpen: (id: string) => void;
}) {
  const { t } = useTranslation();
  return (
    <Table className="table-fixed">
      <THead>
        <TR>
          <TH>{t("users.columns.user")}</TH>
          <TH className="hidden w-48 md:table-cell">{t("users.columns.roles")}</TH>
          <TH className="hidden w-52 sm:table-cell">{t("users.columns.security")}</TH>
          <TH className="hidden w-36 lg:table-cell">{t("users.columns.lastLogin")}</TH>
          <TH className="w-28">{t("users.columns.status")}</TH>
        </TR>
      </THead>
      <TBody>
        {users.map((user) => (
          <TR
            key={user.id}
            interactive
            onClick={() => onOpen(user.id)}
            tabIndex={0}
            onKeyDown={(e) => {
              if (e.key === "Enter") onOpen(user.id);
            }}
          >
            <TD>
              <div className="flex items-center gap-2">
                <Avatar size="sm" initials={user.displayName.slice(0, 1).toUpperCase()} />
                <div className="flex min-w-0 flex-col sm:flex-row sm:items-baseline sm:gap-2">
                  <span className="text-fg truncate font-medium">{user.displayName}</span>
                  <span className="text-fg-muted truncate text-xs">{user.username}</span>
                </div>
              </div>
            </TD>
            <TD className="text-fg-muted hidden truncate md:table-cell">
              {user.roleIds.length === 0
                ? t("common.none")
                : user.roleIds.map((id) => roleName.get(id) ?? "…").join(", ")}
            </TD>
            <TD className="hidden sm:table-cell">
              <div className="flex gap-x-3 overflow-hidden">
                {user.totpEnabled && <StatusText tone="success">{t("users.totpOn")}</StatusText>}
                {user.passkeyCount > 0 && (
                  <span className="text-fg-muted whitespace-nowrap">{t("users.passkeys", { count: user.passkeyCount })}</span>
                )}
                {user.mustChangePassword && <StatusText tone="warning">{t("users.mustChange")}</StatusText>}
              </div>
            </TD>
            <TD className="text-fg-muted hidden truncate lg:table-cell">{formatRelative(user.lastLoginAt)}</TD>
            <TD>
              <StatusText tone={user.status === "active" ? "success" : "neutral"}>
                {user.status === "active" ? t("users.statusActive") : t("users.statusDisabled")}
              </StatusText>
            </TD>
          </TR>
        ))}
      </TBody>
    </Table>
  );
}

export function CreateUserDialog({ roles, onClose }: { roles: Role[]; onClose: () => void }) {
  const { t } = useTranslation();
  const queryClient = useQueryClient();

  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [email, setEmail] = useState("");
  const [roleIds, setRoleIds] = useState<string[]>([]);
  const [onboarding, setOnboarding] = useState<"invite" | "temp_password">("invite");
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<CreateUserResult | null>(null);

  const create = useMutation({
    mutationFn: async () =>
      unwrap(
        await api.POST("/users", {
          body: {
            username,
            displayName,
            email: email.trim() || undefined,
            roleIds,
            onboarding,
          },
        }),
      ),
    onSuccess: (data) => {
      setResult(data);
      void queryClient.invalidateQueries({ queryKey: ["users"] });
    },
    onError: (err) => setError(isApiError(err) ? err.message : t("common.unknownError")),
  });

  if (result) {
    return (
      <Dialog open onOpenChange={(open) => !open && onClose()}>
        <DialogContent
          title={t("users.created.title", { username: result.user.username })}
          description={
            result.inviteUrl
              ? t("users.created.inviteIntro", {
                  expires: result.inviteExpiresAt ? formatDateTime(result.inviteExpiresAt) : "",
                })
              : t("users.created.tempIntro")
          }
          footer={
            <Button variant="primary" onClick={onClose}>
              {t("users.created.understood")}
            </Button>
          }
        >
          <Secret value={result.inviteUrl ?? result.tempPassword ?? ""} />
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        title={t("users.create.title")}
        footer={
          <>
            <Button variant="ghost" onClick={onClose}>
              {t("common.cancel")}
            </Button>
            <Button
              variant="primary"
              disabled={!username.trim() || !displayName.trim()}
              loading={create.isPending}
              onClick={() => {
                setError(null);
                create.mutate();
              }}
            >
              {t("users.create.submit")}
            </Button>
          </>
        }
      >
        <div className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t("users.create.username")} error={error}>
              {(p) => <Input {...p} autoFocus required minLength={3} value={username} onChange={(e) => setUsername(e.target.value)} />}
            </Field>
            <Field label={t("users.create.displayName")}>
              {(p) => <Input {...p} required value={displayName} onChange={(e) => setDisplayName(e.target.value)} />}
            </Field>
          </div>
          <Field label={t("users.create.email")} optional={t("common.optional")}>
            {(p) => <Input {...p} type="email" value={email} onChange={(e) => setEmail(e.target.value)} />}
          </Field>

          <div>
            <p className="text-fg text-sm font-medium">{t("users.create.roles")}</p>
            <p className="text-fg-muted mb-2 text-xs">{t("users.create.rolesHint")}</p>
            <div className="space-y-2">
              {roles.map((role) => (
                <Checkbox
                  key={role.id}
                  checked={roleIds.includes(role.id)}
                  onCheckedChange={(checked) =>
                    setRoleIds((prev) => (checked ? [...prev, role.id] : prev.filter((id) => id !== role.id)))
                  }
                  label={role.name}
                  hint={role.description || undefined}
                />
              ))}
            </div>
          </div>

          <div>
            <p className="text-fg mb-2 text-sm font-medium">{t("users.create.onboarding")}</p>
            <div className="space-y-2">
              <OnboardingOption
                selected={onboarding === "invite"}
                onSelect={() => setOnboarding("invite")}
                label={t("users.create.invite")}
                hint={t("users.create.inviteHint")}
              />
              <OnboardingOption
                selected={onboarding === "temp_password"}
                onSelect={() => setOnboarding("temp_password")}
                label={t("users.create.tempPassword")}
                hint={t("users.create.tempPasswordHint")}
              />
            </div>
          </div>
        </div>
      </DialogContent>
    </Dialog>
  );
}

function OnboardingOption({
  selected,
  onSelect,
  label,
  hint,
}: {
  selected: boolean;
  onSelect: () => void;
  label: string;
  hint: string;
}) {
  return (
    <button
      type="button"
      role="radio"
      aria-checked={selected}
      onClick={onSelect}
      className={
        "w-full cursor-pointer rounded-md border px-3 py-2 text-left transition-colors " +
        (selected
          ? "border-accent bg-accent-soft/50"
          : "border-edge hover:border-edge-strong bg-transparent")
      }
    >
      <p className="text-fg text-sm font-medium">{label}</p>
      <p className="text-fg-muted text-xs">{hint}</p>
    </button>
  );
}
