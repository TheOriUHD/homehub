import { useMemo, useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Bell, BellRing, Boxes, DatabaseBackup, Fingerprint, Users } from "lucide-react";
import { api, isApiError, unwrap, type Channel } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { RES } from "@/lib/perms";
import { SYSTEMS_RES, systemTypeLabel, useIntegrations } from "@/lib/systems";
import { formatBytes } from "@/lib/utils";
import { ChannelEditor, channelTypeIcon } from "@/pages/app-settings";
import { AddSystemWizard } from "@/pages/systems/editor";
import { backupTargetsQuery, useBackupsVisible, BACKUPS_RES } from "@/pages/backups/shared";
import { useKnownHosts } from "@/pages/ssh-host-keys";
import { Initials, LinkBar, Pill, Section, StatusDot, Table, Tag, statusTone, type Tone } from "../ui";
import { DASH, useAgo, useShortStamp } from "./parts";
import { addressOf } from "./integrations";
import type { SectionId } from "./settings";

/** Outbound channels are guarded by their own resource, not by settings. */
export const NOTIFY_RES = "system/notifications";

/** A table inside an overview section: 36px pitch, first column pulled in to the title. */
function OverviewTable({ head, children }: { head: ReactNode; children: ReactNode }) {
  return (
    <div className="overflow-x-auto">
      <Table
        hover={false}
        minWidth={720}
        className="[&_td]:h-[35px] [&_td:first-child]:pl-2 [&_th]:h-[38px] [&_th:first-child]:pl-2 [&_thead_th]:bg-transparent"
        head={head}
      >
        {children}
      </Table>
    </div>
  );
}

function Named({ tone, children }: { tone: Tone; children: ReactNode }) {
  return (
    <span className="flex items-center gap-2.5">
      <StatusDot tone={tone} />
      <span className="truncate">{children}</span>
    </span>
  );
}

/**
 * The settings overview (screenshot 9): one outlined section per thing
 * HomeHub manages, each a compact table with "Create New | Manage" under it.
 * A section the viewer may not see is left out.
 */
