# Go repo/module shape tradeoffs for sparkplug-go

> Research asset for [fabianmerino/sparkplug-go#4](https://github.com/fabianmerino/sparkplug-go/issues/4).
> Feeds decision ticket [#2](https://github.com/fabianmerino/sparkplug-go/issues/2).
> Date: 2026-07-12.
>
> This is **research only**. No `.go`, `go.mod`, or `go.work` files were modified. Evidence is
> primary-source: Go official docs + the local `go1.26.5` toolchain's own `go help` output, the
> GoFr/paho/Sparkplug official docs, the `huskar-t/opcda` README, and this repo's own `go.mod`,
> `Makefile`, and `cmd/*/main.go`. A sibling research note, `docs/research/coupling-analysis.md`
> (issue #3), supplies the `go list -deps` counts cited here and is treated as a primary source for
> *this repo's* dependency graph.

## TL;DR

For a small team running three services off a tightly-shared hexagonal core (6 packages reached by
all three services [source: repo-coupling-analysis §2]), Shape A (single module, one repo — the
current shape) is the lowest-overhead default the Go docs favor, but its concrete costs here are
real: a single `go test ./...`/`go build ./...` compiles the **union** of all deps on every CI run
and is **gated to Windows** by the unguarded `opcda` package [source: repo-makefile; repo-opcda-no-buildtags;
opcda-readme]. Shape B (`go.work` multi-module monorepo) buys genuine per-service build isolation —
host/config/core can CI on Linux while only `edge-node` needs Windows — and lets `config-server` own
GoFr and `edge-node` own the industrial drivers in their own `go.mod`; but it reintroduces
shared-core versioning for releases and the Go docs **explicitly warn** CI should not use a
checked-in `go.work` [source: go-mod-ref]. Shape C (split repos) maximizes independence at the
highest cross-repo coordination cost, reintroducing the pre-1.18 `replace`-directive dance that
`go.work` was built to remove [source: go-workspaces-blog]. The evidence most directly supports **B
as the sweet spot** for this project's scale — provided the team accepts shared-core versioning and
first splits the three bundled packages (`rest`, `application`, `config`) that the coupling analysis
already flags as the real seams [source: repo-coupling-analysis §6]. The decision is for ticket #2.

## The three shapes

### Shape A: Single module, one repo (current)

One `go.mod` at the repo root with module path `github.com/fabianmerino/sparkplug-go`, `go 1.26.0`,
and `cmd/{sparkplug-host,edge-node,config-server}` plus `internal/...`. No `go.work` exists today
(`go env GOWORK` is empty) [source: go-env-local; repo-no-gowork].

**What the toolchain actually does in this shape.** A module is "a collection of packages that are
released, versioned, and distributed together" [source: go-mod-ref]. With one `go.mod`, the whole
tree is one versioned unit: one `go` directive (toolchain), one set of `require`s, one `go.sum`.
`go build ./cmd/<svc>` only compiles the packages *transitively imported* by that service, so each
*binary* is somewhat isolated — `edge-node` builds as a 345-transitive-dep binary with no
gofr/gin [source: repo-coupling-analysis §3]. But `go build ./...`, `go test ./...`, `go mod tidy`,
and `go mod download` operate on the **whole module** — the union of every service's deps. The
repo's `make test` is exactly `go test -v ./...` [source: repo-makefile], so a host-only change still
type-checks/compiles `internal/adapters/secondary/opcda` (Windows-only COM) and pulls GoFr's tree
into the module graph.

**Real costs when services deploy independently:**

- **Shared version, shared dep tree.** One `go.mod` = one pinned version of every dependency. A
  GoFr upgrade for `config-server` rewrites `go.mod`/`go.sum` for the whole module, touching
  `sparkplug-host` and `edge-node`'s `go.sum` even though neither imports GoFr [source: go-mod-local].
  The reverse holds too: a `paho.golang` bump for host/edge touches config-server's `go.sum`. There
  is no way for one service to pin a different version of a shared dep (e.g. `bbolt`, `viper`,
  `paho`) than the others.
- **No per-service build isolation at the module level.** The binary-level isolation is real but
  the *module* is the unit CI/lint/`go mod tidy` see. `go test ./...` and `go build ./...` compile
  the **union** — GoFr (~120 indirect deps) + all six industrial-driver libs + gin + paho v1 & v2 —
  on every run [source: go-mod-local; repo-coupling-analysis §3].
- **Windows gating via `opcda`.** `internal/adapters/secondary/opcda/*.go` has **no `//go:build`
  constraint** [source: repo-opcda-no-buildtags], and `cmd/edge-node/main.go:90` registers it
  unconditionally. The `huskar-t/opcda` library "only supports the Windows operating system" and
  "cannot be compiled on non-Windows platforms because it relies on Windows platform COM
  interfaces" [source: opcda-readme; opcda-godoc]. So `go test ./...` (and `go build ./cmd/edge-node`)
  only succeeds on Windows today. A single `make test` cannot pass on Linux. This is the most
  concrete Shape-A cost for CI.
- **A "host is lightest" assumption is wrong.** The issue context framed `sparkplug-host` as the
  lightest service, but the actual `go list -deps` evidence shows the opposite: `sparkplug-host` =
  **896** transitive deps (heaviest), `config-server` = **884**, `edge-node` = **345** (lightest)
  [source: repo-coupling-analysis §3]. The host is heaviest because the shared
  `internal/adapters/primary/rest` package bundles gin handlers (host) and gofr `ConfigHandler`
  (config-server) in one Go package, and Go compiles a package as a unit — so the host binary drags
  in the entire GoFr framework + paho v1 even though it never calls `NewConfigHandler` [source:
  repo-coupling-analysis §3; repo-main-files]. This is a *package-granularity* problem, not a
  *module-shape* problem — fixable without leaving Shape A — but it shows the single `go.mod` does
  not protect services from each other's accidental coupling.

### Shape B: Multi-module monorepo (go.work)

The repo stays one git repository, but `internal/` is reorganized into modules, each with its own
`go.mod`: a shared `core` module (`core/domain`, `core/ports`, `config`, `application`,
`secondary/storage`, `secondary/repository`, and probably `shared/mqtt/protobuf` + the `mqtt`
adapter) plus per-service modules (`host`, `edge`, `config-server`). A root `go.work` `use`s them
all for local development.

**What `go.work` actually buys (primary-source).** A workspace is "a collection of modules on disk
that are used as the main modules when running minimal version selection (MVS)" [source:
go-mod-ref]. The `use` directive "adds a module on disk to the set of main modules in a workspace"
[source: go-mod-ref; go-help-work]. In local dev this means: edit a file in `core`, rebuild any
service, and the change is visible immediately — **no `replace` directives and no publish step**
[source: go-workspaces-blog: "With Go workspaces, you control all your dependencies using a `go.work`
file... so there is no need to edit each `go.mod` file individually"; go-workspaces-tutorial:
"`go.work` can be used instead of adding `replace` directives to work across multiple modules"]. The
Go team's stated workflow for "multiple interdependent modules in the same repository" is exactly
this: `go work init <mods>` then edit across modules [source: go-workspaces-blog].

**What it costs in Go:**

- **CI must not use a checked-in `go.work`.** The Go Modules Reference is explicit:
  > "It is generally inadvisable to commit `go.work` files into version control systems... A
  > checked-in `go.work` file may cause a continuous integration (CI) system to select and thus test
  > the wrong versions of a module's dependencies. CI systems should generally not be allowed to use
  > the `go.work` file so that they can test the behavior of the module as it would be used when
  > required by other modules, where a `go.work` file within the module has no effect." [source:
  > go-mod-ref]
  
  The docs allow committing `go.work` only when "the modules in a repository are developed
  exclusively with each other" [source: go-mod-ref] — which is this project's case, so committing it
  for *local dev* is defensible, but CI still needs `GOWORK=off` (or per-module builds) to validate
  each service against its **published** `go.mod` requirements, not the local siblings [source:
  go-mod-ref; go-env-local: `GOWORK=off` forces single-module mode]. This is the central tension of
  Shape B: `go.work` is great for local dev but CI must bypass it, which means you still need the
  versioning/publish machinery for releases.
- **Shared-module versioning for independent releases.** When services release on independent
  cadences, each service's `go.mod` pins a version of `core`. To consume a *new* `core` change in a
  service you must (a) tag `core` and (b) bump that service's `go.mod` with
  `go get core@vX.Y.Z` [source: go-workspaces-tutorial: "to properly release these modules we'd
  need to make a release of the [upstream] module... Once the release is done, we can increase the
  requirement... `go get ...@v0.1.0`"]. `replace` directives pointing `core` to a local path only work
  in the main module's own `go.mod` and "are ignored in other modules" [source: go-mod-ref], so a
  published service binary always consumes a **tagged** `core` version, never a local replace. So
  for releases Shape B carries the same versioning burden as Shape C — `go.work` only smooths local
  dev, not publishing.
- **`replace` coordination.** With multiple main modules, "Conflicting `replace` directives across
  main modules are disallowed, and must be removed or overridden in a replace in the `go.work`
  file" and "`replace` directives in `go.work` files override any replaces of the same module or
  module version in workspace modules" [source: go-mod-ref; go-help-work: "The replace directive...
  takes precedence over replaces in `go.mod` files. It is primarily intended to override
  conflicting replaces in different workspace modules"]. So every service that needs a local
  override (e.g. a forked `grid-x/modbus`) must coordinate via `go.work`, not its own `go.mod`.
- **`go work sync` is a one-way upgrade.** `go work sync` "syncs the workspace's build list back to
  the workspace's modules... sequentially upgrading each of the dependency modules specified in a
  workspace module to the version in the build list if the dependency module's version is not
  already the same as the build list's version" and "Minimal Version Selection guarantees that the
  build list's version of each module is always the same or higher than that in each workspace
  module" [source: go-help-work-sync]. Running it can bump versions in service `go.mod` files you
  did not intend — a subtle footgun for a small team.
- **Vendoring is fiddly.** `go work vendor` "resets the workspace's vendor directory to include
  all packages needed to build and test all the workspace's packages" [source: go-help-work-vendor]
  — a single combined `vendor/` for the whole workspace, which interacts awkwardly with per-service
  builds and per-service `vendor/` expectations.

**The wins for this project:** real build/test isolation per service. `host`'s `go.mod` would not
list GoFr; `edge`'s would not list gin/GoFr; `config-server`'s would not list the industrial drivers.
Crucially, the `opcda` Windows-CGO constraint becomes **isolated to the `edge` module** —
`core`/`host`/`config-server` can run their `go test ./...` on Linux cleanly, and only the `edge`
module needs Windows CI runners. That is the single strongest project-specific argument for moving
off Shape A.

### Shape C: Split repos

Each service gets its own repository and `go.mod`; the shared core becomes its own repo published
as a versioned module that each service `require`s at a tagged version.

**Build isolation: maximum.** Each repo carries only its own deps + `core`'s. Fully independent
`go.sum`, toolchain version, and CI. The host repo's `go.mod` has no GoFr and no `opcda`; the edge
repo's has no GoFr/gin; the config-server repo's has no industrial drivers.

**Version independence: maximum.** Each service pins its own `core` version and its own dep
versions. Fully independent release cadences, tags, and branches.

**The overhead — cross-repo versioning and the publish-consume cycle.** Every `core` change is now
a multi-repo dance: commit to `core`, tag `core vX.Y.Z`, then in each consuming service repo
`go get core@vX.Y.Z`, test, commit [source: go-workspaces-tutorial; go-release-workflow]. For local
dev across repos you fall back to a `replace` directive in each service's `go.mod` pointing to a
local `core` checkout [source: go-managing-deps: "You can reference a module locally from the
client module's `go.mod` file by using the `replace` directive"; go-release-workflow], and you must
remember to remove it before release — "to publish without errors, you had to remove the `replace`
directive from the dependent module's `go.mod` file" [source: go-workspaces-tutorial]. This is
exactly the pre-1.18 friction `go.work` was designed to remove [source: go-workspaces-blog:
"Previously... you needed to either publish the changes to the first module, or edit the `go.mod`
file of the dependent module with a `replace` directive... In order to publish without errors, you
had to remove the `replace` directive"]. Shape C reintroduces that dance, just across repos rather
than within one.

**Breaking `core` changes are heavy.** A breaking change to `core` requires a new major version,
which in Go means a **new module path** (e.g. `core/v2`) and updating every import in every service
[source: go-release-workflow; go-mod-ref major-version-suffixes]. The Go docs frame a major version
bump as "a last resort" and "very disruptive" [source: go-release-workflow]. Avoiding it means
evolving `core` compatibly — "add, don't change or remove" — but the docs are blunt that
"interfaces, function arguments, and return values can't be added in backwards-compatible ways"
[source: go-compat-blog]. For a hexagonal codebase whose `core/ports` are *interfaces*, this is a
real constraint: adding a method to a port interface is a breaking change for any external
implementer, so the Go team's recommended pattern is to add an unexported method to a port
interface to "prevent users implementing the interface... freeing you to add methods later without
breaking user implementations" [source: go-compat-blog]. That technique is already used by the
standard library (`testing.TB.private()`) [source: go-compat-blog]. This is shared-core-evolution
discipline the team would need to adopt under Shape B or C.

**CI: separate per repo.** Simplest per-repo CI config, but N configs to maintain and no single
"whole system green at commit X" guarantee. Cross-repo integration is only validated when a service
repo bumps and tests against a *published* `core` version — which lags the `core` commit. For the
`opcda` constraint, split repos isolate it to the edge repo (good), same as Shape B.

## Comparison matrix

| Axis | Shape A: Single module, one repo (current) | Shape B: Multi-module monorepo (`go.work`) | Shape C: Split repos |
|---|---|---|---|
| **Build isolation** | Binary-level only: `go build ./cmd/<svc>` compiles just that service's imports, but `go test ./...`/`go build ./...`/`go mod tidy` compile the **union** of all deps [source: go-mod-ref; repo-coupling-analysis §3]. | Real per-module isolation: each service's `go.mod` lists only its deps + `core`; per-module `go test ./...` is isolated. Local dev uses `go.work`; CI must use `GOWORK=off` [source: go-mod-ref]. | Maximum: each repo has only its deps + `core`. Fully independent `go.sum`/toolchain/CI. |
| **Version independence** | None. One pinned version of every dep; a GoFr/paho/bbolt bump touches all services' `go.sum` [source: go-mod-local]. | Each service pins its own dep versions **and** its own `core` version. `config-server` can upgrade GoFr without touching `host`'s `go.mod`. Services can sit on different `core` versions (drift risk). | Maximum. Each repo pins its own `core` + dep versions; fully independent release cadences. Drift is hardest to see across repos. |
| **Tooling overhead** | Lowest. One `go.mod`, one `go.sum`, one `make test`. No `go.work`, no tagging/publishing of shared code. Only a `build` target for host exists [source: repo-makefile]. | Medium-high. N `go.mod` + N `go.sum` + 1 `go.work` + `go.work.sum`. Must tag/publish `core` for releases; must run CI with `GOWORK=off`; `go work sync`/`replace` discipline needed [source: go-mod-ref; go-help-work-sync]. | Highest. Cross-repo publish-consume cycle per `core` change; `replace`-directive dance across repos for local dev; separate CI per repo; cross-cutting changes span N repos [source: go-workspaces-blog; go-managing-deps]. |
| **Shared-code evolution** | Trivial: edit `internal/`, all services see it next build. No versioning, no drift. But a port/domain change breaks all 3 at compile time (finds breakage immediately). | Compat-additive changes: tag `core`, each service `go get core@latest` when ready — services upgrade at their own pace. Breaking changes need a `core` major version (new module path) [source: go-release-workflow]. Interface evolution discipline required [source: go-compat-blog]. | Slowest. Every `core` change is cross-repo with a publish-consume lag. Atomic cross-cutting changes span N repos. Breaking changes = `core` major version + service migrations. |
| **Fit for this project's scale** | Adequate but with concrete pain: `go test ./...` is Windows-gated by unguarded `opcda` [source: repo-opcda-no-buildtags; opcda-readme]; CI compiles gofr+drivers+gin union on every run; host is accidentally the *heaviest* binary (896 deps) due to the shared `rest` package [source: repo-coupling-analysis §3]. | Best fit for the stated need. Isolates GoFr to `config-server`, industrial drivers to `edge`, fixes the host's gofr-drag bloat, and lets `core`/`host`/`config-server` CI on Linux while only `edge` needs Windows. Requires accepting `core` versioning. | Viable but oversolved for one small team with a tightly-shared core. Independence gains over B are marginal; coordination costs are materially higher. Strongest case: if services are owned/released by different teams — not the stated situation. |

## Project-specific sharp edges

### The industrial-driver dependency burden (edge-node)

`cmd/edge-node/main.go` is the only service that imports the industrial-driver adapters
(`modbus`, `opcua`, `opcda`, `dnp3`, `s7`, `drivers`) [source: repo-main-files; repo-coupling-analysis
§1]. These pull `github.com/grid-x/modbus`, `github.com/grid-x/serial`, `github.com/gopcua/opcua`,
`github.com/nblair2/go-dnp3`, `github.com/robinson/gos7` [source: go-mod-local]. Under Shape A these
sit in the shared `go.mod`/`go.sum` for all services even though only `edge-node` uses them;
under Shape B/C they live only in the `edge` module/repo, so `host`/`config-server` never download
them. This is a clean win for B/C.

### The `opcda` Windows-only CGO constraint

This is the sharpest edge. `github.com/huskar-t/opcda` "only supports the Windows operating system"
and "cannot be compiled on non-Windows platforms because it relies on Windows platform COM
interfaces" [source: opcda-readme]; `go doc github.com/huskar-t/opcda` confirms it uses
`windows.GUID`, `com.IUnknown`, and `unsafe.Pointer` [source: opcda-godoc]. The repo's
`internal/adapters/secondary/opcda/*.go` files have **no `//go:build` constraint** [source:
repo-opcda-no-buildtags], and `cmd/edge-node/main.go:90` registers the driver unconditionally, so
`go test -v ./...` (the `make test` target) and `go build ./cmd/edge-node` only succeed on Windows
[source: repo-makefile]. Consequences per shape:

- **Shape A:** the *entire* module's `go test ./...` is Windows-gated. CI for a host-only or
  config-only change must run on Windows (or skip `opcda`, or add build tags — none of which exist
  today).
- **Shape B:** only the `edge` module is Windows-gated; `core`/`host`/`config-server` run `go test
  ./...` on Linux. This is the concrete CI benefit of splitting.
- **Shape C:** same as B — only the `edge` repo needs Windows runners.

### The GoFr dependency burden (config-server only)

`gofr.dev v1.55.0` is an "opinionated web framework" [source: gofr-docs] whose feature set (logging,
health checks, Prometheus metrics, tracing [source: gofr-docs]) explains the large transitive tree
in `go.mod`: `cloud.google.com/go/pubsub`, `go.opentelemetry.io/*`, `modernc.org/sqlite`,
`github.com/redis/go-redis`, `github.com/graphql-go/graphql`, `google.golang.org/grpc`,
`github.com/segmentio/kafka-go`, `github.com/eclipse/paho.mqtt.golang` (v1), etc. — ~120 `//
indirect` entries [source: go-mod-local]. Only `cmd/config-server/main.go` imports GoFr
(`gofr.dev/pkg/gofr`) [source: repo-main-files]. Under Shape A this tree is in `go.mod`/`go.sum`
for all three services; under Shape B/C it is confined to the `config-server` module/repo.

A non-obvious coupling finding: because the shared `internal/adapters/primary/rest` package puts gin
handlers and the gofr `ConfigHandler` in **one Go package**, Go compiles them together, so
`sparkplug-host` (which imports `rest` for the gin `Handler`) drags in the entire GoFr framework +
paho v1, making the host the **heaviest** service at 896 transitive deps [source:
repo-coupling-analysis §3]. This is a package-granularity bug, not a module-shape issue, but it
interacts with the shape decision: under Shape B/C you would naturally split `rest` into per-service
packages (or per-service modules), which fixes the drag. Under Shape A you can fix it too, but the
single `go.mod` gives you no structural pressure to.

### The shared protobuf / Sparkplug B layer

Sparkplug is a spec defining "an MQTT Topic Namespace, payload, and session state management";
"Payload B Addition" (Sparkplug B) landed in v2.1 and the spec is now v3.0 (2022) [source:
sparkplug-spec]. The repo encodes this in `internal/shared/mqtt/protobuf/` (a generated
`sparkplug_b.pb.go` importing only `google.golang.org/protobuf`, plus hand-written conversion
helpers in `sparkplug_b.go` that depend on `core/domain` + `core/ports`) [source:
repo-coupling-analysis §5; go-mod-local]. It is reached **only** via the `mqtt` adapter, by
`sparkplug-host` and `edge-node` — `config-server` does not touch it [source:
repo-coupling-analysis §5]. Implications:

- The generated `.pb.go` + `.proto` are a pure, trivially extractable leaf; the package *as a whole*
  is not, because the conversion helpers bind it to `core/domain`/`core/ports` [source:
  repo-coupling-analysis §5]. So under Shape B/C, `protobuf` either rides inside `core` (simplest,
  since it already depends inward on `core`), or is split into a pure generated-leaf module plus a
  conversion package kept in the `mqtt` adapter. The dependency *direction* is clean (no cycles),
  so either is viable; the choice is a design decision for ticket #2.
- Because `config-server` does not depend on protobuf, isolating it is not a driver of the shape
  decision — but it confirms `core` is not the only shared boundary; `protobuf`+`mqtt` form a
  host+edge-only shared slice.

### The shared config layer (config/config.yaml)

One `Config` struct, one `config/config.yaml`, one `LoadConfig()` for all three services; no
per-service unmarshal — every service parses and validates the *whole* struct, including
`EdgeNodeConfig.Drivers` whose `DriverEntry.Type` carries a `validate:"oneof=modbus opcua opcda dnp3
s7 ethernetip"` tag, so loading config in `config-server` (which has nothing to do with drivers)
still runs the driver-type validator [source: repo-coupling-analysis §4]. The sections are
separable as a shared base (`server`/`mqtt`/`storage`/`sparkplug`) + a per-service extension
(`edge_node` for edge only), but nothing enforces that today [source: repo-coupling-analysis §4].
Under Shape B/C this forces an explicit decision: keep one shared `config` package in `core` (and
accept that the edge-driver validator leaks into all services), or split `config` into a shared
base in `core` plus an `edge_node` extension in the `edge` module. Shape A lets you defer this, but
the leak exists today regardless.

### CGO considerations for `opcda`

Beyond the Windows-only point above: `opcda` uses the Windows COM API via `unsafe.Pointer` and
`windows.GUID` [source: opcda-godoc], i.e. it is effectively CGO/syscall-bound. This blocks
cross-compilation of the `edge` binary from Linux and means the `edge` build host must have a
Windows C/COM toolchain. In Shape A this constrains the *whole* module's `go test ./...`; in Shapes
B/C it constrains only the `edge` module/repo's CI. None of the other industrial drivers appear to
require CGO (modbus/opcua/dnp3/s7 are pure Go), so `opcda` is the lone CGO/Windows anchor.

## How `go.work` actually behaves (primary-source grounded)

- **Definition.** A workspace is "a collection of modules on disk that are used as the main modules
  when running minimal version selection (MVS)" [source: go-mod-ref]. Declared in a `go.work` file
  via `use` directives whose arguments are relative paths to each module's `go.mod` directory; a
  `use` "does not add modules contained in subdirectories of its argument directory" — each module
  needs its own `use` line [source: go-mod-ref; go-help-work].
- **Detection.** "A command determines whether it is in a workspace context by first examining the
  `GOWORK` environment variable. If `GOWORK` is set to `off`, the command will be in a
  single-module context. If it is empty or not provided, the command will search the current working
  directory, and then successive parent directories, for a file `go.work`." [source: go-mod-ref].
  `go env GOWORK` reports the file in use, or empty if not in workspace mode [source: go-mod-ref;
  go-env-local: today it is empty].
- **Local dev.** All `use`d modules are main modules simultaneously, so an edit in `core` is seen
  by any service build with no `replace` and no publish [source: go-workspaces-blog;
  go-workspaces-tutorial]. `go work use [-r] [dir]` adds/removes modules; `go work init` creates the
  file [source: go-help-work; go-workspaces-blog].
- **CI behavior — the key caveat.** "A checked-in `go.work` file may cause a continuous
  integration (CI) system to select and thus test the wrong versions of a module's dependencies. CI
  systems should generally not be allowed to use the `go.work` file so that they can test the
  behavior of the module as it would be used when required by other modules, where a `go.work` file
  within the module has no effect." [source: go-mod-ref]. Practically: CI should set `GOWORK=off` or
  build per-module so each service validates against its **published** `go.mod` requirements. This
  means `go.work` only smooths local dev; it does not remove the need to tag/publish `core` for
  releases.
- **`replace` interaction.** "`replace` directives in `go.work` files override any replaces of the
  same module or module version in workspace modules"; "Conflicting `replace` directives across
  main modules are disallowed, and must be removed or overridden in a replace in the `go.work`
  file." [source: go-mod-ref; go-help-work: "The replace directive... takes precedence over
  replaces in `go.mod` files. It is primarily intended to override conflicting replaces in
  different workspace modules"]. A wildcard `go.work` replace overrides a version-specific `go.mod`
  replace [source: go-mod-ref].
- **`go work sync`.** Computes the workspace's MVS build list and "syncs those versions back to
  each of modules specified in the workspace (with `use` directives)" by "sequentially upgrading
  each of the dependency modules specified in a workspace module to the version in the build list
  if the dependency module's version is not already the same as the build list's version" — and MVS
  guarantees the build-list version is always **≥** each module's version, so `sync` only ever
  upgrades [source: go-help-work-sync; go-mod-ref]. It rewrites each module's `go.mod`; run
  deliberately, not casually.
- **When a workspace is NOT present.** "When no `go.work` file exists, the workspace consists of
  the single module containing the current directory" [source: go-mod-ref]. That is exactly today's
  state (`GOWORK` empty, no `go.work` file) [source: go-env-local; repo-no-gowork]. Without a
  workspace, consuming a sibling `core` requires either a published version or a `replace`
  directive in the service's own `go.mod` (which is "ignored in other modules" — i.e. has no effect
  downstream) [source: go-mod-ref; go-managing-deps; go-release-workflow].

## Shared-module versioning across independent releases

Shapes B and C both require the shared `core` to be versioned and consumed when services release
independently. The mechanics, all primary-source:

- **Tagged releases (the normal path).** Tag `core` at a semantic version; in a service, `go get
  core@vX.Y.Z` to bump the `require` directive [source: go-workspaces-tutorial; go-release-workflow].
  `v0`/`v1` carry compatibility commitments; breaking changes require a new major version and a new
  module path (`core/v2`) with all imports updated [source: go-release-workflow; go-mod-ref
  major-version-suffixes].
- **Pseudo-versions for untagged commits.** `go get core@<commithash>` or `@<branch>` synthesizes a
  pseudo-version of the form `vX.Y.(Z+1)-0.yyyymmddhhmmss-abcdefabcdef`, whose timestamp must match
  the revision's and whose base must be an ancestor [source: go-mod-ref]. Useful for fast-moving
  `core` without tagging every commit, but pseudo-versions are opaque and the go command enforces
  strict ancestry/timestamp checks to prevent gaming MVS [source: go-mod-ref].
- **`replace` directives — local-only, not for releases.** `replace ... => ../core` works in the
  service's own `go.mod` for local dev but "only apply in the main module's `go.mod` file and are
  ignored in other modules" [source: go-mod-ref], so a published service binary never uses them.
  Before publishing you must remove the `replace` (or it will fail / be ignored) [source:
  go-workspaces-tutorial]. `go.work` replaces this dance for local dev but **not** for publishing
  [source: go-workspaces-blog].
- **Evolving `core` compatibly to avoid major versions.** "Add, don't change or remove" — but
  "there is, in fact, no backward-compatible change you can make to a function's signature," and
  "directly adding to an interface is a breaking change." For ports (interfaces), prefer concrete
  return types or add an unexported method to "prevent users implementing the interface... freeing
  you to add methods later without breaking user implementations" [source: go-compat-blog]. For
  structs, adding a field with a meaningful zero value is safe, but adding a non-comparable field
  to an all-comparable struct is a breaking change [source: go-compat-blog]. This is the
  shared-core-evolution discipline B/C impose.
- **Drift.** In B, services can sit on different `core` versions; the monorepo's shared git
  history makes drift visible (you can see which service `go.mod` lags). In C, drift is spread
  across repos and is harder to track without tooling (Renovate/Dependabot bumping `core`). In A,
  there is one `core` "version" (the working tree) shared by all — zero versioning, zero drift,
  zero independence.

## CI considerations per shape

- **Shape A.** One pipeline running `go test -v ./...` [source: repo-makefile]. Two problems: (1)
  the `opcda` package has no build tag and is Windows-only, so the whole-module test only passes on
  Windows [source: repo-opcda-no-buildtags; opcda-readme]; (2) every run compiles the union of
  GoFr + all six industrial drivers + gin + paho v1 & v2 even for a host-only change
  [source: go-mod-local; repo-coupling-analysis §3]. `make build` only builds the host; `edge-node`
  and `config-server` are built via raw `go build ./cmd/<svc>` [source: repo-makefile; CLAUDE.md],
  with no isolation from the union `go.mod`.
- **Shape B.** Per-module CI. `core` + `host` + `config-server` run `go test ./...` on Linux; only
  `edge` needs Windows runners (for `opcda`). Each module downloads only its deps — the host
  pipeline never downloads GoFr or the drivers. CI must run with `GOWORK=off` (or build per-module)
  so each service is validated against its **published** `core` requirement, not the local sibling
  [source: go-mod-ref]. This is the concrete CI win over A: Linux CI for three of four modules, and
  no cross-service dep downloads.
- **Shape C.** Per-repo CI — trivially independent, no `go.work` concern. Edge repo on Windows;
  others on Linux. But cross-repo integration is only validated when a service repo bumps and tests
  against a *published* `core` version, which lags the `core` commit. There is no single "whole
  system green at commit X" pipeline unless you build a meta-CI.

## Community practice for small Go teams (2-4 services)

The Go official docs lean toward single-module-per-repo as the simpler default and treat
multi-module-in-one-repo as a supported-but-heavier option. From "Managing module source":

> "Designing your repository so that it hosts a single module at its root directory will help keep
> maintenance simpler, particularly over time as you publish new minor and patch versions, branch
> into new major versions, and so on. However, if your needs require it, you can instead maintain a
> collection of modules in a single repository." [source: go-managing-source]

The same page notes that multi-module-in-one-repo changes the version-tag form: "Sourcing module
code in subdirectories changes the form of the version tag you must use when publishing a module.
You must prefix the version number part of the tag with the name of the subdirectory that is the
module root" (e.g. `module1/v1.2.3`) [source: go-managing-source] — a small but real bit of extra
discipline for Shape B.

Workspaces were built for exactly two cases — "add a feature to an upstream module and use it in
your own module" and "work with multiple interdependent modules in the same repository" [source:
go-workspaces-blog] — i.e. the Go team presents `go.work` as the tool for multi-module, not as a
recommendation to split. Combined with the explicit CI caveat against checked-in `go.work`
[source: go-mod-ref], the primary-source-guided reading is: **prefer a single module unless you
have a concrete need for independent versioning/release or dep isolation**. This project *does*
have such a need (independent dep trees, independent release cadences, the `opcda` Windows-CGO
isolation), which is what makes Shape B worth the overhead for this codebase specifically.

> Note on secondary sources: general "monorepo vs polyrepo" blog guidance for Go is widespread but
> largely folklore; the above is grounded in the Go project's own docs and toolchain. No
> maintainer quote beyond the official docs is claimed.

## Open questions for the decision ticket

1. **Is the team willing to tag/publish the shared `core` for every release (B/C)?** `go.work`
   smooths local dev but CI and releases still need a tagged `core` [source: go-mod-ref;
   go-workspaces-tutorial]. If "edit and go" simplicity is preferred and release cadences are not
   truly independent, Shape A (with build tags added to `opcda` and the `rest` package split) may
   capture most of the value at lower cost.
2. **Is the `opcda` Windows-CGO pain big enough to drive the split?** It is the single strongest
   project-specific reason to move off A: it gates the *whole* module's `go test ./...` to Windows
   today [source: repo-opcda-no-buildtags; opcda-readme]. If Linux CI for host/config/core is a
   real goal, Shape B (or C) is needed; if CI-on-Windows is acceptable, A's cost is lower.
3. **Will the bundled `rest`/`application`/`config` packages be split first?** The coupling
   analysis identifies these three as the real seams, not the module boundary [source:
   repo-coupling-analysis §6]. Splitting `rest` (gin vs gofr) is a prerequisite for a clean module
   boundary in either B or C, and it fixes the host's 896-dep gofr-drag bloat independently of the
   shape decision.
4. **Where does `protobuf` live?** Keep conversion helpers in `core` (simplest), or split the
   generated `.pb.go` into a pure leaf module and move `CreateSparkplugPayload`/`ExtractDomainMetrics`
   into the `mqtt` adapter? [source: repo-coupling-analysis §5]. Affects the module count in B/C.
5. **How are cross-cutting port changes coordinated in B/C?** Adding a method to a `core/ports`
   interface is a breaking change unless the port has an unexported method [source: go-compat-blog].
   Does the team adopt that pattern, or accept `core` major versions for breaking changes?
6. **Who bumps lagging services to new `core` versions?** In B this is visible in one repo; in C
   it needs cross-repo tooling (Renovate/Dependabot). Process decision.
7. **Is GoFr permanent?** If `config-server`'s GoFr dependency is here to stay, isolating it to a
   `config-server` module (B/C) has durable value; if GoFr is likely to be replaced, the bloat is
   temporary and Shape A's shared-`go.mod` pain is shorter-lived.
8. **Does `edge-node` need to cross-compile from Linux for any deployment target?** If yes,
   `opcda`'s Windows-COM requirement is a hard blocker regardless of module shape, and a build-tag
   guard + empty non-Windows implementation (as the `huskar-t/opcda` README itself suggests
   [source: opcda-readme]) is needed in *all* shapes.

## Sources

Each claim is cited inline as `[source: <label>]`. Full listing:

- **go-mod-ref** — Go Modules Reference, The Go Programming Language. https://go.dev/ref/mod
  (Sections: "Modules, packages, and versions"; "`replace` directive"; "Workspaces"; "`go.work`
  files"; "`use` directive"; "`replace` directive [go.work]"; "Pseudo-versions"; "Major version
  suffixes".) Accessed 2026-07-12.
- **go-workspaces-tutorial** — "Tutorial: Getting started with multi-module workspaces",
  https://go.dev/doc/tutorial/workspaces (Sections: "Create the workspace"; "Download and modify
  the... module"; "Future step"; "Learn more about workspaces".) Accessed 2026-07-12.
- **go-workspaces-blog** — Beth Brown, Go team, "Get familiar with workspaces", The Go Blog,
  2022-04-05, https://go.dev/blog/get-familiar-with-workspaces (Sections: "Workspaces";
  "Workflows"; "Workspace commands".) Accessed 2026-07-12.
- **go-managing-source** — "Managing module source", https://go.dev/doc/modules/managing-source
  (Sections: "Choosing repository scope"; "Sourcing one module per repository"; "Sourcing multiple
  modules in a single repository".) Accessed 2026-07-12.
- **go-release-workflow** — "Module release and versioning workflow",
  https://go.dev/doc/modules/release-workflow (Sections: "Coding against an unpublished module";
  "Publishing the first (unstable) version"; "Publishing the first stable version"; "Publishing
  bug fixes"; "Publishing non-breaking API changes"; "Publishing breaking API changes".)
  Accessed 2026-07-12.
- **go-managing-deps** — "Managing dependencies", https://go.dev/doc/modules/managing-dependencies
  (Sections: "Developing and testing against unpublished module code"; "Requiring module code in a
  local directory"; "Requiring external module code from your own repository fork".)
  Accessed 2026-07-12.
- **go-compat-blog** — Jean Barkhuysen and Jonathan Amsterdam, Go team, "Keeping Your Modules
  Compatible", The Go Blog, 2020-07-07, https://go.dev/blog/module-compatibility (Sections:
  "Introduction"; "Adding to a function"; "Working with interfaces"; "Add configuration methods";
  "Maintaining struct compatibility"; "Conclusion".) Accessed 2026-07-12.
- **go-help-work** — `go help work` output from the local `go1.26.5` toolchain (Windows/amd64),
  captured 2026-07-12. Authoritative subcommand list and the statement: "The replace directive has
  the same syntax as the replace directive in a `go.mod` file and takes precedence over replaces in
  `go.mod` files. It is primarily intended to override conflicting replaces in different workspace
  modules."
- **go-help-work-sync** — `go help work sync` output, local `go1.26.5`, 2026-07-12. Quotes the
  one-way MVS upgrade behavior.
- **go-help-work-vendor** — `go help work vendor` output, local `go1.26.5`, 2026-07-12.
- **go-env-local** — `go version` (`go version go1.26.5 windows/amd64`) and `go env GOVERSION GOMOD
  GOWORK` (GOMOD = `E:\projects\sparkplug-host-app\go.mod`, GOWORK empty), captured locally
  2026-07-12. Establishes: toolchain version and that no workspace is active today.
- **gofr-docs** — GoFr Documentation, "Getting started", https://gofr.dev/docs ("GoFr is an
  opinionated web framework written in Go"; Key Features: Logging, Health check, Metrics
  (Prometheus), Tracing.) Accessed 2026-07-12.
- **paho-readme** — Eclipse Paho MQTT Go client README, `master` branch,
  https://raw.githubusercontent.com/eclipse/paho.golang/master/README.md (Section: "Folder
  Structure" — "`autopaho`... automates the connection process and will automatically reconnect
  should the connection drop"; v0.20 breaking changes; `paho.mqtt.golang` v1 is a separate older
  client.) Accessed 2026-07-12.
- **sparkplug-spec** — "The Sparkplug Specification", Eclipse Foundation,
  https://sparkplug.eclipse.org/specification/ (Sparkplug defines an MQTT topic namespace, payload,
  and session state; "Payload B Addition" in v2.1; current spec v3.0, 2022-10-21.) Accessed
  2026-07-12.
