import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { api, isApiError, unwrap, type Role, type User } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { RES } from "@/lib/perms";
import { cn } from "@/lib/utils";
import { CreateUserDialog } from "@/pages/users";
import { RoleEditorDialog } from "@/pages/roles";
import {
  CheckRow,
  EmptyRow,
  Initials,
  PageBody,
  Pill,
  SearchField,
  SidebarBlock,
  SidebarLinks,
  SidebarPage,
  SidebarSection,
  Table,
} from "../ui";
import { DASH, SidebarButtons, StopSlider, useAgo } from "./parts";
import { AdminPanel } from "./admin-panel";
import { usePanelId } from "./activity";

type Activity = "1h" | "1d" | "3d" | "7d" | "30d" | "any";
const ACTIVITY_MS: Record<Exclude<Activity, "any">, number> = {
  "1h": 3_600_000,
  "1d": 86_400_000,
  "3d": 3 * 86_400_000,
  "7d": 7 * 86_400_000,
  "30d": 30 * 86_400_000,
};

/** The built-in role that owns the installation (internal/rbac/seed.go). */
const OWNER = "Owner";

/** Accounts that were created but have never signed in: UniFi's "Pending". */
const pending = (u: User) => u.status === "active" && !u.lastLoginAt;

/**
 * Admins (screenshot 34): the people who can sign in, with their roles as
 * pills, how they sign in, and when they last did. Add Person and Add Role
 * open the same dialogs as the classic Users and Roles pages.
 */
