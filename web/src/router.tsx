import {
  createRootRoute,
  createRoute,
  createRouter,
  Navigate,
  Outlet,
} from "@tanstack/react-router";
import { SetupPage } from "./pages/setup";
import { LoginPage } from "./pages/login";
import { LandingPage } from "./pages/landing";
import { InvitePage } from "./pages/invite";
import { ChangePasswordPage } from "./pages/change-password";
import { AppShell } from "./components/shell";
import { CONSOLE } from "./lib/look";
import { ConsoleShell } from "./console/shell";
import { consoleRoutes } from "./console/routes";
import { ConsoleDashboardPage } from "./console/systems";
import { AdminsPage, AlarmManagerPage, ConsoleSettingsPage, IntegrationsPage } from "./console/admin";
import { OverviewPage } from "./pages/overview";
import { HealthPage } from "./pages/health";
import { AssistantPage } from "./pages/assistant";
import { AssistantHubPage } from "./pages/assistant-hub";
import { HistoryPage } from "./pages/history";
import { AlertsPage } from "./pages/alerts";
import { BackupsPage } from "./pages/backups";
import { AccountPage } from "./pages/account";
import { UsersPage } from "./pages/users";
import { UserDetailPage } from "./pages/user-detail";
import { RolesPage } from "./pages/roles";
import { AuditPage } from "./pages/audit";
import { AppSettingsPage } from "./pages/app-settings";
import { ToolsPage } from "./pages/tools";
import { ToolsEditorPage } from "./pages/tools/editor";
import { ToolsFilesPage } from "./pages/tools/files";
import { ToolsSftpPage } from "./pages/tools/sftp";
import { ToolsConvertPage } from "./pages/tools/convert";
import { ToolsDownloadPage } from "./pages/tools/download";
import { ToolsMdViewPage } from "./pages/tools/md-view";
import { SignalsPage } from "./pages/signals";
import { CalendarPage } from "./pages/calendar";
import { MdStandalonePage } from "./pages/tools/md-standalone";
import { ToolAppPage } from "./pages/tools/tool-layout";
import { NotFoundPage } from "./pages/not-found";
import { SystemsPage } from "./pages/systems";
import { SSHHostsPage } from "./pages/ssh-hosts";
import { SystemTypeLanding } from "./pages/systems/type-landing";
import { PveModulePage } from "./pages/pve/module";
import { PveSummaryPage } from "./pages/pve/summary";
import { PveGuestsPage } from "./pages/pve/guests";
import { PveGuestDetailPage } from "./pages/pve/guest-detail";
import { PveBackupsPage, PveStoragePage, PveTasksPage } from "./pages/pve/misc";
import { DockerModulePage } from "./pages/docker/module";
import { DockerAllContainersPage, DockerHostsPage, DockerHubPage } from "./pages/docker/unified";
import { DockerContainersPage } from "./pages/docker/containers";
import { DockerContainerDetailPage } from "./pages/docker/container-detail";
import { DockerImagesPage, DockerNetworksPage, DockerStacksPage, DockerVolumesPage } from "./pages/docker/misc";
import { HaModulePage } from "./pages/ha/module";
import { HaBoardPage } from "./pages/ha/board";
import { HaEntitiesPage } from "./pages/ha/entities";
import { HaAutomationsPage } from "./pages/ha/automations";
import { McModulePage } from "./pages/mc/module";
import { McLandingPage } from "./pages/mc/landing";
import { McConsolePage } from "./pages/mc/console";
import { McNetworkPage } from "./pages/mc/network";
import { McServerPage } from "./pages/mc/server";
import { McPlayersPage } from "./pages/mc/players";
import { McSetupPage } from "./pages/mc/setup";
import { McPerformancePage } from "./pages/mc/performance";
import { DnsModulePage } from "./pages/dns/module";
import { DnsOverviewPage } from "./pages/dns/overview";
import { DnsQueryLogPage } from "./pages/dns/querylog";
import { DnsListsPage } from "./pages/dns/lists";
import { DnsClientsPage } from "./pages/dns/clients";
import { DnsSyncPage } from "./pages/dns/sync";
import { DbLandingPage } from "./pages/db/landing";
import { DbModulePage } from "./pages/db/module";
import { DbDatabasesPage } from "./pages/db/databases";
import { DbBrowsePage } from "./pages/db/browse";
import { DbConsolePage } from "./pages/db/console";
import { DbSessionsPage } from "./pages/db/sessions";
import { DbPerformancePage } from "./pages/db/performance";
import { AmpModulePage } from "./pages/amp/module";
import { TsModulePage } from "./pages/ts/module";
import { CaddyModulePage } from "./pages/caddy/module";
import { NvrModulePage } from "./pages/nvr/module";
import { MoonrakerModulePage } from "./pages/moonraker/module";
import { CaddySitesPage } from "./pages/caddy/sites";
import { CaddyServedPage } from "./pages/caddy/served";
import { CaddyDnsPage } from "./pages/caddy/dns";
import { TsDevicesPage } from "./pages/ts/devices";
import { TsKeysPage } from "./pages/ts/keys";
import { TsDnsPage } from "./pages/ts/dns";
import { AmpOverviewPage } from "./pages/amp/overview";
import { AmpInstancePage } from "./pages/amp/instance";
import { CloudflaredLandingPage, CloudflaredModulePage } from "./pages/monitors/cloudflared";
import { ForgejoModulePage } from "./pages/monitors/forgejo";
import { GrafanaModulePage } from "./pages/monitors/grafana";
import { NtfyModulePage } from "./pages/monitors/ntfy";
import { PbsModulePage } from "./pages/monitors/pbs";
import { PocketidModulePage } from "./pages/monitors/pocketid";
import { PostgresqlModulePage } from "./pages/monitors/postgresql";
import { PrometheusModulePage } from "./pages/monitors/prometheus";
import { UnraidModulePage } from "./pages/monitors/unraid";
import { UptimekumaModulePage } from "./pages/monitors/uptimekuma";
import { TruenasModulePage } from "./pages/truenas/module";
import { TruenasOverviewPage } from "./pages/truenas/overview";
import { TruenasDatasetsPage } from "./pages/truenas/datasets";
import { TruenasSharesPage } from "./pages/truenas/shares";
import { TruenasSnapshotsPage } from "./pages/truenas/snapshots";
import { TruenasPerformancePage } from "./pages/truenas/performance";
import { TruenasAlertsPage } from "./pages/truenas/alerts";
import { PatchpilotModulePage } from "./pages/patchpilot/module";
import { PatchpilotHostsPage } from "./pages/patchpilot/hosts";
import { PatchpilotHostDetailPage } from "./pages/patchpilot/host-detail";
import { PatchpilotSchedulesPage } from "./pages/patchpilot/schedules";
import { PatchpilotRunsPage } from "./pages/patchpilot/runs";

