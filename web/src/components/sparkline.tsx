import { useSyncExternalStore } from "react";
import { liveStore, TREND_WINDOW_MS } from "@/live/store";

/** A tiny SVG line of the client-side 15-minute buffer of a metric. */
export function Sparkline({
  metricId,
  width = 96,
  height = 24,
}: {
  metricId: string;
  width?: number;
  height?: number;
}) {
  useSyncExternalStore(liveStore.subscribe, liveStore.getVersion);
  const samples = liveStore.trend(metricId).filter((s) => s.v !== null);
  if (samples.length < 2)
    return <span className="inline-block text-xs text-muted-foreground" style={{ width }} />;
  const now = Date.now();
  const t0 = now - TREND_WINDOW_MS;
  let lo = Number.POSITIVE_INFINITY;
  let hi = Number.NEGATIVE_INFINITY;
  for (const s of samples) {
    lo = Math.min(lo, s.v as number);
    hi = Math.max(hi, s.v as number);
  }
  const span = hi - lo || 1;
  const x = (t: number) => ((t - t0) / TREND_WINDOW_MS) * width;
  const y = (v: number) => height - 2 - ((v - lo) / span) * (height - 4);
  const d = samples
    .map((s, i) => `${i ? "L" : "M"}${x(s.t).toFixed(1)},${y(s.v as number).toFixed(1)}`)
    .join("");
  return (
    <svg width={width} height={height} className="text-primary" aria-hidden>
      <path d={d} fill="none" stroke="currentColor" strokeWidth={1.5} strokeLinejoin="round" />
    </svg>
  );
}
