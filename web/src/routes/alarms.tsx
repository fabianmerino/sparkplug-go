import { Bell, BellOff, Check, Pencil, Plus, Trash2 } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import {
  type Alarm,
  type AlarmRule,
  type AlarmRuleRequest,
  useAlarmMutations,
  useAlarmRules,
  useAlarmSummary,
  useAlarms,
} from "@/api/alarms";
import { useMetrics } from "@/api/queries";
import { errorMessage, useCan } from "@/auth/session";
import { ErrorState, PageHeader } from "@/components/page";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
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
import { Tooltip } from "@/components/ui/tooltip";
import { formatDateTime, formatValue } from "@/lib/format";

const THRESHOLD_OPS = [">", ">=", "<", "<="] as const;
const STATE_OPS = ["==", "!=", "bad_quality"] as const;

function SeverityBadge({ severity }: { severity: string }) {
  const { t } = useTranslation();
  return <Badge variant={severity === "critical" ? "bad" : "warn"}>{t(`alarms.severity.${severity}`)}</Badge>;
}

function Stat({
  label,
  value,
  tone,
  testId,
}: {
  label: string;
  value: number;
  tone?: string;
  testId: string;
}) {
  return (
    <Card>
      <CardContent className="pt-4">
        <div className="text-xs text-muted-foreground">{label}</div>
        <div className={`mt-1 text-2xl font-semibold tabular-nums ${tone ?? ""}`} data-testid={testId}>
          {value}
        </div>
      </CardContent>
    </Card>
  );
}

function AlarmsTable({ state }: { state: "open" | "all" }) {
  const { t } = useTranslation();
  const canAck = useCan("operator");
  const alarms = useAlarms(state);
  const { ack } = useAlarmMutations();
  if (alarms.isError) return <ErrorState error={alarms.error} onRetry={() => alarms.refetch()} />;
  if (!alarms.data) return <Skeleton className="h-32" />;
  if (alarms.data.length === 0) {
    return (
      <div className="flex flex-col items-center gap-2 py-10 text-sm text-muted-foreground">
        <BellOff className="size-6" />
        {state === "open" ? t("alarms.noOpen") : t("alarms.noHistory")}
      </div>
    );
  }
  return (
    <Table data-testid={`alarms-${state}`}>
      <THead>
        <TR className="hover:bg-transparent">
          <TH>{t("alarms.severityLabel")}</TH>
          <TH>{t("alarms.rule")}</TH>
          <TH>{t("alarms.metric")}</TH>
          <TH>{t("alarms.value")}</TH>
          <TH>{t("alarms.triggered")}</TH>
          <TH>{t("alarms.state")}</TH>
          <TH className="text-right">{t("common.actions")}</TH>
        </TR>
      </THead>
      <TBody>
        {alarms.data.map((a: Alarm) => (
          <TR key={a.id} data-testid="alarm-row">
            <TD>
              <SeverityBadge severity={a.severity} />
            </TD>
            <TD className="font-medium">
              {a.rule_name}
              <div className="text-xs font-normal text-muted-foreground">{a.message}</div>
            </TD>
            <TD className="font-mono text-xs">{a.metric}</TD>
            <TD className="tabular-nums">{formatValue(a.value ?? a.trigger_value)}</TD>
            <TD className="text-xs text-muted-foreground">{formatDateTime(a.triggered_at)}</TD>
            <TD>
              <div className="flex flex-wrap gap-1">
                <Badge variant={a.active ? "bad" : "ok"}>
                  {a.active ? t("alarms.active") : t("alarms.cleared")}
                </Badge>
                {a.acked && (
                  <Badge variant="secondary" title={a.acked_at ? formatDateTime(a.acked_at) : undefined}>
                    {t("alarms.ackedBy", { name: a.acked_by })}
                  </Badge>
                )}
              </div>
            </TD>
            <TD>
              <div className="flex justify-end">
                {!a.acked && canAck && (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={ack.isPending}
                    onClick={() =>
                      ack.mutate(a.id, {
                        onError: (e: Error) =>
                          toast(t("common.error"), { type: "error", description: errorMessage(e) }),
                      })
                    }
                  >
                    <Check />
                    {t("alarms.ack")}
                  </Button>
                )}
              </div>
            </TD>
          </TR>
        ))}
      </TBody>
    </Table>
  );
}

interface RuleForm {
  name: string;
  enabled: boolean;
  severity: "warning" | "critical";
  metricKey: string; // index into the metric list, or "" when keeping the rule's own
  kind: "threshold" | "state";
  op: string;
  value: string;
}