const rootRoute = createRootRoute({
  component: Outlet,
  notFoundComponent: NotFoundPage,
});

const setupRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/setup",
  component: SetupPage,
});

const loginRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/login",
  component: LoginPage,
});

// Public, with no app chrome: everyone's front door.
const landingRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/",
  component: LandingPage,
});

const inviteRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/invite/$token",
  component: InvitePage,
});

const changePasswordRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/change-password",
  component: ChangePasswordPage,
});

// Standalone document page: one markdown file, no app chrome. Auth still
// applies (the API 401s and the page bounces to /login).
const mdStandaloneRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/md/$fileId",
  component: MdStandalonePage,
});

// Everything below /app-shell requires an authenticated session; the shell
// enforces that and renders only permitted navigation.
const shellRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "shell",
  component: CONSOLE ? ConsoleShell : AppShell,
});

const overviewRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/overview",
  component: CONSOLE ? ConsoleDashboardPage : OverviewPage,
});

const healthRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/health",
  component: HealthPage,
});
const toolsRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/tools",
  component: ToolsPage,
});
const toolsEditorRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/tools/editor",
  component: ToolsEditorPage,
  validateSearch: (s: Record<string, unknown>) => ({
    file: typeof s.file === "string" ? s.file : undefined,
  }),
});
const toolsFilesRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/tools/files",
  component: ToolsFilesPage,
});
const toolsSftpRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/tools/sftp",
  component: ToolsSftpPage,
});
const toolsConvertRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/tools/convert",
  component: ToolsConvertPage,
});
const toolsDownloadRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/tools/download",
  component: ToolsDownloadPage,
});
const toolsMdViewRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/tools/md/$fileId",
  component: ToolsMdViewPage,
});
const toolAppRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/tools/$toolId",
  component: ToolAppPage,
});

const assistantRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/assistant",
  component: AssistantPage,
});

// What the assistant remembers and may do on its own, per person.
const assistantHubRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/assistant/memory",
  component: AssistantHubPage,
  validateSearch: (s: Record<string, unknown>): { tab?: string } =>
    typeof s.tab === "string" ? { tab: s.tab } : {},
});

const calendarRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/calendar",
  component: CalendarPage,
});

const signalsRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/signals",
  component: SignalsPage,
});

const historyRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/history",
  component: HistoryPage,
});

const alertsRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/alerts",
  component: CONSOLE ? AlarmManagerPage : AlertsPage,
});

const backupsRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/backups",
  component: BackupsPage,
});

const accountRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/account",
  component: AccountPage,
});

const usersRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/admin/users",
  component: CONSOLE ? AdminsPage : UsersPage,
});

const userDetailRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/admin/users/$userId",
  component: UserDetailPage,
});

const rolesRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/admin/roles",
  component: RolesPage,
});

const auditRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/admin/audit",
  component: AuditPage,
});

const appSettingsRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/admin/settings",
  component: CONSOLE ? ConsoleSettingsPage : AppSettingsPage,
});

const sshHostsRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/ssh-hosts",
  component: SSHHostsPage,
});

const systemsRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/systems",
  component: CONSOLE ? IntegrationsPage : SystemsPage,
});

// The old admin page moved to /systems — keep saved links working.
const integrationsRedirectRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/admin/integrations",
  component: () => <Navigate to="/systems" replace />,
});

// Types without a unified module get a minimal per-type landing.
const pveLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/pve",
  component: () => <SystemTypeLanding type="proxmox" />,
});

const haLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/ha",
  component: () => <SystemTypeLanding type="homeassistant" />,
});

const mcLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/mc",
  component: McLandingPage,
});

const truenasLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/truenas",
  component: () => <SystemTypeLanding type="truenas" />,
});

const patchpilotLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/patchpilot",
  component: () => <SystemTypeLanding type="patchpilot" />,
});

const patchpilotModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/patchpilot/$instanceId",
  component: PatchpilotModulePage,
});
const patchpilotHostsRoute = createRoute({
  getParentRoute: () => patchpilotModuleRoute,
  path: "/",
  component: PatchpilotHostsPage,
});
const patchpilotHostDetailRoute = createRoute({
  getParentRoute: () => patchpilotModuleRoute,
  path: "/host/$hostId",
  component: PatchpilotHostDetailPage,
});
const patchpilotSchedulesRoute = createRoute({
  getParentRoute: () => patchpilotModuleRoute,
  path: "/schedules",
  component: PatchpilotSchedulesPage,
});
const patchpilotRunsRoute = createRoute({
  getParentRoute: () => patchpilotModuleRoute,
  path: "/runs",
  component: PatchpilotRunsPage,
});

const ampLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/amp",
  component: () => <SystemTypeLanding type="amp" />,
});

const tsLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/ts",
  component: () => <SystemTypeLanding type="tailscale" />,
});

const caddyLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/caddy",
  component: () => <SystemTypeLanding type="caddy" />,
});

const nvrLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/nvr",
  component: () => <SystemTypeLanding type="aperture" />,
});

const nvrModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/nvr/$instanceId",
  component: NvrModulePage,
});

const moonrakerLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/moonraker",
  component: () => <SystemTypeLanding type="moonraker" />,
});

const moonrakerModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/moonraker/$instanceId",
  component: MoonrakerModulePage,
});

const caddyModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/caddy/$instanceId",
  component: CaddyModulePage,
});

const caddySitesRoute = createRoute({
  getParentRoute: () => caddyModuleRoute,
  path: "/",
  component: CaddySitesPage,
});

const caddyServedRoute = createRoute({
  getParentRoute: () => caddyModuleRoute,
  path: "/served",
  component: CaddyServedPage,
});

const caddyDnsRoute = createRoute({
  getParentRoute: () => caddyModuleRoute,
  path: "/dns",
  component: CaddyDnsPage,
});

const tsModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/ts/$instanceId",
  component: TsModulePage,
});

const tsDevicesRoute = createRoute({
  getParentRoute: () => tsModuleRoute,
  path: "/",
  component: TsDevicesPage,
});

const tsKeysRoute = createRoute({
  getParentRoute: () => tsModuleRoute,
  path: "/keys",
  component: TsKeysPage,
});

const tsDnsRoute = createRoute({
  getParentRoute: () => tsModuleRoute,
  path: "/dns",
  component: TsDnsPage,
});

const ampModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/amp/$instanceId",
  component: AmpModulePage,
});

const ampOverviewRoute = createRoute({
  getParentRoute: () => ampModuleRoute,
  path: "/",
  component: AmpOverviewPage,
});

const ampInstanceRoute = createRoute({
  getParentRoute: () => ampModuleRoute,
  path: "/i/$serverId",
  component: AmpInstancePage,
});

const pveModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/pve/$instanceId",
  component: PveModulePage,
});

const pveSummaryRoute = createRoute({
  getParentRoute: () => pveModuleRoute,
  path: "/",
  component: PveSummaryPage,
});

const pveGuestsRoute = createRoute({
  getParentRoute: () => pveModuleRoute,
  path: "/guests",
  component: PveGuestsPage,
});

const pveGuestDetailRoute = createRoute({
  getParentRoute: () => pveModuleRoute,
  path: "/guests/$vmid",
  component: PveGuestDetailPage,
});

const pveStorageRoute = createRoute({
  getParentRoute: () => pveModuleRoute,
  path: "/storage",
  component: PveStoragePage,
});

const pveTasksRoute = createRoute({
  getParentRoute: () => pveModuleRoute,
  path: "/tasks",
  component: PveTasksPage,
});

const pveBackupsRoute = createRoute({
  getParentRoute: () => pveModuleRoute,
  path: "/backups",
  component: PveBackupsPage,
});

// The unified Docker module: all hosts' containers in one place. Static
// segments outrank $instanceId, so /docker and /docker/hosts resolve here.
const dockerHubRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/docker",
  component: DockerHubPage,
});

const dockerAllContainersRoute = createRoute({
  getParentRoute: () => dockerHubRoute,
  path: "/",
  component: DockerAllContainersPage,
});

const dockerHostsRoute = createRoute({
  getParentRoute: () => dockerHubRoute,
  path: "/hosts",
  component: DockerHostsPage,
});

const dockerModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/docker/$instanceId",
  component: DockerModulePage,
});

const dockerContainersRoute = createRoute({
  getParentRoute: () => dockerModuleRoute,
  path: "/",
  component: DockerContainersPage,
});

const dockerContainerDetailRoute = createRoute({
  getParentRoute: () => dockerModuleRoute,
  path: "/containers/$name",
  component: DockerContainerDetailPage,
  // ?tab= lets the unified containers table deep-link logs/shell.
  validateSearch: (search: Record<string, unknown>): { tab?: "inspect" | "logs" | "shell" } => {
    const tab = search.tab;
    return tab === "inspect" || tab === "logs" || tab === "shell" ? { tab } : {};
  },
});

