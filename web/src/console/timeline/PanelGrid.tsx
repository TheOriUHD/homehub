// The one grid every panel lives in: 12 columns, 56px rows, 12px gaps, in
// the order of the panel list. A panel moves by the grip in its header (or
// the keyboard) and resizes from its bottom-right corner, snapping to whole
// columns and rows; the snapped outline shows while dragging. On phones the
// grid is one column of natural heights: reorder stays, resize goes.
import { useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import {
  closestCenter,
  DndContext,
  DragOverlay,
  KeyboardSensor,
  PointerSensor,
  useSensor,
  useSensors,
  type DragEndEvent,
} from "@dnd-kit/core";
import { arrayMove, SortableContext, sortableKeyboardCoordinates, useSortable } from "@dnd-kit/sortable";
import { GripVertical } from "lucide-react";
import { cn } from "@/lib/utils";
import { useMediaQuery } from "../ui";
import { clampSize, COLS, panelKey, ROW_PX, sizeOf, type Panel } from "./panels";

const GAP = 12;

export function PanelGrid({
  panels,
  onChange,
  render,
  label,
}: {
  panels: Panel[];
  onChange: (next: Panel[]) => void;
  /** One panel's content; `grip` goes in its header. */
  render: (p: Panel, grip: ReactNode) => ReactNode;
  /** A readable name for a panel, for the grip's label and drag announcements. */
  label: (p: Panel) => string;
}) {
  const wide = useMediaQuery("(min-width: 640px)");
  const gridRef = useRef<HTMLDivElement>(null);
  const [active, setActive] = useState<string | null>(null);
  const [over, setOver] = useState<string | null>(null);
  const [resizing, setResizing] = useState<{ key: string; w: number; h: number } | null>(null);
  const sensors = useSensors(
    useSensor(PointerSensor, { activationConstraint: { distance: 4 } }),
    useSensor(KeyboardSensor, { coordinateGetter: sortableKeyboardCoordinates }),
  );
  const keys = panels.map(panelKey);

  const onDragEnd = (e: DragEndEvent) => {
    setActive(null);
    setOver(null);
    if (!e.over || e.active.id === e.over.id) return;
    const from = keys.indexOf(String(e.active.id));
    const to = keys.indexOf(String(e.over.id));
    if (from >= 0 && to >= 0) onChange(arrayMove(panels, from, to));
  };

  /** Pointer drag on the corner: snap to column and row units, commit on release. */
  const startResize = (p: Panel, e: React.PointerEvent<HTMLButtonElement>) => {
    const grid = gridRef.current;
    if (!grid) return;
    e.preventDefault();
    e.stopPropagation();
    const colUnit = (grid.clientWidth - GAP * (COLS - 1)) / COLS + GAP;
    const rowUnit = ROW_PX + GAP;
    const start = sizeOf(p);
    const x0 = e.clientX;
    const y0 = e.clientY;
    const key = panelKey(p);
    let last = start;
    setResizing({ key, ...start });
    const move = (ev: PointerEvent) => {
      last = clampSize(p.kind, start.w + (ev.clientX - x0) / colUnit, start.h + (ev.clientY - y0) / rowUnit);
      setResizing({ key, ...last });
    };
    const up = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", up);
      window.removeEventListener("pointercancel", up);
      setResizing(null);
      if (last.w !== start.w || last.h !== start.h) onChange(panels.map((x) => (panelKey(x) === key ? { ...x, w: last.w, h: last.h } : x)));
    };
    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", up);
    window.addEventListener("pointercancel", up);
  };

  const activePanel = panels.find((p) => panelKey(p) === active);
  return (
    <DndContext
      sensors={sensors}
      collisionDetection={closestCenter}
      onDragStart={(e) => setActive(String(e.active.id))}
      onDragOver={(e) => setOver(e.over ? String(e.over.id) : null)}
      onDragEnd={onDragEnd}
      onDragCancel={() => {
        setActive(null);
        setOver(null);
      }}
    >
      {/* Panels of different sizes do not shift around while dragging (they would
          overlap); the target is outlined instead and the move lands on drop. */}
      <SortableContext items={keys} strategy={() => null}>
        <div
          ref={gridRef}
          data-testid="panels"
          className={cn("grid gap-2 sm:gap-3", wide ? "grid-cols-12" : "grid-cols-1")}
          style={wide ? { gridAutoRows: ROW_PX } : undefined}
        >
          {panels.map((p) => {
            const key = panelKey(p);
            const size = resizing?.key === key ? resizing : sizeOf(p);
            return (
              <Cell
                key={key}
                id={key}
                label={label(p)}
                size={wide ? size : null}
                resizing={resizing?.key === key}
                target={active !== null && over === key && active !== key}
                onResizeStart={wide ? (e) => startResize(p, e) : undefined}
                onResizeBy={(dw, dh) => {
                  const s = sizeOf(p);
                  const n = clampSize(p.kind, s.w + dw, s.h + dh);
                  if (n.w !== s.w || n.h !== s.h) onChange(panels.map((x) => (panelKey(x) === key ? { ...x, ...n } : x)));
                }}
                render={(grip) => render(p, grip)}
              />
            );
          })}
        </div>
      </SortableContext>
      <DragOverlay dropAnimation={null}>
        {activePanel && (
          <div className="bg-ink-800/90 border-brand shadow-pop text-fg flex h-full items-start rounded-lg border-2 px-3 py-2.5 text-[13px] font-semibold">
            {label(activePanel)}
          </div>
        )}
      </DragOverlay>
    </DndContext>
  );
}

