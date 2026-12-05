// Protect's device list (screenshot 37): the NVR itself and every camera,
// with type, name, status, model, last event, recording resolution and mode.
// Only fields Aperture really gives, from HomeHub's whitelist: no RTSP links
// and therefore no camera IP addresses (Aperture only knows them inside
// those links).
import { useMemo, useState } from "react";
import { useQueries } from "@tanstack/react-query";
import { useNavigate, useSearch } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import { Cctv, Server } from "lucide-react";
import { CheckRow, EmptyRow, PageBody, SearchField, SidebarBlock, SidebarLinks, SidebarPage, SidebarSection, StatusDot, Table, statusTone, type Tone } from "../ui";
import { errorText, fetchEvents, useOverview, useProtectNvr, type ProtectCamera, go } from "./data";
import { ApertureNotice, NoNvr } from "./parts";
import { CameraPanel, NvrPanel } from "./device-panel";

type Kind = "console" | "camera";
type Status = "online" | "offline" | "disabled";

interface Row {
  id: string;
  kind: Kind;
  name: string;
  status: Status;
  tone: Tone;
  model: string;
  lastEvent: number | null | undefined;
  resolution: string;
  mode: string;
  camera?: ProtectCamera;
}

function resolutionOf(h: number | undefined, native: string): string {
  if (!h) return native;
  if (h >= 2160) return "4K";
  if (h >= 1440) return "2K";
  return `${h}p`;
}

