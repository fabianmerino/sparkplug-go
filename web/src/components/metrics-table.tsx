import { Link } from "@tanstack/react-router";
import {
  type ColumnDef,
  flexRender,
  getCoreRowModel,
  getFilteredRowModel,
  getSortedRowModel,
  type SortingState,
  useReactTable,
} from "@tanstack/react-table";
import { ArrowDown, ArrowUp, LineChart, Lock, Search } from "lucide-react";
import { useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import type { Metric } from "@/api/client";
import { useCan } from "@/auth/session";
import { Sparkline } from "@/components/sparkline";
import { StatusBadge } from "@/components/status";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Table, TBody, TD, TH, THead, TR } from "@/components/ui/table";
import { Tooltip } from "@/components/ui/tooltip";
import { WriteButton } from "@/components/write-dialog";
import { formatRelative, formatValue } from "@/lib/format";

/** Live table of metrics with filter, sorting, sparklines and writes. */
export function MetricsTable({ metrics }: { metrics: Metric[] }) {
  const { t } = useTranslation();
  const canWrite = useCan("operator");
  const [filter, setFilter] = useState("");
  const [writableOnly, setWritableOnly] = useState(false);
  const [sorting, setSorting] = useState<SortingState>([{ id: "name", desc: false }]);

  const data = useMemo(
    () => (writableOnly ? metrics.filter((m) => m.writable) : metrics),
    [metrics, writableOnly],
  );

  const columns = useMemo<ColumnDef<Metric>[]>(
    () => [
      {
        id: "name",
        accessorKey: "name",
        header: t("metric.name"),
        cell: ({ row }) => (
          <div className="min-w-0">
            <Link
              to="/metrics/$metricId"
              params={{ metricId: row.original.id }}
              className="font-medium hover:text-primary hover:underline"
            >
              {row.original.name}
            </Link>
            {row.original.description && (
              <div className="truncate text-xs text-muted-foreground">{row.original.description}</div>
            )}
          </div>
        ),
      },
      {
        id: "value",
        accessorFn: (m) => (typeof m.value === "number" ? m.value : String(m.value ?? "")),
        header: t("metric.value"),
        sortingFn: "basic",
        cell: ({ row }) => (
          <span
            className={`tabular font-mono ${row.original.quality !== "GOOD" ? "text-muted-foreground line-through decoration-warn/60" : ""}`}
            data-testid={`value-${row.original.name}`}
          >
            {formatValue(row.original.value, row.original.data_type)}
            {row.original.unit && (
              <span className="ml-1 text-xs text-muted-foreground">{row.original.unit}</span>
            )}
          </span>
        ),
      },
      {
        id: "trend",
        header: "",
        enableSorting: false,
        cell: ({ row }) => <Sparkline metricId={row.original.id} />,
      },
      {
        id: "quality",
        accessorKey: "quality",
        header: t("metric.quality"),
        cell: ({ row }) => <StatusBadge status={row.original.quality} />,
      },
      {
        id: "type",
        accessorKey: "data_type",
        header: t("metric.type"),
        cell: (c) => <span className="text-xs text-muted-foreground">{c.getValue<string>()}</span>,
      },
      {
        id: "updated",
        accessorKey: "timestamp",
        header: t("metric.updated"),
        cell: (c) => (
          <span className="text-xs whitespace-nowrap text-muted-foreground">
            {formatRelative(c.getValue<string>())}
          </span>
        ),
      },
      {
        id: "actions",
        header: "",
        enableSorting: false,
        cell: ({ row }) => (
          <div className="flex items-center justify-end gap-2">
            <Tooltip content={t("metric.trend")}>
              <Link
                to="/metrics/$metricId"
                params={{ metricId: row.original.id }}
                className="rounded-md p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground"
                aria-label={t("metric.trend")}
              >
                <LineChart className="size-4" />
              </Link>
            </Tooltip>
            {row.original.writable ? (
              canWrite ? (
                <WriteButton metric={row.original} />
              ) : (
                <Badge variant="secondary">{t("metric.writable")}</Badge>
              )
            ) : (
              <Tooltip content={t("metric.readOnly")}>
                <span className="p-1.5 text-muted-foreground/50" role="img" aria-label={t("metric.readOnly")}>
                  <Lock className="size-3.5" />
                </span>
              </Tooltip>
            )}
          </div>
        ),
      },
    ],
    [t, canWrite],
  );

  const table = useReactTable({
    data,
    columns,
    state: { sorting, globalFilter: filter },
    onSortingChange: setSorting,
    onGlobalFilterChange: setFilter,
    globalFilterFn: (row, _id, value: string) => {
      const v = value.toLowerCase();
      return (
        row.original.name.toLowerCase().includes(v) ||
        (row.original.description ?? "").toLowerCase().includes(v)
      );
    },
    getCoreRowModel: getCoreRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    getRowId: (m) => m.id,
  });

  return (
    <div className="grid gap-3">
      <div className="flex flex-wrap items-center gap-3">
        <div className="relative w-full max-w-xs">
          <Search className="pointer-events-none absolute top-2.5 left-2.5 size-4 text-muted-foreground" />
          <Input
            className="pl-8"
            placeholder={t("device.filter")}
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            aria-label={t("device.filter")}
          />
        </div>
        <label className="flex items-center gap-2 text-sm text-muted-foreground">
          <input
            type="checkbox"
            checked={writableOnly}
            onChange={(e) => setWritableOnly(e.target.checked)}
            className="accent-primary"
          />
          {t("device.onlyWritable")}
        </label>
        <span className="ml-auto text-xs text-muted-foreground">
          {table.getRowModel().rows.length} / {metrics.length}
        </span>
      </div>
      <Table data-testid="metrics-table">
        <THead>
          {table.getHeaderGroups().map((hg) => (
            <TR key={hg.id} className="hover:bg-transparent">
              {hg.headers.map((h) => (
                <TH
                  key={h.id}
                  aria-sort={
                    h.column.getIsSorted() === "asc"
                      ? "ascending"
                      : h.column.getIsSorted() === "desc"
                        ? "descending"
                        : undefined
                  }
                >
                  {h.column.getCanSort() ? (
                    <button
                      type="button"
                      className="inline-flex items-center gap-1 hover:text-foreground"
                      onClick={h.column.getToggleSortingHandler()}
                    >
                      {flexRender(h.column.columnDef.header, h.getContext())}
                      {h.column.getIsSorted() === "asc" && <ArrowUp className="size-3" />}
                      {h.column.getIsSorted() === "desc" && <ArrowDown className="size-3" />}
                    </button>
                  ) : (
                    flexRender(h.column.columnDef.header, h.getContext())
                  )}
                </TH>
              ))}
            </TR>
          ))}
        </THead>
        <TBody>
          {table.getRowModel().rows.map((row) => (
            <TR key={row.id} data-metric={row.original.name}>
              {row.getVisibleCells().map((cell) => (
                <TD key={cell.id}>{flexRender(cell.column.columnDef.cell, cell.getContext())}</TD>
              ))}
            </TR>
          ))}
          {table.getRowModel().rows.length === 0 && (
            <TR>
              <TD colSpan={columns.length} className="py-8 text-center text-muted-foreground">
                {t("common.noData")}
              </TD>
            </TR>
          )}
        </TBody>
      </Table>
    </div>
  );
}