const dockerStacksRoute = createRoute({
  getParentRoute: () => dockerModuleRoute,
  path: "/stacks",
  component: DockerStacksPage,
});

const dockerImagesRoute = createRoute({
  getParentRoute: () => dockerModuleRoute,
  path: "/images",
  component: DockerImagesPage,
});

const dockerVolumesRoute = createRoute({
  getParentRoute: () => dockerModuleRoute,
  path: "/volumes",
  component: DockerVolumesPage,
});

const dockerNetworksRoute = createRoute({
  getParentRoute: () => dockerModuleRoute,
  path: "/networks",
  component: DockerNetworksPage,
});

const haModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/ha/$instanceId",
  component: HaModulePage,
});

// The index is the caller's personal board; the previous browse-everything
// view lives at /entities. The automations deep link is unchanged.
const haBoardRoute = createRoute({
  getParentRoute: () => haModuleRoute,
  path: "/",
  component: HaBoardPage,
});

const haEntitiesRoute = createRoute({
  getParentRoute: () => haModuleRoute,
  path: "/entities",
  component: HaEntitiesPage,
});

const haAutomationsRoute = createRoute({
  getParentRoute: () => haModuleRoute,
  path: "/automations",
  component: HaAutomationsPage,
});

const mcModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/mc/$instanceId",
  component: McModulePage,
});

const mcNetworkRoute = createRoute({
  getParentRoute: () => mcModuleRoute,
  path: "/",
  component: McNetworkPage,
});

const mcSetupRoute = createRoute({
  getParentRoute: () => mcModuleRoute,
  path: "/setup",
  component: McSetupPage,
});

const mcServerRoute = createRoute({
  getParentRoute: () => mcModuleRoute,
  path: "/s/$serverId",
  component: McServerPage,
});

const mcConsoleRoute = createRoute({
  getParentRoute: () => mcServerRoute,
  path: "/",
  component: McConsolePage,
});

const mcPlayersRoute = createRoute({
  getParentRoute: () => mcServerRoute,
  path: "/players",
  component: McPlayersPage,
});

const mcPerformanceRoute = createRoute({
  getParentRoute: () => mcServerRoute,
  path: "/performance",
  component: McPerformancePage,
});

const dnsModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/dns",
  component: DnsModulePage,
});

const dnsOverviewRoute = createRoute({
  getParentRoute: () => dnsModuleRoute,
  path: "/",
  component: DnsOverviewPage,
});

const dnsQueriesRoute = createRoute({
  getParentRoute: () => dnsModuleRoute,
  path: "/queries",
  component: DnsQueryLogPage,
});

const dnsListsRoute = createRoute({
  getParentRoute: () => dnsModuleRoute,
  path: "/lists",
  component: DnsListsPage,
});

const dnsClientsRoute = createRoute({
  getParentRoute: () => dnsModuleRoute,
  path: "/clients",
  component: DnsClientsPage,
});

const dnsSyncRoute = createRoute({
  getParentRoute: () => dnsModuleRoute,
  path: "/sync",
  component: DnsSyncPage,
});

// The unified Databases module: MySQL/MariaDB and MongoDB instances behind
// one entry. The static /db landing outranks $instanceId.
const dbLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/db",
  component: DbLandingPage,
});

const dbModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/db/$instanceId",
  component: DbModulePage,
});

const dbDatabasesRoute = createRoute({
  getParentRoute: () => dbModuleRoute,
  path: "/",
  component: DbDatabasesPage,
});

// The Adminer-style data browser/editor for one table or collection.
const dbBrowseRoute = createRoute({
  getParentRoute: () => dbModuleRoute,
  path: "/browse/$database/$object",
  component: DbBrowsePage,
});

const dbConsoleRoute = createRoute({
  getParentRoute: () => dbModuleRoute,
  path: "/console",
  component: DbConsolePage,
});