export function ProtectDevicesPage() {
  const { t, i18n } = useTranslation();
  const navigate = useNavigate();
  const params = useSearch({ strict: false }) as { id?: string };
  const openId = params.id;
  const { nvr, isLoading } = useProtectNvr();
  const overview = useOverview(nvr?.id, 30_000);
  const cameras = overview.data?.cameras ?? [];

  // The newest event per camera: one small query each, served from
  // HomeHub's event cache, so a busy camera cannot hide a quiet one.
  const to = Math.floor(Date.now() / 60_000) * 60_000 + 60_000;
  const lastEvents = useQueries({
    queries: cameras.map((c) => ({
      queryKey: ["protect-last-event", nvr?.id, c.id, to],
      queryFn: () => fetchEvents(nvr!.id, { cameras: [c.id], from: to - 30 * 86_400_000, to, limit: 1 }),
      enabled: !!nvr,
      staleTime: 60_000,
      retry: false,
    })),
  });

  const [search, setSearch] = useState("");
  const [kinds, setKinds] = useState<Kind[]>([]);
  const [statuses, setStatuses] = useState<Status[]>([]);
  const [modes, setModes] = useState<string[]>([]);

  const rows = useMemo<Row[]>(() => {
    if (!nvr) return [];
    const nvrTone = statusTone(nvr.status);
    const out: Row[] = [
      {
        id: nvr.id,
        kind: "console",
        name: nvr.name,
        status: nvrTone === "ok" || nvrTone === "warn" ? "online" : "offline",
        tone: nvrTone,
        model: overview.data?.serverVersion ? `Aperture ${overview.data.serverVersion}` : "Aperture",
        lastEvent: undefined,
        resolution: "",
        mode: "",
      },
    ];
    cameras.forEach((c, i) => {
      const q = lastEvents[i];
      const status: Status = !c.enabled ? "disabled" : c.online === false ? "offline" : "online";
      out.push({
        id: c.id,
        kind: "camera",
        name: c.name,
        status,
        tone: status === "online" ? "ok" : status === "disabled" ? "off" : "bad",
        model: c.vendor ? c.vendor.charAt(0).toUpperCase() + c.vendor.slice(1) : "",
        lastEvent: q?.data ? (q.data.events[0]?.start ?? null) : undefined,
        resolution: c.recordMode === "never" ? "" : resolutionOf(c.recordHeight, t("console.protect.devices.native")),
        mode: c.recordMode,
        camera: c,
      });
    });
    return out;
  }, [nvr, cameras, lastEvents, overview.data?.serverVersion, t]);

  if (isLoading) return null;
  if (!nvr) return <NoNvr />;

  const count = <K extends keyof Row>(key: K, v: Row[K]) => rows.filter((r) => r[key] === v).length;
  const allModes = [...new Set(cameras.map((c) => c.recordMode))];
  const shown = rows.filter((r) => {
    if (search && !r.name.toLowerCase().includes(search.toLowerCase())) return false;
    if (kinds.length && !kinds.includes(r.kind)) return false;
    if (statuses.length && !statuses.includes(r.status)) return false;
    if (modes.length && (r.kind !== "camera" || !modes.includes(r.mode))) return false;
    return true;
  });
  const toggle = <T,>(list: T[], v: T, on: boolean) => (on ? [...list, v] : list.filter((x) => x !== v));
  const rel = new Intl.RelativeTimeFormat(i18n.language.startsWith("de") ? "de" : "en", { numeric: "auto" });
  const ago = (ms: number) => {
    const s = (ms - Date.now()) / 1000;
    const abs = Math.abs(s);
    if (abs < 3600) return rel.format(Math.round(s / 60), "minute");
    if (abs < 86_400) return rel.format(Math.round(s / 3600), "hour");
    return rel.format(Math.round(s / 86_400), "day");
  };
  const eventsFailed = lastEvents.find((q) => q.isError);
  const openRow = rows.find((r) => r.id === openId);
  const closePanel = () => void navigate({ ...go("/protect/devices", { nvr: nvr.id }), replace: true });

  const sidebar = (
    <>
      <SidebarBlock>
        <SearchField value={search} onChange={setSearch} />
      </SidebarBlock>
      <SidebarSection title={t("console.protect.devices.type")}>
        {(["console", "camera"] as Kind[]).map((k) => (
          <CheckRow key={k} checked={kinds.includes(k)} onChange={(v) => setKinds((l) => toggle(l, k, v))} label={t(`console.protect.devices.kinds.${k}`)} count={count("kind", k)} />
        ))}
      </SidebarSection>
      <SidebarSection title={t("console.protect.devices.status")}>
        {(["online", "offline", "disabled"] as Status[]).map((s) => (
          <CheckRow key={s} checked={statuses.includes(s)} onChange={(v) => setStatuses((l) => toggle(l, s, v))} label={t(`console.protect.devices.statuses.${s}`)} count={count("status", s)} />
        ))}
      </SidebarSection>
      <SidebarSection title={t("console.protect.devices.mode")}>
        {allModes.map((m) => (
          <CheckRow key={m} checked={modes.includes(m)} onChange={(v) => setModes((l) => toggle(l, m, v))} label={t(`console.protect.modes.${m}`, { defaultValue: m })} count={count("mode", m)} />
        ))}
      </SidebarSection>
      <SidebarLinks>
        <button
          type="button"
          className="u-link"
          disabled={!search && !kinds.length && !statuses.length && !modes.length}
          onClick={() => {
            setSearch("");
            setKinds([]);
            setStatuses([]);
            setModes([]);
          }}
        >
          {t("console.protect.clearFilters")}
        </button>
      </SidebarLinks>
    </>
  );

  return (
    <SidebarPage sidebar={sidebar} storageKey="protect-devices" width={302}>
      <PageBody className="pt-2 lg:px-4">
        {overview.isError && <ApertureNotice className="mb-3" message={errorText(overview.error, t)} />}
        {eventsFailed && <ApertureNotice className="mb-3" message={errorText(eventsFailed.error, t)} />}
        <Table
          minWidth={900}
          head={
            <>
              <th className="w-16">{t("console.protect.devices.cols.type")}</th>
              <th>{t("console.protect.devices.cols.name")}</th>
              <th>{t("console.protect.devices.cols.status")}</th>
              <th>{t("console.protect.devices.cols.model")}</th>
              <th>{t("console.protect.devices.cols.lastEvent")}</th>
              <th>{t("console.protect.devices.cols.resolution")}</th>
              <th>{t("console.protect.devices.cols.mode")}</th>
            </>
          }
        >
          {shown.length === 0 ? (
            <EmptyRow colSpan={7} title={t("console.protect.devices.empty")} />
          ) : (
            shown.map((r) => (
              <tr
                key={r.id}
                className={[r.status === "disabled" ? "is-faded" : "", r.id === openId ? "is-selected" : ""].join(" ").trim() || undefined}
                onClick={() => void navigate({ ...go("/protect/devices", { nvr: nvr.id, id: r.id }), replace: true })}
              >
                <td>
                  <span className="flex items-center gap-3">
                    <StatusDot tone={r.tone} />
                    {r.kind === "camera" ? <Cctv className="text-fg-muted size-4" /> : <Server className="text-fg-muted size-4" />}
                  </span>
                </td>
                <td className="text-fg">{r.name}</td>
                <td>{t(`console.protect.devices.statuses.${r.status}`)}</td>
                <td>{r.model || "-"}</td>
                <td className="u-num">{r.kind === "console" ? "-" : r.lastEvent ? ago(r.lastEvent) : r.lastEvent === null ? t("console.protect.devices.noEvents") : "-"}</td>
                <td>{r.resolution || "-"}</td>
                <td>{r.mode ? t(`console.protect.modes.${r.mode}`, { defaultValue: r.mode }) : "-"}</td>
              </tr>
            ))
          )}
        </Table>
      </PageBody>
      {openRow?.kind === "camera" && openRow.camera && (
        <CameraPanel
          nvr={nvr.id}
          baseUrl={overview.data?.baseUrl}
          camera={openRow.camera}
          lastEvent={openRow.lastEvent}
          ago={ago}
          onClose={closePanel}
        />
      )}
      {openRow?.kind === "console" && (
        <NvrPanel
          nvr={nvr}
          version={overview.data?.serverVersion}
          baseUrl={overview.data?.baseUrl}
          cameras={cameras}
          capBytes={overview.data?.capBytes}
          onClose={closePanel}
        />
      )}
    </SidebarPage>
  );
}
