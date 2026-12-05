// The dashboard's large time-series panel, drawn the way UniFi draws its
// Internet chart: a square grid of hairlines, 10px axis numbers, a unit in
// the top-left corner, thin unfilled lines and a crosshair readout.
import { useEffect, useMemo, useRef, useState } from "react";

export type FleetSeries = { key: string; label: string; color: string; points: { ts: number; value: number }[] };

const PAD_L = 34;
const PAD_R = 12;
const PAD_T = 22;
const PAD_B = 22;
/** UniFi's grid is square: a line every 30px down and roughly every 65px across. */
const ROW = 30;
const COL = 65;

export function FleetChart({
  series,
  from,
  to,
  unit,
  format,
  formatTip = format,
  height = 322,
  max,
}: {
  series: FleetSeries[];
  from: number;
  to: number;
  unit: string;
  /** Axis numbers. */
  format: (v: number) => string;
  /** The crosshair readout; the axis format when not given. */
  formatTip?: (v: number) => string;
  height?: number;
  /** A fixed top for the y-axis (1 for fractions); otherwise the data's. */
  max?: number;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  const [hover, setHover] = useState<number | null>(null);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    setWidth(el.clientWidth);
    return () => ro.disconnect();
  }, []);

  const plotW = Math.max(0, width - PAD_L - PAD_R);
  const plotH = height - PAD_T - PAD_B;
  // A fixed top gets a row count that divides it evenly (10% steps for a fraction).
  const rows =
    max !== undefined
      ? [2, 4, 5, 10, 20].reduce((a, b) => (Math.abs(b - plotH / ROW) < Math.abs(a - plotH / ROW) ? b : a))
      : Math.max(2, Math.round(plotH / ROW));
  const cols = Math.max(2, Math.round(plotW / COL));

  const top = useMemo(() => {
    if (max !== undefined) return max;
    let m = 0;
    for (const s of series) for (const p of s.points) m = Math.max(m, p.value);
    return niceCeil(m || 1, rows);
  }, [series, max, rows]);

  const x = (ts: number) => PAD_L + ((ts - from) / (to - from)) * plotW;
  const y = (v: number) => PAD_T + plotH - (Math.min(v, top) / top) * plotH;

  // A gap of more than three typical steps breaks the line, so missing data reads as missing.
  const paths = series.map((s) => {
        const pts = s.points.filter((p) => p.ts >= from && p.ts <= to);
        if (pts.length === 0) return "";
        const steps = pts.slice(1).map((p, i) => p.ts - pts[i].ts).sort((a, b) => a - b);
        const typical = steps[Math.floor(steps.length / 2)] ?? 0;
        let d = "";
        pts.forEach((p, i) => {
          const brk = i === 0 || (typical > 0 && p.ts - pts[i - 1].ts > typical * 3);
          d += `${brk ? "M" : "L"}${x(p.ts).toFixed(1)},${y(p.value).toFixed(1)}`;
        });
        return d;
      });

  const hoverTs = hover === null ? null : from + ((hover - PAD_L) / plotW) * (to - from);
  const readout =
    hoverTs === null
      ? []
      : series
          .map((s) => {
            let best: { ts: number; value: number } | null = null;
            for (const p of s.points) if (!best || Math.abs(p.ts - hoverTs) < Math.abs(best.ts - hoverTs)) best = p;
            return best && Math.abs(best.ts - hoverTs) < (to - from) / 40 ? { s, p: best } : null;
          })
          .filter((r): r is { s: FleetSeries; p: { ts: number; value: number } } => r !== null)
          .sort((a, b) => b.p.value - a.p.value);

  const span = to - from;
  const tickLabel = (ts: number) => {
    const d = new Date(ts);
    if (span <= 2 * 86_400_000) return d.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", hourCycle: "h23" });
    return d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
  };
  const every = Math.max(1, Math.round(cols / 6));

  return (
    <div ref={ref} className="relative select-none" style={{ height }}>
      {width > 0 && (
        <svg
          width={width}
          height={height}
          className="block"
          onMouseMove={(e) => {
            const r = e.currentTarget.getBoundingClientRect();
            const px = e.clientX - r.left;
            setHover(px >= PAD_L && px <= PAD_L + plotW ? px : null);
          }}
          onMouseLeave={() => setHover(null)}
        >
          <text x={PAD_L - 16} y={10} className="fill-fg-faint" fontSize={10}>
            {unit}
          </text>
          {Array.from({ length: rows + 1 }, (_, i) => {
            const yy = PAD_T + (plotH / rows) * i + 0.5;
            const v = top - (top / rows) * i;
            return (
              <g key={`r${i}`}>
                <line x1={PAD_L} x2={PAD_L + plotW} y1={yy} y2={yy} stroke="#292c2d" strokeWidth={1} />
                <text x={PAD_L - 8} y={yy + 3} textAnchor="end" className="fill-fg-faint" fontSize={10}>
                  {format(v)}
                </text>
              </g>
            );
          })}
          {Array.from({ length: cols + 1 }, (_, i) => {
            const xx = Math.round(PAD_L + (plotW / cols) * i) + 0.5;
            const ts = from + ((to - from) / cols) * i;
            const label = i === cols ? null : i % every === 0 ? tickLabel(ts) : null;
            return (
              <g key={`c${i}`}>
                <line x1={xx} x2={xx} y1={PAD_T} y2={PAD_T + plotH} stroke="#292c2d" strokeWidth={1} />
                {label && (
                  <text x={xx} y={height - 6} className="fill-fg-faint" fontSize={10}>
                    {label}
                  </text>
                )}
              </g>
            );
          })}
          {paths.map((d, i) =>
            d ? <path key={series[i].key} d={d} fill="none" stroke={series[i].color} strokeWidth={1.25} strokeLinejoin="round" /> : null,
          )}
          {hover !== null && <line x1={hover} x2={hover} y1={PAD_T} y2={PAD_T + plotH} stroke="#6f7378" strokeWidth={1} />}
          {readout.map(({ s, p }) => (
            <circle key={s.key} cx={x(p.ts)} cy={y(p.value)} r={3} fill={s.color} stroke="#111314" strokeWidth={1.5} />
          ))}
        </svg>
      )}
      {hover !== null && hoverTs !== null && readout.length > 0 && (
        <div
          className="bg-ink-700 shadow-pop pointer-events-none absolute z-10 min-w-40 rounded-md px-2.5 py-2 text-xs"
          style={{ top: PAD_T + 4, left: hover + 12 + 200 > width ? hover - 212 : hover + 12 }}
        >
          <p className="text-fg-muted mb-1.5 tabular-nums">{new Date(hoverTs).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" })}</p>
          {readout.slice(0, 8).map(({ s, p }) => (
            <p key={s.key} className="text-fg flex items-center gap-2 leading-5">
              <span className="h-0.5 w-2.5 shrink-0" style={{ background: s.color }} />
              <span className="min-w-0 flex-1 truncate">{s.label}</span>
              <span className="tabular-nums">{formatTip(p.value)}</span>
            </p>
          ))}
        </div>
      )}
    </div>
  );
}

/** Rounds a maximum up so every grid row lands on a round number. */
function niceCeil(v: number, rows: number): number {
  const raw = v / rows;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const step = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => s >= raw) ?? raw;
  return step * rows;
}
