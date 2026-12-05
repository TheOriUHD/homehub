import { useMemo, useState } from "react";
import { useMutation, useQueries, useQueryClient } from "@tanstack/react-query";
import { Link, Outlet, useNavigate, useRouterState } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { AlertTriangle, FileText, Play, RotateCcw, Server, Square, SquareTerminal } from "lucide-react";
import { api, unwrap, isApiError, type DockerContainer, type Integration } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useLiveInvalidate } from "@/lib/live";
import { SYSTEMS_RES, statusTone, useIntegrations } from "@/lib/systems";
import { cn } from "@/lib/utils";
import { Card } from "@/ui/card";
import { PageHeader } from "@/ui/page-header";
import { Button } from "@/ui/button";
import { StatusDot, StatusText } from "@/ui/badge";
import { Input } from "@/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/ui/select";
import { PageLoader } from "@/ui/misc";
import { EmptyState, ErrorState } from "@/ui/states";
import { MiniStat } from "@/components/mini-stat";
import { SkeletonRows } from "@/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { useToast } from "@/ui/toast";
import { Tooltip } from "@/ui/tooltip";
import { containerStateLabel, containerStateTone, type DockerContainerAction } from "./containers";

const CONTAINER_STATES = ["running", "exited", "created", "paused", "restarting", "dead"] as const;

/** The Docker hosts the caller can see, in stable name order. */
function useDockerHosts() {
  const integrations = useIntegrations();
  const hosts = useMemo(
    () =>
      (integrations.data ?? [])
        .filter((row) => row.type === "docker" && row.enabled)
        .sort((a, b) => a.name.localeCompare(b.name)),
    [integrations.data],
  );
  return { integrations, hosts };
}

/** One containers query per host — cache keys match the per-host module. */
function useHostContainers(hosts: Integration[]) {
  return useQueries({
    queries: hosts.map((host) => ({
      queryKey: ["docker", host.id, "containers"],
      queryFn: async () =>
        unwrap(await api.GET("/docker/{id}/containers", { params: { path: { id: host.id } } })),
    })),
  });
}

/** HostLive keeps one host's containers fresh over its WS topic. */
function HostLive({ hostId }: { hostId: string }) {
  useLiveInvalidate(`integration:docker/${hostId}`, [["docker", hostId, "containers"]], ["containers-changed"]);
  return null;
}

/**
 * DockerHubPage is the unified Docker module at /docker: every visible host's
 * containers in one table, plus a hosts overview. Per-host drill-down
 * (images, volumes, networks, stacks) stays at /docker/$instanceId.
 */
export function DockerHubPage() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const pathname = useRouterState({ select: (s) => s.location.pathname });

  const { integrations, hosts } = useDockerHosts();
  const containerResults = useHostContainers(hosts);
  useLiveInvalidate("integrations", [["integrations"]]);

  if (integrations.isLoading) return <PageLoader />;
  if (integrations.isError) {
    return (
      <Card>
        <ErrorState error={integrations.error} onRetry={() => void integrations.refetch()} />
      </Card>
    );
  }

  if (hosts.length === 0) {
    return (
      <Card>
        <EmptyState
          title={t("docker.unified.empty.title")}
          body={t("docker.unified.empty.body")}
          action={
            can(SYSTEMS_RES, "configure") ? (
              <Link to="/systems" className="text-accent text-sm font-medium hover:underline">
                {t("docker.unified.empty.action")}
              </Link>
            ) : undefined
          }
        />
      </Card>
    );
  }

  const online = hosts.filter((h) => h.status === "connected").length;
  const containers = containerResults.flatMap((r) => r.data ?? []);
  const running = containers.filter((c) => c.state === "running").length;
  const stopped = containers.filter((c) => c.state === "exited").length;
  const trouble = containers.filter(
    (c) => c.state === "restarting" || c.state === "dead" || (c.status ?? "").toLowerCase().includes("unhealthy"),
  ).length;
  const tabs = [
    { to: "/docker", label: t("docker.unified.tabs.containers"), exact: true },
    { to: "/docker/hosts", label: t("docker.unified.tabs.hosts") },
  ];

  return (
    <div className="space-y-4">
      {hosts.map((host) => (
        <HostLive key={host.id} hostId={host.id} />
      ))}
      <PageHeader
        title={t("systems.types.docker")}
        context={t("docker.unified.hostsSummary", { online, total: hosts.length })}
      />

      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <MiniStat
          icon={Server}
          label={t("docker.unified.stats.hosts")}
          value={`${online}/${hosts.length}`}
          tone={online === hosts.length ? "success" : "warning"}
        />
        <MiniStat icon={Play} label={t("docker.unified.stats.running")} value={running} />
        <MiniStat icon={Square} label={t("docker.unified.stats.stopped")} value={stopped} />
        <MiniStat
          icon={AlertTriangle}
          label={t("docker.unified.stats.problems")}
          value={trouble}
          tone={trouble > 0 ? "danger" : undefined}
        />
      </div>

      <nav className="border-edge no-scrollbar flex gap-1 overflow-x-auto overflow-y-hidden border-b">
        {tabs.map((tab) => {
          const active = tab.exact ? pathname === tab.to : pathname.startsWith(tab.to);
          return (
            <Link
              key={tab.to}
              to={tab.to}
              className={cn(
                "-mb-px shrink-0 border-b-2 px-3 py-2 text-sm font-medium transition-colors",
                active ? "border-accent text-fg" : "text-fg-muted hover:text-fg border-transparent",
              )}
            >
              {tab.label}
            </Link>
          );
        })}
      </nav>

      <Outlet />
    </div>
  );
}

