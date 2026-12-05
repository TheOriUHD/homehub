import { useEffect, useMemo, useRef, useState } from "react";
import { useParams } from "@tanstack/react-router";
import { useTranslation } from "react-i18next";
import {
  AlertTriangle,
  ArrowDown,
  ArrowDownToLine,
  ArrowLeft,
  ArrowRight,
  ArrowUp,
  ArrowUpFromLine,
  ChevronDown,
  ExternalLink,
  Fan as FanIcon,
  Flame,
  FlipHorizontal2,
  FlipVertical2,
  Home,
  Lightbulb,
  Maximize2,
  Move3d,
  OctagonX,
  Pause,
  Play,
  Power,
  Printer,
  RefreshCw,
  RotateCw,
  Search,
  Square,
  Terminal,
  Thermometer,
  Video,
  VideoOff,
} from "lucide-react";
import {
  type MoonrakerCamera,
  type MoonrakerFan,
  type MoonrakerLed,
  type MoonrakerOutputPin,
  type MoonrakerSnapshot,
} from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { useIntegrations, statusTone } from "@/lib/systems";
import { live } from "@/lib/ws";
import { cn } from "@/lib/utils";
import { Badge, StatusText } from "@/ui/badge";
import { Button } from "@/ui/button";
import { Card, CardBody } from "@/ui/card";
import { ConfirmDialog } from "@/ui/confirm";
import { Dialog, DialogContent } from "@/ui/dialog";
import { Input } from "@/ui/input";
import { PageHeader } from "@/ui/page-header";
import { Slider } from "@/ui/slider";
import { Table, TBody, TD, TH, THead, TR } from "@/ui/table";
import { Tooltip } from "@/ui/tooltip";
import { PageLoader } from "@/ui/misc";
import { EmptyState, ErrorState } from "@/ui/states";
import { useToast } from "@/ui/toast";
import {
  mrTopic,
  useMoonrakerEstop,
  useMoonrakerFirmwareRestart,
  useMoonrakerGcode,
  useMoonrakerPrint,
  useMoonrakerSetTemp,
  useMoonrakerSetWebcam,
  useMoonrakerSnapshot,
  webcamSnapshotUrl,
  webcamStreamUrl,
} from "./shared";

type Pt = { ts: number; value: number };
type HistoryRef = React.MutableRefObject<Map<string, Pt[]>>;

// The app's categorical series, in their fixed order, for the temperature
// table icons and graph lines.
const TEMP_COLORS = [1, 2, 3, 4, 5, 6].map((n) => `var(--hh-series-${n})`);

type TempRow = {
  key: string;
  object: string;
  name: string;
  color: string;
  temp: number;
  target?: number;
  power?: number; // heater duty 0..1
  speed?: number; // temp-fan speed 0..1
  kind: "extruder" | "bed" | "generic" | "tempfan" | "sensor";
  editable: boolean;
};

/**
 * MoonrakerModulePage is the printer dashboard: a Status/Tool/Camera
 * /Macros/Fans column on the left and a Thermals (table + live graph) + Console
 * column on the right. It renders whatever the snapshot reports — the object set
 * is discovered per printer — so any Klipper machine gets a correct board.
 */
export function MoonrakerModulePage() {
  const { t } = useTranslation();
  const { can } = useAuth();
  const { instanceId } = useParams({ from: "/shell/moonraker/$instanceId" });
  const integrations = useIntegrations();
  const snapshot = useMoonrakerSnapshot(instanceId);
  const snap = snapshot.data;

  // Rolling temperature history for the graph + change rates.
  const history = useRef<Map<string, Pt[]>>(new Map());
  useEffect(() => {
    if (!snap) return;
    const now = Date.now();
    const push = (key: string, value: number) => {
      const arr = history.current.get(key) ?? [];
      if (arr.length === 0 || arr[arr.length - 1].value !== value || now - arr[arr.length - 1].ts > 3000) {
        arr.push({ ts: now, value });
      }
      while (arr.length > 0 && now - arr[0].ts > 10 * 60_000) arr.shift();
      while (arr.length > 400) arr.shift();
      history.current.set(key, arr);
    };
    snap.heaters.forEach((h) => push("h:" + h.object, h.temp));
    snap.tempFans.forEach((f) => push("f:" + f.object, f.temp));
    snap.sensors.forEach((s) => push("s:" + s.object, s.temp));
  }, [snap]);

  const tempRows = useMemo<TempRow[]>(() => {
    if (!snap) return [];
    const rows: TempRow[] = [];
    let i = 0;
    const nextColor = () => TEMP_COLORS[i++ % TEMP_COLORS.length];
    snap.heaters.forEach((h) =>
      rows.push({ key: "h:" + h.object, object: h.object, name: h.name, color: nextColor(), temp: h.temp, target: h.target, power: h.power, kind: h.kind as TempRow["kind"], editable: true }),
    );
    snap.tempFans.forEach((f) =>
      rows.push({ key: "f:" + f.object, object: f.object, name: f.name, color: nextColor(), temp: f.temp, target: f.target, speed: f.speed, kind: "tempfan", editable: true }),
    );
    snap.sensors.forEach((s) =>
      rows.push({ key: "s:" + s.object, object: s.object, name: s.name, color: nextColor(), temp: s.temp, kind: "sensor", editable: false }),
    );
    return rows;
  }, [snap]);

  if (integrations.isLoading || snapshot.isLoading) return <PageLoader />;
  const instance = integrations.data?.find((row) => row.id === instanceId);
  if (!instance) {
    return (
      <Card>
        <EmptyState icon={AlertTriangle} title={t("errors.notFound.title")} body={t("errors.notFound.body")} />
      </Card>
    );
  }
  if (snapshot.isError || !snap) {
    return (
      <div className="space-y-4">
        <Header name={instance.name} status={instance.status} snap={undefined} instanceId={instanceId} />
        <Card>
          <ErrorState error={snapshot.error} onRetry={() => void snapshot.refetch()} />
        </Card>
      </div>
    );
  }

  const klippyBad = snap.klippy.state === "shutdown" || snap.klippy.state === "error";
  const hasControl = can("moonraker/" + instanceId, "control");
  const baseUrl = typeof instance.config?.baseUrl === "string" ? instance.config.baseUrl : null;

  return (
    <div className="space-y-4">
      <Header name={instance.name} status={instance.status} snap={snap} instanceId={instanceId} canControl={hasControl} baseUrl={baseUrl} />

      {klippyBad && <KlippyBanner snap={snap} instanceId={instanceId} canControl={hasControl} />}

      <div className="grid grid-cols-1 items-start gap-4 xl:grid-cols-2">
        {/* Left column: status, camera, tool, macros, fans & outputs. */}
        <div className="space-y-4">
          <StatusCard snap={snap} instanceId={instanceId} canControl={hasControl} />
          {snap.cameras.length > 0 && <CameraSection cameras={snap.cameras} instanceId={instanceId} canControl={hasControl} />}
          {snap.toolhead && <ToolCard snap={snap} instanceId={instanceId} canControl={hasControl} />}
          {snap.macros.length > 0 && <MacroCard snap={snap} instanceId={instanceId} canControl={hasControl} />}
          <FansOutputsCard snap={snap} instanceId={instanceId} canControl={hasControl} />
        </div>

        {/* Right column: thermals (table + graph) and the console. */}
        <div className="space-y-4">
          {tempRows.length > 0 && (
            <ThermalsCard rows={tempRows} history={history} instanceId={instanceId} canControl={hasControl} />
          )}
          <ConsoleCard instanceId={instanceId} canControl={hasControl} />
          {snap.extra.length > 0 && (
            <FCard icon={Move3d} title={t("moonraker.otherObjects")} defaultOpen={false}>
              <div className="flex flex-wrap gap-1">
                {snap.extra.map((o) => (
                  <span key={o} className="text-fg-muted bg-bg-subtle rounded-sm px-1.5 py-0.5 font-mono text-xs">
                    {o}
                  </span>
                ))}
              </div>
            </FCard>
          )}
        </div>
      </div>
    </div>
  );
}

