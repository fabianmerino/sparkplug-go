import { useEffect, useRef } from "react";
import uPlot from "uplot";

export interface TrendData {
  /** Seconds since epoch. */
  t: number[];
  /** Main line (value or bucket average); null breaks the line. */
  v: (number | null)[];
  /** Optional min/max band of downsampled buckets. */
  min?: (number | null)[];
  max?: (number | null)[];
  stepped?: boolean;
}

function cssVar(name: string) {
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim() || "#888";
}

/** A responsive uPlot line chart that follows the console theme. */
export function TrendChart({
  data,
  height = 280,
  unit,
}: {
  data: TrendData;
  height?: number;
  unit?: string;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const plot = useRef<uPlot | null>(null);
  const band = !!(data.min && data.max);

  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const primary = cssVar("--primary");
    const muted = cssVar("--muted-foreground");
    const grid = cssVar("--border");
    const axis: uPlot.Axis = {
      stroke: muted,
      grid: { stroke: grid, width: 1 },
      ticks: { stroke: grid, width: 1 },
      font: "11px system-ui",
    };
    const series: uPlot.Series[] = [
      {},
      {
        label: "value",
        stroke: primary,
        width: 1.75,
        spanGaps: false,
        paths: data.stepped ? uPlot.paths.stepped!({ align: 1 }) : undefined,
        value: (_u, v) => (v == null ? "—" : `${v}${unit ? ` ${unit}` : ""}`),
      },
    ];
    if (band) {
      series.push(
        { label: "min", stroke: "transparent", width: 0 },
        { label: "max", stroke: "transparent", width: 0 },
      );
    }
    const opts: uPlot.Options = {
      width: el.clientWidth,
      height,
      series,
      bands: band
        ? [{ series: [3, 2], fill: `color-mix(in oklch, ${primary} 18%, transparent)` }]
        : undefined,
      scales: { x: { time: true } },
      axes: [
        axis,
        {
          ...axis,
          size: 64,
          values: (_u, vals) => vals.map((v) => (v == null ? "" : `${+v.toPrecision(6)}`)),
        },
      ],
      cursor: { drag: { x: true, y: false }, points: { size: 6, fill: primary } },
      legend: { show: false },
    };
    const aligned: uPlot.AlignedData = band
      ? [data.t, data.v, data.min ?? [], data.max ?? []]
      : [data.t, data.v];
    plot.current?.destroy();
    plot.current = new uPlot(opts, aligned, el);
    const ro = new ResizeObserver(() => plot.current?.setSize({ width: el.clientWidth, height }));
    ro.observe(el);
    return () => {
      ro.disconnect();
      plot.current?.destroy();
      plot.current = null;
    };
  }, [data, height, band, unit]);

  return <div ref={ref} className="w-full" data-testid="trend-chart" />;
}