- **opcda-readme** — `huskar-t/opcda` repository README, https://github.com/huskar-t/opcda
  (Sections: "Prerequisites" — "Windows operating system with amd64/i386 architecture";
  "Frequently Questions" — "This client only supports the Windows operating system" and "This
  client cannot be compiled on non-Windows platforms because it relies on Windows platform COM
  interfaces. If the program needs to support multiple platforms, interfaces can be encapsulated,
  and non-Windows platform interfaces can be set to empty implementations.") Accessed 2026-07-12.
- **opcda-godoc** — `go doc github.com/huskar-t/opcda` output, local `go1.26.5`, 2026-07-12.
  Confirms use of `windows.GUID`, `com.IUnknown`, `unsafe.Pointer` (Windows COM / CGO-style
  bindings).
- **go-mod-local** — `E:\projects\sparkplug-host-app\go.mod` (module
  `github.com/fabianmerino/sparkplug-go`, `go 1.26.0`; direct requires including `paho.golang
  v0.23.0`, `gopcua/opcua v0.8.0`, `grid-x/modbus`, `grid-x/serial`, `huskar-t/opcda v0.4.1`,
  `nblair2/go-dnp3 v1.0.1`, `robinson/gos7`, `viper v1.21.0`, `bbolt v1.4.3`, `gofr.dev v1.55.0`,
  `protobuf v1.36.11`; ~120 `// indirect` entries spanning pubsub/otel/sqlite/redis/graphql/grpc/
  kafka.) Read 2026-07-12.
- **repo-makefile** — `E:\projects\sparkplug-host-app\Makefile` (`test: go test -v ./...` at line
  41; `build` only builds `./cmd/sparkplug-host` at line 20; no `edge`/`config-server`/`go.work`
  targets.) Read 2026-07-12.
- **repo-main-files** — `cmd/sparkplug-host/main.go`, `cmd/edge-node/main.go`,
  `cmd/config-server/main.go` (import lists confirming: only `edge-node` imports the industrial
  drivers and registers `opcda` at line 90; only `config-server` imports `gofr.dev/pkg/gofr`;
  `sparkplug-host` imports `gin-gonic/gin` and the websocket adapter.) Read 2026-07-12.
- **repo-no-gowork** — Glob for `go.work*` in the repo root returned no files, 2026-07-12.
- **repo-opcda-no-buildtags** — Grep for `//go:build`/`// +build` in
  `internal/adapters/secondary/opcda/` returned no matches, 2026-07-12. The three files
  (`opcda_driver.go`, `opcda_config.go`, `opcda_client.go`) compile unconditionally.
- **repo-coupling-analysis** — `docs/research/coupling-analysis.md` (sibling research for issue
  #3, 2026-07-12). Primary `go list -deps` evidence (Go 1.26.5): transitive counts
  `sparkplug-host=896`, `config-server=884`, `edge-node=345`; shared core = 6 packages
  (`core/domain`, `core/ports`, `config`, `application`, `secondary/storage`, `secondary/repository`);
  `rest` bundles gin+gofr; `protobuf` reached only via the `mqtt` adapter (host+edge); `opcda` is
  edge-only/Windows; the three bundled packages `rest`/`application`/`config` are the real seams.