// ---- card chrome ------------------------------------------------------------

/** FCard is the printer board's panel: a header bar (icon, title, actions,
 * collapse) over a body that folds away. */
function FCard({
  icon: Icon,
  title,
  actions,
  defaultOpen = true,
  bodyClass,
  children,
}: {
  icon?: React.ComponentType<{ className?: string }>;
  title: React.ReactNode;
  actions?: React.ReactNode;
  defaultOpen?: boolean;
  bodyClass?: string;
  children: React.ReactNode;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(defaultOpen);
  return (
    <Card className="overflow-hidden">
      <div className={cn("border-edge flex min-h-10 items-center gap-2 px-3 py-1", open && "border-b")}>
        {Icon && <Icon className="text-fg-subtle size-4 shrink-0" />}
        <span className="text-fg truncate text-base font-semibold">{title}</span>
        <div className="ml-auto flex items-center gap-2">
          {actions}
          <button
            type="button"
            onClick={() => setOpen((v) => !v)}
            aria-label={open ? t("moonraker.panel.collapse") : t("moonraker.panel.expand")}
            aria-expanded={open}
            className="interactive-muted flex size-7 cursor-pointer items-center justify-center"
          >
            <ChevronDown className={cn("size-4 transition-transform", !open && "-rotate-90")} />
          </button>
        </div>
      </div>
      {open && <div className={cn("p-3", bodyClass)}>{children}</div>}
    </Card>
  );
}

// ---- header + banners -------------------------------------------------------

function Header({
  name,
  status,
  snap,
  instanceId,
  canControl,
  baseUrl,
}: {
  name: string;
  status: string;
  snap: MoonrakerSnapshot | undefined;
  instanceId: string;
  canControl?: boolean;
  baseUrl?: string | null;
}) {
  const { t } = useTranslation();
  const estop = useMoonrakerEstop(instanceId);
  const toast = useToast();
  const [confirmEstop, setConfirmEstop] = useState(false);
  const tone = statusTone[status as keyof typeof statusTone] ?? "neutral";
  const klippy = snap?.klippy.state;

  const version = snap?.printer.klipperVersion
    ? t("moonraker.subtitleVersion", { version: shortVersion(snap.printer.klipperVersion) })
    : t("moonraker.subtitle");

  return (
    <>
      <PageHeader
        title={
          <>
            {name}
            <StatusText tone={tone} className="text-sm font-normal">
              {t(`integrations.status.${status}`)}
            </StatusText>
            {klippy && (
              <StatusText tone={klippyTone(klippy)} className="text-sm font-normal">
                {t(`moonraker.klippy.${klippy}`, klippy)}
              </StatusText>
            )}
          </>
        }
        context={snap ? `${version} · ${snap.live ? t("moonraker.live") : t("moonraker.polling")}` : version}
        actions={
          <>
            {baseUrl && (
              <a
                href={baseUrl}
                target="_blank"
                rel="noopener noreferrer"
                className="border-edge bg-surface hover:bg-surface-hover hover:border-edge-strong text-fg inline-flex h-8 items-center gap-1.5 rounded-md border px-3 text-sm font-medium transition-colors"
              >
                <ExternalLink className="size-4" />
                {t("moonraker.open")}
              </a>
            )}
            {canControl && status === "connected" && (
              <Button variant="danger" onClick={() => setConfirmEstop(true)} loading={estop.isPending}>
                <OctagonX />
                {t("moonraker.estop")}
              </Button>
            )}
          </>
        }
      />
      <ConfirmDialog
        open={confirmEstop}
        onOpenChange={setConfirmEstop}
        tone="danger"
        title={t("moonraker.estopConfirm.title")}
        body={t("moonraker.estopConfirm.body")}
        confirmLabel={t("moonraker.estop")}
        onConfirm={() =>
          estop.mutate(undefined, {
            onSuccess: () => toast("warning", t("moonraker.toast.estop")),
            onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)),
          })
        }
      />
    </>
  );
}

function KlippyBanner({ snap, instanceId, canControl }: { snap: MoonrakerSnapshot; instanceId: string; canControl?: boolean }) {
  const { t } = useTranslation();
  const restart = useMoonrakerFirmwareRestart(instanceId);
  const toast = useToast();
  return (
    <Card className="border-danger/40">
      <CardBody className="flex flex-wrap items-start gap-3">
        <AlertTriangle className="text-danger mt-0.5 size-4 shrink-0" />
        <div className="min-w-0 flex-1">
          <p className="text-fg text-sm font-semibold">{t(`moonraker.klippy.${snap.klippy.state}`, snap.klippy.state)}</p>
          {snap.klippy.message && (
            <pre className="text-fg-muted mt-1 max-h-40 overflow-auto font-mono text-xs whitespace-pre-wrap">{snap.klippy.message}</pre>
          )}
        </div>
        {canControl && (
          <Button
            variant="secondary"
            loading={restart.isPending}
            onClick={() =>
              restart.mutate(undefined, {
                onSuccess: () => toast("info", t("moonraker.toast.firmwareRestart")),
                onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)),
              })
            }
          >
            <RefreshCw />
            {t("moonraker.firmwareRestart")}
          </Button>
        )}
      </CardBody>
    </Card>
  );
}

