// Topology, ported from the switch UI's (src/pages/Topology.tsx,
// topology.css; owner screenshot switch-59): the uplink device, the switch
// with its live front, one node per linked port, wires in the speed colour
// with a light that runs while traffic flows, drag to pan, wheel to zoom.
// The switch is the 3D model's front render with the LEDs drawn live, so the
// map needs no three.js.
import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { Maximize2, Minus, Plus, Users } from "lucide-react";
import { cn } from "@/lib/utils";
import {
  connectedIdentity,
  formatBps,
  speedInfo,
  useSwitch,
  type Port,
  type SwitchModel,
} from "./model";
import { PortPanel } from "./panels";
import { DeviceIcon, SwitchFront, SwitchGate, connectionLabel } from "./parts";

interface View {
  x: number;
  y: number;
  k: number;
}

const MIN_ZOOM = 0.35;
const MAX_ZOOM = 3;
const clampZoom = (k: number) => Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, k));

/** Pan with a drag, zoom with the wheel or a pinch around the pointer; a drag never counts as a click. */
function usePanZoom(ready: boolean) {
  const box = useRef<HTMLDivElement>(null);
  const [view, setView] = useState<View>({ x: 0, y: 0, k: 1 });
  const [dragging, setDragging] = useState(false);
  const drag = useRef<{
    id: number;
    x: number;
    y: number;
    vx: number;
    vy: number;
    moved: boolean;
  } | null>(null);
  const suppressClick = useRef(false);

  const zoomAt = (factor: number, cx = 0, cy = 0) =>
    setView((v) => {
      const k = clampZoom(v.k * factor);
      const f = k / v.k;
      return { k, x: cx - (cx - v.x) * f, y: cy - (cy - v.y) * f };
    });

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const r = el.getBoundingClientRect();
      const speed = e.ctrlKey ? 0.01 : e.deltaMode === 1 ? 0.05 : 0.0015;
      zoomAt(
        Math.exp(-e.deltaY * speed),
        e.clientX - r.left - r.width / 2,
        e.clientY - r.top - r.height / 2,
      );
    };
    const onClickCapture = (e: MouseEvent) => {
      if (!suppressClick.current) return;
      suppressClick.current = false;
      e.preventDefault();
      e.stopPropagation();
    };
    el.addEventListener("wheel", onWheel, { passive: false });
    el.addEventListener("click", onClickCapture, true);
    return () => {
      el.removeEventListener("wheel", onWheel);
      el.removeEventListener("click", onClickCapture, true);
    };
  }, [ready]);

  const end = (e: React.PointerEvent) => {
    const d = drag.current;
    if (!d || d.id !== e.pointerId) return;
    if (d.moved) {
      suppressClick.current = true;
      setTimeout(() => (suppressClick.current = false), 0);
    }
    drag.current = null;
    setDragging(false);
  };
  const handlers = {
    onPointerDown: (e: React.PointerEvent) => {
      if (
        e.button !== 0 ||
        (e.target as HTMLElement).closest(".nw-topo__controls")
      )
        return;
      drag.current = {
        id: e.pointerId,
        x: e.clientX,
        y: e.clientY,
        vx: view.x,
        vy: view.y,
        moved: false,
      };
    },
    onPointerMove: (e: React.PointerEvent) => {
      const d = drag.current;
      if (!d || d.id !== e.pointerId) return;
      const dx = e.clientX - d.x;
      const dy = e.clientY - d.y;
      if (!d.moved && Math.hypot(dx, dy) < 4) return;
      if (!d.moved) {
        d.moved = true;
        setDragging(true);
        box.current?.setPointerCapture(e.pointerId);
      }
      setView((v) => ({ ...v, x: d.vx + dx, y: d.vy + dy }));
    },
    onPointerUp: end,
    onPointerCancel: end,
  };
  return {
    box,
    view,
    dragging,
    handlers,
    zoomIn: () => zoomAt(1.25),
    zoomOut: () => zoomAt(0.8),
    reset: () => setView({ x: 0, y: 0, k: 1 }),
  };
}

/** The neighbour's own port, unless it only repeats its MAC address. */
function remotePort(port: Port): string {
  const id = port.neighbor?.portDescription || port.neighbor?.portId || "";
  return id && id.toLowerCase() !== port.neighbor?.chassisId?.toLowerCase()
    ? id
    : "";
}

const wire = (port: Port) =>
  ({
    "--wire": speedInfo(port.speedMbps)?.color ?? "var(--nw-faint)",
  }) as React.CSSProperties;
const flowing = (port: Port) =>
  (port.rate?.rx ?? 0) + (port.rate?.tx ?? 0) > 50_000;

function LinkLabel({ port }: { port: Port }) {
  const speed = speedInfo(port.speedMbps);
  const rate = (port.rate?.rx ?? 0) + (port.rate?.tx ?? 0);
  return (
    <span className="nw-topo__link">
      <b>{port.name}</b>
      {speed && <span style={{ color: speed.color }}>{speed.label}</span>}
      {port.rate && <span className="nw-num">{formatBps(rate)}</span>}
    </span>
  );
}