const emptyForm: RuleForm = {
  name: "",
  enabled: true,
  severity: "warning",
  metricKey: "",
  kind: "threshold",
  op: ">",
  value: "",
};

function RuleDialog({
  open,
  onOpenChange,
  rule,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  rule?: AlarmRule;
}) {
  const { t } = useTranslation();
  const { create, update } = useAlarmMutations();
  const metrics = useMetrics({}, open);
  const [form, setForm] = useState<RuleForm>(emptyForm);
  const [error, setError] = useState<string | null>(null);
  const [seeded, setSeeded] = useState<string | null>(null);

  // Seed the form when the dialog opens (for the rule being edited).
  const seed = open ? (rule?.id ?? "new") : null;
  if (seed !== seeded) {
    setSeeded(seed);
    setError(null);
    setForm(
      rule
        ? {
            name: rule.name,
            enabled: rule.enabled,
            severity: rule.severity,
            metricKey: `${rule.group_id}/${rule.node_id}/${rule.device_id ?? ""}/${rule.metric}`,
            kind: rule.kind,
            op: rule.op,
            value: rule.value === undefined || rule.value === null ? "" : String(rule.value),
          }
        : emptyForm,
    );
  }

  const options = new Map<string, string>();
  for (const m of metrics.data ?? []) {
    const key = `${m.group_id}/${m.node_id}/${m.device_id ?? ""}/${m.name}`;
    options.set(key, [m.group_id, m.node_id, m.device_id, m.name].filter(Boolean).join(" / "));
  }
  if (form.metricKey && !options.has(form.metricKey))
    options.set(form.metricKey, form.metricKey.replace(/\/+/g, " / "));
  const ops = form.kind === "threshold" ? THRESHOLD_OPS : STATE_OPS;
  const pending = create.isPending || update.isPending;

  const submit = () => {
    const [group_id, node_id, device_id, ...rest] = form.metricKey.split("/");
    const body: AlarmRuleRequest = {
      name: form.name,
      enabled: form.enabled,
      severity: form.severity,
      group_id,
      node_id,
      device_id,
      metric: rest.join("/"),
      kind: form.kind,
      op: form.op as AlarmRuleRequest["op"],
    };
    if (form.op !== "bad_quality") {
      body.value = form.kind === "threshold" ? Number(form.value) : parseState(form.value);
    }
    const done = {
      onSuccess: () => {
        toast(t("alarms.ruleSaved"), { type: "success" });
        onOpenChange(false);
      },
      onError: (e: Error) => setError(errorMessage(e)),
    };
    if (rule) update.mutate({ id: rule.id, body }, done);
    else create.mutate(body, done);
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogTitle>{rule ? t("alarms.editRule") : t("alarms.addRule")}</DialogTitle>
        <form
          className="grid gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <div className="grid gap-2">
            <Label htmlFor="r-name">{t("alarms.ruleName")}</Label>
            <Input
              id="r-name"
              required
              value={form.name}
              onChange={(e) => setForm({ ...form, name: e.target.value })}
            />
          </div>
          <div className="grid gap-2">
            <Label htmlFor="r-metric">{t("alarms.metric")}</Label>
            <NativeSelect
              id="r-metric"
              required
              value={form.metricKey}
              onChange={(e) => setForm({ ...form, metricKey: e.target.value })}
            >
              <option value="" disabled>
                {t("alarms.pickMetric")}
              </option>
              {[...options.entries()].map(([key, label]) => (
                <option key={key} value={key}>
                  {label}
                </option>
              ))}
            </NativeSelect>
          </div>
          <div className="grid grid-cols-2 gap-4">
            <div className="grid gap-2">
              <Label htmlFor="r-kind">{t("alarms.kind")}</Label>
              <NativeSelect
                id="r-kind"
                value={form.kind}
                onChange={(e) => {
                  const kind = e.target.value as RuleForm["kind"];
                  setForm({ ...form, kind, op: kind === "threshold" ? ">" : "==", value: "" });
                }}
              >
                <option value="threshold">{t("alarms.kinds.threshold")}</option>
                <option value="state">{t("alarms.kinds.state")}</option>
              </NativeSelect>
            </div>
            <div className="grid gap-2">
              <Label htmlFor="r-sev">{t("alarms.severityLabel")}</Label>
              <NativeSelect
                id="r-sev"
                value={form.severity}
                onChange={(e) => setForm({ ...form, severity: e.target.value as RuleForm["severity"] })}
              >
                <option value="warning">{t("alarms.severity.warning")}</option>
                <option value="critical">{t("alarms.severity.critical")}</option>
              </NativeSelect>
            </div>
            <div className="grid gap-2">
              <Label htmlFor="r-op">{t("alarms.operator")}</Label>
              <NativeSelect
                id="r-op"
                value={form.op}
                onChange={(e) => setForm({ ...form, op: e.target.value })}
              >
                {ops.map((o) => (
                  <option key={o} value={o}>
                    {o === "bad_quality" ? t("alarms.badQuality") : o}
                  </option>
                ))}
              </NativeSelect>
            </div>
            {form.op !== "bad_quality" && (
              <div className="grid gap-2">
                <Label htmlFor="r-value">{t("alarms.threshold")}</Label>
                <Input
                  id="r-value"
                  required
                  type={form.kind === "threshold" ? "number" : "text"}
                  step="any"
                  value={form.value}
                  onChange={(e) => setForm({ ...form, value: e.target.value })}
                />
              </div>
            )}
          </div>
          <label className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              checked={form.enabled}
              onChange={(e) => setForm({ ...form, enabled: e.target.checked })}
            />
            {t("alarms.enabled")}
          </label>
          {error && (
            <p role="alert" className="text-sm text-destructive">
              {error}
            </p>
          )}
          <DialogFooter>
            <Button type="submit" disabled={pending || !form.metricKey}>
              {t("common.save")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

/** State rules compare against numbers, booleans or text as typed. */
function parseState(s: string): unknown {
  const v = s.trim();
  if (v === "true") return true;
  if (v === "false") return false;
  if (v !== "" && !Number.isNaN(Number(v))) return Number(v);
  return v;
}

function describe(r: AlarmRule, t: (k: string) => string): string {
  if (r.op === "bad_quality") return t("alarms.badQuality");
  return `${r.op} ${String(r.value)}`;
}

function RulesTable() {
  const { t } = useTranslation();
  const rules = useAlarmRules();
  const { remove, update } = useAlarmMutations();
  const [dialog, setDialog] = useState<{ open: boolean; rule?: AlarmRule }>({ open: false });
  const [deleting, setDeleting] = useState<AlarmRule | null>(null);
  const fail = (e: Error) => toast(t("common.error"), { type: "error", description: errorMessage(e) });
  const toggle = (r: AlarmRule) =>
    update.mutate(
      {
        id: r.id,
        body: {
          name: r.name,
          enabled: !r.enabled,
          severity: r.severity,
          group_id: r.group_id,
          node_id: r.node_id,
          device_id: r.device_id,
          metric: r.metric,
          kind: r.kind,
          op: r.op,
          value: r.value,
        },
      },
      { onError: fail },
    );

  return (
    <>
      <div className="mb-3 flex justify-end">
        <Button size="sm" onClick={() => setDialog({ open: true })} data-testid="add-rule">
          <Plus />
          {t("alarms.addRule")}
        </Button>
      </div>
      {rules.isError ? (
        <ErrorState error={rules.error} onRetry={() => rules.refetch()} />
      ) : !rules.data ? (
        <Skeleton className="h-32" />
      ) : rules.data.length === 0 ? (
        <p className="py-10 text-center text-sm text-muted-foreground">{t("alarms.noRules")}</p>
      ) : (
        <Table data-testid="rules-table">
          <THead>
            <TR className="hover:bg-transparent">
              <TH>{t("alarms.ruleName")}</TH>
              <TH>{t("alarms.metric")}</TH>
              <TH>{t("alarms.condition")}</TH>
              <TH>{t("alarms.severityLabel")}</TH>
              <TH>{t("alarms.enabled")}</TH>
              <TH className="text-right">{t("common.actions")}</TH>
            </TR>
          </THead>
          <TBody>
            {rules.data.map((r) => (
              <TR key={r.id}>
                <TD className="font-medium">{r.name}</TD>
                <TD className="font-mono text-xs">
                  {[r.group_id, r.node_id, r.device_id, r.metric].filter(Boolean).join("/")}
                </TD>
                <TD className="font-mono text-xs">{describe(r, t)}</TD>
                <TD>
                  <SeverityBadge severity={r.severity} />
                </TD>
                <TD>
                  <input
                    type="checkbox"
                    aria-label={t("alarms.enabled")}
                    checked={r.enabled}
                    onChange={() => toggle(r)}
                  />
                </TD>
                <TD>
                  <div className="flex justify-end gap-1">
                    <Tooltip content={t("common.edit")}>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        aria-label={t("common.edit")}
                        onClick={() => setDialog({ open: true, rule: r })}
                      >
                        <Pencil />
                      </Button>
                    </Tooltip>
                    <Tooltip content={t("common.delete")}>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        aria-label={t("common.delete")}
                        onClick={() => setDeleting(r)}
                      >
                        <Trash2 />
                      </Button>
                    </Tooltip>
                  </div>
                </TD>
              </TR>
            ))}
          </TBody>
        </Table>
      )}
      <RuleDialog
        open={dialog.open}
        rule={dialog.rule}
        onOpenChange={(o) => setDialog({ ...dialog, open: o })}
      />
      <AlertDialog open={!!deleting} onOpenChange={(o) => !o && setDeleting(null)}>
        <AlertDialogContent>
          <AlertDialogTitle>{t("common.delete")}</AlertDialogTitle>
          <AlertDialogDescription>
            {t("alarms.deleteConfirm", { name: deleting?.name })}
          </AlertDialogDescription>
          <DialogFooter>
            <AlertDialogClose render={<Button variant="ghost">{t("common.cancel")}</Button>} />
            <Button
              variant="destructive"
              onClick={() =>
                deleting && remove.mutate(deleting.id, { onSuccess: () => setDeleting(null), onError: fail })
              }
            >
              {t("common.delete")}
            </Button>
          </DialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}

export function AlarmsPage() {
  const { t } = useTranslation();
  const isAdmin = useCan("admin");
  const summary = useAlarmSummary();
  const s = summary.data;
  return (
    <>
      <PageHeader title={t("alarms.title")} subtitle={t("alarms.subtitle")} />
      {summary.isError ? (
        <ErrorState error={summary.error} onRetry={() => summary.refetch()} />
      ) : (
        <>
          <div className="mb-6 grid grid-cols-1 gap-4 sm:grid-cols-3">
            <Stat
              testId="stat-active"
              label={t("alarms.stats.active")}
              value={s?.active ?? 0}
              tone={s?.active ? "text-bad" : ""}
            />
            <Stat
              testId="stat-unacked"
              label={t("alarms.stats.unacked")}
              value={s?.unacked ?? 0}
              tone={s?.unacked ? "text-warn" : ""}
            />
            <Stat
              testId="stat-critical"
              label={t("alarms.stats.critical")}
              value={s?.critical ?? 0}
              tone={s?.critical ? "text-bad" : ""}
            />
          </div>
          <Tabs defaultValue="open">
            <TabsList>
              <TabsTab value="open">
                <Bell className="size-4" />
                {t("alarms.tabOpen")}
              </TabsTab>
              <TabsTab value="history">{t("alarms.tabHistory")}</TabsTab>
              <TabsTab value="rules">{t("alarms.tabRules")}</TabsTab>
            </TabsList>
            <TabsPanel value="open" className="mt-4" data-testid="panel-open">
              <Card>
                <CardContent className="pt-4">
                  <AlarmsTable state="open" />
                </CardContent>
              </Card>
            </TabsPanel>
            <TabsPanel value="history" className="mt-4" data-testid="panel-history">
              <Card>
                <CardContent className="pt-4">
                  <AlarmsTable state="all" />
                </CardContent>
              </Card>
            </TabsPanel>
            <TabsPanel value="rules" className="mt-4" data-testid="panel-rules">
              <Card>
                <CardContent className="pt-4">{isAdmin ? <RulesTable /> : <ReadOnlyRules />}</CardContent>
              </Card>
            </TabsPanel>
          </Tabs>
        </>
      )}
    </>
  );
}

function ReadOnlyRules() {
  const { t } = useTranslation();
  const rules = useAlarmRules();
  if (rules.isError) return <ErrorState error={rules.error} onRetry={() => rules.refetch()} />;
  if (!rules.data) return <Skeleton className="h-32" />;
  if (rules.data.length === 0)
    return <p className="py-10 text-center text-sm text-muted-foreground">{t("alarms.noRules")}</p>;
  return (
    <Table data-testid="rules-table">
      <THead>
        <TR className="hover:bg-transparent">
          <TH>{t("alarms.ruleName")}</TH>
          <TH>{t("alarms.metric")}</TH>
          <TH>{t("alarms.condition")}</TH>
          <TH>{t("alarms.severityLabel")}</TH>
        </TR>
      </THead>
      <TBody>
        {rules.data.map((r) => (
          <TR key={r.id}>
            <TD className="font-medium">{r.name}</TD>
            <TD className="font-mono text-xs">
              {[r.group_id, r.node_id, r.device_id, r.metric].filter(Boolean).join("/")}
            </TD>
            <TD className="font-mono text-xs">{describe(r, t)}</TD>
            <TD>
              <SeverityBadge severity={r.severity} />
            </TD>
          </TR>
        ))}
      </TBody>
    </Table>
  );
}
