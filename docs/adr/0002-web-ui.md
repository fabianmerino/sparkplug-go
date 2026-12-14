# Web console: React SPA embedded in the Primary Host binary

We're adding a web console to the Primary Host as a **React + TypeScript single-page application built with Vite and embedded in `sparkplug-host` with `//go:embed`**, served from the same origin as `/api` and `/ws`. The host remains one binary and one container image; a `noweb` build tag compiles it without the UI so the Go modules build and test without Node.

## Considered Options

- **React SPA embedded in the host (chosen).** One deployable, no CORS, works on air-gapped plant networks. Rich live tables, trends and typed write dialogs are first-class in this ecosystem (TanStack Query/Router/Table, uPlot). Costs a Node toolchain confined to `web/` and one Docker build stage.
- **HTMX + templ (Go only).** No JS toolchain and excellent for forms, but live tables, trends and typed write dialogs need substantial hand-written JS. Rejected for the operator use case; still a fit for a minimal status page.
- **SvelteKit.** Smaller bundles, thinner ecosystem for industrial tables and charts. Rejected.
- **Next.js / Remix.** SSR adds nothing for an authenticated operator console and requires a Node runtime next to the Go binary on site. Rejected.
- **Grafana.** Excellent for trends, but cannot send commands, trigger rebirths or administer configuration. May complement the console later; not a replacement.

## Decisions

- **UI kit:** Tailwind CSS v4 + shadcn/ui on **Base UI** (`@base-ui/react`) primitives, components copied into the repo.
- **Data:** TanStack Query for REST; the WebSocket feeds the same cache. TanStack Router and TanStack Table (virtualized). uPlot for time series.
- **Contract:** an OpenAPI 3.1 document next to the Gin handlers; TypeScript types are generated from it (`openapi-typescript`), and a Go test fails when a route is undocumented.
- **Security:** local users stored in BBolt with argon2id hashes; session cookie (`HttpOnly`, `SameSite=Strict`) plus a CSRF token on state-changing requests; roles `viewer`, `operator` (writes, rebirth) and `admin` (users, configuration). The WebSocket upgrade requires a session and a same-origin `Origin`. Every command is audited. OIDC is a later extension.
- **Writes:** only metrics the Edge Node declares writable, via a Sparkplug `writable` property in DBIRTH.
- **History:** stored by the host behind `ports.MetricHistory` (BBolt implementation with retention), so a time-series database can replace it without UI changes.
- **Language:** Spanish by default, English available (`i18next`).
- **Name:** "Sparkplug Console", overridable with `web.title`.

## Consequences

- The REST API and WebSocket stop accepting anonymous requests once a user exists; the first admin is created from configuration or the CLI (`sparkplug-host user add`).
- `make build-host` builds the UI first; CI adds a `web` job (Biome, type check, Vitest, build) and a Playwright end-to-end job against the simulator stack.
- The Edge Node publishes a `writable` property for each writable metric; older Edge Nodes simply expose no writable metrics.
- See [docs/plans/web-ui.md](../plans/web-ui.md) for the screens and phases.