function Node({
  port,
  model,
  selected,
  onOpen,
}: {
  port: Port;
  model: SwitchModel;
  selected: boolean;
  onOpen: (n: number) => void;
}) {
  const { t } = useTranslation();
  const id = connectedIdentity(port, model.identify);
  const remote = remotePort(port);
  return (
    <button
      type="button"
      className={cn("nw-topo__node", selected && "is-selected")}
      onClick={() => onOpen(port.number)}
    >
      <span className="nw-topo__tile">
        {id ? (
          <DeviceIcon category={id.category} size={22} />
        ) : (
          <Users size={22} strokeWidth={1.5} aria-hidden="true" />
        )}
      </span>
      <span className="nw-topo__name">
        {connectionLabel(port, model, t) || port.name}
      </span>
      {remote && (
        <span className="nw-topo__sub">
          {t("console.network.topo.onPort", { port: remote })}
        </span>
      )}
    </button>
  );
}

export function NetworkTopologyPage() {
  const { t } = useTranslation();
  const state = useSwitch();
  const map = usePanZoom(!!state.model);
  const [open, setOpen] = useState<number | null>(null);
  return (
    <SwitchGate state={state}>
      {(model) => {
        const uplink = model.uplink;
        const children = model.ports.filter((p) => p.up && !p.isUplink);
        return (
          <div className="h-full p-3">
            <div
              className={cn("nw-topo", map.dragging && "nw-topo--dragging")}
              ref={map.box}
              {...map.handlers}
            >
              <div
                className="nw-topo__stage"
                style={{
                  transform: `translate(${map.view.x}px, ${map.view.y}px) scale(${map.view.k})`,
                }}
              >
                {uplink && (
                  <>
                    <Node
                      port={uplink}
                      model={model}
                      selected={open === uplink.number}
                      onOpen={setOpen}
                    />
                    <span
                      className={cn(
                        "nw-topo__edge",
                        flowing(uplink) && "nw-topo__flow",
                      )}
                      style={wire(uplink)}
                    >
                      <LinkLabel port={uplink} />
                    </span>
                  </>
                )}
                <div className="nw-topo__node nw-topo__node--self">
                  <div className="nw-topo__plate">
                    <SwitchFront
                      model={model}
                      selected={open ?? undefined}
                      onSelect={(p) => setOpen(p.number)}
                    />
                  </div>
                  <span className="nw-topo__name">
                    {model.hostname || t("console.network.dash.switch")}
                  </span>
                  <span className="nw-topo__sub">
                    SL510S-4T2XS ·{" "}
                    <span className="nw-num">{model.ip || "–"}</span>
                  </span>
                </div>
                {children.length > 0 && (
                  <>
                    <span
                      className="nw-topo__edge nw-topo__edge--short nw-topo__edge--trunk"
                      aria-hidden="true"
                    />
                    <ul className="nw-topo__children">
                      {children.map((port) => (
                        <li key={port.number} style={wire(port)}>
                          <span
                            className={cn(
                              "nw-topo__drop",
                              flowing(port) && "nw-topo__flow",
                            )}
                            aria-hidden="true"
                          />
                          <LinkLabel port={port} />
                          <span
                            className={cn(
                              "nw-topo__drop nw-topo__drop--short",
                              flowing(port) && "nw-topo__flow",
                            )}
                            aria-hidden="true"
                          />
                          <Node
                            port={port}
                            model={model}
                            selected={open === port.number}
                            onOpen={setOpen}
                          />
                        </li>
                      ))}
                    </ul>
                  </>
                )}
                {!uplink && children.length === 0 && (
                  <p className="text-fg-muted mt-6 text-sm">
                    {t("console.network.topo.empty")}
                  </p>
                )}
              </div>
              <div
                className="nw-topo__controls"
                role="group"
                aria-label={t("console.network.topo.view")}
              >
                <button
                  type="button"
                  className="nw-topo__control"
                  aria-label={t("console.network.topo.zoomIn")}
                  disabled={map.view.k >= MAX_ZOOM}
                  onClick={map.zoomIn}
                >
                  <Plus size={16} aria-hidden="true" />
                </button>
                <button
                  type="button"
                  className="nw-topo__control"
                  aria-label={t("console.network.topo.zoomOut")}
                  disabled={map.view.k <= MIN_ZOOM}
                  onClick={map.zoomOut}
                >
                  <Minus size={16} aria-hidden="true" />
                </button>
                <button
                  type="button"
                  className="nw-topo__control"
                  aria-label={t("console.network.topo.reset")}
                  onClick={map.reset}
                >
                  <Maximize2 size={15} aria-hidden="true" />
                </button>
              </div>
            </div>
            {open != null && (
              <PortPanel
                swId={state.id!}
                model={model}
                port={model.ports.find((p) => p.number === open)}
                onClose={() => setOpen(null)}
              />
            )}
          </div>
        );
      }}
    </SwitchGate>
  );
}
