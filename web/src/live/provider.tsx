import { useQueryClient } from "@tanstack/react-query";
import { createContext, type ReactNode, useContext, useEffect, useMemo, useRef, useState } from "react";
import { keys } from "@/api/queries";
import { type LiveEvent, LiveSocket, type SocketState } from "./socket";
import { liveStore } from "./store";

interface LiveContext {
  state: SocketState;
  events: LiveEvent[];
}

const Ctx = createContext<LiveContext>({ state: "closed", events: [] });

const MAX_EVENTS = 200;

/** Opens the WebSocket while mounted (i.e. while logged in). */
export function LiveProvider({ children, onSessionEnd }: { children: ReactNode; onSessionEnd: () => void }) {
  const qc = useQueryClient();
  const [state, setState] = useState<SocketState>("connecting");
  const [events, setEvents] = useState<LiveEvent[]>([]);
  const known = useRef(new Map<string, string>());
  const seq = useRef(0);
  const pending = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const endRef = useRef(onSessionEnd);
  endRef.current = onSessionEnd;

  useEffect(() => {
    const refresh = () => {
      if (pending.current) return;
      pending.current = setTimeout(() => {
        pending.current = undefined;
        void qc.invalidateQueries({ queryKey: keys.nodes });
        void qc.invalidateQueries({ queryKey: keys.devices });
        void qc.invalidateQueries({ queryKey: keys.summary });
      }, 750);
    };
    const record = (kind: LiveEvent["kind"], id: string, name: string, status: string) => {
      const prev = known.current.get(id);
      known.current.set(id, status);
      if (prev === undefined || prev === status) return;
      setEvents((ev) =>
        [{ id: ++seq.current, at: Date.now(), kind, name, status }, ...ev].slice(0, MAX_EVENTS),
      );
    };
    const socket = new LiveSocket(liveStore, {
      onState: setState,
      onNode: (n) => {
        record("node", n.id, `${n.group_id}/${n.node_id}`, n.status);
        refresh();
      },
      onDevice: (d) => {
        record("device", d.id, `${d.group_id}/${d.node_id}/${d.device_id}`, d.status);
        refresh();
      },
      onSessionEnd: () => endRef.current(),
    });
    socket.start();
    return () => {
      socket.stop();
      clearTimeout(pending.current);
    };
  }, [qc]);

  const value = useMemo(() => ({ state, events }), [state, events]);
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export const useLive = () => useContext(Ctx);
