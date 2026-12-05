// The switch UI's charts (src/components/UniChart.tsx and LineChart.tsx):
// thin monotone lines without fill, a dotted grid, 9px axis labels with the
// unit on top, times ending in "Now", a crosshair readout on hover. Two of
// the switch's known flaws are fixed here (DESIGN §6.1): gridlines follow
// the round scale step, and a missing sample leaves a gap instead of a drop.
import { useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";

export interface ChartSeries {
  key: string;
  label: string;
  color: string;
  values: (number | null)[];
  axis?: "left" | "right";
  dashed?: boolean;
}

/** A smooth path that never overshoots (monotone cubic, Fritsch–Carlson). */
export function monotonePath(xs: number[], ys: number[]): string {
  const n = xs.length;
  if (n === 0) return "";
  if (n === 1) return `M${xs[0]},${ys[0]}`;
  const dx: number[] = [];
  const m: number[] = [];
  for (let i = 0; i < n - 1; i++) {
    dx[i] = xs[i + 1] - xs[i];
    m[i] = dx[i] === 0 ? 0 : (ys[i + 1] - ys[i]) / dx[i];
  }
  const t: number[] = [m[0]];
  for (let i = 1; i < n - 1; i++)
    t[i] = m[i - 1] * m[i] <= 0 ? 0 : (m[i - 1] + m[i]) / 2;
  t[n - 1] = m[n - 2];
  for (let i = 0; i < n - 1; i++) {
    if (m[i] === 0) {
      t[i] = 0;
      t[i + 1] = 0;
      continue;
    }
    const a = t[i] / m[i];
    const b = t[i + 1] / m[i];
    const h = a * a + b * b;
    if (h > 9) {
      const k = 3 / Math.sqrt(h);
      t[i] = k * a * m[i];
      t[i + 1] = k * b * m[i];
    }
  }
  let d = `M${xs[0].toFixed(1)},${ys[0].toFixed(1)}`;
  for (let i = 0; i < n - 1; i++) {
    const c = dx[i] / 3;
    d += `C${(xs[i] + c).toFixed(1)},${(ys[i] + c * t[i]).toFixed(1)} ${(xs[i + 1] - c).toFixed(1)},${(ys[i + 1] - c * t[i + 1]).toFixed(1)} ${xs[i + 1].toFixed(1)},${ys[i + 1].toFixed(1)}`;
  }
  return d;
}

/** Averages samples into at most `buckets` groups; a group with no reading stays empty. */
function bucketize(
  times: number[],
  series: (number | null)[][],
  buckets: number,
) {
  if (times.length <= buckets || buckets < 2) return { times, values: series };
  const per = times.length / buckets;
  const outT: number[] = [];
  const outV: (number | null)[][] = series.map(() => []);
  for (let b = 0; b < buckets; b++) {
    const from = Math.floor(b * per);
    const to = Math.max(from + 1, Math.floor((b + 1) * per));
    let t = 0;
    for (let i = from; i < to; i++) t += times[i];
    outT.push(t / (to - from));
    series.forEach((vals, k) => {
      let v = 0;
      let n = 0;
      for (let i = from; i < to; i++) {
        const x = vals[i];
        if (x != null) {
          v += x;
          n++;
        }
      }
      outV[k].push(n ? v / n : null);
    });
  }
  return { times: outT, values: outV };
}

/** A path per unbroken run of readings. */
function gappedPath(xs: number[], ys: (number | null)[]): string {
  let d = "";
  let runX: number[] = [];
  let runY: number[] = [];
  const flush = () => {
    if (runX.length) d += monotonePath(runX, runY);
    runX = [];
    runY = [];
  };
  ys.forEach((y, i) => {
    if (y == null) flush();
    else {
      runX.push(xs[i]);
      runY.push(y);
    }
  });
  flush();
  return d;
}

/** A round top value and step: 0 / 100 / 200 / 300. */
export function niceScale(value: number): { max: number; step: number } {
  if (value <= 0) return { max: 1, step: 0.25 };
  const target = value * 1.1;
  const magnitude = 10 ** Math.floor(Math.log10(target));
  for (const base of [0.1, 0.2, 0.25, 0.5, 1, 2, 2.5, 5, 10]) {
    const step = base * magnitude;
    const n = Math.ceil(target / step);
    if (n <= 5) return { max: Math.max(n, 3) * step, step };
  }
  return { max: 10 * magnitude, step: 2.5 * magnitude };
}

function useWidth() {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    if (!box.current) return;
    const ro = new ResizeObserver((e) =>
      setWidth(Math.floor(e[0].contentRect.width)),
    );
    ro.observe(box.current);
    return () => ro.disconnect();
  }, []);
  return { box, width };
}

