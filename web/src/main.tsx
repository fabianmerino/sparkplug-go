import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { RouterProvider } from "@tanstack/react-router";
import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./app.css";
import "./i18n";
import { ApiError, setUnauthorizedHandler } from "./api/client";
import { keys } from "./api/queries";
import { Toaster, ToastProvider, toastManager } from "./components/ui/toast";
import { TooltipProvider } from "./components/ui/tooltip";
import { initTheme } from "./lib/theme";
import { makeRouter } from "./routes/router";

initTheme();

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 5_000,
      refetchOnWindowFocus: true,
      retry: (count, err) => !(err instanceof ApiError && err.status < 500) && count < 2,
    },
  },
});

const router = makeRouter(queryClient);

// A 401 from any API call means the session ended: back to the login page.
setUnauthorizedHandler(() => {
  queryClient.setQueryData(keys.me, null);
  if (router.state.location.pathname !== "/login") {
    void router.navigate({ to: "/login", search: { redirect: router.state.location.href } });
  }
});

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <ToastProvider toastManager={toastManager}>
        <TooltipProvider>
          <RouterProvider router={router} />
        </TooltipProvider>
        <Toaster />
      </ToastProvider>
    </QueryClientProvider>
  </StrictMode>,
);