// ---- status / print ---------------------------------------------------------

function StatusCard({ snap, instanceId, canControl }: { snap: MoonrakerSnapshot; instanceId: string; canControl?: boolean }) {
  const { t } = useTranslation();
  const print = snap.print;
  const printMut = useMoonrakerPrint(instanceId);
  const toast = useToast();
  const [confirmCancel, setConfirmCancel] = useState(false);
  const state = print?.state ?? "standby";
  const active = state === "printing" || state === "paused";
  const printing = state === "printing";
  const pct = Math.round(clamp01(print?.progress ?? 0) * 100);
  const eta =
    printing && print && print.progress > 0.01 && print.printDuration > 0
      ? (print.printDuration * (1 - print.progress)) / print.progress
      : null;
  const act = (action: "pause" | "resume" | "cancel") =>
    printMut.mutate(action, { onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)) });

  return (
    <FCard
      icon={Printer}
      title={t("moonraker.sections.status")}
      actions={<Badge tone={printStateTone(state)}>{t(`moonraker.printState.${state}`, state)}</Badge>}
    >
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        {(active || state === "complete") && (
          <span className="text-fg text-xl font-semibold tabular-nums">{pct}%</span>
        )}
        <div className="min-w-0 flex-[1_1_12rem]">
          {print && print.filename ? (
            <p className="text-fg truncate font-mono text-xs font-medium" title={print.filename}>
              {print.filename}
            </p>
          ) : (
            <p className="text-fg-muted text-sm">{t("moonraker.print.idle")}</p>
          )}
          {print && (active || state === "complete") && (
            <div className="text-fg-muted mt-1 flex flex-wrap gap-x-4 gap-y-0.5 text-xs tabular-nums">
              {print.totalLayer > 0 && <span>{t("moonraker.print.layer", { current: print.currentLayer, total: print.totalLayer })}</span>}
              <span>{t("moonraker.print.elapsed")} {fmtDuration(print.printDuration)}</span>
              {eta !== null && <span>{t("moonraker.print.remaining")} {fmtDuration(eta)}</span>}
              {print.filamentUsed > 0 && <span>{(print.filamentUsed / 1000).toFixed(2)} m</span>}
            </div>
          )}
        </div>
        {canControl && active && (
          <div className="flex shrink-0 items-center gap-2">
            {printing ? (
              <Button variant="secondary" onClick={() => act("pause")} loading={printMut.isPending}>
                <Pause />
                {t("moonraker.print.pause")}
              </Button>
            ) : (
              <Button variant="primary" onClick={() => act("resume")} loading={printMut.isPending}>
                <Play />
                {t("moonraker.print.resume")}
              </Button>
            )}
            <Button variant="danger-ghost" onClick={() => setConfirmCancel(true)}>
              <Square />
              {t("moonraker.print.cancel")}
            </Button>
          </div>
        )}
      </div>
      {active && (
        <div className="bg-bg-subtle mt-3 h-1.5 w-full overflow-hidden rounded-sm">
          <div className="bg-accent h-full rounded-sm transition-all" style={{ width: `${pct}%` }} />
        </div>
      )}
      <ConfirmDialog
        open={confirmCancel}
        onOpenChange={setConfirmCancel}
        tone="danger"
        title={t("moonraker.print.cancelConfirm.title")}
        body={t("moonraker.print.cancelConfirm.body")}
        confirmLabel={t("moonraker.print.cancel")}
        onConfirm={() => act("cancel")}
      />
    </FCard>
  );
}

// ---- thermals (table + graph) ----------------------------------------------

function ThermalsCard({ rows, history, instanceId, canControl }: { rows: TempRow[]; history: HistoryRef; instanceId: string; canControl?: boolean }) {
  const { t } = useTranslation();
  const setTemp = useMoonrakerSetTemp(instanceId);
  const gcode = useMoonrakerGcode(instanceId);
  const toast = useToast();

  const setTarget = (row: TempRow, v: number) => {
    if (row.kind === "tempfan") {
      gcode.mutate(`SET_TEMPERATURE_FAN_TARGET TEMPERATURE_FAN=${configName(row.object)} TARGET=${v}`, {
        onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)),
      });
    } else {
      setTemp.mutate({ heater: row.object, target: v }, { onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)) });
    }
  };

  return (
    <FCard icon={Thermometer} title={t("moonraker.sections.thermals")} bodyClass="p-0">
      <Table>
        <THead>
          <TR>
            <TH>{t("moonraker.thermals.name")}</TH>
            <TH className="text-right">{t("moonraker.thermals.power")}</TH>
            <TH className="text-right">{t("moonraker.thermals.change")}</TH>
            <TH className="text-right">{t("moonraker.thermals.actual")}</TH>
            <TH className="text-right">{t("moonraker.thermals.target")}</TH>
          </TR>
        </THead>
        <TBody>
          {rows.map((row) => {
            const pts = history.current.get(row.key) ?? [];
            const change = rateOf(pts);
            const power =
              row.kind === "tempfan"
                ? `${Math.round((row.speed ?? 0) * 100)}%`
                : row.kind === "sensor"
                  ? ""
                  : (row.target ?? 0) > 0
                    ? `${Math.round((row.power ?? 0) * 100)}%`
                    : t("moonraker.temp.off");
            return (
              <TR key={row.key}>
                <TD>
                  <span className="flex items-center gap-2">
                    {row.kind === "sensor" || row.kind === "tempfan" ? (
                      <Thermometer className="size-4 shrink-0" style={{ color: row.color }} />
                    ) : (
                      <Flame className="size-4 shrink-0" style={{ color: row.color }} />
                    )}
                    <span className="text-fg whitespace-nowrap" title={row.name}>{row.name}</span>
                  </span>
                </TD>
                <TD className="text-fg-muted text-right">{power}</TD>
                <TD className="text-fg-muted text-right">
                  {change >= 0 ? "+" : ""}
                  {change.toFixed(1)}
                </TD>
                <TD className="text-fg text-right font-semibold">{row.temp.toFixed(1)}°</TD>
                <TD className="text-right">
                  {row.editable ? (
                    <TargetInput
                      value={row.target ?? 0}
                      name={row.name}
                      canControl={canControl}
                      onSet={(v) => setTarget(row, v)}
                    />
                  ) : (
                    <span className="text-fg-subtle">–</span>
                  )}
                </TD>
              </TR>
            );
          })}
        </TBody>
      </Table>
      <TemperatureGraph rows={rows} history={history} />
    </FCard>
  );
}

