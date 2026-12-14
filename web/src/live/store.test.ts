import { describe, expect, it, vi } from "vitest";
import type { Metric } from "@/api/client";
import { LiveSocket } from "./socket";
import { LiveStore, TREND_WINDOW_MS, toNumber } from "./store";

const base = Date.UTC(2026, 5, 1, 12, 0, 0);

function metric(id: string, value: unknown, t: number, quality = "GOOD"): Metric {
  return {
    id,
    name: id,
    group_id: "G",
    node_id: "N",
    device_id: "D",
    data_type: "Int32",
    value,
    quality,
    timestamp: new Date(t).toISOString(),
    writable: false,
  } as Metric;
}

describe("LiveStore", () => {
  it("keeps the latest value and notifies once per batch", () => {
    const s = new LiveStore();
    const fn = vi.fn();
    s.subscribe(fn);
    s.apply([metric("a", 1, base), metric("a", 2, base + 1000), metric("b", 5, base)], base + 1000);
    expect(fn).toHaveBeenCalledTimes(1);
    expect(s.get("a")?.value).toBe(2);
    expect(s.trend("a").map((p) => p.v)).toEqual([1, 2]);
    expect(s.getVersion()).toBe(1);
  });

  it("records bad quality as gaps and ignores duplicates", () => {
    const s = new LiveStore();
    s.apply([metric("a", 1, base)], base);
    s.apply([metric("a", 1, base)], base);
    s.apply([metric("a", 7, base + 1000, "BAD")], base + 1000);
    expect(s.trend("a")).toEqual([
      { t: base, v: 1 },
      { t: base + 1000, v: null },
    ]);
  });

  it("drops samples older than the trend window", () => {
    const s = new LiveStore();
    s.apply([metric("a", 1, base)], base);
    const later = base + TREND_WINDOW_MS + 5000;
    s.apply([metric("a", 2, later)], later);
    expect(s.trend("a")).toEqual([{ t: later, v: 2 }]);
  });

  it("overlays newer live values on REST data", () => {
    const s = new LiveStore();
    s.apply([metric("a", 9, base + 5000)], base + 5000);
    const rest = [metric("a", 1, base), metric("b", 3, base)];
    const merged = s.merge(rest);
    expect(merged[0].value).toBe(9);
    expect(merged[1]).toBe(rest[1]);
    // REST data newer than the live copy wins.
    expect(s.merge([metric("a", 4, base + 9000)])[0].value).toBe(4);
  });

  it("converts values for plotting", () => {
    expect(toNumber(true)).toBe(1);
    expect(toNumber(Number.NaN)).toBeNull();
    expect(toNumber("x")).toBeNull();
  });
});

describe("LiveSocket.dispatch", () => {
  it("routes messages to the store and handlers", () => {
    const s = new LiveStore();
    const onNode = vi.fn();
    const onDevice = vi.fn();
    const sock = new LiveSocket(s, { onNode, onDevice });
    sock.dispatch(JSON.stringify({ type: "METRIC_BATCH", payload: [metric("a", 1, base)] }));
    sock.dispatch(JSON.stringify({ type: "METRIC", payload: metric("b", 2, base) }));
    sock.dispatch(JSON.stringify({ type: "NODE", payload: { id: "n" } }));
    sock.dispatch(JSON.stringify({ type: "DEVICE", payload: { id: "d" } }));
    sock.dispatch("not json");
    sock.dispatch(JSON.stringify({ type: "UNKNOWN", payload: {} }));
    expect(s.get("a")?.value).toBe(1);
    expect(s.get("b")?.value).toBe(2);
    expect(onNode).toHaveBeenCalledWith({ id: "n" });
    expect(onDevice).toHaveBeenCalledWith({ id: "d" });
  });
});
