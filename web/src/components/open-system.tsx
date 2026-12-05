import { useTranslation } from "react-i18next";
import { ExternalLink } from "lucide-react";
import type { Integration } from "@/lib/api";
import { useIntegrations } from "@/lib/systems";

/**
 * systemWebUrl is where a person opens a system: its Service URL exactly as
 * typed when it has one, else the upstream's own web UI address derived from
 * the instance's config, mirroring each driver's host normalization (default
 * scheme/port). Returns null for types without a web interface.
 */
export function systemWebUrl(instance: Pick<Integration, "type" | "config" | "webUrl">): string | null {
  if (instance.webUrl) return instance.webUrl;
  const cfg = instance.config as Record<string, unknown>;
  const str = (key: string) => (typeof cfg[key] === "string" ? (cfg[key] as string).trim() : "");
  const withScheme = (raw: string, scheme: "http" | "https") =>
    raw.includes("://") ? raw : `${scheme}://${raw}`;

  switch (instance.type) {
    case "proxmox": {
      const host = str("host");
      if (!host) return null;
      // Mirror the driver: default https, and default port 8006 only when the
      // URL parser (IPv6-safe) reports none.
      try {
        const u = new URL(withScheme(host, "https"));
        if (!u.port && u.protocol === "https:") u.port = "8006";
        return u.origin;
      } catch {
        return null;
      }
    }
    case "homeassistant": {
      const host = str("host");
      return host ? withScheme(host, "http") : null;
    }
    case "amp": {
      const host = str("host");
      return host ? withScheme(host, "http") : null;
    }
    case "truenas": {
      const host = str("host");
      return host ? withScheme(host, "https") : null;
    }
    case "adguard": {
      const host = str("host");
      return host ? withScheme(host, "http") : null;
    }
    case "pihole": {
      const host = str("host");
      return host ? `${withScheme(host, "http").replace(/\/$/, "")}/admin` : null;
    }
    case "tailscale":
      return "https://login.tailscale.com/admin";
    // These connect to the address a person would open anyway. cloudflared's
    // is a metrics port and postgresql has none, so they stay out.
    case "pbs":
    case "forgejo":
    case "grafana":
    case "pocketid":
    case "ntfy": {
      const address = str("address");
      return address ? withScheme(address, "https") : null;
    }
    case "unraid":
    case "prometheus":
    case "uptimekuma": {
      const address = str("address");
      return address ? withScheme(address, "http") : null;
    }
    // The switch's own UI, at its management address (the driver's default).
    case "switchui":
      return withScheme(str("baseUrl") || "http://192.168.1.2", "http");
    case "moonraker":
    case "aperture":
    case "caddy": {
      const base = str("baseUrl");
      // caddy's baseUrl is the helper, not a UI — only the first two link out.
      return instance.type === "caddy" ? null : base ? withScheme(base, "http") : null;
    }
    default:
      return null;
  }
}

/** Product names for the "Open X" label, keyed by type. */
const productName: Record<string, string> = {
  proxmox: "Proxmox",
  homeassistant: "Home Assistant",
  amp: "AMP",
  truenas: "TrueNAS",
  adguard: "AdGuard Home",
  pihole: "Pi-hole",
  tailscale: "Tailscale",
  moonraker: "Moonraker",
  aperture: "Aperture",
  pbs: "Proxmox Backup Server",
  unraid: "Unraid",
  forgejo: "Forgejo",
  prometheus: "Prometheus",
  grafana: "Grafana",
  uptimekuma: "Uptime Kuma",
  ntfy: "ntfy",
  pocketid: "Pocket ID",
  switchui: "Switch",
};

/**
 * OpenSystemLink renders the "Open <product>" header button for instances
 * whose upstream has its own web interface; renders nothing otherwise.
 * Self-sufficient: give it an instance id and it reads the (cached)
 * integrations list for the type + config.
 */
export function OpenSystemLink({ instanceId }: { instanceId: string }) {
  const { t } = useTranslation();
  const integrations = useIntegrations();
  const instance = integrations.data?.find((row) => row.id === instanceId);
  const url = instance ? systemWebUrl(instance) : null;
  if (!instance || !url) return null;
  return (
    <a
      href={url}
      target="_blank"
      rel="noopener noreferrer"
      className="border-edge bg-surface hover:bg-surface-hover hover:border-edge-strong text-fg inline-flex h-8 shrink-0 items-center gap-1.5 rounded-md border px-3 text-sm font-medium transition-colors"
    >
      <ExternalLink className="size-4" aria-hidden />
      {t("systems.open", { product: productName[instance.type] ?? instance.type })}
    </a>
  );
}
