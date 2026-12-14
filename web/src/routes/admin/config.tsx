import { useQueryClient } from "@tanstack/react-query";
import { Download, History, Pencil, RefreshCw, RotateCcw, Upload } from "lucide-react";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { api, unwrap } from "@/api/client";
import {
  type ConfigSetting,
  type DriverConfig,
  exportSettings,
  useChangelog,
  useConfigServerStatus,
  useDriverConfigs,
  useSettingMutations,
  useSettings,
} from "@/api/configserver";
import { useInfo } from "@/api/queries";
import { errorMessage } from "@/auth/session";
import { EmptyState, ErrorState, PageHeader } from "@/components/page";
import { StatusBadge } from "@/components/status";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  AlertDialog,
  AlertDialogClose,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
  Dialog,
  DialogContent,
  DialogFooter,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input, Label, NativeSelect } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/components/ui/table";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@/components/ui/tabs";
import { toast } from "@/components/ui/toast";
import { formatDateTime } from "@/lib/format";

function show(v: unknown): string {
  if (v === null || v === undefined) return "—";
  return typeof v === "object" ? JSON.stringify(v) : String(v);
}

/** Converts the edited text back to the setting's type. */
function parseSetting(s: ConfigSetting, raw: string): unknown {
  switch (s.type) {
    case "int":
    case "port": {
      const n = Number(raw);
      if (raw.trim() === "" || !Number.isInteger(n)) throw new Error("integer");
      return n;
    }
    case "float": {
      const n = Number(raw.replace(",", "."));
      if (raw.trim() === "" || !Number.isFinite(n)) throw new Error("number");
      return n;
    }
    case "bool":
      return raw === "true";
    case "json":
    case "array":
      return JSON.parse(raw);
    default:
      return raw;
  }
}

