import { Link } from "@tanstack/react-router";
import { Boxes, Cpu, Gauge, Server } from "lucide-react";
import type * as React from "react";
import { useTranslation } from "react-i18next";
import type { Node } from "@/api/client";
import { useDevices, useHost, useNodes, useSummary } from "@/api/queries";
import { EmptyState, ErrorState, PageHeader } from "@/components/page";
import { StatusBadge, StatusDot } from "@/components/status";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TBody, TD, TH, THead, TR } from "@/components/ui/table";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useLive } from "@/live/provider";

function Kpi({
  icon,
  label,
  value,
  detail,
}: {
  icon: React.ReactNode;
  label: string;
  value?: number;
  detail?: React.ReactNode;
}) {
  return (
    <Card>
      <CardContent className="flex items-start gap-4 pt-4">
        <div className="rounded-lg bg-primary/10 p-2 text-primary [&_svg]:size-5">{icon}</div>
        <div className="min-w-0">
          <div className="text-xs text-muted-foreground">{label}</div>
          <div className="tabular text-2xl font-semibold">
            {value ?? <Skeleton className="mt-1 h-7 w-12" />}
          </div>
          {detail && <div className="mt-0.5 text-xs text-muted-foreground">{detail}</div>}
        </div>
      </CardContent>
    </Card>
  );
}

export function OverviewPage() {
  const { t } = useTranslation();
  const summary = useSummary();
  const host = useHost();
  const nodes = useNodes();
  const devices = useDevices();
  const { events } = useLive();
  const s = summary.data;

  const devicesOf = (n: Node) =>
    (devices.data ?? []).filter((d) => d.group_id === n.group_id && d.node_id === n.node_id);
  const sorted = [...(nodes.data ?? [])].sort((a, b) =>
    `${a.group_id}/${a.node_id}`.localeCompare(`${b.group_id}/${b.node_id}`),
  );

  return (
    <>
      <PageHeader
        title={t("overview.title")}
        subtitle={s ? `${t("overview.groups")}: ${s.groups.join(", ") || "—"}` : undefined}
      />
      {summary.isError && <ErrorState error={summary.error} onRetry={() => summary.refetch()} />}
      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Kpi
          icon={<Server />}
          label={t("overview.nodes")}
          value={s?.nodes.total}
          detail={
            s &&
            `${s.nodes.online} ${t("overview.online")} · ${s.nodes.offline + s.nodes.stale} ${t("status.OFFLINE").toLowerCase()}`
          }
        />
        <Kpi
          icon={<Cpu />}
          label={t("overview.devices")}
          value={s?.devices.total}
          detail={s && `${s.devices.online} ${t("overview.online")}`}
        />
        <Kpi
          icon={<Gauge />}
          label={t("overview.metrics")}
          value={s?.metrics.total}
          detail={
            s && `${s.metrics.writable} ${t("overview.writable")} · ${s.metrics.stale} ${t("overview.stale")}`
          }
        />
        <Card>
          <CardContent className="grid gap-1 pt-4 text-xs">
            <div className="mb-1 flex items-center gap-2 text-sm font-medium">
              <Boxes className="size-4 text-primary" />
              {t("overview.host")}
            </div>
            <div className="flex justify-between gap-2">
              <span className="text-muted-foreground">{t("overview.hostId")}</span>
              <span className="truncate font-mono">{host.data?.host_app_id}</span>
            </div>
            <div className="flex justify-between gap-2">
              <span className="text-muted-foreground">{t("overview.broker")}</span>
              <span className="flex items-center gap-1.5 truncate font-mono">
                <StatusDot status={host.data?.mqtt_connected ? "ONLINE" : "OFFLINE"} />
                {host.data?.broker_url}
              </span>
            </div>
            <div className="flex justify-between gap-2">
              <span className="text-muted-foreground">{t("overview.uptime")}</span>
              <span>{formatDateTime(host.data?.started_at)}</span>
            </div>
          </CardContent>
        </Card>
      </div>

      <div className="mt-6 grid gap-6 xl:grid-cols-3">
        <Card className="xl:col-span-2">
          <CardHeader>
            <CardTitle>{t("overview.nodeList")}</CardTitle>
          </CardHeader>
          <CardContent>
            {nodes.isError ? (
              <ErrorState error={nodes.error} onRetry={() => nodes.refetch()} />
            ) : nodes.isLoading ? (
              <Skeleton className="h-24" />
            ) : sorted.length === 0 ? (
              <EmptyState>{t("overview.noNodes")}</EmptyState>
            ) : (
              <Table data-testid="nodes-table">
                <THead>
                  <TR className="hover:bg-transparent">
                    <TH>{t("node.title")}</TH>
                    <TH>{t("node.group")}</TH>
                    <TH>{t("node.devices")}</TH>
                    <TH>{t("metric.quality")}</TH>
                    <TH>{t("node.lastSeen")}</TH>
                  </TR>
                </THead>
                <TBody>
                  {sorted.map((n) => {
                    const ds = devicesOf(n);
                    return (
                      <TR key={n.id}>
                        <TD>
                          <Link
                            to="/nodes/$group/$node"
                            params={{ group: n.group_id, node: n.node_id }}
                            className="font-medium hover:text-primary hover:underline"
                          >
                            {n.node_id}
                          </Link>
                        </TD>
                        <TD className="text-muted-foreground">{n.group_id}</TD>
                        <TD>
                          <div className="flex flex-wrap gap-1.5">
                            {ds.map((d) => (
                              <Link
                                key={d.id}
                                to="/nodes/$group/$node/devices/$device"
                                params={{ group: n.group_id, node: n.node_id, device: d.device_id }}
                                className="inline-flex items-center gap-1.5 rounded-md border px-1.5 py-0.5 text-xs hover:border-primary"
                              >
                                <StatusDot status={d.status} />
                                {d.device_id}
                              </Link>
                            ))}
                          </div>
                        </TD>
                        <TD>
                          <StatusBadge status={n.status} />
                        </TD>
                        <TD className="text-xs whitespace-nowrap text-muted-foreground">
                          {formatRelative(n.last_seen)}
                        </TD>
                      </TR>
                    );
                  })}
                </TBody>
              </Table>
            )}
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>{t("overview.recentEvents")}</CardTitle>
            <Link to="/events" className="text-xs text-primary hover:underline">
              {t("nav.events")} →
            </Link>
          </CardHeader>
          <CardContent>
            {events.length === 0 ? (
              <p className="py-6 text-center text-sm text-muted-foreground">{t("events.noLive")}</p>
            ) : (
              <ul className="grid gap-2" data-testid="recent-events">
                {events.slice(0, 8).map((e) => (
                  <li key={e.id} className="flex items-center gap-2 text-sm">
                    <StatusDot status={e.status} />
                    <span className="min-w-0 flex-1 truncate">
                      <span className="font-medium">{e.name}</span>{" "}
                      <span className="text-muted-foreground">
                        {t("events.became", { status: t(`status.${e.status}`) })}
                      </span>
                    </span>
                    <span className="text-xs whitespace-nowrap text-muted-foreground">
                      {formatRelative(e.at)}
                    </span>
                  </li>
                ))}
              </ul>
            )}
          </CardContent>
        </Card>
      </div>
    </>
  );
}
