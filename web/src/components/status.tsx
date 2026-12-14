import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";

type Status = "ONLINE" | "OFFLINE" | "STALE" | "GOOD" | "BAD" | string;

const variant = (s: Status) =>
  s === "ONLINE" || s === "GOOD" ? "ok" : s === "STALE" ? "warn" : s === "BAD" ? "bad" : "idle";

const dot: Record<string, string> = {
  ok: "bg-ok",
  warn: "bg-warn",
  bad: "bg-bad",
  idle: "bg-idle",
};

export function StatusBadge({ status }: { status: Status }) {
  const { t } = useTranslation();
  const v = variant(status);
  return (
    <Badge variant={v} data-status={status}>
      <span className={`size-1.5 rounded-full ${dot[v]}`} aria-hidden />
      {t(`status.${status}`, { defaultValue: status })}
    </Badge>
  );
}

export function StatusDot({ status, className = "" }: { status: Status; className?: string }) {
  return (
    <span className={`inline-block size-2 rounded-full ${dot[variant(status)]} ${className}`} aria-hidden />
  );
}