function TargetInput({ value, name, canControl, onSet }: { value: number; name: string; canControl?: boolean; onSet: (v: number) => void }) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState<string | null>(null);
  if (!canControl) {
    return <span className="text-fg-muted tabular-nums">{value > 0 ? `${Math.round(value)}°` : "–"}</span>;
  }
  const shown = draft ?? (value > 0 ? String(Math.round(value)) : "");
  const commit = () => {
    if (draft == null) return;
    const n = Number(draft);
    setDraft(null);
    if (!Number.isNaN(n)) onSet(Math.max(0, Math.round(n)));
  };
  return (
    <Input
      type="number"
      value={shown}
      placeholder="0"
      aria-label={t("moonraker.temp.setTarget", { name })}
      onChange={(e) => setDraft(e.target.value)}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.key === "Enter") e.currentTarget.blur();
      }}
      className="h-7 w-16 px-1.5 text-right tabular-nums"
    />
  );
}

const GRAPH_WINDOW_MS = 10 * 60_000; // 10 minutes, like Fluidd's default

function TemperatureGraph({ rows, history }: { rows: TempRow[]; history: HistoryRef }) {
  const { t } = useTranslation();
  const ref = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(560);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver((entries) => setW(Math.max(240, Math.round(entries[0].contentRect.width))));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const series = rows.map((r) => ({ color: r.color, points: history.current.get(r.key) ?? [] })).filter((s) => s.points.length > 0);

  // Latest timestamp anchors a fixed-width window so the x-axis never "zooms
  // in" to a few seconds of freshly-collected data.
  let tMax = 0;
  let maxV = 0;
  for (const s of series) {
    for (const p of s.points) {
      if (p.ts > tMax) tMax = p.ts;
      if (p.value > maxV) maxV = p.value;
    }
  }
  const enough = series.some((s) => s.points.length > 1);

  const H = 200;
  const ML = 36;
  const MR = 12;
  const MT = 12;
  const MB = 24;
  const plotW = Math.max(1, w - ML - MR);
  const plotH = H - MT - MB;
  const tEnd = tMax || Date.now();
  const tStart = tEnd - GRAPH_WINDOW_MS;
  const vMax = Math.max(40, Math.ceil((maxV + 8) / 20) * 20);
  const x = (ts: number) => ML + Math.min(plotW, Math.max(0, ((ts - tStart) / GRAPH_WINDOW_MS) * plotW));
  const y = (v: number) => MT + plotH - (Math.min(vMax, Math.max(0, v)) / vMax) * plotH;

  const yTicks: number[] = [];
  for (let v = 0; v <= vMax; v += 20) yTicks.push(v);
  const xTicks = Array.from({ length: 6 }, (_, i) => {
    const ts = tStart + (i / 5) * GRAPH_WINDOW_MS;
    return { x: ML + (i / 5) * plotW, label: fmtClock(ts) };
  });

  return (
    <div ref={ref} className="border-edge border-t p-3">
      <div className="text-fg-muted mb-1 text-xs">{t("moonraker.thermals.tempAxis")}</div>
      {!enough ? (
        <div className="text-fg-muted flex items-center justify-center text-xs" style={{ height: H }}>
          {t("moonraker.thermals.collecting")}
        </div>
      ) : (
        <svg width={w} height={H} className="block">
          {yTicks.map((v) => (
            <g key={v}>
              <line x1={ML} x2={w - MR} y1={y(v)} y2={y(v)} stroke="var(--color-edge)" strokeWidth={1} opacity={0.5} />
              <text x={ML - 6} y={y(v) + 3} textAnchor="end" fontSize={12} fill="var(--color-fg-subtle)">
                {v}
              </text>
            </g>
          ))}
          {xTicks.map((tk, i) => (
            <text key={i} x={tk.x} y={H - 6} textAnchor={i === 0 ? "start" : i === xTicks.length - 1 ? "end" : "middle"} fontSize={12} fill="var(--color-fg-subtle)">
              {tk.label}
            </text>
          ))}
          {series.map((s, i) => (
            <polyline
              key={i}
              fill="none"
              stroke={s.color}
              strokeWidth={1.5}
              strokeLinejoin="round"
              strokeLinecap="round"
              points={s.points.filter((p) => p.ts >= tStart).map((p) => `${x(p.ts).toFixed(1)},${y(p.value).toFixed(1)}`).join(" ")}
            />
          ))}
        </svg>
      )}
    </div>
  );
}

function fmtClock(ts: number): string {
  const d = new Date(ts);
  return `${d.getHours()}:${String(d.getMinutes()).padStart(2, "0")}`;
}

// ---- tool (jog + extrude + factors) ----------------------------------------

const JOG_STEPS = [0.1, 1, 10, 25, 50, 100] as const;

