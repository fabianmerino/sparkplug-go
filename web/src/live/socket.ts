import type { Device, Metric } from "@/api/client";
import type { LiveStore } from "./store";

export type SocketState = "connecting" | "open" | "closed";

/** Node and device payloads use the domain JSON names. */
export interface LiveNode {
  id: string;
  group_id: string;
  node_id: string;
  status: "ONLINE" | "OFFLINE" | "STALE";
  devices?: string[];
  birth_time?: string;
  last_seen?: string;
}
export type LiveDevice = Omit<Device, "metric_ids"> & { metrics?: string[] };

export interface LiveEvent {
  id: number;
  at: number;
  kind: "node" | "device";
  name: string;
  status: string;
}

interface Handlers {
  onState?: (s: SocketState) => void;
  onNode?: (n: LiveNode) => void;
  onDevice?: (d: LiveDevice) => void;
  /** The server closed the socket because the session ended. */
  onSessionEnd?: () => void;
}

/**
 * LiveSocket keeps one WebSocket to /ws open while the user is logged in,
 * subscribes with batching and reconnects with backoff.
 */
export class LiveSocket {
  private ws?: WebSocket;
  private retry = 0;
  private timer?: ReturnType<typeof setTimeout>;
  private stopped = true;
  state: SocketState = "closed";

  constructor(
    private store: LiveStore,
    private handlers: Handlers = {},
    private batchMs = 500,
  ) {}

  start() {
    if (!this.stopped) return;
    this.stopped = false;
    this.connect();
  }

  stop() {
    this.stopped = true;
    clearTimeout(this.timer);
    this.ws?.close();
    this.ws = undefined;
    this.setState("closed");
  }

  private setState(s: SocketState) {
    this.state = s;
    this.handlers.onState?.(s);
  }

  private connect() {
    const proto = location.protocol === "https:" ? "wss:" : "ws:";
    this.setState("connecting");
    const ws = new WebSocket(`${proto}//${location.host}/ws`);
    this.ws = ws;
    ws.onopen = () => {
      this.retry = 0;
      this.setState("open");
      ws.send(JSON.stringify({ type: "SUBSCRIBE", payload: { batch_ms: this.batchMs } }));
    };
    ws.onmessage = (ev) => this.dispatch(ev.data);
    ws.onclose = (ev) => {
      if (this.ws !== ws) return;
      this.ws = undefined;
      this.setState("closed");
      if (ev.code === 4401) {
        this.handlers.onSessionEnd?.();
        return;
      }
      if (!this.stopped) {
        const delay = Math.min(30000, 1000 * 2 ** this.retry++) * (0.75 + Math.random() / 2);
        this.timer = setTimeout(() => this.connect(), delay);
      }
    };
  }

  dispatch(raw: string) {
    let msg: { type: string; payload: unknown };
    try {
      msg = JSON.parse(raw);
    } catch {
      return;
    }
    switch (msg.type) {
      case "METRIC_BATCH":
        this.store.apply(msg.payload as Metric[]);
        break;
      case "METRIC":
        this.store.apply([msg.payload as Metric]);
        break;
      case "NODE":
        this.handlers.onNode?.(msg.payload as LiveNode);
        break;
      case "DEVICE":
        this.handlers.onDevice?.(msg.payload as LiveDevice);
        break;
    }
  }
}