function EditDialog({ setting, onClose }: { setting: ConfigSetting | null; onClose: () => void }) {
  const { t } = useTranslation();
  const { update } = useSettingMutations();
  const [raw, setRaw] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [lastKey, setLastKey] = useState<string | null>(null);
  if (setting && setting.key !== lastKey) {
    setLastKey(setting.key);
    setRaw(
      setting.is_secret
        ? ""
        : typeof setting.value === "object"
          ? JSON.stringify(setting.value, null, 2)
          : String(setting.value ?? ""),
    );
    setError(null);
  }
  const multiline = setting?.type === "json" || setting?.type === "array";
  return (
    <Dialog open={!!setting} onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        {setting && (
          <>
            <DialogTitle>{t("config.editTitle", { key: setting.key })}</DialogTitle>
            <p className="text-sm text-muted-foreground">{setting.description}</p>
            <form
              className="grid gap-4"
              onSubmit={(e) => {
                e.preventDefault();
                let value: unknown;
                try {
                  value = parseSetting(setting, raw);
                } catch (err) {
                  setError(err instanceof Error ? err.message : String(err));
                  return;
                }
                update.mutate(
                  { key: setting.key, value },
                  {
                    onSuccess: () => {
                      toast(t("config.saved"), { type: "success", description: t("config.savedNotApplied") });
                      onClose();
                    },
                    onError: (err) => setError(errorMessage(err)),
                  },
                );
              }}
            >
              <div className="grid gap-2">
                <Label htmlFor="cfg-value">{t("config.value")}</Label>
                {setting.type === "bool" ? (
                  <NativeSelect id="cfg-value" value={raw} onChange={(e) => setRaw(e.target.value)}>
                    <option value="true">true</option>
                    <option value="false">false</option>
                  </NativeSelect>
                ) : setting.type === "select" && setting.validation?.options ? (
                  <NativeSelect id="cfg-value" value={raw} onChange={(e) => setRaw(e.target.value)}>
                    {setting.validation.options.map((o) => (
                      <option key={o} value={o}>
                        {o}
                      </option>
                    ))}
                  </NativeSelect>
                ) : multiline ? (
                  <textarea
                    id="cfg-value"
                    className="min-h-32 rounded-lg border bg-background p-2 font-mono text-sm"
                    value={raw}
                    onChange={(e) => setRaw(e.target.value)}
                  />
                ) : (
                  <Input
                    id="cfg-value"
                    type={setting.is_secret ? "password" : "text"}
                    autoComplete="off"
                    value={raw}
                    onChange={(e) => setRaw(e.target.value)}
                  />
                )}
              </div>
              {error && (
                <p role="alert" className="text-sm text-destructive">
                  {error}
                </p>
              )}
              <DialogFooter>
                <Button type="button" variant="ghost" onClick={onClose}>
                  {t("common.cancel")}
                </Button>
                <Button type="submit" disabled={update.isPending}>
                  {t("common.save")}
                </Button>
              </DialogFooter>
            </form>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}

function ChangelogDialog({ settingKey, onClose }: { settingKey: string | null; onClose: () => void }) {
  const { t } = useTranslation();
  const log = useChangelog(settingKey);
  return (
    <Dialog open={!!settingKey} onOpenChange={(o) => !o && onClose()}>
      <DialogContent>
        <DialogTitle>
          {t("config.history")}: {settingKey}
        </DialogTitle>
        {log.isError ? (
          <ErrorState error={log.error} />
        ) : !log.data ? (
          <Skeleton className="h-24" />
        ) : log.data.length === 0 ? (
          <EmptyState>{t("config.noChanges")}</EmptyState>
        ) : (
          <ul className="grid max-h-80 gap-2 overflow-auto text-sm" data-testid="changelog">
            {log.data.map((c) => (
              <li key={c.id} className="rounded-lg border p-2">
                <div className="text-xs text-muted-foreground">
                  {formatDateTime(c.changed_at)} · {c.changed_by} · {c.change_type}
                </div>
                <div className="font-mono">
                  {show(c.old_value)} → {show(c.new_value)}
                </div>
              </li>
            ))}
          </ul>
        )}
      </DialogContent>
    </Dialog>
  );
}

function ServerTab() {
  const { t } = useTranslation();
  const status = useConfigServerStatus();
  const usable = !!status.data?.configured && !!status.data.reachable;
  const settings = useSettings(usable);
  const { reset, reload, importAll } = useSettingMutations();
  const [editing, setEditing] = useState<ConfigSetting | null>(null);
  const [history, setHistory] = useState<string | null>(null);
  const [resetting, setResetting] = useState<ConfigSetting | null>(null);
  const [pendingImport, setPendingImport] = useState<Record<string, unknown> | null>(null);
  const file = useRef<HTMLInputElement>(null);
  const fail = (e: Error) => toast(t("common.error"), { type: "error", description: errorMessage(e) });

  if (!status.data) return <Skeleton className="h-32" />;
  if (!status.data.configured) return <EmptyState>{t("config.unavailable")}</EmptyState>;
  if (!status.data.reachable)
    return <ErrorState error={t("config.unreachable")} onRetry={() => status.refetch()} />;

  const result = reload.data;
  return (
    <div className="grid gap-4">
      <div className="flex flex-wrap items-center gap-2">
        <Button
          size="sm"
          onClick={() =>
            reload.mutate(undefined, {
              onSuccess: (r) =>
                toast(r.success ? t("config.reloadOk") : t("config.reloadPartial"), {
                  type: r.success ? "success" : "info",
                  description: r.message,
                }),
              onError: fail,
            })
          }
          disabled={reload.isPending}
        >
          <RefreshCw />
          {t("config.reload")}
        </Button>
        <Button
          size="sm"
          variant="outline"
          onClick={async () => {
            try {
              const data = await exportSettings();
              const url = URL.createObjectURL(
                new Blob([JSON.stringify(data, null, 2)], { type: "application/json" }),
              );
              const a = document.createElement("a");
              a.href = url;
              a.download = "sparkplug-config.json";
              a.click();
              URL.revokeObjectURL(url);
            } catch (e) {
              fail(e as Error);
            }
          }}
        >
          <Download />
          {t("config.export")}
        </Button>
        <Button size="sm" variant="outline" onClick={() => file.current?.click()}>
          <Upload />
          {t("config.import")}
        </Button>
        <input
          ref={file}
          type="file"
          accept="application/json,.json"
          className="hidden"
          data-testid="import-file"
          onChange={async (e) => {
            const f = e.target.files?.[0];
            e.target.value = "";
            if (!f) return;
            try {
              const data = JSON.parse(await f.text());
              if (typeof data !== "object" || data === null || Array.isArray(data)) throw new Error();
              setPendingImport(data);
            } catch {
              toast(t("common.error"), { type: "error", description: t("config.importInvalid") });
            }
          }}
        />
        <span className="text-xs text-muted-foreground">{t("config.reloadHint")}</span>
      </div>

      {result && (
        <Card data-testid="reload-result">
          <CardContent className="grid gap-1 pt-4 text-sm">
            <div className="flex items-center gap-2">
              <Badge variant={result.success ? "ok" : "warn"}>
                {result.success ? t("config.reloadOk") : t("config.reloadPartial")}
              </Badge>
              <span>{result.message}</span>
            </div>
            {result.components?.length ? (
              <div className="text-xs text-muted-foreground">{result.components.join(", ")}</div>
            ) : null}
            {[...(result.errors ?? []), ...(result.warnings ?? [])].map((m) => (
              <div key={m} className="text-xs text-muted-foreground">
                {m}
              </div>
            ))}
          </CardContent>
        </Card>
      )}

      <Card>
        <CardContent className="pt-4">
          {settings.isError ? (
            <ErrorState error={settings.error} onRetry={() => settings.refetch()} />
          ) : !settings.data ? (
            <Skeleton className="h-40" />
          ) : (
            <Table data-testid="settings-table">
              <THead>
                <TR className="hover:bg-transparent">
                  <TH>{t("config.key")}</TH>
                  <TH>{t("config.value")}</TH>
                  <TH>{t("config.version")}</TH>
                  <TH>{t("config.updated")}</TH>
                  <TH className="text-right">{t("common.actions")}</TH>
                </TR>
              </THead>
              <TBody>
                {settings.data.map((s) => (
                  <TR key={s.key}>
                    <TD>
                      <div className="font-medium">{s.key}</div>
                      <div className="text-xs text-muted-foreground">{s.description}</div>
                    </TD>
                    <TD className="font-mono text-sm">
                      {s.is_secret ? <Badge variant="secondary">{t("config.secret")}</Badge> : show(s.value)}
                    </TD>
                    <TD>{s.version}</TD>
                    <TD className="text-xs text-muted-foreground">
                      {formatDateTime(s.updated_at)}
                      <br />
                      {s.updated_by}
                    </TD>
                    <TD>
                      <div className="flex justify-end gap-1">
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          aria-label={t("config.history")}
                          onClick={() => setHistory(s.key)}
                        >
                          <History />
                        </Button>
                        {s.is_read_only ? (
                          <Badge variant="idle">{t("config.readOnly")}</Badge>
                        ) : (
                          <>
                            <Button
                              size="icon-sm"
                              variant="ghost"
                              aria-label={t("config.edit")}
                              onClick={() => setEditing(s)}
                            >
                              <Pencil />
                            </Button>
                            <Button
                              size="icon-sm"
                              variant="ghost"
                              aria-label={t("config.reset")}
                              onClick={() => setResetting(s)}
                            >
                              <RotateCcw />
                            </Button>
                          </>
                        )}
                      </div>
                    </TD>
                  </TR>
                ))}
              </TBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <EditDialog setting={editing} onClose={() => setEditing(null)} />
      <ChangelogDialog settingKey={history} onClose={() => setHistory(null)} />
      <AlertDialog open={!!resetting} onOpenChange={(o) => !o && setResetting(null)}>
        <AlertDialogContent>
          <AlertDialogTitle>{t("config.reset")}</AlertDialogTitle>
          <AlertDialogDescription>{t("config.resetConfirm", { key: resetting?.key })}</AlertDialogDescription>
          <DialogFooter>
            <AlertDialogClose render={<Button variant="ghost">{t("common.cancel")}</Button>} />
            <Button
              onClick={() =>
                resetting &&
                reset.mutate(resetting.key, { onSuccess: () => setResetting(null), onError: fail })
              }
            >
              {t("common.confirm")}
            </Button>
          </DialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog open={!!pendingImport} onOpenChange={(o) => !o && setPendingImport(null)}>
        <AlertDialogContent>
          <AlertDialogTitle>{t("config.import")}</AlertDialogTitle>
          <AlertDialogDescription>
            {t("config.importConfirm", { count: Object.keys(pendingImport ?? {}).length })}
          </AlertDialogDescription>
          <DialogFooter>
            <AlertDialogClose render={<Button variant="ghost">{t("common.cancel")}</Button>} />
            <Button
              onClick={() =>
                pendingImport &&
                importAll.mutate(pendingImport, {
                  onSuccess: () => {
                    toast(t("config.imported"), { type: "success" });
                    setPendingImport(null);
                  },
                  onError: (e) => {
                    setPendingImport(null);
                    fail(e);
                  },
                })
              }
            >
              {t("common.confirm")}
            </Button>
          </DialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

type Outcome =
  { kind: "waiting" } | { kind: "applied" } | { kind: "rejected"; reason: string } | { kind: "timeout" };

function DriverCard({ d }: { d: DriverConfig }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [draft, setDraft] = useState<string | null>(null);
  const [confirm, setConfirm] = useState(false);
  const [outcome, setOutcome] = useState<Outcome | null>(null);
  const text = draft ?? d.content ?? "";
  const dirty = draft !== null && draft !== d.content;

  async function apply() {
    setConfirm(false);
    const before = d.revision ?? 0;
    setOutcome({ kind: "waiting" });
    try {
      unwrap(
        await api.POST("/api/nodes/command", {
          body: {
            group_id: d.group,
            node_id: d.node,
            metrics: [{ name: `Drivers/${d.name}/Config`, dataType: "String", value: text }],
          },
        }),
      );
    } catch (e) {
      setOutcome({ kind: "rejected", reason: errorMessage(e) });
      return;
    }
    // The Edge Node answers by republishing ConfigRevision/ConfigResult.
    for (let i = 0; i < 20; i++) {
      await new Promise((r) => setTimeout(r, 750));
      const list = await qc.fetchQuery({ queryKey: ["drivers"], staleTime: 0 }).catch(() => undefined);
      const cur = (list as DriverConfig[] | undefined)?.find(
        (x) => x.group === d.group && x.node === d.node && x.name === d.name,
      );
      if (cur && (cur.revision ?? 0) > before) {
        if (cur.result?.startsWith("rejected")) {
          setOutcome({ kind: "rejected", reason: cur.result.replace(/^rejected:\s*/, "") });
        } else {
          setOutcome({ kind: "applied" });
          setDraft(null);
        }
        return;
      }
    }
    setOutcome({ kind: "timeout" });
  }

  return (
    <Card data-testid={`driver-${d.name}`}>
      <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
        <div>
          <CardTitle className="font-mono text-base">{d.name}</CardTitle>
          <div className="text-xs text-muted-foreground">
            {t("config.drivers.node")}: {d.group}/{d.node} · {d.type}
          </div>
        </div>
        <div className="flex items-center gap-2">
          {d.status && (
            <StatusBadge
              status={d.status === "RUNNING" ? "ONLINE" : d.status === "DEGRADED" ? "STALE" : "OFFLINE"}
            />
          )}
          <span className="text-xs text-muted-foreground">{d.status}</span>
        </div>
      </CardHeader>
      <CardContent className="grid gap-3">
        {d.lastError && (
          <p className="rounded-lg bg-bad/10 p-2 font-mono text-xs text-bad" data-testid="driver-error">
            {d.lastError}
          </p>
        )}
        <div className="text-xs text-muted-foreground">
          {t("config.drivers.file")}: <span className="font-mono">{d.hash}</span> ·{" "}
          {t("config.drivers.revision")}: {d.revision ?? 0}
          {d.result ? ` · ${t("config.drivers.result")}: ${d.result}` : ""}
        </div>
        <textarea
          aria-label={`${t("config.drivers.file")} ${d.name}`}
          className="min-h-48 rounded-lg border bg-background p-2 font-mono text-xs disabled:opacity-70"
          spellCheck={false}
          value={text}
          readOnly={!d.writable}
          onChange={(e) => setDraft(e.target.value)}
        />
        {!d.writable ? (
          <p className="text-xs text-muted-foreground">{t("config.drivers.readOnlyHint")}</p>
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <Button
              size="sm"
              disabled={!dirty || outcome?.kind === "waiting"}
              onClick={() => setConfirm(true)}
            >
              {t("config.drivers.save")}
            </Button>
            <Button size="sm" variant="ghost" disabled={!dirty} onClick={() => setDraft(null)}>
              {t("config.drivers.discard")}
            </Button>
            {dirty && <Badge variant="warn">{t("config.drivers.unsaved")}</Badge>}
            {outcome?.kind === "waiting" && <span className="text-xs">{t("config.drivers.sent")}</span>}
            {outcome?.kind === "applied" && <Badge variant="ok">{t("config.drivers.applied")}</Badge>}
            {outcome?.kind === "timeout" && <Badge variant="warn">{t("config.drivers.timeout")}</Badge>}
            {outcome?.kind === "rejected" && (
              <span role="alert" className="text-xs text-destructive">
                {t("config.drivers.rejected")}: {outcome.reason}
              </span>
            )}
          </div>
        )}
      </CardContent>
      <AlertDialog open={confirm} onOpenChange={setConfirm}>
        <AlertDialogContent>
          <AlertDialogTitle>{t("config.drivers.confirmTitle", { name: d.name })}</AlertDialogTitle>
          <AlertDialogDescription>{t("config.drivers.confirmBody")}</AlertDialogDescription>
          <DialogFooter>
            <AlertDialogClose render={<Button variant="ghost">{t("common.cancel")}</Button>} />
            <Button onClick={apply}>{t("common.confirm")}</Button>
          </DialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}

function DriversTab() {
  const { t } = useTranslation();
  const drivers = useDriverConfigs();
  if (drivers.isError) return <ErrorState error={drivers.error} onRetry={() => drivers.refetch()} />;
  if (!drivers.data) return <Skeleton className="h-40" />;
  const withConfig = drivers.data.filter((d) => d.content !== undefined);
  if (withConfig.length === 0) return <EmptyState>{t("config.drivers.none")}</EmptyState>;
  return (
    <div className="grid gap-4 lg:grid-cols-2">
      {withConfig.map((d) => (
        <DriverCard key={`${d.group}/${d.node}/${d.name}`} d={d} />
      ))}
    </div>
  );
}

export function ConfigPage() {
  const { t } = useTranslation();
  const info = useInfo();
  return (
    <>
      <PageHeader title={t("config.title")} />
      <Tabs defaultValue={info.data?.config_server === false ? "drivers" : "server"}>
        <TabsList>
          <TabsTab value="server">{t("config.tabServer")}</TabsTab>
          <TabsTab value="drivers">{t("config.tabDrivers")}</TabsTab>
        </TabsList>
        <TabsPanel value="server" className="mt-4">
          <ServerTab />
        </TabsPanel>
        <TabsPanel value="drivers" className="mt-4">
          <DriversTab />
        </TabsPanel>
      </Tabs>
    </>
  );
}