function Cell({
  id,
  label,
  size,
  resizing,
  target,
  onResizeStart,
  onResizeBy,
  render,
}: {
  /** The panel a dragged one will take the place of. */
  target: boolean;
  id: string;
  label: string;
  size: { w: number; h: number } | null;
  resizing: boolean;
  onResizeStart?: (e: React.PointerEvent<HTMLButtonElement>) => void;
  /** Keyboard resize from the handle: arrows change width and height by one unit. */
  onResizeBy: (dw: number, dh: number) => void;
  render: (grip: ReactNode) => ReactNode;
}) {
  const { t } = useTranslation();
  const handle = useSortable({ id });
  const grip = (
    <button
      type="button"
      ref={handle.setActivatorNodeRef}
      {...handle.attributes}
      {...handle.listeners}
      aria-label={t("console.timeline.grid.move", { name: label })}
      title={t("console.timeline.grid.moveHint")}
      className="text-fg-faint hover:text-fg -ml-1 grid size-6 shrink-0 cursor-grab touch-none place-items-center rounded-md active:cursor-grabbing"
    >
      <GripVertical className="size-4" strokeWidth={1.5} />
    </button>
  );
  return (
    <div
      ref={handle.setNodeRef}
      data-panel={id}
      style={{
        ...(size ? { gridColumn: `span ${size.w}`, gridRow: `span ${size.h}` } : {}),
      }}
      className="relative min-h-0 min-w-0"
    >
      {handle.isDragging ? (
        // The drop placeholder: where the panel will land.
        <div className="border-brand/70 bg-brand/[0.06] h-full min-h-24 rounded-lg border-2 border-dashed" />
      ) : (
        <div className="h-full [&>*]:h-full">{render(grip)}</div>
      )}
      {target && <div className="border-brand bg-brand/[0.08] pointer-events-none absolute inset-0 z-20 rounded-lg border-2 border-dashed" />}
      {resizing && <div className="border-brand pointer-events-none absolute inset-0 z-20 rounded-lg border-2" />}
      {onResizeStart && !handle.isDragging && (
        <button
          type="button"
          onPointerDown={onResizeStart}
          onKeyDown={(e) => {
            const d = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }[e.key];
            if (!d) return;
            e.preventDefault();
            onResizeBy(d[0], d[1]);
          }}
          aria-label={t("console.timeline.grid.resize", { name: label })}
          title={t("console.timeline.grid.resizeHint")}
          className="text-fg-faint hover:text-fg absolute right-0.5 bottom-0.5 z-30 grid size-4 cursor-nwse-resize touch-none place-items-center"
          data-testid="resize"
        >
          <svg viewBox="0 0 10 10" className="size-2.5" aria-hidden>
            <path d="M9 1 1 9M9 5 5 9" stroke="currentColor" strokeWidth="1.3" strokeLinecap="round" />
          </svg>
        </button>
      )}
    </div>
  );
}