const dbSessionsRoute = createRoute({
  getParentRoute: () => dbModuleRoute,
  path: "/sessions",
  component: DbSessionsPage,
});

const dbPerformanceRoute = createRoute({
  getParentRoute: () => dbModuleRoute,
  path: "/performance",
  component: DbPerformancePage,
});

// The read-only monitoring types: one page per instance and a landing for more
// than one. The static landing outranks $instanceId.
const pbsLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/pbs",
  component: () => <SystemTypeLanding type="pbs" />,
});

const pbsModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/pbs/$instanceId",
  component: PbsModulePage,
});

const postgresqlLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/postgresql",
  component: () => <SystemTypeLanding type="postgresql" />,
});

const postgresqlModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/postgresql/$instanceId",
  component: PostgresqlModulePage,
});

const unraidLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/unraid",
  component: () => <SystemTypeLanding type="unraid" />,
});

const unraidModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/unraid/$instanceId",
  component: UnraidModulePage,
});

const forgejoLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/forgejo",
  component: () => <SystemTypeLanding type="forgejo" />,
});

const forgejoModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/forgejo/$instanceId",
  component: ForgejoModulePage,
});

const prometheusLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/prometheus",
  component: () => <SystemTypeLanding type="prometheus" />,
});

const prometheusModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/prometheus/$instanceId",
  component: PrometheusModulePage,
});

const grafanaLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/grafana",
  component: () => <SystemTypeLanding type="grafana" />,
});

const grafanaModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/grafana/$instanceId",
  component: GrafanaModulePage,
});

const uptimekumaLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/uptimekuma",
  component: () => <SystemTypeLanding type="uptimekuma" />,
});

const uptimekumaModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/uptimekuma/$instanceId",
  component: UptimekumaModulePage,
});

const ntfyLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/ntfy",
  component: () => <SystemTypeLanding type="ntfy" />,
});

const ntfyModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/ntfy/$instanceId",
  component: NtfyModulePage,
});

const pocketidLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/pocketid",
  component: () => <SystemTypeLanding type="pocketid" />,
});

const pocketidModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/pocketid/$instanceId",
  component: PocketidModulePage,
});

const cloudflaredLandingRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/cloudflared",
  component: CloudflaredLandingPage,
});

const cloudflaredModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/cloudflared/$instanceId",
  component: CloudflaredModulePage,
});

// The unified TrueNAS module: one storage instance with tabbed views. The
// static /truenas landing outranks $instanceId.
const truenasModuleRoute = createRoute({
  getParentRoute: () => shellRoute,
  path: "/truenas/$instanceId",
  component: TruenasModulePage,
});

const truenasOverviewRoute = createRoute({
  getParentRoute: () => truenasModuleRoute,
  path: "/",
  component: TruenasOverviewPage,
});

const truenasDatasetsRoute = createRoute({
  getParentRoute: () => truenasModuleRoute,
  path: "/datasets",
  component: TruenasDatasetsPage,
});

const truenasSharesRoute = createRoute({
  getParentRoute: () => truenasModuleRoute,
  path: "/shares",
  component: TruenasSharesPage,
});

const truenasSnapshotsRoute = createRoute({
  getParentRoute: () => truenasModuleRoute,
  path: "/snapshots",
  component: TruenasSnapshotsPage,
});

const truenasAlertsRoute = createRoute({
  getParentRoute: () => truenasModuleRoute,
  path: "/alerts",
  component: TruenasAlertsPage,
});

const truenasPerformanceRoute = createRoute({
  getParentRoute: () => truenasModuleRoute,
  path: "/performance",
  component: TruenasPerformancePage,
});

