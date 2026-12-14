import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, configServer, unwrap } from "./client";

export interface ConfigSetting {
  key: string;
  value: unknown;
  type: string;
  category: string;
  description: string;
  version: number;
  updated_at: string;
  updated_by: string;
  is_secret: boolean;
  is_read_only: boolean;
  validation?: { options?: string[]; min?: number; max?: number };
}

export interface ConfigChange {
  id: string;
  setting_key: string;
  old_value: unknown;
  new_value: unknown;
  changed_by: string;
  changed_at: string;
  change_type: string;
}

export interface ReloadResult {
  success: boolean;
  message: string;
  reloaded_at: string;
  errors?: string[];
  warnings?: string[];
  components?: string[];
}

export interface ServerStatus {
  configured: boolean;
  reachable: boolean;
}

const k = {
  status: ["config-server", "status"] as const,
  settings: ["config-server", "settings"] as const,
  changelog: (key: string) => ["config-server", "changelog", key] as const,
};

export const useConfigServerStatus = () =>
  useQuery({
    queryKey: k.status,
    queryFn: async () => {
      const r = await fetch("/api/config-server/status", { credentials: "same-origin" });
      return (await r.json()) as ServerStatus;
    },
    refetchInterval: 15_000,
  });

export const useSettings = (enabled: boolean) =>
  useQuery({
    queryKey: k.settings,
    enabled,
    queryFn: async () => (await configServer<{ settings: ConfigSetting[] }>("GET", "settings")).settings,
  });

export const useChangelog = (key: string | null) =>
  useQuery({
    queryKey: k.changelog(key ?? ""),
    enabled: !!key,
    queryFn: () => configServer<ConfigChange[]>("GET", `settings/${encodeURIComponent(key ?? "")}/changelog`),
  });

export function useSettingMutations() {
  const qc = useQueryClient();
  const refresh = () => qc.invalidateQueries({ queryKey: ["config-server"] });
  return {
    update: useMutation({
      mutationFn: (v: { key: string; value: unknown }) =>
        configServer("PUT", `settings/${encodeURIComponent(v.key)}`, { value: v.value }),
      onSuccess: refresh,
    }),
    reset: useMutation({
      mutationFn: (key: string) => configServer("POST", `settings/${encodeURIComponent(key)}/reset`),
      onSuccess: refresh,
    }),
    reload: useMutation({
      mutationFn: () => configServer<ReloadResult>("POST", "reload", { keys: [] }),
      onSuccess: refresh,
    }),
    importAll: useMutation({
      mutationFn: (data: unknown) => configServer("POST", "import", data),
      onSuccess: refresh,
    }),
  };
}

export const exportSettings = () => configServer<Record<string, unknown>>("GET", "export");

/** Driver configuration published by an Edge Node (Drivers/<name>/*). */
export interface DriverConfig {
  group: string;
  node: string;
  name: string;
  type?: string;
  status?: string;
  connected?: boolean;
  lastError?: string;
  content?: string;
  hash?: string;
  revision?: number;
  result?: string;
  writable: boolean;
  metricId?: string;
}

/** Collects the driver metrics of every node into one record per driver. */
export function useDriverConfigs() {
  return useQuery({
    queryKey: ["drivers"],
    refetchInterval: 5_000,
    queryFn: async () => {
      const metrics = unwrap(await api.GET("/api/metrics", { params: { query: { q: "Drivers/" } } }));
      const out = new Map<string, DriverConfig>();
      for (const m of metrics) {
        if (m.device_id || !m.name.startsWith("Drivers/")) continue;
        const rest = m.name.slice("Drivers/".length);
        const slash = rest.lastIndexOf("/");
        if (slash < 0) continue;
        const name = rest.slice(0, slash);
        const field = rest.slice(slash + 1);
        const id = `${m.group_id}/${m.node_id}/${name}`;
        const d = out.get(id) ?? { group: m.group_id, node: m.node_id, name, writable: false };
        const v = m.value;
        switch (field) {
          case "Type":
            d.type = String(v ?? "");
            break;
          case "Status":
            d.status = String(v ?? "");
            break;
          case "Connected":
            d.connected = v === true;
            break;
          case "LastError":
            d.lastError = String(v ?? "");
            break;
          case "Config":
            d.content = String(v ?? "");
            d.writable = !!m.writable;
            d.metricId = m.id;
            break;
          case "ConfigHash":
            d.hash = String(v ?? "");
            break;
          case "ConfigRevision":
            d.revision = Number(v ?? 0);
            break;
          case "ConfigResult":
            d.result = String(v ?? "");
            break;
        }
        out.set(id, d);
      }
      return [...out.values()].sort((a, b) => `${a.node}/${a.name}`.localeCompare(`${b.node}/${b.name}`));
    },
  });
}