export function SettingsOverview({ go }: { go: (id: SectionId) => void }) {
  const { t } = useTranslation();
  const { can } = useAuth();
  const ago = useAgo();
  const short = useShortStamp();
  const [adding, setAdding] = useState(false);
  const [channelOpen, setChannelOpen] = useState(false);

  const integrations = useIntegrations();
  const channels = useQuery({
    queryKey: ["channels"],
    queryFn: async () => unwrap(await api.GET("/channels")),
    retry: (count, err) => !(isApiError(err) && err.status === 403) && count < 2,
  });
  const alerts = useQuery({ queryKey: ["alerts"], queryFn: async () => unwrap(await api.GET("/alerts")) });
  const users = useQuery({ queryKey: ["users"], queryFn: async () => unwrap(await api.GET("/users")), enabled: can(RES.users) });
  const roles = useQuery({ queryKey: ["roles"], queryFn: async () => unwrap(await api.GET("/roles")), enabled: can(RES.roles) });
  const backupsVisible = useBackupsVisible();
  const targets = useQuery({ ...backupTargetsQuery(), enabled: backupsVisible });
  const known = useKnownHosts();

  const roleName = useMemo(() => new Map((roles.data ?? []).map((r) => [r.id, r.name])), [roles.data]);
  const names = useMemo(() => new Map((integrations.data ?? []).map((i) => [i.id, i.name])), [integrations.data]);
  const appliesTo = (resource: string) => {
    const [, id, ...rest] = resource.split("/");
    const name = id ? names.get(id) : undefined;
    return name ? [name, ...rest].join(" · ") : resource;
  };

  const systems = [...(integrations.data ?? [])].sort((a, b) => a.name.localeCompare(b.name));
  const chans: Channel[] = channels.data ?? [];
  const showChannels = !(channels.isError && isApiError(channels.error) && channels.error.status === 403);

  return (
    <div className="space-y-5">
      <Section
        icon={Boxes}
        title={t("console.admin.settings.overviewSystems")}
        actions={
          <LinkBar>
            {can(SYSTEMS_RES, "configure") && (
              <button type="button" className="u-link" onClick={() => setAdding(true)}>
                {t("console.ui.createNew")}
              </button>
            )}
            <Link to="/systems" className="u-link">
              {t("console.ui.manage")}
            </Link>
          </LinkBar>
        }
      >
        <OverviewTable
          head={
            <>
              <th>{t("common.name")}</th>
              <th>{t("console.admin.integrations.type")}</th>
              <th>{t("console.admin.status")}</th>
              <th>{t("console.admin.integrations.address")}</th>
              <th>{t("console.admin.integrations.lastChange")}</th>
            </>
          }
        >
          {systems.length === 0 ? (
            <Blank cols={5}>{integrations.isLoading ? t("common.loading") : t("systems.empty.title")}</Blank>
          ) : (
            systems.map((r) => (
              <tr key={r.id} className={r.enabled ? undefined : "is-faded"}>
                <td>
                  <Named tone={r.enabled ? statusTone(r.status) : "off"}>{r.name}</Named>
                </td>
                <td>{systemTypeLabel(t, r.type)}</td>
                <td>{r.enabled ? t(`integrations.status.${r.status}`) : t("systems.disabledLabel")}</td>
                <td className="max-w-[260px] truncate">{addressOf(r)}</td>
                <td className="u-num">{short(r.statusChangedAt)}</td>
              </tr>
            ))
          )}
        </OverviewTable>
      </Section>

      {showChannels && (
        <Section
          icon={Bell}
          title={t("channels.title")}
          actions={
            <LinkBar>
              {can(NOTIFY_RES, "configure") && (
                <button type="button" className="u-link" onClick={() => setChannelOpen(true)}>
                  {t("console.ui.createNew")}
                </button>
              )}
              <button type="button" className="u-link" onClick={() => go("notifications")}>
                {t("console.ui.manage")}
              </button>
            </LinkBar>
          }
        >
          <OverviewTable
            head={
              <>
                <th>{t("common.name")}</th>
                <th>{t("console.admin.integrations.type")}</th>
                <th>{t("console.admin.status")}</th>
              </>
            }
          >
            {chans.length === 0 ? (
              <Blank cols={3}>{channels.isLoading ? t("common.loading") : t("channels.empty.title")}</Blank>
            ) : (
              chans.map((c) => {
                const Icon = channelTypeIcon[c.type];
                return (
                  <tr key={c.id} className={c.enabled ? undefined : "is-faded"}>
                    <td>
                      <Named tone={c.enabled ? "ok" : "off"}>{c.name}</Named>
                    </td>
                    <td>
                      <span className="inline-flex items-center gap-2">
                        <Icon className="text-fg-muted size-4" />
                        {t(`channels.types.${c.type}`)}
                      </span>
                    </td>
                    <td>{c.enabled ? t("common.enabled") : t("console.admin.disabled")}</td>
                  </tr>
                );
              })
            )}
          </OverviewTable>
        </Section>
      )}

      <Section
        icon={BellRing}
        title={t("console.admin.settings.overviewAlarms")}
        actions={
          <LinkBar>
            <Link to="/alerts" className="u-link">
              {t("console.ui.manage")}
            </Link>
          </LinkBar>
        }
      >
        <OverviewTable
          head={
            <>
              <th>{t("common.name")}</th>
              <th>{t("console.admin.alarms.appliesTo")}</th>
              <th>{t("console.admin.alarms.severity")}</th>
              <th>{t("console.admin.alarms.state")}</th>
              <th>{t("console.admin.alarms.lastChange")}</th>
            </>
          }
        >
          {(alerts.data ?? []).length === 0 ? (
            <Blank cols={5}>{alerts.isLoading ? t("common.loading") : t("alerts.empty.title")}</Blank>
          ) : (
            [...alerts.data!]
              .sort((a, b) => a.name.localeCompare(b.name))
              .map((r) => (
                <tr key={r.id} className={r.enabled ? undefined : "is-faded"}>
                  <td>
                    <Named tone={!r.enabled ? "off" : r.state === "firing" ? "bad" : r.state === "ok" ? "ok" : "off"}>{r.name}</Named>
                  </td>
                  <td className="max-w-[300px] truncate">{appliesTo(r.resource)}</td>
                  <td>{t(`alerts.severity.${r.severity}`)}</td>
                  <td>{t(`alerts.state.${r.state}`)}</td>
                  <td className="u-num">{short(r.stateChangedAt)}</td>
                </tr>
              ))
          )}
        </OverviewTable>
      </Section>

      {can(RES.users) && (
        <Section
          icon={Users}
          title={t("console.admin.settings.overviewAdmins")}
          actions={
            <LinkBar>
              <Link to="/admin/users" className="u-link">
                {t("console.ui.manage")}
              </Link>
              {can(RES.roles) && (
                <Link to="/admin/roles" className="u-link">
                  {t("console.admin.admins.manageRoles")}
                </Link>
              )}
            </LinkBar>
          }
        >
          <OverviewTable
            head={
              <>
                <th>{t("common.name")}</th>
                <th>{t("console.admin.admins.email")}</th>
                <th>{t("console.admin.admins.roles")}</th>
                <th>{t("console.admin.admins.lastActivity")}</th>
              </>
            }
          >
            {(users.data ?? []).length === 0 ? (
              <Blank cols={4}>{users.isLoading ? t("common.loading") : DASH}</Blank>
            ) : (
              users.data!.map((u) => (
                <tr key={u.id} className={u.status === "disabled" ? "is-faded" : undefined}>
                  <td>
                    <span className="flex items-center gap-2">
                      <Initials name={u.displayName || u.username} className="size-5 text-[9px]" />
                      {u.displayName}
                    </span>
                  </td>
                  <td>{u.email || u.username}</td>
                  <td>
                    <span className="flex gap-1">
                      {u.roleIds.length === 0 ? DASH : u.roleIds.map((id) => <Pill key={id}>{roleName.get(id) ?? DASH}</Pill>)}
                    </span>
                  </td>
                  <td>{ago(u.lastLoginAt)}</td>
                </tr>
              ))
            )}
          </OverviewTable>
        </Section>
      )}

      {backupsVisible && can(BACKUPS_RES) && (
        <Section
          icon={DatabaseBackup}
          title={t("backups.title")}
          actions={
            <LinkBar>
              <Link to="/backups" className="u-link">
                {t("console.ui.manage")}
              </Link>
            </LinkBar>
          }
        >
          <OverviewTable
            head={
              <>
                <th>{t("common.name")}</th>
                <th>{t("console.admin.integrations.type")}</th>
                <th>{t("console.admin.status")}</th>
                <th>{t("console.admin.settings.retention")}</th>
                <th>{t("console.admin.settings.free")}</th>
              </>
            }
          >
            {(targets.data ?? []).length === 0 ? (
              <Blank cols={5}>{targets.isLoading ? t("common.loading") : t("console.admin.settings.noTargets")}</Blank>
            ) : (
              targets.data!.map((b) => (
                <tr key={b.id} className={b.enabled ? undefined : "is-faded"}>
                  <td>
                    <Named tone={!b.enabled ? "off" : b.status === "ok" ? "ok" : b.status === "error" ? "bad" : "off"}>{b.name}</Named>
                  </td>
                  <td>
                    <span className="flex items-center gap-1.5">
                      {t(`backups.targets.types.${b.type}`)}
                      {b.encrypt && <Tag className="h-5 text-xs">{t("backups.targets.encryptedBadge")}</Tag>}
                    </span>
                  </td>
                  <td>{t(`backups.targets.status.${b.status}`)}</td>
                  <td>{t("backups.targets.retentionBadge", { days: b.retentionDays })}</td>
                  <td>{b.capacity && !b.capacity.unknown && b.capacity.freeBytes != null ? formatBytes(b.capacity.freeBytes) : DASH}</td>
                </tr>
              ))
            )}
          </OverviewTable>
        </Section>
      )}

      {!known.isError && (
        <Section
          icon={Fingerprint}
          title={t("ssh.hostKey.knownTitle")}
          actions={
            <LinkBar>
              <button type="button" className="u-link" onClick={() => go("hostkeys")}>
                {t("console.ui.manage")}
              </button>
            </LinkBar>
          }
        >
          <OverviewTable
            head={
              <>
                <th>{t("ssh.hostKey.cols.address")}</th>
                <th>{t("ssh.hostKey.cols.usedBy")}</th>
                <th>{t("ssh.hostKey.cols.fingerprint")}</th>
              </>
            }
          >
            {(known.data?.items ?? []).length === 0 ? (
              <Blank cols={3}>{known.isLoading ? t("common.loading") : t("ssh.hostKey.knownEmpty")}</Blank>
            ) : (
              known.data!.items.map((h) => (
                <tr key={`${h.host}:${h.port}`}>
                  <td>
                    {h.host}
                    {h.port !== 22 ? `:${h.port}` : ""}
                  </td>
                  <td className="max-w-[320px] truncate">{h.usedBy?.length ? h.usedBy.join(", ") : DASH}</td>
                  <td className="max-w-[360px] truncate font-mono text-[13px]">{h.fingerprint}</td>
                </tr>
              ))
            )}
          </OverviewTable>
        </Section>
      )}

      {adding && <AddSystemWizard onClose={() => setAdding(false)} />}
      <ChannelEditor open={channelOpen} onOpenChange={setChannelOpen} channel={null} />
    </div>
  );
}

function Blank({ cols, children }: { cols: number; children: ReactNode }) {
  return (
    <tr>
      <td colSpan={cols} className="text-fg-faint">
        {children}
      </td>
    </tr>
  );
}
