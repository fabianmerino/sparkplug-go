import { useTranslation } from "react-i18next";
import { useDevices, useMetrics } from "@/api/queries";
import { MetricsTable } from "@/components/metrics-table";
import { ErrorState, PageHeader } from "@/components/page";
import { StatusBadge } from "@/components/status";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDateTime, formatRelative } from "@/lib/format";
import { Breadcrumbs } from "./node";

export function DevicePage({ group, node, device }: { group: string; node: string; device: string }) {
  const { t } = useTranslation();
  const devices = useDevices();
  const metrics = useMetrics({ group, node, device });
  const d = devices.data?.find((x) => x.group_id === group && x.node_id === node && x.device_id === device);
  return (
    <>
      <PageHeader
        title={
          <span className="flex items-center gap-3">
            {device} {d && <StatusBadge status={d.status} />}
          </span>
        }
        subtitle={
          d &&
          `${t("node.birth")}: ${formatDateTime(d.birth_time)} · ${t("node.lastSeen")}: ${formatRelative(d.last_seen)}`
        }
      >
        <Breadcrumbs
          items={[
            { label: t("nav.overview"), to: "/" },
            { label: group },
            { label: node, to: "/nodes/$group/$node", params: { group, node } },
            { label: device },
          ]}
        />
      </PageHeader>
      <Card>
        <CardContent className="pt-4">
          {metrics.isError ? (
            <ErrorState error={metrics.error} onRetry={() => metrics.refetch()} />
          ) : metrics.data ? (
            <MetricsTable metrics={metrics.data} />
          ) : (
            <Skeleton className="h-64" />
          )}
        </CardContent>
      </Card>
    </>
  );
}