export function AdminsPage() {
  const { t } = useTranslation();
  const { me, can } = useAuth();
  const ago = useAgo();

  const users = useQuery({ queryKey: ["users"], queryFn: async () => unwrap(await api.GET("/users")) });
  const roles = useQuery({
    queryKey: ["roles"],
    queryFn: async () => unwrap(await api.GET("/roles")),
    enabled: can(RES.roles),
  });
  const roleById = useMemo(() => new Map<string, Role>((roles.data ?? []).map((r) => [r.id, r])), [roles.data]);

  const [search, setSearch] = useState("");
  const [activity, setActivity] = useState<Activity>("any");
  const [status, setStatus] = useState<Set<string>>(new Set());
  const [creating, setCreating] = useState(false);
  const [roleOpen, setRoleOpen] = useState(false);
  const [openId, setOpenId] = usePanelId();

  const all = users.data ?? [];
  const statusOf = (u: User) => (u.status === "disabled" ? "disabled" : pending(u) ? "pending" : "active");
  const q = search.trim().toLowerCase();
  const inActivity = (u: User) =>
    activity === "any" || (u.lastLoginAt != null && Date.now() - +new Date(u.lastLoginAt) <= ACTIVITY_MS[activity]);
  const bySearch = all.filter(
    (u) =>
      !q ||
      [u.displayName, u.username, u.email ?? "", ...u.roleIds.map((id) => roleById.get(id)?.name ?? "")].some((s) =>
        s.toLowerCase().includes(q),
      ),
  );
  const rows = bySearch
    .filter((u) => inActivity(u) && (status.size === 0 || status.has(statusOf(u))))
    .sort((a, b) => (a.id === me?.user.id ? -1 : b.id === me?.user.id ? 1 : a.displayName.localeCompare(b.displayName)));
  const countStatus = (s: string) => bySearch.filter((u) => inActivity(u) && statusOf(u) === s).length;

  const activityStops: { value: Activity; label: string }[] = [
    { value: "1h", label: "1H" },
    { value: "1d", label: "1D" },
    { value: "3d", label: "3D" },
    { value: "7d", label: "7D" },
    { value: "30d", label: "30D" },
    { value: "any", label: t("console.admin.admins.any") },
  ];

  const sidebar = (
    <>
      <SidebarBlock>
        <SearchField value={search} onChange={setSearch} />
        {(can(RES.users, "configure") || can(RES.roles, "configure")) && (
          <div className="pt-3">
            <SidebarButtons>
              {can(RES.users, "configure") && (
                <button type="button" className="u-btn-outline px-2" onClick={() => setCreating(true)}>
                  {t("console.admin.admins.addPerson")}
                </button>
              )}
              {can(RES.roles, "configure") && (
                <button type="button" className="u-btn-outline px-2" onClick={() => setRoleOpen(true)}>
                  {t("console.admin.admins.addRole")}
                </button>
              )}
            </SidebarButtons>
          </div>
        )}
      </SidebarBlock>
      <SidebarSection title={t("console.admin.admins.lastActivity")}>
        <StopSlider
          value={activity}
          onChange={setActivity}
          stops={activityStops}
          caption={activity === "any" ? t("console.admin.admins.anyTime") : t("console.admin.admins.within", { span: activityStops.find((s) => s.value === activity)?.label })}
        />
      </SidebarSection>
      <SidebarSection title={t("console.admin.status")}>
        {(["active", "pending", "disabled"] as const).map((s) => (
          <CheckRow
            key={s}
            checked={status.has(s)}
            count={countStatus(s)}
            label={t(`console.admin.admins.status.${s}`)}
            onChange={(on) =>
              setStatus((prev) => {
                const next = new Set(prev);
                if (on) next.add(s);
                else next.delete(s);
                return next;
              })
            }
          />
        ))}
      </SidebarSection>
      <SidebarLinks>
        <button
          type="button"
          className="u-link"
          aria-disabled={!q && activity === "any" && status.size === 0}
          onClick={() => {
            setSearch("");
            setActivity("any");
            setStatus(new Set());
          }}
        >
          {t("console.ui.clearFilters")}
        </button>
        {can(RES.roles) && (
          <Link to="/admin/roles" className="u-link">
            {t("console.admin.admins.manageRoles")}
          </Link>
        )}
      </SidebarLinks>
    </>
  );

  return (
    <SidebarPage sidebar={sidebar} storageKey="admins">
      <div className="h-3 shrink-0" />
      <PageBody className="lg:px-3.5">
        <Table
          minWidth={820}
          className="[&_td]:h-[35px] [&_th]:h-[37px]"
          head={
            <>
              <th className="pl-[44px]">{t("common.name")}</th>
              <th>{t("console.admin.admins.email")}</th>
              <th>{t("console.admin.admins.credentials")}</th>
              <th>{t("console.admin.admins.lastActivity")}</th>
            </>
          }
        >
          {users.isLoading ? (
            <EmptyRow colSpan={4} title={t("common.loading")} />
          ) : users.isError ? (
            <EmptyRow colSpan={4} title={t("console.admin.loadFailed")}>
              {isApiError(users.error) ? users.error.message : String(users.error)}
            </EmptyRow>
          ) : rows.length === 0 ? (
            <EmptyRow colSpan={4} title={t("console.admin.noMatch")} />
          ) : (
            rows.map((u) => {
              const faded = u.status === "disabled" || pending(u);
              const creds = [
                u.totpEnabled ? t("users.totpOn") : null,
                u.passkeyCount > 0 ? t("users.passkeys", { count: u.passkeyCount }) : null,
                u.mustChangePassword ? t("users.mustChange") : null,
              ].filter(Boolean);
              return (
                <tr
                  key={u.id}
                  className={cn(faded && "is-faded", openId === u.id && "is-selected")}
                  onClick={() => setOpenId(u.id)}
                >
                  <td>
                    <span className="flex items-center gap-2">
                      <Initials name={u.displayName || u.username} className={cn(faded && "opacity-50")} />
                      <span className={cn("truncate", !faded && "text-fg")}>{u.displayName}</span>
                      {u.id === me?.user.id && <Pill tone="blue">{t("console.admin.admins.you")}</Pill>}
                      {pending(u) && <Pill tone="orange">{t("console.admin.admins.status.pending")}</Pill>}
                      {u.status === "disabled" && <Pill tone="red">{t("console.admin.admins.status.disabled")}</Pill>}
                      {u.roleIds.map((id) => {
                        const role = roleById.get(id);
                        return role ? (
                          <Pill key={id} tone={role.isSystem && role.name === OWNER ? "blue" : "gray"}>
                            {role.name}
                          </Pill>
                        ) : null;
                      })}
                    </span>
                  </td>
                  <td>{u.email || u.username}</td>
                  <td>{creds.length ? creds.join(", ") : DASH}</td>
                  <td>{ago(u.lastLoginAt)}</td>
                </tr>
              );
            })
          )}
        </Table>
      </PageBody>
      {openId && <AdminPanel userId={openId} roles={roles.data ?? []} onClose={() => setOpenId(null)} />}
      {creating && <CreateUserDialog roles={roles.data ?? []} onClose={() => setCreating(false)} />}
      {roleOpen && <RoleEditorDialog role={null} onClose={() => setRoleOpen(false)} />}
    </SidebarPage>
  );
}