function ToolCard({ snap, instanceId, canControl }: { snap: MoonrakerSnapshot; instanceId: string; canControl?: boolean }) {
  const { t } = useTranslation();
  const th = snap.toolhead!;
  const gcode = useMoonrakerGcode(instanceId);
  const toast = useToast();
  const [step, setStep] = useState(10);
  const [extrudeLen, setExtrudeLen] = useState(10);
  const [extrudeSpeed, setExtrudeSpeed] = useState(5);
  const printing = snap.print?.state === "printing";
  const busy = printing || snap.print?.state === "paused";
  const extruder = snap.heaters.find((h) => h.kind === "extruder");
  const tooCold = !extruder || extruder.temp < 170;
  const canJog = canControl && !printing;
  const canExtrude = canControl && !tooCold && !busy;

  const run = (script: string) => gcode.mutate(script, { onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)) });
  const jog = (axis: "X" | "Y" | "Z", sign: 1 | -1) => run(`G91\nG1 ${axis}${sign * step} F${axis === "Z" ? 900 : 6000}\nG90`);
  const extrude = (sign: 1 | -1) =>
    run(`SAVE_GCODE_STATE NAME=hh_extrude\nM83\nG1 E${sign * extrudeLen} F${Math.round(extrudeSpeed * 60)}\nRESTORE_GCODE_STATE NAME=hh_extrude`);
  const homed = (a: string) => th.homedAxes.toLowerCase().includes(a);

  const JogBtn = ({ axis, sign, icon: Icon, label }: { axis: "X" | "Y" | "Z"; sign: 1 | -1; icon: typeof ArrowUp; label: string }) => (
    <Button size="icon" disabled={!canJog} aria-label={label} onClick={() => jog(axis, sign)}>
      <Icon />
    </Button>
  );

  return (
    <FCard
      icon={Move3d}
      title={t("moonraker.sections.tool")}
      actions={
        canControl ? (
          <Button size="sm" disabled={busy} onClick={() => run("M84")}>
            {t("moonraker.motion.motorsOff")}
          </Button>
        ) : undefined
      }
    >
      <div className="grid gap-4 sm:grid-cols-2">
        {/* Jog pad + step */}
        <div className="space-y-3">
          <div className="flex items-start justify-center gap-4">
            <div className="grid grid-cols-3 grid-rows-3 gap-1">
              <span />
              <JogBtn axis="Y" sign={1} icon={ArrowUp} label={t("moonraker.jog.yPlus")} />
              <span />
              <JogBtn axis="X" sign={-1} icon={ArrowLeft} label={t("moonraker.jog.xMinus")} />
              <Button size="icon" disabled={!canJog} aria-label={t("moonraker.motion.homeAll")} onClick={() => run("G28")}>
                <Home />
              </Button>
              <JogBtn axis="X" sign={1} icon={ArrowRight} label={t("moonraker.jog.xPlus")} />
              <span />
              <JogBtn axis="Y" sign={-1} icon={ArrowDown} label={t("moonraker.jog.yMinus")} />
              <span />
            </div>
            <div className="flex flex-col items-center gap-1">
              <span className="text-fg-muted flex size-8 items-center justify-center text-xs font-medium">Z</span>
              <JogBtn axis="Z" sign={1} icon={ArrowUp} label={t("moonraker.jog.zPlus")} />
              <JogBtn axis="Z" sign={-1} icon={ArrowDown} label={t("moonraker.jog.zMinus")} />
            </div>
          </div>
          <div className="flex flex-wrap items-center justify-center gap-1">
            {JOG_STEPS.map((s) => (
              <button
                key={s}
                type="button"
                onClick={() => setStep(s)}
                className={cn(
                  "h-7 cursor-pointer rounded-md border px-2 text-xs font-medium tabular-nums transition-colors",
                  step === s
                    ? "border-accent bg-accent-soft text-accent-soft-fg"
                    : "border-edge text-fg-muted hover:bg-surface-hover hover:text-fg",
                )}
              >
                {s}
              </button>
            ))}
            <span className="text-fg-muted text-xs">mm</span>
          </div>
        </div>

        {/* Position + extrude */}
        <div className="space-y-3">
          <div className="grid grid-cols-3 gap-2">
            {(["x", "y", "z"] as const).map((axis, i) => (
              <div key={axis} className="border-edge rounded-md border p-2 text-center">
                <div className="text-fg-muted text-xs">{axis.toUpperCase()}</div>
                <div className="text-fg text-sm font-semibold tabular-nums">{th.position[i] != null ? th.position[i].toFixed(1) : "—"}</div>
                <div className="text-fg-muted text-xs">{homed(axis) ? t("moonraker.motion.homed") : t("moonraker.motion.notHomed")}</div>
              </div>
            ))}
          </div>
          <div className="flex items-end gap-2">
            <label className="flex-1">
              <span className="text-fg-muted mb-1 block text-xs">{t("moonraker.extruder.length")}</span>
              <Input type="number" value={extrudeLen} onChange={(e) => setExtrudeLen(Number(e.target.value) || 0)} />
            </label>
            <label className="flex-1">
              <span className="text-fg-muted mb-1 block text-xs">{t("moonraker.extruder.speed")}</span>
              <Input type="number" value={extrudeSpeed} onChange={(e) => setExtrudeSpeed(Number(e.target.value) || 0)} />
            </label>
          </div>
          <div className="grid grid-cols-2 gap-2">
            <Button disabled={!canExtrude} onClick={() => extrude(-1)}>
              <ArrowUpFromLine />
              {t("moonraker.extruder.retract")}
            </Button>
            <Button disabled={!canExtrude} onClick={() => extrude(1)}>
              <ArrowDownToLine />
              {t("moonraker.extruder.extrude")}
            </Button>
          </div>
          {canControl && tooCold && !busy && <p className="text-fg-muted text-center text-xs">{t("moonraker.extruder.cold")}</p>}
        </div>
      </div>

      {/* Speed & flow — safe mid-print */}
      <div className="mt-3 grid gap-3 sm:grid-cols-2">
        <FactorSlider label={t("moonraker.motion.speed")} value={Math.round((th.speedFactor ?? 1) * 100)} onCommit={(v) => run(`M220 S${v}`)} disabled={!canControl} />
        <FactorSlider label={t("moonraker.motion.flow")} value={Math.round((th.extrudeFactor ?? 1) * 100)} onCommit={(v) => run(`M221 S${v}`)} disabled={!canControl} />
      </div>
      {printing && <p className="text-fg-muted mt-2 text-center text-xs">{t("moonraker.jog.lockedPrinting")}</p>}
    </FCard>
  );
}

function FactorSlider({ label, value, onCommit, disabled }: { label: string; value: number; onCommit: (v: number) => void; disabled?: boolean }) {
  const [draft, setDraft] = useState<number | null>(null);
  const shown = draft ?? value;
  return (
    <div>
      <div className="mb-1 flex items-center justify-between">
        <span className="text-fg-muted text-xs">{label}</span>
        <span className="text-fg text-xs font-semibold tabular-nums">{shown}%</span>
      </div>
      <Slider
        value={shown}
        min={50}
        max={200}
        step={5}
        disabled={disabled}
        aria-label={label}
        onValueChange={setDraft}
        onValueCommit={(v) => {
          setDraft(null);
          onCommit(v);
        }}
      />
    </div>
  );
}

// ---- fans & outputs ---------------------------------------------------------

function FansOutputsCard({ snap, instanceId, canControl }: { snap: MoonrakerSnapshot; instanceId: string; canControl?: boolean }) {
  const { t } = useTranslation();
  if (snap.fans.length === 0 && snap.leds.length === 0 && snap.outputPins.length === 0) return null;
  return (
    <FCard icon={FanIcon} title={t("moonraker.sections.fansOutputs")}>
      <div className="divide-edge divide-y">
        {snap.fans.map((f) => (
          <FanRow key={f.object} fan={f} instanceId={instanceId} canControl={canControl} />
        ))}
        {snap.leds.map((l) => (
          <LedRow key={l.object} led={l} instanceId={instanceId} canControl={canControl} />
        ))}
        {snap.outputPins.map((p) => (
          <OutputPinRow key={p.object} pin={p} instanceId={instanceId} canControl={canControl} />
        ))}
      </div>
    </FCard>
  );
}

function Row({ label, icon, children }: { label: string; icon?: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="flex min-h-9 items-center gap-3 py-0.5 first:pt-0 last:pb-0">
      <span className="text-fg flex min-w-0 items-center gap-2 text-sm">
        {icon}
        <span className="truncate" title={label}>{label}</span>
      </span>
      <div className="ml-auto flex min-w-0 items-center gap-2">{children}</div>
    </div>
  );
}

