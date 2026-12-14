import { Download } from "lucide-react";
import { useMemo, useState, useSyncExternalStore } from "react";
import { useTranslation } from "react-i18next";
import type { Series } from "@/api/client";
import { historyCsvUrl, useHistory, useHost, useMetric } from "@/api/queries";
import { useCan } from "@/auth/session";
import { ErrorState, PageHeader } from "@/components/page";
import { StatusBadge } from "@/components/status";
import { TrendChart, type TrendData } from "@/components/trend-chart";
import { Badge } from "@/components/ui/badge";
import { buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { WriteButton } from "@/components/write-dialog";
import { formatDateTime, formatValue, isNumericType } from "@/lib/format";
import { cn } from "@/lib/utils";
import { liveStore } from "@/live/store";
import { Breadcrumbs } from "./node";

const RANGES = [
  { key: "live", ms: 0 },
  { key: "1h", ms: 3_600_000 },
  { key: "6h", ms: 6 * 3_600_000 },
  { key: "24h", ms: 24 * 3_600_000 },
  { key: "7d", ms: 7 * 24 * 3_600_000 },
  { key: "custom", ms: -1 },
] as const;
type RangeKey = (typeof RANGES)[number]["key"];

/** Converts a history answer to chart columns. */
export function seriesToTrend(s: Series, stepped: boolean): TrendData {
  if (s.downsampled && s.buckets) {
    return {
      t: s.buckets.map((b) => Date.parse(b.t) / 1000),
      v: s.buckets.map((b) => b.avg),
      min: s.buckets.map((b) => b.min),
      max: s.buckets.map((b) => b.max),
      stepped,
    };
  }
  return {
    t: s.points.map((p) => Date.parse(p.t) / 1000),
    v: s.points.map((p) => (p.gap ? null : (p.v ?? null))),
    stepped,
  };
}

const toLocalInput = (d: Date) =>
  new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16);

function LiveTrend({ id, stepped, unit }: { id: string; stepped: boolean; unit?: string }) {
  const version = useSyncExternalStore(liveStore.subscribe, liveStore.getVersion);
  // biome-ignore lint/correctness/useExhaustiveDependencies: version drives refreshes of the live buffer
  const data = useMemo<TrendData>(() => {
    const samples = liveStore.trend(id);
    return { t: samples.map((s) => s.t / 1000), v: samples.map((s) => s.v), stepped };
  }, [id, version, stepped]);
  return <TrendChart data={data} unit={unit} />;
}