const routeTree = rootRoute.addChildren([
  setupRoute,
  loginRoute,
  landingRoute,
  inviteRoute,
  changePasswordRoute,
  mdStandaloneRoute,
  shellRoute.addChildren([
    ...(CONSOLE ? consoleRoutes(shellRoute) : []),
    overviewRoute,
    assistantRoute,
    assistantHubRoute,
    healthRoute,
    toolsRoute,
    toolsEditorRoute,
    toolsFilesRoute,
    toolsSftpRoute,
    toolsConvertRoute,
    toolsDownloadRoute,
    toolsMdViewRoute,
    toolAppRoute,
    signalsRoute,
    calendarRoute,
    historyRoute,
    alertsRoute,
    backupsRoute,
    accountRoute,
    usersRoute,
    userDetailRoute,
    rolesRoute,
    auditRoute,
    appSettingsRoute,
    systemsRoute,
    sshHostsRoute,
    integrationsRedirectRoute,
    pveLandingRoute,
    haLandingRoute,
    mcLandingRoute,
    ampLandingRoute,
    tsLandingRoute,
    caddyLandingRoute,
    nvrLandingRoute,
    moonrakerLandingRoute,
    truenasLandingRoute,
    patchpilotLandingRoute,
    dockerHubRoute.addChildren([dockerAllContainersRoute, dockerHostsRoute]),
    pveModuleRoute.addChildren([
      pveSummaryRoute,
      pveGuestsRoute,
      pveGuestDetailRoute,
      pveStorageRoute,
      pveTasksRoute,
      pveBackupsRoute,
    ]),
    dockerModuleRoute.addChildren([
      dockerContainersRoute,
      dockerContainerDetailRoute,
      dockerStacksRoute,
      dockerImagesRoute,
      dockerVolumesRoute,
      dockerNetworksRoute,
    ]),
    haModuleRoute.addChildren([haBoardRoute, haEntitiesRoute, haAutomationsRoute]),
    mcModuleRoute.addChildren([
      mcNetworkRoute,
      mcSetupRoute,
      mcServerRoute.addChildren([mcConsoleRoute, mcPlayersRoute, mcPerformanceRoute]),
    ]),
    dnsModuleRoute.addChildren([
      dnsOverviewRoute,
      dnsQueriesRoute,
      dnsListsRoute,
      dnsClientsRoute,
      dnsSyncRoute,
    ]),
    dbLandingRoute,
    dbModuleRoute.addChildren([
      dbDatabasesRoute,
      dbBrowseRoute,
      dbConsoleRoute,
      dbSessionsRoute,
      dbPerformanceRoute,
    ]),
    truenasModuleRoute.addChildren([
      truenasOverviewRoute,
      truenasDatasetsRoute,
      truenasSharesRoute,
      truenasSnapshotsRoute,
      truenasPerformanceRoute,
      truenasAlertsRoute,
    ]),
    patchpilotModuleRoute.addChildren([
      patchpilotHostsRoute,
      patchpilotHostDetailRoute,
      patchpilotSchedulesRoute,
      patchpilotRunsRoute,
    ]),
    ampModuleRoute.addChildren([ampOverviewRoute, ampInstanceRoute]),
    tsModuleRoute.addChildren([tsDevicesRoute, tsKeysRoute, tsDnsRoute]),
    caddyModuleRoute.addChildren([caddySitesRoute, caddyDnsRoute, caddyServedRoute]),
    nvrModuleRoute,
    moonrakerModuleRoute,
    pbsLandingRoute,
    pbsModuleRoute,
    postgresqlLandingRoute,
    postgresqlModuleRoute,
    unraidLandingRoute,
    unraidModuleRoute,
    forgejoLandingRoute,
    forgejoModuleRoute,
    prometheusLandingRoute,
    prometheusModuleRoute,
    grafanaLandingRoute,
    grafanaModuleRoute,
    uptimekumaLandingRoute,
    uptimekumaModuleRoute,
    ntfyLandingRoute,
    ntfyModuleRoute,
    pocketidLandingRoute,
    pocketidModuleRoute,
    cloudflaredLandingRoute,
    cloudflaredModuleRoute,
  ]),
]);

export const router = createRouter({
  routeTree,
  defaultPreload: "intent",
});

declare module "@tanstack/react-router" {
  interface Register {
    router: typeof router;
  }
}
