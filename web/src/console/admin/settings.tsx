import { useState, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Bell, DatabaseBackup, Fingerprint, History, KeyRound, LayoutGrid, Settings2, type LucideIcon } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { RES } from "@/lib/perms";
import { cn } from "@/lib/utils";
import { useBackupsVisible } from "@/pages/backups/shared";
import { SearchField, useDesktop } from "../ui";
import { SettingsOverview } from "./settings-overview";
import { SystemSettings } from "./settings-system";
import { SignInSettings } from "./settings-signin";
import { NotificationSettings } from "./settings-notifications";
import { RetentionSettings } from "./settings-retention";
import { HostKeySettings } from "./settings-hostkeys";

export type SectionId = "overview" | "system" | "signin" | "notifications" | "retention" | "hostkeys";

type NavItem = {
  id: SectionId;
  icon: LucideIcon;
  /** Words the settings search also matches: the labels of the rows inside. */
  keys: string[];
  when?: boolean;
};

/**
 * Settings (screenshots 9 to 30, 40): UniFi's two-column settings, a 243px
 * nav with a search on top and the page beside it. The section lives in the
 * address (?section=), so a link can open any of them.
 */
export function ConsoleSettingsPage() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const desktop = useDesktop();
  const navigate = useNavigate();
  const search = useSearch({ strict: false }) as Record<string, string | undefined>;
  const [filter, setFilter] = useState("");
  const backups = useBackupsVisible();
  const version = useQuery({
    queryKey: ["setup-status"],
    queryFn: async () => unwrap(await api.GET("/setup/status")),
    staleTime: 5 * 60_000,
  });

  const configure = can(RES.settings, "configure");
  const top: NavItem[] = [{ id: "overview", icon: LayoutGrid, keys: [] }];
  const main: NavItem[] = [
    {
      id: "system",
      icon: Settings2,
      keys: [t("settingsPage.look.title"), t("settingsPage.appUrl"), t("console.admin.settings.sessionLifetime")],
    },
    {
      id: "notifications",
      icon: Bell,
      keys: [t("channels.title"), t("notifPrefs.title"), t("assistant.telegram.policy.title"), "Telegram", "ntfy", "Discord", "Gotify", "Email"],
    },
    {
      id: "signin",
      icon: KeyRound,
      keys: ["OIDC", "OpenID", t("settingsPage.oidc.issuer"), t("settingsPage.oidc.clientId")],
      when: configure,
    },
  ];
  const data: NavItem[] = [
    {
      id: "retention",
      icon: History,
      keys: [t("settingsPage.retention.title"), t("settingsPage.history.title"), t("audit.title"), "PatchPilot"],
    },
    { id: "hostkeys", icon: Fingerprint, keys: ["SSH", t("ssh.hostKey.knownTitle")] },
  ];

  const all = [...top, ...main, ...data].filter((i) => i.when !== false);
  const requested = (search.section ?? "overview") as SectionId;
  const active = all.some((i) => i.id === requested) ? requested : "overview";
  const go = (id: SectionId) =>
    void navigate({ to: "/admin/settings", search: (id === "overview" ? {} : { section: id }) as never, replace: true });

  const q = filter.trim().toLowerCase();
  const show = (items: NavItem[]) =>
    items.filter((i) => i.when !== false && (!q || [t(`console.admin.settings.nav.${i.id}`), ...i.keys].some((k) => k.toLowerCase().includes(q))));
  const groups = [show(top), show(main), show(data)];
  const backupsMatch = backups && (!q || t("backups.title").toLowerCase().includes(q));

  const item = (i: NavItem) => (
    <button key={i.id} type="button" onClick={() => go(i.id)} className={cn("u-side-item cursor-pointer", active === i.id && "is-active")}>
      <i.icon className="size-[18px] shrink-0" strokeWidth={1.6} />
      <span className="truncate">{t(`console.admin.settings.nav.${i.id}`)}</span>
    </button>
  );

  const nav = (
    <nav className="flex flex-col">
      <SearchField value={filter} onChange={setFilter} placeholder={t("console.admin.settings.search")} className="mb-2 [&_.u-input]:h-9" />
      {groups[0].map(item)}
      {groups[1].length > 0 && <NavRule />}
      {groups[1].map(item)}
      {(groups[2].length > 0 || backupsMatch) && (
        <>
          <NavRule />
          <p className="text-fg px-2 pt-1 pb-2 text-[13px] font-semibold">{t("console.admin.settings.groupData")}</p>
        </>
      )}
      {groups[2].map(item)}
      {backupsMatch && (
        <Link to="/backups" className="u-side-item">
          <DatabaseBackup className="size-[18px] shrink-0" strokeWidth={1.6} />
          <span className="truncate">{t("backups.title")}</span>
        </Link>
      )}
      {q && groups.every((g) => g.length === 0) && !backupsMatch && (
        <p className="text-fg-faint px-3 py-2 text-sm">{t("console.admin.noMatch")}</p>
      )}
    </nav>
  );

  const page: Record<SectionId, ReactNode> = {
    overview: <SettingsOverview go={go} />,
    system: <SystemSettings />,
    signin: <SignInSettings />,
    notifications: <NotificationSettings />,
    retention: <RetentionSettings />,
    hostkeys: <HostKeySettings />,
  };

  if (!desktop) {
    return (
      <div className="h-full overflow-y-auto px-4 py-3">
        <select
          className="u-input mb-4"
          value={active}
          aria-label={t("console.admin.settings.title")}
          onChange={(e) => go(e.target.value as SectionId)}
        >
          {all.map((i) => (
            <option key={i.id} value={i.id}>
              {t(`console.admin.settings.nav.${i.id}`)}
            </option>
          ))}
        </select>
        {page[active]}
      </div>
    );
  }

  return (
    <div className="flex h-full min-h-0">
      <aside className="border-line flex w-[244px] shrink-0 flex-col overflow-y-auto border-r px-2.5 pt-[17px] pb-4">
        {nav}
        {version.data?.version && <p className="text-fg-muted mt-auto px-2 pt-6 text-xs">HomeHub {version.data.version}</p>}
      </aside>
      <div className="min-w-0 flex-1 overflow-y-auto px-5 pt-[17px] pb-6">{page[active]}</div>
    </div>
  );
}

function NavRule() {
  return <div className="bg-line mx-0 my-2 h-px" />;
}