export function MetricPage({ metricId }: { metricId: string }) {
  const { t } = useTranslation();
  const metric = useMetric(metricId);
  const host = useHost();
  const canWrite = useCan("operator");
  const [range, setRange] = useState<RangeKey>("1h");
  const [custom, setCustom] = useState(() => ({ from: new Date(Date.now() - 3_600_000), to: new Date() }));
  const [anchor, setAnchor] = useState(() => Date.now());
  const m = metric.data;
  const numeric = !!m && (isNumericType(m.data_type) || m.data_type === "Boolean");
  const stepped =
    m?.data_type === "Boolean" ||
    (!!m && m.data_type.startsWith("Int")) ||
    (!!m && m.data_type.startsWith("UInt"));
  const historyEnabled = host.data?.history_enabled !== false;

  const { from, to } = useMemo(() => {
    if (range === "custom") return custom;
    const r = RANGES.find((x) => x.key === range)!;
    return { from: new Date(anchor - Math.max(r.ms, 0)), to: new Date(anchor) };
  }, [range, custom, anchor]);

  const history = useHistory(metricId, from, to, range !== "live" && historyEnabled && numeric);
  const trend = useMemo(
    () => (history.data ? seriesToTrend(history.data, stepped) : null),
    [history.data, stepped],
  );

  if (metric.isError) return <ErrorState error={metric.error} onRetry={() => metric.refetch()} />;
  if (!m) return <Skeleton className="h-96" />;

  return (
    <>
      <PageHeader
        title={
          <span className="flex flex-wrap items-center gap-3">
            {m.name} <StatusBadge status={m.quality} />
            {m.writable && <Badge variant="secondary">{t("metric.writable")}</Badge>}
          </span>
        }
        subtitle={m.description}
        actions={m.writable && canWrite && <WriteButton metric={m} />}
      >
        <Breadcrumbs
          items={[
            { label: t("nav.overview"), to: "/" },
            { label: m.node_id, to: "/nodes/$group/$node", params: { group: m.group_id, node: m.node_id } },
            ...(m.device_id
              ? [
                  {
                    label: m.device_id,
                    to: "/nodes/$group/$node/devices/$device",
                    params: { group: m.group_id, node: m.node_id, device: m.device_id },
                  },
                ]
              : []),
            { label: m.name },
          ]}
        />
      </PageHeader>

      <div className="mb-6 grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
        <Card>
          <CardContent className="pt-4">
            <div className="text-xs text-muted-foreground">{t("metric.value")}</div>
            <div className="tabular truncate font-mono text-2xl font-semibold" data-testid="metric-value">
              {formatValue(m.value, m.data_type)}
              {m.unit && <span className="ml-1 text-sm text-muted-foreground">{m.unit}</span>}
            </div>
          </CardContent>
        </Card>
        <Card>
          <CardContent className="pt-4 text-sm">
            <div className="text-xs text-muted-foreground">{t("metric.type")}</div>
            <div className="font-medium">{m.data_type}</div>
          </CardContent>
        </Card>
        <Card>
          <CardContent className="pt-4 text-sm">
            <div className="text-xs text-muted-foreground">{t("metric.updated")}</div>
            <div className="font-medium">{formatDateTime(m.timestamp)}</div>
          </CardContent>
        </Card>
        <Card>
          <CardContent className="pt-4 text-sm">
            <div className="text-xs text-muted-foreground">Sparkplug</div>
            <div className="truncate font-mono text-xs">
              {m.group_id}/{m.node_id}
              {m.device_id && `/${m.device_id}`}
            </div>
          </CardContent>
        </Card>
      </div>

      {numeric && (
        <Card>
          <CardHeader className="flex-wrap">
            <CardTitle>{t("metric.history")}</CardTitle>
            <div className="flex flex-wrap items-center gap-2">
              <fieldset
                className="inline-flex rounded-lg border-0 bg-muted p-1"
                aria-label={t("metric.range")}
              >
                {RANGES.map((r) => (
                  <button
                    key={r.key}
                    type="button"
                    aria-pressed={range === r.key}
                    disabled={r.key !== "live" && !historyEnabled}
                    onClick={() => {
                      setRange(r.key);
                      setAnchor(Date.now());
                    }}
                    className={cn(
                      "rounded-md px-2.5 py-1 text-xs font-medium text-muted-foreground transition-colors disabled:opacity-40",
                      range === r.key && "bg-background text-foreground shadow-sm",
                    )}
                  >
                    {r.key === "live" ? "15m" : r.key === "custom" ? t("metric.custom") : r.key}
                  </button>
                ))}
              </fieldset>
              {range !== "live" && historyEnabled && (
                <a
                  href={historyCsvUrl(metricId, from, to)}
                  className={buttonVariants({ variant: "outline", size: "sm" })}
                  download
                >
                  <Download />
                  {t("metric.exportCsv")}
                </a>
              )}
            </div>
          </CardHeader>
          <CardContent>
            {range === "custom" && (
              <div className="mb-3 flex flex-wrap items-center gap-2 text-sm">
                <span className="text-muted-foreground">{t("metric.from")}</span>
                <Input
                  type="datetime-local"
                  className="w-auto"
                  value={toLocalInput(custom.from)}
                  onChange={(e) => e.target.value && setCustom({ ...custom, from: new Date(e.target.value) })}
                />
                <span className="text-muted-foreground">{t("metric.to")}</span>
                <Input
                  type="datetime-local"
                  className="w-auto"
                  value={toLocalInput(custom.to)}
                  onChange={(e) => e.target.value && setCustom({ ...custom, to: new Date(e.target.value) })}
                />
              </div>
            )}
            {range === "live" ? (
              <>
                <LiveTrend id={metricId} stepped={stepped} unit={m.unit} />
                <p className="mt-2 text-xs text-muted-foreground">{t("metric.live15")}</p>
              </>
            ) : !historyEnabled ? (
              <p className="py-10 text-center text-sm text-muted-foreground">{t("metric.historyDisabled")}</p>
            ) : history.isError ? (
              <ErrorState error={history.error} onRetry={() => history.refetch()} />
            ) : !trend ? (
              <Skeleton className="h-[280px]" />
            ) : trend.t.length === 0 ? (
              <p className="py-10 text-center text-sm text-muted-foreground">{t("metric.noHistory")}</p>
            ) : (
              <>
                <TrendChart data={trend} unit={m.unit} />
                <p className="mt-2 text-xs text-muted-foreground" data-testid="history-info">
                  {history.data?.downsampled
                    ? t("metric.downsampled", {
                        total: history.data.total,
                        buckets: history.data.buckets?.length ?? 0,
                      })
                    : t("metric.samples", { total: history.data?.total ?? 0 })}
                </p>
              </>
            )}
          </CardContent>
        </Card>
      )}
    </>
  );
}