function FanRow({ fan, instanceId, canControl }: { fan: MoonrakerFan; instanceId: string; canControl?: boolean }) {
  const { t } = useTranslation();
  const gcode = useMoonrakerGcode(instanceId);
  const toast = useToast();
  const [draft, setDraft] = useState<number | null>(null);
  const pct = Math.round((draft ?? fan.speed) * 100);
  const commit = (value: number) => {
    setDraft(null);
    const frac = value / 100;
    const script = fan.kind === "part" ? (frac <= 0 ? "M107" : `M106 S${Math.round(frac * 255)}`) : `SET_FAN_SPEED FAN=${configName(fan.object)} SPEED=${frac.toFixed(2)}`;
    gcode.mutate(script, { onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)) });
  };
  return (
    <Row
      label={fan.name}
      icon={<FanIcon className={cn("size-4 shrink-0", fan.speed > 0 ? "text-fg" : "text-fg-subtle")} />}
    >
      {fan.controllable && canControl ? (
        <>
          <div className="w-32 sm:w-40">
            <Slider value={pct} min={0} max={100} step={1} aria-label={fan.name} onValueChange={(v) => setDraft(v / 100)} onValueCommit={commit} />
          </div>
          <span className="text-fg w-9 text-right text-xs font-semibold tabular-nums">{pct}%</span>
        </>
      ) : (
        <span className="text-fg-muted text-xs tabular-nums">
          {pct > 0 ? `${pct}%` : t("moonraker.pin.off")}
          {fan.rpm != null ? ` · ${Math.round(fan.rpm)} rpm` : ""}
        </span>
      )}
    </Row>
  );
}

function LedRow({ led, instanceId, canControl }: { led: MoonrakerLed; instanceId: string; canControl?: boolean }) {
  const { t } = useTranslation();
  const gcode = useMoonrakerGcode(instanceId);
  const toast = useToast();
  const hex = rgbToHex(led.color);
  const on = led.color.some((c) => c > 0.01);
  const setColor = (rgbHex: string) => {
    const [r, g, b] = hexToRgb(rgbHex);
    const w = led.color[3] ?? 0;
    gcode.mutate(`SET_LED LED=${configName(led.object)} RED=${r.toFixed(2)} GREEN=${g.toFixed(2)} BLUE=${b.toFixed(2)} WHITE=${w.toFixed(2)} SYNC=0 TRANSMIT=1`, {
      onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)),
    });
  };
  const off = () =>
    gcode.mutate(`SET_LED LED=${configName(led.object)} RED=0 GREEN=0 BLUE=0 WHITE=0 SYNC=0 TRANSMIT=1`, {
      onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)),
    });
  return (
    <Row label={led.name} icon={<Lightbulb className={cn("size-4 shrink-0", on ? "text-fg" : "text-fg-subtle")} />}>
      {canControl ? (
        <>
          <input
            type="color"
            value={hex}
            onChange={(e) => setColor(e.target.value)}
            aria-label={t("moonraker.led.pick", { name: led.name })}
            className="border-edge size-7 cursor-pointer rounded-md border bg-transparent p-0.5"
          />
          <Button variant="ghost" size="sm" aria-label={t("moonraker.led.off", { name: led.name })} onClick={off}>
            <Power />
          </Button>
        </>
      ) : (
        <span className="border-edge size-5 rounded-sm border" style={{ background: on ? hex : "var(--color-bg-subtle)" }} />
      )}
    </Row>
  );
}

function OutputPinRow({ pin, instanceId, canControl }: { pin: MoonrakerOutputPin; instanceId: string; canControl?: boolean }) {
  const { t } = useTranslation();
  const gcode = useMoonrakerGcode(instanceId);
  const toast = useToast();
  const on = pin.value > 0.01;
  const toggle = () =>
    gcode.mutate(`SET_PIN PIN=${configName(pin.object)} VALUE=${on ? 0 : 1}`, { onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)) });
  return (
    <Row label={pin.name} icon={<Power className={cn("size-4 shrink-0", on ? "text-fg" : "text-fg-subtle")} />}>
      <span className="text-fg-muted text-xs tabular-nums">{pin.pwm ? `${Math.round(pin.value * 100)}%` : on ? t("moonraker.pin.on") : t("moonraker.pin.off")}</span>
      {canControl && (
        <Button size="sm" onClick={toggle}>
          {on ? t("moonraker.pin.turnOff") : t("moonraker.pin.turnOn")}
        </Button>
      )}
    </Row>
  );
}

// ---- macros -----------------------------------------------------------------

function MacroCard({ snap, instanceId, canControl }: { snap: MoonrakerSnapshot; instanceId: string; canControl?: boolean }) {
  const { t } = useTranslation();
  const gcode = useMoonrakerGcode(instanceId);
  const toast = useToast();
  const [q, setQ] = useState("");
  const filtered = useMemo(() => {
    const needle = q.trim().toLowerCase();
    if (!needle) return snap.macros;
    return snap.macros.filter((m) => m.name.toLowerCase().includes(needle) || (m.description ?? "").toLowerCase().includes(needle));
  }, [snap.macros, q]);
  const run = (name: string) =>
    gcode.mutate(name, {
      onSuccess: () => toast("success", t("moonraker.toast.macroRan", { name })),
      onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)),
    });

  return (
    <FCard
      icon={Terminal}
      title={
        <span className="flex items-center gap-1.5">
          {t("moonraker.sections.macros")}
          <span className="text-fg-muted text-xs font-normal">{snap.macros.length}</span>
        </span>
      }
      actions={
        snap.macros.length > 8 ? (
          <div className="relative">
            <Search className="text-fg-subtle absolute top-1/2 left-2 size-4 -translate-y-1/2" />
            <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("moonraker.macros.search")} className="h-7.5 w-36 pl-7" />
          </div>
        ) : undefined
      }
    >
      {filtered.length === 0 ? (
        <p className="text-fg-muted text-sm">{t("moonraker.macros.noMatch")}</p>
      ) : (
        <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
          {filtered.map((m) => {
            const btn = (
              <button
                key={m.object}
                disabled={!canControl || gcode.isPending}
                onClick={() => run(m.name)}
                className="border-edge bg-surface hover:bg-surface-hover hover:border-edge-strong flex h-8 min-w-0 cursor-pointer items-center gap-2 rounded-md border px-2.5 text-left transition-colors disabled:cursor-not-allowed disabled:opacity-50"
              >
                <Play className="text-fg-subtle size-4 shrink-0" />
                <span className="text-fg truncate font-mono text-xs" title={m.name}>{m.name}</span>
              </button>
            );
            return m.description ? (
              <Tooltip key={m.object} label={m.description}>{btn}</Tooltip>
            ) : (
              btn
            );
          })}
        </div>
      )}
    </FCard>
  );
}

