import { PencilLine } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import type { Metric } from "@/api/client";
import { useWriteMetric } from "@/api/queries";
import { errorMessage } from "@/auth/session";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogTitle } from "@/components/ui/dialog";
import { Input, Label } from "@/components/ui/input";
import { toast } from "@/components/ui/toast";
import { formatValue, parseWriteValue } from "@/lib/format";

/** Button + dialog that writes a new value to a writable metric. */
export function WriteButton({ metric }: { metric: Metric }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [input, setInput] = useState("");
  const [error, setError] = useState<string | null>(null);
  const write = useWriteMetric();
  const isBool = metric.data_type === "Boolean";
  const target = [metric.group_id, metric.node_id, metric.device_id].filter(Boolean).join("/");

  const onOpenChange = (o: boolean) => {
    setOpen(o);
    if (o) {
      setInput(metric.value === null || metric.value === undefined ? "" : String(metric.value));
      setError(null);
    }
  };

  const submit = (raw: string) => {
    const parsed = parseWriteValue(raw, metric.data_type);
    if ("error" in parsed) {
      setError(t("metric.invalidNumber"));
      return;
    }
    write.mutate(
      { metric, value: parsed.value },
      {
        onSuccess: () => {
          toast(t("metric.written"), {
            type: "success",
            description: `${metric.name} ← ${formatValue(parsed.value, metric.data_type)}`,
          });
          setOpen(false);
        },
        onError: (e) => setError(errorMessage(e)),
      },
    );
  };

  return (
    <>
      <Button
        size="sm"
        variant="outline"
        onClick={() => onOpenChange(true)}
        aria-label={t("metric.writeTitle", { name: metric.name })}
      >
        <PencilLine />
        {t("metric.write")}
      </Button>
      <Dialog open={open} onOpenChange={onOpenChange}>
        <DialogContent>
          <DialogTitle>{t("metric.writeTitle", { name: metric.name })}</DialogTitle>
          <DialogDescription>
            {t("metric.writeConfirm", { cmd: metric.device_id ? "DCMD" : "NCMD", target })}
          </DialogDescription>
          <div className="grid gap-1 text-sm">
            <span className="text-muted-foreground">{t("metric.currentValue")}</span>
            <span className="tabular font-mono">
              {formatValue(metric.value, metric.data_type)} {metric.unit}
              <span className="ml-2 text-xs text-muted-foreground">{metric.data_type}</span>
            </span>
          </div>
          <form
            className="grid gap-4"
            onSubmit={(e) => {
              e.preventDefault();
              submit(input);
            }}
          >
            {isBool ? (
              <div className="flex gap-2">
                <Button
                  type="button"
                  variant="outline"
                  className="flex-1"
                  disabled={write.isPending}
                  onClick={() => submit("false")}
                >
                  false
                </Button>
                <Button
                  type="button"
                  className="flex-1"
                  disabled={write.isPending}
                  onClick={() => submit("true")}
                >
                  true
                </Button>
              </div>
            ) : (
              <div className="grid gap-2">
                <Label htmlFor="write-value">{t("metric.newValue")}</Label>
                <Input
                  id="write-value"
                  autoFocus
                  value={input}
                  inputMode={metric.data_type === "String" ? "text" : "decimal"}
                  onChange={(e) => {
                    setInput(e.target.value);
                    setError(null);
                  }}
                  aria-invalid={!!error}
                />
              </div>
            )}
            {error && (
              <p role="alert" className="text-sm text-destructive">
                {error}
              </p>
            )}
            {!isBool && (
              <DialogFooter>
                <Button type="button" variant="ghost" onClick={() => setOpen(false)}>
                  {t("common.cancel")}
                </Button>
                <Button type="submit" disabled={write.isPending}>
                  {t("metric.write")}
                </Button>
              </DialogFooter>
            )}
          </form>
        </DialogContent>
      </Dialog>
    </>
  );
}
