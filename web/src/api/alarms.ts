import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, type Schemas, unwrap } from "./client";

export type Alarm = Schemas["Alarm"];
export type AlarmRule = Schemas["AlarmRule"];
export type AlarmRuleRequest = Schemas["AlarmRuleRequest"];

const POLL_MS = 4_000;

export const alarmKeys = {
  all: ["alarms"] as const,
  list: (state: "open" | "all") => ["alarms", "list", state] as const,
  summary: ["alarms", "summary"] as const,
  rules: ["alarms", "rules"] as const,
};

/** Counts of open alarms; polled, since alarms have no live channel. Disabled
 * engines answer 404, which is treated as "no alarms". */
export const useAlarmSummary = (enabled = true) =>
  useQuery({
    queryKey: alarmKeys.summary,
    queryFn: async () => unwrap(await api.GET("/api/alarms/summary")),
    refetchInterval: POLL_MS,
    enabled,
    retry: false,
  });

export const useAlarms = (state: "open" | "all") =>
  useQuery({
    queryKey: alarmKeys.list(state),
    queryFn: async () => unwrap(await api.GET("/api/alarms", { params: { query: { state, limit: 500 } } })),
    refetchInterval: POLL_MS,
    retry: false,
  });

export const useAlarmRules = () =>
  useQuery({
    queryKey: alarmKeys.rules,
    queryFn: async () => unwrap(await api.GET("/api/alarm-rules")),
    retry: false,
  });

export function useAlarmMutations() {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: alarmKeys.all });
  return {
    ack: useMutation({
      mutationFn: async (id: string) =>
        unwrap(await api.POST("/api/alarms/{alarmID}/ack", { params: { path: { alarmID: id } } })),
      onSuccess: done,
    }),
    create: useMutation({
      mutationFn: async (body: AlarmRuleRequest) => unwrap(await api.POST("/api/alarm-rules", { body })),
      onSuccess: done,
    }),
    update: useMutation({
      mutationFn: async ({ id, body }: { id: string; body: AlarmRuleRequest }) =>
        unwrap(await api.PUT("/api/alarm-rules/{ruleID}", { params: { path: { ruleID: id } }, body })),
      onSuccess: done,
    }),
    remove: useMutation({
      mutationFn: async (id: string) =>
        unwrap(await api.DELETE("/api/alarm-rules/{ruleID}", { params: { path: { ruleID: id } } })),
      onSuccess: done,
    }),
  };
}
