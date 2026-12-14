import { Link } from "@tanstack/react-router";
import { ChevronRight, RefreshCw } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { useDevices, useMetrics, useNodes, useRebirth } from "@/api/queries";
import { errorMessage, useCan } from "@/auth/session";
import { MetricsTable } from "@/components/metrics-table";
import { EmptyState, ErrorState, PageHeader } from "@/components/page";
import { StatusBadge } from "@/components/status";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  AlertDialog,
  AlertDialogClose,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
  DialogFooter,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toast";
import { formatDateTime, formatRelative } from "@/lib/format";

export function Breadcrumbs({
  items,
}: {
  items: { label: string; to?: string; params?: Record<string, string> }[];
}) {
  return (
    <nav
      aria-label="breadcrumb"
      className="mb-1 flex flex-wrap items-center gap-1 text-xs text-muted-foreground"
    >
      {items.map((it, i) => (
        // biome-ignore lint/suspicious/noArrayIndexKey: breadcrumbs are positional
        <span key={`${it.label}-${i}`} className="flex items-center gap-1">
          {i > 0 && <ChevronRight className="size-3" />}
          {it.to ? (
            // biome-ignore lint/suspicious/noExplicitAny: typed routes accept string paths here
            <Link to={it.to as any} params={it.params as any} className="hover:text-foreground">
              {it.label}
            </Link>
          ) : (
            <span>{it.label}</span>
          )}
        </span>
      ))}
    </nav>
  );
}

export function RebirthButton({ group, node }: { group: string; node: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const rebirth = useRebirth();
  return (
    <>
      <Button variant="outline" size="sm" onClick={() => setOpen(true)}>
        <RefreshCw />
        {t("node.rebirth")}
      </Button>
      <AlertDialog open={open} onOpenChange={setOpen}>
        <AlertDialogContent>
          <AlertDialogTitle>{t("node.rebirth")}</AlertDialogTitle>
          <AlertDialogDescription>
            {t("node.rebirthConfirm", { node: `${group}/${node}` })}
          </AlertDialogDescription>
          <DialogFooter>
            <AlertDialogClose render={<Button variant="ghost">{t("common.cancel")}</Button>} />
            <Button
              disabled={rebirth.isPending}
              onClick={() =>
                rebirth.mutate(
                  { group_id: group, node_id: node },
                  {
                    onSuccess: () => {
                      toast(t("node.rebirthSent"), { type: "success", description: `${group}/${node}` });
                      setOpen(false);
                    },
                    onError: (e) => toast(t("common.error"), { type: "error", description: errorMessage(e) }),
                  },
                )
              }
            >
              {t("common.confirm")}
            </Button>
          </DialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}

export function NodePage({ group, node }: { group: string; node: string }) {
  const { t } = useTranslation();
  const canOperate = useCan("operator");
  const nodes = useNodes();
  const devices = useDevices();
  const metrics = useMetrics({ group, node, device: "" });
  const n = nodes.data?.find((x) => x.group_id === group && x.node_id === node);
  const ds = (devices.data ?? []).filter((d) => d.group_id === group && d.node_id === node);

  return (
    <>
      <PageHeader
        title={
          <span className="flex items-center gap-3">
            {node} {n && <StatusBadge status={n.status} />}
          </span>
        }
        subtitle={
          n &&
          `${t("node.birth")}: ${formatDateTime(n.birth_time)} · ${t("node.lastSeen")}: ${formatRelative(n.last_seen)}`
        }
        actions={canOperate && <RebirthButton group={group} node={node} />}
      >
        <Breadcrumbs items={[{ label: t("nav.overview"), to: "/" }, { label: group }, { label: node }]} />
      </PageHeader>

      <Card className="mb-6">
        <CardHeader>
          <CardTitle>{t("node.devices")}</CardTitle>
        </CardHeader>
        <CardContent>
          {devices.isLoading ? (
            <Skeleton className="h-16" />
          ) : ds.length === 0 ? (
            <EmptyState>{t("node.noDevices")}</EmptyState>
          ) : (
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
              {ds.map((d) => (
                <Link
                  key={d.id}
                  to="/nodes/$group/$node/devices/$device"
                  params={{ group, node, device: d.device_id }}
                  className="flex items-center justify-between gap-3 rounded-lg border p-3 transition-colors hover:border-primary"
                >
                  <div className="min-w-0">
                    <div className="truncate font-medium">{d.device_id}</div>
                    <div className="text-xs text-muted-foreground">
                      {t("node.metricsCount", { count: d.metric_ids?.length ?? 0 })} ·{" "}
                      {formatRelative(d.last_seen)}
                    </div>
                  </div>
                  <StatusBadge status={d.status} />
                </Link>
              ))}
            </div>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t("node.nodeMetrics")}</CardTitle>
        </CardHeader>
        <CardContent>
          {metrics.isError ? (
            <ErrorState error={metrics.error} onRetry={() => metrics.refetch()} />
          ) : metrics.data ? (
            <MetricsTable metrics={metrics.data} />
          ) : (
            <Skeleton className="h-40" />
          )}
        </CardContent>
      </Card>
    </>
  );
}