const PAD = { top: 22, bottom: 20 };

function clock(t: number, long: boolean, locale: string) {
  return new Date(t).toLocaleTimeString(
    locale,
    long
      ? { hour: "2-digit", minute: "2-digit", hourCycle: "h23" }
      : {
          hour: "2-digit",
          minute: "2-digit",
          second: "2-digit",
          hourCycle: "h23",
        },
  );
}

export function UniChart(p: {
  times: number[];
  series: ChartSeries[];
  height?: number;
  leftUnit: string;
  leftFormat: (v: number) => string;
  leftTick?: (v: number) => string;
  rightUnit?: string;
  rightFormat?: (v: number) => string;
  rightTick?: (v: number) => string;
  rightMax?: number;
  waiting?: string;
}) {
  const { t, i18n } = useTranslation();
  const locale = i18n.language;
  const { box, width } = useWidth();
  const [hover, setHover] = useState<number | null>(null);
  const height = p.height ?? 270;

  const hasRight = p.series.some((s) => s.axis === "right");
  const plotH = height - PAD.top - PAD.bottom;
  const t0 = p.times[0] ?? 0;
  const t1 = p.times[p.times.length - 1] ?? 1;
  const span = Math.max(1, t1 - t0);
  const longRange = span > 3 * 3600e3;

  const left = useMemo(
    () =>
      niceScale(
        Math.max(
          0,
          ...p.series
            .filter((s) => s.axis !== "right")
            .flatMap((s) => s.values.map((v) => v ?? 0)),
        ),
      ),
    [p.series],
  );
  const right = useMemo(() => {
    if (p.rightMax != null) return { max: p.rightMax, step: p.rightMax / 5 };
    return niceScale(
      Math.max(
        0,
        ...p.series
          .filter((s) => s.axis === "right")
          .flatMap((s) => s.values.map((v) => v ?? 0)),
      ),
    );
  }, [p.series, p.rightMax]);

  // Gridlines on the round steps of the left scale.
  const ticks = Math.max(1, Math.round(left.max / left.step));
  const gutter = (labels: string[]) =>
    Math.min(
      76,
      Math.max(
        26,
        Math.ceil(Math.max(...labels.map((l) => l.length)) * 5.4) + 10,
      ),
    );
  const tickValues = (max: number) =>
    Array.from({ length: ticks }, (_, i) => max * (1 - i / ticks));
  const padLeft = gutter([
    p.leftUnit,
    ...tickValues(left.max).map((v) => (p.leftTick ?? p.leftFormat)(v)),
  ]);
  const padRight = hasRight
    ? gutter([
        p.rightUnit ?? "",
        ...tickValues(right.max).map((v) =>
          (p.rightTick ?? p.rightFormat ?? String)(v),
        ),
      ])
    : 12;
  const plotW = Math.max(0, width - padLeft - padRight);

  const x = (tt: number) => padLeft + ((tt - t0) / span) * plotW;
  const yOf = (v: number, axis?: "left" | "right") => {
    const max = axis === "right" ? right.max : left.max;
    return PAD.top + plotH - (Math.min(v, max) / max) * plotH;
  };

  const paths = useMemo(() => {
    const smooth = bucketize(
      p.times,
      p.series.map((s) => s.values),
      Math.max(2, Math.floor(plotW / 3)),
    );
    const xs = smooth.times.map(x);
    return p.series.map((s, k) => ({
      ...s,
      d: gappedPath(
        xs,
        smooth.values[k].map((v) => (v == null ? null : yOf(v, s.axis))),
      ),
    }));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [p.times, p.series, plotW, plotH, left.max, right.max]);

  const xLabels = Math.max(2, Math.min(7, Math.floor(plotW / 110)));

  const onMove = (e: React.PointerEvent<SVGSVGElement>) => {
    if (!p.times.length) return;
    const rect = e.currentTarget.getBoundingClientRect();
    const tt = t0 + ((e.clientX - rect.left - padLeft) / plotW) * span;
    let best = 0;
    for (let i = 1; i < p.times.length; i++)
      if (Math.abs(p.times[i] - tt) < Math.abs(p.times[best] - tt)) best = i;
    setHover(best);
  };

  if (p.times.length < 2) {
    return (
      <div className="nw-chart nw-chart--empty" ref={box} style={{ height }}>
        <p className="px-4 text-center">
          {p.waiting ?? t("console.network.chart.collecting")}
        </p>
      </div>
    );
  }

  const hx = hover != null ? x(p.times[hover]) : 0;
  return (
    <div className="nw-chart" ref={box} style={{ height }}>
      {width > 0 && (
        <svg
          width={width}
          height={height}
          onPointerMove={onMove}
          onPointerLeave={() => setHover(null)}
          role="img"
          aria-label={t("console.network.chart.label")}
        >
          {Array.from({ length: ticks + 1 }, (_, i) => {
            const yy = PAD.top + (plotH * i) / ticks;
            const lv = left.max * (1 - i / ticks);
            const rv = right.max * (1 - i / ticks);
            return (
              <g key={i}>
                <line
                  className="nw-chart__grid"
                  x1={padLeft}
                  x2={padLeft + plotW}
                  y1={yy}
                  y2={yy}
                />
                {i > 0 && (
                  <text
                    className="nw-chart__label"
                    x={padLeft - 6}
                    y={yy + 3}
                    textAnchor="end"
                  >
                    {(p.leftTick ?? p.leftFormat)(lv)}
                  </text>
                )}
                {hasRight && i > 0 && (
                  <text
                    className="nw-chart__label"
                    x={padLeft + plotW + 6}
                    y={yy + 3}
                  >
                    {(p.rightTick ?? p.rightFormat ?? String)(rv)}
                  </text>
                )}
              </g>
            );
          })}
          <text
            className="nw-chart__label"
            x={padLeft - 6}
            y={PAD.top - 9}
            textAnchor="end"
          >
            {p.leftUnit}
          </text>
          {hasRight && (
            <text
              className="nw-chart__label"
              x={padLeft + plotW + 6}
              y={PAD.top - 9}
            >
              {p.rightUnit}
            </text>
          )}
          {Array.from({ length: xLabels }, (_, i) => {
            const tt = t0 + (span * i) / (xLabels - 1);
            const last = i === xLabels - 1;
            return (
              <text
                key={i}
                className="nw-chart__label"
                x={x(tt)}
                y={height - 6}
                textAnchor={i === 0 ? "start" : last ? "end" : "middle"}
              >
                {last
                  ? t("console.network.chart.now")
                  : clock(tt, longRange, locale)}
              </text>
            );
          })}
          {paths.map((s) => (
            <path
              key={s.key}
              d={s.d}
              className="nw-chart__line"
              stroke={s.color}
              strokeDasharray={s.dashed ? "1 3" : undefined}
            />
          ))}
          {hover != null && (
            <g>
              <line
                className="nw-chart__cross"
                x1={hx}
                x2={hx}
                y1={PAD.top}
                y2={PAD.top + plotH}
              />
              {p.series.map((s) => {
                const v = s.values[hover];
                return v == null ? null : (
                  <circle
                    key={s.key}
                    cx={hx}
                    cy={yOf(v, s.axis)}
                    r={3}
                    fill={s.color}
                    className="nw-chart__dot"
                  />
                );
              })}
            </g>
          )}
        </svg>
      )}
      {hover != null && (
        <div
          className="nw-chart__tip"
          style={{ left: Math.min(Math.max(hx + 12, 0), width - 180) }}
        >
          <p className="nw-chart__tip-time">
            {new Date(p.times[hover]).toLocaleString(locale, {
              hour: "2-digit",
              minute: "2-digit",
              second: longRange ? undefined : "2-digit",
              month: "short",
              day: "numeric",
              hourCycle: "h23",
            })}
          </p>
          {p.series.map((s) => {
            const v = s.values[hover];
            return (
              <p key={s.key} className="nw-chart__tip-row">
                <span
                  className="nw-chart__swatch"
                  style={{ background: s.color }}
                />
                <span>{s.label}</span>
                <span className="nw-num">
                  {v == null
                    ? "–"
                    : (s.axis === "right"
                        ? (p.rightFormat ?? String)
                        : p.leftFormat)(v)}
                </span>
              </p>
            );
          })}
        </div>
      )}
    </div>
  );
}

/**
 * The device card's live strip: received and sent over a fixed window ending
 * at the newest sample, with a soft fill under each line.
 */
export function LiveThroughput({
  points,
  windowMs,
  height = 48,
  title,
}: {
  points: { t: number; rx: number; tx: number }[];
  windowMs: number;
  height?: number;
  title?: string;
}) {
  const { box, width } = useWidth();
  const end = points.length ? points[points.length - 1].t : 0;
  const start = end - windowMs;
  const firstIn = points.findIndex((p) => p.t >= start);
  const shown =
    firstIn > 0 ? points.slice(firstIn - 1) : firstIn === 0 ? points : [];
  const max = Math.max(1000, ...shown.map((p) => Math.max(p.rx, p.tx))) * 1.15;
  const xs = shown.map((p) => ((p.t - start) / windowMs) * width);
  const y = (v: number) => height - (v / max) * (height - 3);
  const rx =
    shown.length > 1
      ? monotonePath(
          xs,
          shown.map((p) => y(p.rx)),
        )
      : "";
  const tx =
    shown.length > 1
      ? monotonePath(
          xs,
          shown.map((p) => y(p.tx)),
        )
      : "";
  const x0 = xs[0] ?? 0;
  const x1 = xs[xs.length - 1] ?? 0;
  return (
    <div ref={box} style={{ height }} title={title} className="my-1 w-full">
      {width > 0 && rx && (
        <svg width={width} height={height} aria-hidden="true">
          <defs>
            <linearGradient id="nw-live-rx" x1="0" x2="0" y1="0" y2="1">
              <stop offset="0%" stopColor="var(--nw-rx)" stopOpacity="0.4" />
              <stop offset="100%" stopColor="var(--nw-rx)" stopOpacity="0.03" />
            </linearGradient>
            <linearGradient id="nw-live-tx" x1="0" x2="0" y1="0" y2="1">
              <stop offset="0%" stopColor="var(--nw-tx)" stopOpacity="0.28" />
              <stop offset="100%" stopColor="var(--nw-tx)" stopOpacity="0.02" />
            </linearGradient>
          </defs>
          <path
            d={`${tx}L${x1},${height}L${x0},${height}Z`}
            fill="url(#nw-live-tx)"
          />
          <path
            d={`${rx}L${x1},${height}L${x0},${height}Z`}
            fill="url(#nw-live-rx)"
          />
          <path d={tx} fill="none" stroke="var(--nw-tx)" strokeWidth="1.25" />
          <path d={rx} fill="none" stroke="var(--nw-rx)" strokeWidth="1.25" />
        </svg>
      )}
    </div>
  );
}