// ---- containers across all hosts -------------------------------------------

type MergedRow = { host: Integration; container: DockerContainer };

export function DockerAllContainersPage() {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const { can } = useAuth();
  const toast = useToast();
  const queryClient = useQueryClient();

  const { hosts } = useDockerHosts();
  const results = useHostContainers(hosts);

  const [filter, setFilter] = useState("");
  const [hostFilter, setHostFilter] = useState("all");
  const [stateFilter, setStateFilter] = useState("all");

  const loading = hosts.length > 0 && results.every((r) => r.isLoading);
  const failedHosts = hosts.filter((_, i) => results[i]?.isError);

  const rows = useMemo(() => {
    const merged: MergedRow[] = [];
    hosts.forEach((host, i) => {
      for (const container of results[i]?.data ?? []) merged.push({ host, container });
    });
    merged.sort(
      (a, b) =>
        a.host.name.localeCompare(b.host.name) || a.container.name.localeCompare(b.container.name),
    );
    const needle = filter.trim().toLowerCase();
    return merged.filter(({ host, container }) => {
      if (hostFilter !== "all" && host.id !== hostFilter) return false;
      if (stateFilter !== "all" && container.state !== stateFilter) return false;
      if (!needle) return true;
      return (
        container.name.toLowerCase().includes(needle) ||
        container.image.toLowerCase().includes(needle) ||
        (container.composeProject ?? "").toLowerCase().includes(needle) ||
        host.name.toLowerCase().includes(needle)
      );
    });
  }, [hosts, results, filter, hostFilter, stateFilter]);

  const action = useMutation({
    mutationFn: async (vars: { hostId: string; name: string; action: DockerContainerAction }) =>
      unwrap(
        await api.POST("/docker/{id}/containers/{name}/action", {
          params: { path: { id: vars.hostId, name: vars.name } },
          body: { action: vars.action },
        }),
      ),
    onSuccess: (_data, vars) => {
      toast("success", t("docker.actions.done", { action: t(`docker.actions.${vars.action}`) }));
      void queryClient.invalidateQueries({ queryKey: ["docker", vars.hostId, "containers"] });
    },
    onError: (err, vars) =>
      toast(
        "error",
        t("docker.actions.failedFor", { name: vars.name }),
        isApiError(err) ? err.message : t("common.unknownError"),
      ),
  });

  if (loading) return <SkeletonRows rows={6} />;

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <Input
          placeholder={t("docker.containers.searchPlaceholder")}
          className="max-w-72"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
        <Select value={hostFilter} onValueChange={setHostFilter}>
          <SelectTrigger className="w-44">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t("docker.unified.allHosts")}</SelectItem>
            {hosts.map((host) => (
              <SelectItem key={host.id} value={host.id}>
                {host.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select value={stateFilter} onValueChange={setStateFilter}>
          <SelectTrigger className="w-40">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t("docker.unified.allStates")}</SelectItem>
            {CONTAINER_STATES.map((state) => (
              <SelectItem key={state} value={state}>
                {t(`docker.containers.state.${state}`)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {failedHosts.length > 0 && (
        <div
          className="bg-warning-soft text-warning-soft-fg flex items-start gap-2 rounded-lg px-4 py-3 text-sm"
          role="alert"
        >
          <AlertTriangle className="mt-0.5 size-4 shrink-0" />
          {t("docker.unified.unreachableHosts", {
            hosts: failedHosts.map((h) => h.name).join(", "),
          })}
        </div>
      )}

      <Card className="overflow-hidden">
        {rows.length === 0 ? (
          <EmptyState title={t("docker.containers.empty.title")} body={t("docker.unified.emptyBody")} />
        ) : (
          <Table>
            <THead>
              <tr>
                <TH>{t("docker.unified.columns.host")}</TH>
                <TH>{t("docker.containers.columns.container")}</TH>
                <TH>{t("docker.containers.columns.state")}</TH>
                <TH className="w-40">{t("common.actions")}</TH>
              </tr>
            </THead>
            <TBody>
              {rows.map(({ host, container }) => {
                const canControl = can(`docker/${host.id}/container/${container.name}`, "control");
                const busy =
                  action.isPending &&
                  action.variables?.hostId === host.id &&
                  action.variables?.name === container.name;
                const running = container.state === "running";
                return (
                  <TR
                    key={`${host.id}/${container.id}`}
                    interactive
                    onClick={() =>
                      void navigate({
                        to: "/docker/$instanceId/containers/$name",
                        params: { instanceId: host.id, name: container.name },
                      })
                    }
                  >
                    <TD className="whitespace-nowrap">
                      <span className="text-fg flex items-center gap-2 font-medium">
                        <StatusDot tone={statusTone[host.status]} />
                        {host.name}
                      </span>
                    </TD>
                    <TD>
                      <div className="max-w-44 min-w-0 md:max-w-none">
                        <p className="text-fg truncate font-medium">
                          {container.name}
                          {container.composeProject && (
                            <span className="text-fg-muted ml-2 text-xs font-normal">{container.composeProject}</span>
                          )}
                        </p>
                        <p className="text-fg-muted truncate font-mono text-xs">{container.image}</p>
                      </div>
                    </TD>
                    <TD>
                      <StatusText tone={containerStateTone[container.state as keyof typeof containerStateTone] ?? "neutral"}>
                        {containerStateLabel(t, container.state)}
                      </StatusText>
                    </TD>
                    <TD onClick={(e) => e.stopPropagation()}>
                      <div className="flex items-center gap-0.5">
                        {canControl && !running && (
                          <Tooltip label={t("docker.actions.start")}>
                            <Button
                              variant="ghost"
                              size="icon"
                              aria-label={t("docker.actions.start")}
                              loading={busy}
                              onClick={() =>
                                action.mutate({ hostId: host.id, name: container.name, action: "start" })
                              }
                            >
                              <Play className="size-4" />
                            </Button>
                          </Tooltip>
                        )}
                        {canControl && running && (
                          <>
                            <Tooltip label={t("docker.actions.stop")}>
                              <Button
                                variant="ghost"
                                size="icon"
                                aria-label={t("docker.actions.stop")}
                                loading={busy}
                                onClick={() =>
                                  action.mutate({ hostId: host.id, name: container.name, action: "stop" })
                                }
                              >
                                <Square className="size-4" />
                              </Button>
                            </Tooltip>
                            <Tooltip label={t("docker.actions.restart")}>
                              <Button
                                variant="ghost"
                                size="icon"
                                aria-label={t("docker.actions.restart")}
                                loading={busy}
                                onClick={() =>
                                  action.mutate({ hostId: host.id, name: container.name, action: "restart" })
                                }
                              >
                                <RotateCcw className="size-4" />
                              </Button>
                            </Tooltip>
                          </>
                        )}
                        <Tooltip label={t("docker.container.logs")}>
                          <Link
                            to="/docker/$instanceId/containers/$name"
                            params={{ instanceId: host.id, name: container.name }}
                            search={{ tab: "logs" }}
                            aria-label={t("docker.container.logs")}
                            className="interactive-muted flex size-8 items-center justify-center"
                          >
                            <FileText className="size-4" />
                          </Link>
                        </Tooltip>
                        <Tooltip label={t("docker.container.shell")}>
                          <Link
                            to="/docker/$instanceId/containers/$name"
                            params={{ instanceId: host.id, name: container.name }}
                            search={{ tab: "shell" }}
                            aria-label={t("docker.container.shell")}
                            className="interactive-muted flex size-8 items-center justify-center"
                          >
                            <SquareTerminal className="size-4" />
                          </Link>
                        </Tooltip>
                      </div>
                    </TD>
                  </TR>
                );
              })}
            </TBody>
          </Table>
        )}
      </Card>
    </div>
  );
}

// ---- hosts overview --------------------------------------------------------

export function DockerHostsPage() {
  const { t } = useTranslation();
  const { hosts } = useDockerHosts();
  const results = useHostContainers(hosts);

  return (
    <Card className="overflow-hidden">
      <Table>
        <THead>
          <tr>
            <TH>{t("docker.unified.columns.host")}</TH>
            <TH>{t("docker.unified.columns.status")}</TH>
            <TH>{t("docker.unified.columns.endpoint")}</TH>
            <TH className="text-right">{t("docker.unified.stats.running")}</TH>
            <TH>{t("docker.unified.columns.details")}</TH>
          </tr>
        </THead>
        <TBody>
          {hosts.map((host, i) => (
            <HostRow key={host.id} host={host} containers={results[i]?.data} failed={Boolean(results[i]?.isError)} />
          ))}
        </TBody>
      </Table>
    </Card>
  );
}

/**
 * One host in the fleet table: name, state, the endpoint it talks to, running
 * over total with a bar, and the non-running states. Unreachable hosts stay
 * on the board with the reported error.
 */
function HostRow({
  host,
  containers,
  failed,
}: {
  host: Integration;
  containers: DockerContainer[] | undefined;
  failed: boolean;
}) {
  const { t } = useTranslation();
  const navigate = useNavigate();
  const offline = host.status !== "connected";
  const list = containers ?? [];
  const running = list.filter((c) => c.state === "running").length;

  // The endpoint this host is reached over, straight from the stored config:
  // a TCP address, or the local socket.
  const endpoint =
    typeof host.config.host === "string" && host.config.host
      ? host.config.host
      : host.config.transport === "socket"
        ? t("docker.unified.socket")
        : null;

  const stateCounts = CONTAINER_STATES.filter((s) => s !== "running")
    .map((state) => [state, list.filter((c) => c.state === state).length] as const)
    .filter(([, n]) => n > 0);

  return (
    <TR interactive onClick={() => void navigate({ to: "/docker/$instanceId", params: { instanceId: host.id } })}>
      <TD className="font-medium whitespace-nowrap">
        <Link
          to="/docker/$instanceId"
          params={{ instanceId: host.id }}
          className="text-fg hover:text-accent transition-colors"
          onClick={(e) => e.stopPropagation()}
        >
          {host.name}
        </Link>
      </TD>
      <TD>
        <StatusText tone={statusTone[host.status]}>{t(`integrations.status.${host.status}`)}</StatusText>
      </TD>
      <TD className="text-fg-muted font-mono text-xs">{endpoint ?? "—"}</TD>
      <TD className="text-right whitespace-nowrap">
        {offline || failed || !containers ? (
          <span className="text-fg-muted">—</span>
        ) : (
          <span className="inline-flex items-center justify-end gap-2">
            <span className="bg-bg-subtle block h-1 w-16 overflow-hidden rounded-sm">
              <span
                className="bg-success block h-full rounded-sm"
                style={{ width: `${list.length > 0 ? (running / list.length) * 100 : 0}%` }}
              />
            </span>
            <span className="text-fg">
              {running}
              <span className="text-fg-muted">/{list.length}</span>
            </span>
          </span>
        )}
      </TD>
      <TD className="text-fg-muted">
        {offline ? (
          (host.statusMessage ?? "")
        ) : failed ? (
          t("docker.unified.countUnavailable")
        ) : (
          <span className="flex flex-wrap gap-x-3">
            {stateCounts.map(([state, n]) => (
              <StatusText key={state} tone={containerStateTone[state] ?? "neutral"}>
                {t("docker.unified.stateCount", { n, state: containerStateLabel(t, state) })}
              </StatusText>
            ))}
          </span>
        )}
      </TD>
    </TR>
  );
}
