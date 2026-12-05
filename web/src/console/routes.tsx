import { createRoute, type AnyRoute } from "@tanstack/react-router";
import { DevicesPage, UpdatesPage, WorkloadsPage } from "./systems";
import { LogsPage } from "./admin";
import { DetectionsPage, PlaybackPage, ProtectDevicesPage, ProtectLivePage } from "./protect";
import { TimelinePage } from "./timeline";
import {
  NetworkClientsPage,
  NetworkDashboardPage,
  NetworkEventsPage,
  NetworkPortsPage,
  NetworkTopologyPage,
  NetworkVlansPage,
} from "./network";

/** Search params pass through untyped; each page reads its own with useSearch({ strict: false }). */
const loose = (s: Record<string, unknown>) => s as Record<string, string | undefined>;

/**
 * The console's new addresses. Pages that replace a classic one (/overview,
 * /alerts, /systems, /admin/users, /admin/settings) are switched in
 * router.tsx instead, so their addresses never change.
 */
export function consoleRoutes(shell: AnyRoute) {
  const route = (path: string, component: () => React.ReactNode) =>
    createRoute({ getParentRoute: () => shell, path, component, validateSearch: loose });
  return [
    route("/devices", DevicesPage),
    route("/workloads", WorkloadsPage),
    route("/updates", UpdatesPage),
    route("/logs", LogsPage),
    route("/protect", ProtectLivePage),
    route("/protect/detections", DetectionsPage),
    route("/protect/devices", ProtectDevicesPage),
    route("/protect/playback", PlaybackPage),
    route("/protect/timeline", TimelinePage),
    route("/network", NetworkDashboardPage),
    route("/network/topology", NetworkTopologyPage),
    route("/network/ports", NetworkPortsPage),
    route("/network/clients", NetworkClientsPage),
    route("/network/vlans", NetworkVlansPage),
    route("/network/events", NetworkEventsPage),
  ];
}
