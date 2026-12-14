import type { Metric } from "@/api/client";

/** A plotted sample of the client-side trend buffer. */
export interface Sample {
  t: number; // ms
  v: number | null;
}

/** How long the client keeps live samples for quick trends. */
export const TREND_WINDOW_MS = 15 * 60 * 1000;
const MAX_SAMPLES = 2000;

export function toNumber(v: unknown): number | null {
  if (typeof v === "number") return Number.isFinite(v) ? v : null;
  if (typeof v === "boolean") return v ? 1 : 0;
  return null;
}

type Listener = () => void;

/**
 * LiveStore holds the latest value of every metric pushed by the WebSocket,
 * plus a 15-minute ring of numeric samples per metric. Components read it
 * with useSyncExternalStore; the version changes once per batch.
 */
export class LiveStore {
  private metrics = new Map<string, Metric>();
  private samples = new Map<string, Sample[]>();
  private listeners = new Set<Listener>();
  private version = 0;

  subscribe = (fn: Listener) => {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  };

  getVersion = () => this.version;

  get(id: string): Metric | undefined {
    return this.metrics.get(id);
  }

  trend(id: string): Sample[] {
    return this.samples.get(id) ?? [];
  }

  /** Applies a batch of metric updates and notifies once. */
  apply(batch: Metric[], now = Date.now()) {
    if (batch.length === 0) return;
    for (const m of batch) {
      const prev = this.metrics.get(m.id);
      this.metrics.set(m.id, m);
      const t = Date.parse(m.timestamp) || now;
      const v = m.quality === "GOOD" ? toNumber(m.value) : null;
      if (prev && prev.timestamp === m.timestamp && prev.quality === m.quality) continue;
      let ring = this.samples.get(m.id);
      if (!ring) {
        ring = [];
        this.samples.set(m.id, ring);
      }
      if (ring.length === 0 || t >= ring[ring.length - 1].t) ring.push({ t, v });
      const cutoff = now - TREND_WINDOW_MS;
      let drop = 0;
      while (drop < ring.length && ring[drop].t < cutoff) drop++;
      if (ring.length - drop > MAX_SAMPLES) drop = ring.length - MAX_SAMPLES;
      if (drop > 0) ring.splice(0, drop);
    }
    this.version++;
    for (const fn of this.listeners) fn();
  }

  /** Overlays live values on metrics fetched over REST. */
  merge(list: Metric[]): Metric[] {
    return list.map((m) => {
      const live = this.metrics.get(m.id);
      if (!live) return m;
      const newer = Date.parse(live.timestamp) >= Date.parse(m.timestamp);
      return newer || live.quality !== "GOOD" ? { ...m, ...live } : m;
    });
  }

  clear() {
    this.metrics.clear();
    this.samples.clear();
    this.version++;
    for (const fn of this.listeners) fn();
  }
}

export const liveStore = new LiveStore();
