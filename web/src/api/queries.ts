import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useSyncExternalStore } from "react";
import { liveStore } from "@/live/store";
import { api, type Metric, type MetricWrite, type Role, type Series, unwrap } from "./client";

export const keys = {
  info: ["info"] as const,
  me: ["me"] as const,
  host: ["host"] as const,
  summary: ["summary"] as const,
  nodes: ["nodes"] as const,
  devices: ["devices"] as const,
  metrics: (f: MetricFilter) => ["metrics", f] as const,
  metric: (id: string) => ["metric", id] as const,
  history: (id: string, from: string, to: string) => ["history", id, from, to] as const,
  audit: (f: AuditFilter) => ["audit", f] as const,
  users: ["users"] as const,
};

export interface MetricFilter {
  group?: string;
  node?: string;
  device?: string; // "" selects node metrics
  q?: string;
  writable?: boolean;
}

export interface AuditFilter {
  action?: string;
  user?: string;
  limit?: number;
}

export const useInfo = () =>
  useQuery({
    queryKey: keys.info,
    queryFn: async () => unwrap(await api.GET("/api/info")),
    staleTime: 60_000,
  });

export const useHost = () =>
  useQuery({
    queryKey: keys.host,
    queryFn: async () => unwrap(await api.GET("/api/host")),
    refetchInterval: 10_000,
  });

export const useSummary = () =>
  useQuery({
    queryKey: keys.summary,
    queryFn: async () => unwrap(await api.GET("/api/summary")),
    refetchInterval: 15_000,
  });

export const useNodes = () =>
  useQuery({ queryKey: keys.nodes, queryFn: async () => unwrap(await api.GET("/api/nodes")) });

export const useDevices = () =>
  useQuery({ queryKey: keys.devices, queryFn: async () => unwrap(await api.GET("/api/devices")) });

/** Metrics matching a filter, with live values overlaid. */
export function useMetrics(filter: MetricFilter, enabled = true) {
  const query = useQuery({
    queryKey: keys.metrics(filter),
    queryFn: async () => {
      const q: Record<string, string> = {};
      if (filter.group) q.group = filter.group;
      if (filter.node) q.node = filter.node;
      if (filter.device !== undefined) q.device = filter.device;
      if (filter.q) q.q = filter.q;
      if (filter.writable) q.writable = "true";
      return unwrap(await api.GET("/api/metrics", { params: { query: q } }));
    },
    placeholderData: keepPreviousData,
    enabled,
  });
  const version = useSyncExternalStore(liveStore.subscribe, liveStore.getVersion);
  const data = query.data ? liveStore.merge(query.data) : undefined;
  return { ...query, data, liveVersion: version };
}

export function useMetric(id: string) {
  const query = useQuery({
    queryKey: keys.metric(id),
    queryFn: async () =>
      unwrap(await api.GET("/api/metrics/{metricID}", { params: { path: { metricID: id } } })),
  });
  useSyncExternalStore(liveStore.subscribe, liveStore.getVersion);
  const data = query.data ? liveStore.merge([query.data])[0] : undefined;
  return { ...query, data };
}

export function useHistory(id: string, from: Date, to: Date, enabled = true) {
  const fromS = from.toISOString();
  const toS = to.toISOString();
  return useQuery({
    queryKey: keys.history(id, fromS, toS),
    queryFn: async () =>
      unwrap(
        await api.GET("/api/metrics/{metricID}/history", {
          params: { path: { metricID: id }, query: { from: fromS, to: toS, maxPoints: 1500 } },
        }),
      ) as Series,
    placeholderData: keepPreviousData,
    enabled,
  });
}

export function historyCsvUrl(id: string, from: Date, to: Date) {
  const q = new URLSearchParams({ from: from.toISOString(), to: to.toISOString(), format: "csv" });
  return `/api/metrics/${encodeURIComponent(id)}/history?${q}`;
}

export function useAudit(filter: AuditFilter, enabled = true) {
  return useQuery({
    queryKey: keys.audit(filter),
    queryFn: async () =>
      unwrap(
        await api.GET("/api/audit", {
          params: {
            query: {
              action: filter.action || undefined,
              user: filter.user || undefined,
              limit: filter.limit ?? 200,
            },
          },
        }),
      ),
    enabled,
    refetchInterval: 15_000,
  });
}

export interface WriteRequest {
  metric: Metric;
  value: unknown;
}

/** Writes one metric (DCMD or NCMD) and refreshes it. */
export function useWriteMetric() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ metric, value }: WriteRequest) => {
      const metrics: MetricWrite[] = [{ name: metric.name, dataType: metric.data_type, value }];
      if (metric.device_id) {
        return unwrap(
          await api.POST("/api/devices/command", {
            body: {
              group_id: metric.group_id,
              node_id: metric.node_id,
              device_id: metric.device_id,
              metrics,
            },
          }),
        );
      }
      return unwrap(
        await api.POST("/api/nodes/command", {
          body: { group_id: metric.group_id, node_id: metric.node_id, metrics },
        }),
      );
    },
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ["audit"] });
    },
  });
}

export function useRebirth() {
  return useMutation({
    mutationFn: async (n: { group_id: string; node_id: string }) =>
      unwrap(await api.POST("/api/nodes/rebirth", { body: n })),
  });
}

export const useUsers = (enabled = true) =>
  useQuery({ queryKey: keys.users, queryFn: async () => unwrap(await api.GET("/api/users")), enabled });

export function useUserMutations() {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: keys.users });
  return {
    create: useMutation({
      mutationFn: async (u: { username: string; password: string; role: Role }) =>
        unwrap(await api.POST("/api/users", { body: u })),
      onSuccess: done,
    }),
    update: useMutation({
      mutationFn: async ({
        username,
        ...body
      }: {
        username: string;
        password?: string;
        role?: Role;
        disabled?: boolean;
      }) => unwrap(await api.PATCH("/api/users/{username}", { params: { path: { username } }, body })),
      onSuccess: done,
    }),
    remove: useMutation({
      mutationFn: async (username: string) => {
        const r = await api.DELETE("/api/users/{username}", { params: { path: { username } } });
        if (!r.response.ok) unwrap(r);
      },
      onSuccess: done,
    }),
  };
}