// ---- console ----------------------------------------------------------------

function ConsoleCard({ instanceId, canControl }: { instanceId: string; canControl?: boolean }) {
  const { t } = useTranslation();
  const gcode = useMoonrakerGcode(instanceId);
  const toast = useToast();
  const [lines, setLines] = useState<string[]>([]);
  const [cmd, setCmd] = useState("");
  const preRef = useRef<HTMLPreElement>(null);

  useEffect(() => {
    return live.subscribe(mrTopic(instanceId), (raw: unknown) => {
      const { event, data } = (raw ?? {}) as { event?: string; data?: { line?: string } };
      if (event === "gcode" && data?.line != null) {
        setLines((prev) => [...prev.slice(-400), data.line as string]);
      }
    });
  }, [instanceId]);
  useEffect(() => {
    if (preRef.current) preRef.current.scrollTop = preRef.current.scrollHeight;
  }, [lines]);

  const send = () => {
    const script = cmd.trim();
    if (!script) return;
    setLines((prev) => [...prev.slice(-400), "> " + script]);
    setCmd("");
    gcode.mutate(script, { onError: (e) => toast("error", t("moonraker.toast.failed"), String(e)) });
  };

  return (
    <FCard icon={Terminal} title={t("moonraker.sections.console")}>
      <pre ref={preRef} className="bg-bg-subtle text-fg-muted h-64 overflow-auto rounded-md p-3 font-mono text-xs whitespace-pre-wrap">
        {lines.length ? lines.join("\n") : t("moonraker.console.empty")}
      </pre>
      {canControl && (
        <div className="mt-2 flex items-center gap-2">
          <Input value={cmd} onChange={(e) => setCmd(e.target.value)} onKeyDown={(e) => e.key === "Enter" && send()} placeholder={t("moonraker.console.placeholder")} className="font-mono text-sm" />
          <Button variant="primary" className="shrink-0" onClick={send} disabled={!cmd.trim()}>
            {t("moonraker.console.send")}
          </Button>
        </div>
      )}
    </FCard>
  );
}

// ---- cameras ----------------------------------------------------------------

function CameraSection({ cameras, instanceId, canControl }: { cameras: MoonrakerCamera[]; instanceId: string; canControl?: boolean }) {
  const { t } = useTranslation();
  const [expanded, setExpanded] = useState<MoonrakerCamera | null>(null);
  return (
    <FCard icon={Video} title={t("moonraker.sections.cameras")} bodyClass="p-3">
      <div className="flex flex-wrap gap-3">
        {cameras.map((cam) => (
          <CameraTile key={cam.name} cam={cam} instanceId={instanceId} canControl={canControl} onExpand={() => setExpanded(cam)} />
        ))}
      </div>
      {expanded && (
        <Dialog open onOpenChange={(o) => !o && setExpanded(null)}>
          <DialogContent wide className="max-w-[min(94vw,1400px)]" title={expanded.name}>
            <div className="w-full">
              <CameraTile cam={expanded} instanceId={instanceId} canControl={canControl} expanded />
            </div>
          </DialogContent>
        </Dialog>
      )}
    </FCard>
  );
}

/** parseAspect turns Moonraker's "4:3" style ratio into a number, or null. */
function parseAspect(ratio: string): number | null {
  const m = ratio.match(/^(\d+)\s*:\s*(\d+)$/);
  if (m && Number(m[1]) > 0 && Number(m[2]) > 0) return Number(m[1]) / Number(m[2]);
  return null;
}

