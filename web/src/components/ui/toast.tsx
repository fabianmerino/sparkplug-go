import { Toast } from "@base-ui/react/toast";
import { X } from "lucide-react";
import { cn } from "@/lib/utils";

export const toastManager = Toast.createToastManager();

type Kind = "success" | "error" | "info";

/** Shows a toast from anywhere (no hook needed). */
export function toast(title: string, opts: { description?: string; type?: Kind } = {}) {
  toastManager.add({
    title,
    description: opts.description,
    type: opts.type ?? "info",
    timeout: opts.type === "error" ? 8000 : 4000,
  });
}

function ToastList() {
  const { toasts } = Toast.useToastManager();
  return toasts.map((t) => (
    <Toast.Root
      key={t.id}
      toast={t}
      className={cn(
        "relative flex w-full items-start gap-3 rounded-lg border bg-popover p-3 pr-8 text-popover-foreground shadow-lg transition-all duration-200 data-ending-style:translate-x-full data-ending-style:opacity-0 data-starting-style:translate-y-2 data-starting-style:opacity-0",
        "data-[type=success]:border-l-4 data-[type=success]:border-l-ok data-[type=error]:border-l-4 data-[type=error]:border-l-bad",
      )}
    >
      <Toast.Content className="flex min-w-0 flex-1 flex-col gap-0.5">
        <Toast.Title className="text-sm font-medium" />
        <Toast.Description className="text-xs break-words text-muted-foreground" />
      </Toast.Content>
      <Toast.Close aria-label="Close" className="absolute top-2 right-2 opacity-60 hover:opacity-100">
        <X className="size-4" />
      </Toast.Close>
    </Toast.Root>
  ));
}

export function Toaster() {
  return (
    <Toast.Portal>
      <Toast.Viewport className="fixed right-4 bottom-4 z-[60] flex w-[22rem] max-w-[calc(100vw-2rem)] flex-col gap-2">
        <ToastList />
      </Toast.Viewport>
    </Toast.Portal>
  );
}

export const ToastProvider = Toast.Provider;
