import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { AuditEntry } from "@/api/client";
import { useAudit } from "@/api/queries";
import { useCan } from "@/auth/session";
import { ErrorState, PageHeader } from "@/components/page";
import { StatusDot } from "@/components/status";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent } from "@/components/ui/card";
import { NativeSelect } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/components/ui/table";
import { Tabs, TabsList, TabsPanel, TabsTab } from "@/components/ui/tabs";
import { formatDateTime } from "@/lib/format";
import { useLive } from "@/live/provider";

const ACTIONS = ["", "command.", "rebirth.", "auth.", "user.", "config.", "alarm."] as const;

function details(e: AuditEntry): string {
  if (!e.details) return "";
  if (Array.isArray(e.details)) {
    return (e.details as { name?: string; value?: unknown }[])
      .map((d) => `${d.name} = ${JSON.stringify(d.value)}`)
      .join(", ");
  }
  return JSON.stringify(e.details);
}

export function AuditTable({ action, compact = false }: { action?: string; compact?: boolean }) {
  const { t } = useTranslation();
  const audit = useAudit({ action });
  if (audit.isError) return <ErrorState error={audit.error} onRetry={() => audit.refetch()} />;
  if (!audit.data) return <Skeleton className="h-40" />;
  return (
    <Table data-testid="audit-table">
      <THead>
        <TR className="hover:bg-transparent">
          <TH>{t("events.time")}</TH>
          <TH>{t("events.user")}</TH>
          <TH>{t("events.action")}</TH>
          <TH>{t("events.target")}</TH>
          {!compact && <TH>{t("events.details")}</TH>}
          <TH>{t("events.result")}</TH>
        </TR>
      </THead>
      <TBody>
        {audit.data.map((e) => (
          <TR key={e.id}>
            <TD className="text-xs whitespace-nowrap text-muted-foreground">{formatDateTime(e.time)}</TD>
            <TD className="whitespace-nowrap">
              {e.username}
              {e.source && <span className="ml-1 text-xs text-muted-foreground">({e.source})</span>}
            </TD>
            <TD className="font-mono text-xs">{e.action}</TD>
            <TD className="font-mono text-xs">{e.target}</TD>
            {!compact && (
              <TD className="max-w-xs truncate font-mono text-xs" title={details(e)}>
                {details(e)}
              </TD>
            )}
            <TD>
              {e.success ? (
                <Badge variant="ok">{t("events.ok")}</Badge>
              ) : (
                <Badge variant="bad" title={e.error}>
                  {t("events.failed")}
                </Badge>
              )}
              {!e.success && e.error && (
                <div className="mt-1 max-w-xs truncate text-xs text-bad" title={e.error}>
                  {e.error}
                </div>
              )}
            </TD>
          </TR>
        ))}
        {audit.data.length === 0 && (
          <TR>
            <TD colSpan={6} className="py-8 text-center text-muted-foreground">
              {t("common.noData")}
            </TD>
          </TR>
        )}
      </TBody>
    </Table>
  );
}

export function EventsPage() {
  const { t } = useTranslation();
  const admin = useCan("admin");
  const { events } = useLive();
  const [action, setAction] = useState("");
  return (
    <>
      <PageHeader title={t("events.title")} />
      <Tabs defaultValue="live">
        <TabsList>
          <TabsTab value="live">{t("events.live")}</TabsTab>
          <TabsTab value="audit">{t("events.audit")}</TabsTab>
        </TabsList>
        <TabsPanel value="live" className="mt-4">
          <Card>
            <CardContent className="pt-4">
              {events.length === 0 ? (
                <p className="py-8 text-center text-sm text-muted-foreground">{t("events.noLive")}</p>
              ) : (
                <Table data-testid="live-events">
                  <THead>
                    <TR className="hover:bg-transparent">
                      <TH>{t("events.time")}</TH>
                      <TH>{t("events.target")}</TH>
                      <TH>{t("events.result")}</TH>
                    </TR>
                  </THead>
                  <TBody>
                    {events.map((e) => (
                      <TR key={e.id}>
                        <TD className="text-xs whitespace-nowrap text-muted-foreground">
                          {formatDateTime(e.at)}
                        </TD>
                        <TD className="font-mono text-xs">{e.name}</TD>
                        <TD className="flex items-center gap-2">
                          <StatusDot status={e.status} /> {t(`status.${e.status}`)}
                        </TD>
                      </TR>
                    ))}
                  </TBody>
                </Table>
              )}
            </CardContent>
          </Card>
        </TabsPanel>
        <TabsPanel value="audit" className="mt-4">
          <Card>
            <CardContent className="pt-4">
              {!admin ? (
                <p className="py-8 text-center text-sm text-muted-foreground">{t("events.adminOnly")}</p>
              ) : (
                <>
                  <div className="mb-3 flex items-center gap-2 text-sm">
                    <span className="text-muted-foreground">{t("events.filterAction")}</span>
                    <NativeSelect
                      value={action}
                      onChange={(e) => setAction(e.target.value)}
                      aria-label={t("events.filterAction")}
                    >
                      {ACTIONS.map((a) => (
                        <option key={a} value={a}>
                          {t(`events.actions.${a || "all"}` as "events.actions.all")}
                        </option>
                      ))}
                    </NativeSelect>
                  </div>
                  <AuditTable action={action} />
                </>
              )}
            </CardContent>
          </Card>
        </TabsPanel>
      </Tabs>
    </>
  );
}