function CameraTile({ cam, instanceId, canControl, onExpand, expanded }: { cam: MoonrakerCamera; instanceId: string; canControl?: boolean; onExpand?: () => void; expanded?: boolean }) {
  const { t } = useTranslation();
  const setWebcam = useMoonrakerSetWebcam(instanceId);
  const toast = useToast();
  const [flipH, setFlipH] = useState(cam.flipHorizontal);
  const [flipV, setFlipV] = useState(cam.flipVertical);
  const [rotation, setRotation] = useState(cam.rotation);
  const [nonce, setNonce] = useState(0);
  const [errored, setErrored] = useState(false);
  useEffect(() => {
    setFlipH(cam.flipHorizontal);
    setFlipV(cam.flipVertical);
    setRotation(cam.rotation);
  }, [cam.flipHorizontal, cam.flipVertical, cam.rotation]);

  const save = (patch: { flipHorizontal?: boolean; flipVertical?: boolean; rotation?: 0 | 90 | 180 | 270 }, revert: () => void) =>
    setWebcam.mutate({ name: cam.name, ...patch }, { onError: (e) => { revert(); toast("error", t("moonraker.toast.failed"), String(e)); } });
  const toggleH = () => { const prev = flipH; const v = !flipH; setFlipH(v); save({ flipHorizontal: v }, () => setFlipH(prev)); };
  const toggleV = () => { const prev = flipV; const v = !flipV; setFlipV(v); save({ flipVertical: v }, () => setFlipV(prev)); };
  const rotate = () => { const prev = rotation; const v = (((rotation + 90) % 360) as 0 | 90 | 180 | 270); setRotation(v); save({ rotation: v }, () => setRotation(prev)); };

  // The configured aspect ratio is often wrong (default 16:9 on a 4:3 cam),
  // which letterboxes the stream in black bars. Measure the real frame and
  // size the card to THAT; a 90°/270° rotation swaps the card's axes and the
  // image gets a compensating scale so it fills the swapped card instead of
  // shrinking inside it (object-contain fits BEFORE the rotate transform).
  const [measured, setMeasured] = useState<number | null>(null);
  const imgRef = useRef<HTMLImageElement>(null);
  const rotated = rotation === 90 || rotation === 270;
  const ratio = measured ?? parseAspect(cam.aspectRatio) ?? 16 / 9;
  const frameRatio = rotated ? 1 / ratio : ratio;
  const rotScale = rotated ? Math.max(ratio, 1 / ratio) : 1;
  const transform = `rotate(${rotation}deg) scale(${rotScale}) scaleX(${flipH ? -1 : 1}) scaleY(${flipV ? -1 : 1})`;
  const measure = (img: HTMLImageElement | null) => {
    if (img && img.naturalWidth > 0 && img.naturalHeight > 0) {
      const r = img.naturalWidth / img.naturalHeight;
      setMeasured((prev) => (prev != null && Math.abs(prev - r) < 0.01 ? prev : r));
    }
  };
  // Chromium doesn't fire onLoad for active multipart/MJPEG streams — poll
  // naturalWidth briefly until the first frame has decoded.
  useEffect(() => {
    if (measured != null) return;
    let tries = 0;
    const id = window.setInterval(() => {
      measure(imgRef.current);
      if (++tries > 30 || imgRef.current == null) window.clearInterval(id);
    }, 700);
    return () => window.clearInterval(id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [measured, nonce]);
  const streamable = !/webrtc|hls|rtsp/i.test(cam.service ?? "");
  const [tick, setTick] = useState(0);
  useEffect(() => {
    if (streamable || !cam.snapshot) return;
    const id = window.setInterval(() => setTick((x) => x + 1), 1000);
    return () => window.clearInterval(id);
  }, [streamable, cam.snapshot]);
  const src = streamable ? `${webcamStreamUrl(instanceId, cam.name)}&_=${nonce}` : cam.snapshot ? `${webcamSnapshotUrl(instanceId, cam.name)}&_=${tick}` : null;

  return (
    <div
      className={cn("border-edge group relative overflow-hidden rounded-lg border bg-black", expanded ? "mx-auto w-full" : "w-full")}
      style={{ aspectRatio: String(frameRatio), maxHeight: expanded ? "78vh" : undefined }}
    >
      {src == null ? (
        <div className="absolute inset-0 flex flex-col items-center justify-center gap-2 px-4 text-center">
          <VideoOff className="size-4 text-white/70" />
          <span className="text-xs text-white/80">{t("moonraker.camera.unsupported")}</span>
          <span className="font-mono text-xs text-white/60">{cam.service}</span>
        </div>
      ) : streamable && errored ? (
        <button type="button" onClick={() => { setErrored(false); setNonce((n) => n + 1); }} className="absolute inset-0 flex flex-col items-center justify-center gap-2 text-center">
          <VideoOff className="size-4 text-white/70" />
          <span className="text-xs text-white/80">{t("moonraker.camera.offline")}</span>
          <span className="text-xs text-white/60">{t("moonraker.camera.retry")}</span>
        </button>
      ) : (
        <img
          ref={imgRef}
          src={src}
          alt={cam.name}
          onError={() => streamable && setErrored(true)}
          onLoad={(e) => measure(e.currentTarget)}
          className="absolute inset-0 size-full object-contain"
          style={{ transform }}
        />
      )}

      <div className="absolute top-2 right-2 flex items-center gap-1 opacity-0 transition-opacity group-hover:opacity-100">
        {canControl && (
          <>
            <CamBtn active={flipH} label={t("moonraker.camera.flipH")} onClick={toggleH}><FlipHorizontal2 className="size-4" /></CamBtn>
            <CamBtn active={flipV} label={t("moonraker.camera.flipV")} onClick={toggleV}><FlipVertical2 className="size-4" /></CamBtn>
            <CamBtn active={rotation !== 0} label={t("moonraker.camera.rotate")} onClick={rotate}><RotateCw className="size-4" /></CamBtn>
          </>
        )}
        {onExpand && <CamBtn label={t("moonraker.camera.expand")} onClick={onExpand}><Maximize2 className="size-4" /></CamBtn>}
      </div>

      <div className="pointer-events-none absolute inset-x-0 bottom-0 flex items-center gap-2 bg-black/60 px-3 py-1">
        <span className="truncate text-xs font-medium text-white">{cam.name}</span>
        {(flipH || flipV || rotation !== 0) && (
          <span className="text-xs text-white/70">{[flipH && "H", flipV && "V", rotation !== 0 && `${rotation}°`].filter(Boolean).join(" · ")}</span>
        )}
      </div>
    </div>
  );
}

function CamBtn({ active, label, onClick, children }: { active?: boolean; label: string; onClick: () => void; children: React.ReactNode }) {
  return (
    <button
      type="button"
      title={label}
      aria-label={label}
      aria-pressed={active}
      onClick={onClick}
      className={cn("flex size-7 cursor-pointer items-center justify-center rounded-md border transition-colors", active ? "border-accent bg-accent text-accent-fg" : "border-white/20 bg-black/60 text-white/85 hover:bg-black/80")}
    >
      {children}
    </button>
  );
}

// ---- helpers ----------------------------------------------------------------

function clamp01(n: number): number {
  return Math.max(0, Math.min(1, n));
}

function rateOf(points: Pt[]): number {
  if (points.length < 2) return 0;
  const a = points[points.length - 2];
  const b = points[points.length - 1];
  const dt = (b.ts - a.ts) / 1000;
  return dt > 0 ? (b.value - a.value) / dt : 0;
}

function fmtDuration(secs: number): string {
  secs = Math.max(0, Math.round(secs));
  const h = Math.floor(secs / 3600);
  const m = Math.floor((secs % 3600) / 60);
  const s = secs % 60;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m ${s}s`;
  return `${s}s`;
}

function shortVersion(v: string): string {
  const m = v.match(/^v?\d+\.\d+\.\d+/);
  return m ? m[0] : v;
}

function klippyTone(state: string): "success" | "warning" | "danger" | "info" | "neutral" {
  switch (state) {
    case "ready":
      return "success";
    case "startup":
      return "info";
    case "shutdown":
    case "error":
      return "danger";
    default:
      return "neutral";
  }
}

function printStateTone(state: string): "success" | "warning" | "danger" | "info" | "neutral" {
  switch (state) {
    case "printing":
      return "info";
    case "paused":
      return "warning";
    case "complete":
      return "success";
    case "cancelled":
    case "error":
      return "danger";
    default:
      return "neutral";
  }
}

/** Klipper SET_* commands address a device by its config name — the object name
 * minus its type prefix ("neopixel status" → "status", "fan" → "fan"). */
function configName(object: string): string {
  const i = object.indexOf(" ");
  return i >= 0 ? object.slice(i + 1) : object;
}

function rgbToHex(color: number[]): string {
  const to = (n: number) => Math.round(clamp01(n ?? 0) * 255).toString(16).padStart(2, "0");
  return `#${to(color[0])}${to(color[1])}${to(color[2])}`;
}

function hexToRgb(hex: string): [number, number, number] {
  const m = hex.replace("#", "");
  const r = parseInt(m.slice(0, 2), 16) / 255;
  const g = parseInt(m.slice(2, 4), 16) / 255;
  const b = parseInt(m.slice(4, 6), 16) / 255;
  return [r || 0, g || 0, b || 0];
}
