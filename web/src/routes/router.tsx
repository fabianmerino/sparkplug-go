import type { QueryClient } from "@tanstack/react-query";
import {
  createRootRouteWithContext,
  createRoute,
  createRouter,
  Outlet,
  redirect,
  useNavigate,
} from "@tanstack/react-router";
import { keys } from "@/api/queries";
import { allows, fetchSession, useCurrentUser } from "@/auth/session";
import { AppShell } from "@/components/app-shell";
import { LiveProvider } from "@/live/provider";
import { ConfigPage } from "./admin/config";
import { UsersPage } from "./admin/users";
import { AlarmsPage } from "./alarms";
import { DevicePage } from "./device";
import { EventsPage } from "./events";
import { LoginPage } from "./login";
import { MetricPage } from "./metric";
import { NodePage } from "./node";
import { OverviewPage } from "./overview";
import { ForbiddenPage, NotFoundPage } from "./placeholder";

interface Ctx {
  queryClient: QueryClient;
}

const rootRoute = createRootRouteWithContext<Ctx>()({
  component: Outlet,
  notFoundComponent: NotFoundPage,
});

const loginRoute = createRoute({
  getParentRoute: () => rootRoute,
  path: "/login",
  validateSearch: (s: Record<string, unknown>) => ({
    redirect: typeof s.redirect === "string" ? s.redirect : undefined,
  }),
  beforeLoad: async ({ context }) => {
    const s = await context.queryClient.ensureQueryData({ queryKey: keys.me, queryFn: fetchSession });
    if (s) throw redirect({ to: "/" });
  },
  component: function Login() {
    const { redirect: to } = loginRoute.useSearch();
    return <LoginPage redirect={to} />;
  },
});

function Authenticated() {
  const navigate = useNavigate();
  return (
    <LiveProvider onSessionEnd={() => navigate({ to: "/login", search: { redirect: location.pathname } })}>
      <AppShell>
        <Outlet />
      </AppShell>
    </LiveProvider>
  );
}

const appRoute = createRoute({
  getParentRoute: () => rootRoute,
  id: "app",
  beforeLoad: async ({ context, location }) => {
    const s = await context.queryClient.ensureQueryData({ queryKey: keys.me, queryFn: fetchSession });
    if (!s) throw redirect({ to: "/login", search: { redirect: location.href } });
    return { session: s };
  },
  component: Authenticated,
  notFoundComponent: NotFoundPage,
});

const overviewRoute = createRoute({ getParentRoute: () => appRoute, path: "/", component: OverviewPage });

const nodeRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/nodes/$group/$node",
  component: function Node() {
    const { group, node } = nodeRoute.useParams();
    return <NodePage group={group} node={node} />;
  },
});

const deviceRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/nodes/$group/$node/devices/$device",
  component: function Device() {
    const { group, node, device } = deviceRoute.useParams();
    return <DevicePage group={group} node={node} device={device} />;
  },
});

const metricRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/metrics/$metricId",
  component: function Metric() {
    const { metricId } = metricRoute.useParams();
    return <MetricPage key={metricId} metricId={metricId} />;
  },
});

const eventsRoute = createRoute({ getParentRoute: () => appRoute, path: "/events", component: EventsPage });

function AdminOnly({ children }: { children: React.ReactNode }) {
  const me = useCurrentUser();
  return allows(me.role, "admin") ? children : <ForbiddenPage />;
}

const alarmsRoute = createRoute({ getParentRoute: () => appRoute, path: "/alarms", component: AlarmsPage });

const usersRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/admin/users",
  component: () => (
    <AdminOnly>
      <UsersPage />
    </AdminOnly>
  ),
});

const configRoute = createRoute({
  getParentRoute: () => appRoute,
  path: "/admin/config",
  component: () => (
    <AdminOnly>
      <ConfigPage />
    </AdminOnly>
  ),
});

export const routeTree = rootRoute.addChildren([
  loginRoute,
  appRoute.addChildren([
    overviewRoute,
    nodeRoute,
    deviceRoute,
    metricRoute,
    alarmsRoute,
    eventsRoute,
    usersRoute,
    configRoute,
  ]),
]);

export function makeRouter(queryClient: QueryClient) {
  return createRouter({
    routeTree,
    context: { queryClient },
    defaultPreload: "intent",
    scrollRestoration: true,
  });
}

declare module "@tanstack/react-router" {
  interface Register {
    router: ReturnType<typeof makeRouter>;
  }
}
