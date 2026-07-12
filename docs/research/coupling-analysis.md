# Coupling Analysis: `internal/` sharing across the three services

One-line purpose: map exactly what each of the three `cmd/` services imports from `internal/` and from each other, to feed the monorepo-vs-split decision.

**Research for issue #3 (wayfinder map #2).** Date: 2026-07-12.

> **Where this file lives and why.** It is at `docs/research/coupling-analysis.md`. The repo keeps docs under `docs/` (e.g. `docs/DRIVER_ARCHITECTURE.md`, `docs/agents/`, ADRs under `docs/adr/`), with `CONTEXT.md` at the repo root. No `docs/research/` folder existed, so it was created here — the sensible home for research notes that feed an ADR. All evidence below is primary-source: `go list -deps` output (Go 1.26.5, module `github.com/fabianmerino/sparkplug-go`) and `file_path:line_number` references. No source/config/`go.mod` was modified.

## 1. Per-service import table

Transitive `internal/...` dependencies, from `go list -deps -f '{{.ImportPath}}' ./cmd/<service>` filtered to `github.com/fabianmerino/sparkplug-go/internal`. Total transitive dependency counts (all packages, internal+external) from `go list -deps`: **sparkplug-host = 896**, **edge-node = 345**, **config-server = 884**.

### `cmd/sparkplug-host` (Primary Host — MQTT subscriber + REST + WebSocket)

| internal package (transitive) | Shared? | Role |
|---|---|---|
| `internal/config` | Shared (3) | Viper config struct + `LoadConfig()` |
| `internal/core/domain` | Shared (3) | Node/Device/Metric/Config domain models |
| `internal/core/ports` | Shared (3) | Repository + service interfaces |
| `internal/application` | Shared (3) | Use-case layer (`ApplicationService`, etc.) |
| `internal/adapters/primary/rest` | Shared (2) | **gin** REST handlers (`Handler`) + gofr `ConfigHandler` (mixed) |
| `internal/adapters/primary/websocket` | **Host-only** | gorilla/websocket real-time metrics publisher |
| `internal/shared/mqtt/protobuf` | Shared (2) | Sparkplug B proto + domain conversion helpers |
| `internal/adapters/secondary/mqtt` | Shared (2) | `paho.golang/autopaho` host + edge MQTT clients |
| `internal/adapters/secondary/repository` | Shared (3) | In-memory repos (dragged via `storage`) |
| `internal/adapters/secondary/storage` | Shared (3) | BBolt repos + `RepositoryFactory` + metric buffer |

Notable external deps pulled (from `go list -deps ./cmd/sparkplug-host`): `github.com/gin-gonic/gin`, `github.com/gorilla/websocket`, `github.com/gorilla/mux`, **`gofr.dev/pkg/gofr`** (≈30 subpackages — see §4), `github.com/eclipse/paho.mqtt.golang` (v1, via gofr), `github.com/eclipse/paho.golang` + `autopaho` (v2, via mqtt adapter), `go.etcd.io/bbolt`, `github.com/spf13/viper`. **No** modbus/opcua/opcda/dnp3/s7 libs.

### `cmd/edge-node` (EoN — industrial drivers → MQTT)

| internal package (transitive) | Shared? | Role |
|---|---|---|
| `internal/core/domain` | Shared (3) | Domain models |
| `internal/core/ports` | Shared (3) | `EdgeNodeService`, `IndustrialDriver` ports |
| `internal/config` | Shared (3) | Config (reads `edge_node.*`) |
| `internal/application` | Shared (3) | `EdgeNodeService` + `StoreForwardService` |
| `internal/adapters/secondary/dnp3` | **Edge-only** | DNP3 master driver (`nblair2/go-dnp3`) |
| `internal/adapters/secondary/drivers` | **Edge-only** | Driver factory + hot-reload watcher |
| `internal/adapters/secondary/modbus` | **Edge-only** | Modbus TCP/RTU driver (`grid-x/modbus`) |
| `internal/adapters/secondary/opcda` | **Edge-only** | OPC-DA driver (`huskar-t/opcda`, Windows) |
| `internal/adapters/secondary/opcua` | **Edge-only** | OPC-UA driver (`gopcua/opcua`) |
| `internal/adapters/secondary/s7` | **Edge-only** | Siemens S7 driver (`robinson/gos7`) |
| `internal/shared/mqtt/protobuf` | Shared (2) | Proto payload builder/converter |
| `internal/adapters/secondary/mqtt` | Shared (2) | Edge MQTT client (`paho.golang` v2) |
| `internal/adapters/secondary/repository` | Shared (3) | In-memory repos (used directly) |
| `internal/adapters/secondary/storage` | Shared (3) | `BBoltMetricBuffer` for store-&-forward |

Notable external deps: `github.com/eclipse/paho.golang` + `autopaho`, `github.com/grid-x/modbus`, `github.com/grid-x/serial`, `github.com/huskar-t/opcda`, `github.com/gopcua/opcua`, `github.com/robinson/gos7`, `github.com/nblair2/go-dnp3`, `github.com/gorilla/websocket` (transitive via paho v2, not via app websocket), `go.etcd.io/bbolt`, `github.com/spf13/viper`. **No** gofr, **no** gin, **no** paho v1.

### `cmd/config-server` (GoFr-based config admin API + dashboard)

| internal package (transitive) | Shared? | Role |
|---|---|---|
| `internal/config` | Shared (3) | Config (reads `server.port`, `storage.*`) |
| `internal/core/domain` | Shared (3) | `ConfigSetting`, `ConfigChangeLog`, etc. |
| `internal/core/ports` | Shared (3) | `ConfigRepository` port |
| `internal/application` | Shared (3) | `ConfigService` + `ConfigReloader` |
| `internal/adapters/primary/rest` | Shared (2) | gofr `ConfigHandler` (its real use) + gin `Handler` (dragged) |
| `internal/adapters/secondary/repository` | Shared (3) | Dragged transitively via `storage` |
| `internal/adapters/secondary/storage` | Shared (3) | `RepositoryFactory.CreateConfigRepository()` + BBolt config repo |

Notable external deps: **`gofr.dev/pkg/gofr`** (≈30 subpackages, used directly as the HTTP server), `github.com/gin-gonic/gin` (dragged via shared `rest/handler.go` — see §4), `github.com/gorilla/mux`, `github.com/gorilla/websocket` (via gofr), `github.com/eclipse/paho.mqtt.golang` v1 (via gofr's pubsub/mqtt datasource), `go.etcd.io/bbolt`, `github.com/spf13/viper`. **No** paho.golang v2, **no** modbus/opcua/opcda/dnp3/s7 libs. config-server has **no service-specific internal package** — it only uses shared ones.

## 2. Shared vs service-specific classification

Set intersection of the three `go list -deps` outputs. Total `internal/...` packages that exist: **16** (from `go list ./internal/...`), which equals the union of the three services' sets — i.e. **no orphan/dead/test-only internal packages**; every internal package is reached by at least one service.

**Shared by all 3 services (6 packages):**
- `internal/core/domain`
- `internal/core/ports`
- `internal/config`
- `internal/application`
- `internal/adapters/secondary/storage`
- `internal/adapters/secondary/repository` (config-server reaches it transitively via `storage/repository_factory.go:11`; host & edge reach it directly/transitively)

**Shared by exactly 2 services (3 packages):**
- `internal/adapters/primary/rest` — sparkplug-host + config-server (but **mixed**: gin handlers for host, gofr handlers for config-server in one Go package)
- `internal/adapters/secondary/mqtt` — sparkplug-host + edge-node (host's `SparkplugClient` + edge's `EdgeNodeClient`)
- `internal/shared/mqtt/protobuf` — sparkplug-host + edge-node (both via the mqtt adapter)

**Service-specific (7 packages):**
- `internal/adapters/primary/websocket` — **sparkplug-host only** (`cmd/sparkplug-host/main.go:14`)
- `internal/adapters/secondary/drivers` — **edge-node only**
- `internal/adapters/secondary/modbus` — **edge-node only**
- `internal/adapters/secondary/opcua` — **edge-node only**
- `internal/adapters/secondary/opcda` — **edge-node only**
- `internal/adapters/secondary/dnp3` — **edge-node only**
- `internal/adapters/secondary/s7` — **edge-node only**

config-server has zero service-specific packages; edge-node carries 6 of the 7 service-specific packages (all industrial drivers).

## 3. Dependency bloat per service

Direct quotes from `go list -deps -f '{{.ImportPath}}' ./cmd/<service>` (filtered to the heavy libs). These are the *proof* lines.

### Q: Does `config-server` pull in modbus/opcua/dnp3/s7?
**No.** `go list -deps ./cmd/config-server` contains none of `grid-x/modbus`, `grid-x/serial`, `huskar-t/opcda`, `gopcua/opcua`, `nblair2/go-dnp3`, `robinson/gos7`, and none of `internal/adapters/secondary/{modbus,opcua,opcda,dnp3,s7,drivers}`. config-server's transitive set is the smallest internal footprint (7 internal packages) and is free of every industrial-protocol library. Clean.

### Q: Does `sparkplug-host` pull in gofr?
**Yes — unexpectedly.** `go list -deps ./cmd/sparkplug-host` lists the entire gofr framework:
```
gofr.dev/pkg/gofr
gofr.dev/pkg/gofr/container
gofr.dev/pkg/gofr/http
gofr.dev/pkg/gofr/http/middleware
gofr.dev/pkg/gofr/grpc
gofr.dev/pkg/gofr/datasource/pubsub/mqtt
... (≈30 gofr.dev/pkg/gofr/* packages)
github.com/eclipse/paho.mqtt.golang        ← v1, dragged in by gofr's MQTT pubsub datasource
```
**Cause chain (the #1 coupling hotspot):** `cmd/sparkplug-host/main.go:13` imports `internal/adapters/primary/rest`; that package's `internal/adapters/primary/rest/config_handler.go:8` does `import "gofr.dev/pkg/gofr"` (for config-server's `ConfigHandler`). Go compiles *every file in a package together*, so importing the `rest` package for the gin `Handler` forces compilation of the gofr `ConfigHandler` too — and thus the whole gofr framework (+ paho v1) lands in the host binary even though the host never calls `NewConfigHandler`. sparkplug-host ends up at **896** transitive deps (the heaviest) because it carries *both* the gofr stack (via shared `rest`) *and* its own gin + gorilla/websocket + paho.golang v2 + bbolt stack.

### Q: Does `edge-node` pull in REST/WebSocket/gin?
**No.** `go list -deps ./cmd/edge-node` contains no `gin-gonic` and none of `internal/adapters/primary/{rest,websocket}`. The only `gorilla/websocket` line in edge-node's output is transitive via `github.com/eclipse/paho.golang` (paho v2 supports MQTT-over-WebSocket), not via the application's websocket adapter. edge-node is the lightest service at **345** transitive deps and carries no web framework.

### Q: Does `config-server` pull in gin?
**Yes — unexpectedly (the mirror image).** `go list -deps ./cmd/config-server` lists:
```
github.com/gin-gonic/gin
github.com/gin-gonic/gin/binding
github.com/gin-gonic/gin/render
github.com/gorilla/mux
github.com/gorilla/websocket
```
config-server uses **gofr** for HTTP, not gin. gin arrives because `cmd/config-server/main.go:10` imports `internal/adapters/primary/rest`, whose `handler.go:8` does `import "github.com/gin-gonic/gin"` (for sparkplug-host's `Handler.SetupRoutes(router *gin.Engine)`, `handler.go:116`). Same package, same problem, other direction: config-server pays the gin + gorilla/mux compilation cost to use a `rest` package whose gin half it never calls. This is the #2 coupling hotspot.

### Bloat summary

| service | transitive deps | unwanted frameworks dragged (and why) |
|---|---|---|
| sparkplug-host | 896 | **gofr + paho v1** (via shared `rest/config_handler.go`); host only needs gin + gorilla/websocket + paho v2 + bbolt |
| config-server | 884 | **gin + gorilla/mux** (via shared `rest/handler.go`); config-server only needs gofr + bbolt + viper |
| edge-node | 345 | none material — its libs (modbus/opcua/dnp3/s7/paho v2/bbolt) are all genuinely used |

The 896-vs-345 gap is almost entirely explained by the shared `rest` package dragging gofr into the host and gin into config-server. Splitting `rest` along the gin/gofr seam would remove ~540 deps from the host binary and ~? from config-server (gofr is needed by config-server for real, so config-server would keep gofr but drop gin).

## 4. Config-sharing picture

**One struct, one file, one loader — for all three services.**

- Top-level `Config` struct at `internal/config/config.go:13-19`:
  ```go
  type Config struct {
      Server    ServerConfig    `mapstructure:"server"`
      MQTT      MQTTConfig      `mapstructure:"mqtt"`
      Storage   StorageConfig   `mapstructure:"storage"`
      Sparkplug SparkplugConfig `mapstructure:"sparkplug"`
      EdgeNode  EdgeNodeConfig  `mapstructure:"edge_node"`
  }
  ```
  Sections: `ServerConfig` (`config.go:22`), `MQTTConfig` (`:27`), `StorageConfig` (`:36`), `SparkplugConfig` (`:43`), `EdgeNodeConfig` (`:52`, with `StoreForwardConfig` at `:62` and `DriverEntry` at `:70`).
- Single entry point `LoadConfig()` at `config.go:76`, which does `viper.Unmarshal(config)` at `config.go:129` of the **whole** struct. There is **no per-service unmarshal**: every service calls `config.LoadConfig()` and gets all five sections, then reads only what it needs.
- Single config file `config/config.yaml` with all five top-level keys (`server`, `mqtt`, `storage`, `sparkplug`, `edge_node` + nested `drivers`). No per-service config files.

**Which service reads which section** (by `cfg.<Section>.<field>` usage in each `main.go`):

| section | sparkplug-host | edge-node | config-server |
|---|---|---|---|
| `server` (port) | yes (`main.go:109`) | no | yes (`main.go:184`) |
| `mqtt` | yes (`main.go:42-46`) | yes (`main.go:47-52`) | no |
| `storage` | yes (via `storage.NewRepositoryFactory`, `main.go:30`) | yes (via `storage.NewBBoltMetricBuffer`, `main.go:68`) | yes (via `storage.NewRepositoryFactory`, `main.go:28`) |
| `sparkplug` | yes (`main.go:46-53`) | yes (`main.go:38`) | no |
| `edge_node` | **no** | yes (`main.go:32,67-83,96-129`) | **no** |

**Verdict — does any service read another service's section?** No service reads another service's *section values* at runtime (host never touches `cfg.EdgeNode`; config-server never touches `cfg.MQTT`/`cfg.Sparkplug`/`cfg.EdgeNode`). **But all three parse and validate the entire struct**, including the `EdgeNodeConfig.Drivers` field whose `DriverEntry.Type` carries `validate:"required,oneof=modbus opcua opcda dnp3 s7 ethernetip"` (`config.go:71`). That means loading config in **config-server** (which has nothing to do with drivers) still runs the driver-type validator — a small, concrete leak of edge-node's concern into the shared config path.

**Separability:** the sections are **not cleanly partitionable into 3 disjoint sets** — `storage`, `mqtt`, `sparkplug`, `server` each overlap across two services. They *are* separable as a **shared base** (`server`/`mqtt`/`storage`/`sparkplug`) **+ per-service extension** (`edge_node` for edge only). Today nothing enforces that separation: it's one struct, one file, one `LoadConfig`.

## 5. `shared/mqtt/protobuf` boundary

- **Files** (`internal/shared/mqtt/protobuf/`): `sparkplug_b.proto`, `sparkplug_b.pb.go` (generated), `sparkplug_b.go` (hand-written conversion helpers), `sparkplug_b_test.go`.
- **Imports:** `sparkplug_b.go:8-9` imports `internal/core/domain` and `internal/core/ports`; the generated `sparkplug_b.pb.go` imports only `google.golang.org/protobuf` (pure). So the *package* is split: the `.pb.go` is a clean leaf, the hand-written `sparkplug_b.go` binds the package to `domain.Metric` / `domain.MetricDataType` / `ports.MetricPayload` (e.g. `ExtractDomainMetrics` at `sparkplug_b.go:237` returns `[]*domain.Metric`, `convertMetricToProto` at `:45` takes `ports.MetricPayload`).
- **Who imports it** (grep for `internal/shared/mqtt/protobuf` across `internal/` + `cmd/`): exactly two files, both in the mqtt adapter —
  - `internal/adapters/secondary/mqtt/sparkplug_client.go:18`
  - `internal/adapters/secondary/mqtt/edge_node_client.go:16`
  No `cmd/` imports it directly; `application` does **not** import it; `config-server` does **not** reach it. So protobuf is a dependency of the **mqtt adapter only**; host and edge get it transitively via that adapter.
- **Back-dependency / leaf check:** the package depends **inward** on `core/domain` + `core/ports` (the correct hexagonal direction). It does **not** depend on any adapter, on `application`, or on `config`. `core` does not depend back on protobuf. So there is no cycle and no outward reach.
- **Verdict — cleanly extractable?** **Partially.** The generated `.pb.go` + `.proto` are a pure, trivially extractable leaf. The package **as a whole** is not a clean standalone module because `sparkplug_b.go`'s conversion helpers depend on `core/domain` + `core/ports`. To extract the whole package you must either (a) also extract `core/domain` + `core/ports`, or (b) split the conversion helpers out of the protobuf package (keep `.proto`+`.pb.go` as a pure shared module; move `CreateSparkplugPayload`/`ExtractDomainMetrics` into the mqtt adapter or a separate `protobufconv` package). The dependency *direction* is clean, so it is a viable shared-module boundary; the only blocker is the package bundling generated code with domain-coupled conversion code.

## 6. Verdict

The **shared core is genuinely shared and cleanly hexagonal**: `core/domain`, `core/ports`, `config`, `application`, `secondary/storage`, `secondary/repository` are reached by all three services, and the dependency direction is strictly inward — `application` imports only `core/domain` + `core/ports` (verified for every `application/*.go`), `storage` imports only `config` + `core/*` + `repository`, `repository` imports only `core/domain`, the `mqtt` adapter imports only `core/*` + `protobuf`. There are **no adapter→adapter edges except through shared ports**, and **no cycles**. That core (6 packages) is a natural shared module and a multi-module split is mechanically feasible.

However, **three packages bundle multiple services' code into one Go package**, and those are the real coupling — not the dependency *direction* but the package *granularity*:

1. **`internal/adapters/primary/rest`** is the dominant hotspot. One package, two HTTP frameworks: `handler.go` is gin (for the host's `ApplicationService` REST API), `config_handler.go` is gofr (for config-server's `ConfigHandler`). Because Go compiles a package as a unit, **the host binary drags in gofr + paho v1** (`sparkplug-host` = 896 deps) and **config-server drags in gin + gorilla/mux** (`config-server` = 884 deps) — each service paying for a framework the other service uses. Both services would shed hundreds of transitive deps if `rest` were split along the gin/gofr seam (or into per-service packages).
2. **`internal/application`** is one package holding all three services' use cases (`ApplicationService` for host, `ConfigService`+`ConfigReloader` for config-server, `EdgeNodeService`+`StoreForwardService` for edge). This is *lightweight* coupling — `application` depends only on ports/domain/config, so it pulls no heavy third-party libs — but every binary still compiles the other services' use-case code.
3. **`internal/config`** is one struct + one `config.yaml` + one `LoadConfig` for all services. No service reads another's *values*, but all unmarshal and validate the whole struct (including edge's driver-type validator running inside config-server).

**Implication for the monorepo-vs-split decision:** the toolchain already isolates per-binary builds well — `go build ./cmd/edge-node` yields a 345-dep binary with no gofr/gin, proving that once package-level tangles are fixed, the module boundary can be drawn cleanly. The dependency *direction* supports a multi-module `go.work` or split-repo split (no cycles, inward-only edges, a clear shared-core set of 6 packages + a near-extractable `protobuf` boundary). But a *clean* split requires first partitioning the three bundled packages (`rest`, `application`, `config`) along service lines; today they are the seams where the services are stitched together. The single `go.mod` does not itself cause bloat for targeted `go build ./cmd/<svc>`, but it does force the *union* of all deps on any `go build ./...` / CI lint pass and prevents consumers from importing a lean shared core without also picking up gofr/gin/drivers. This picture argues for: (a) split `rest` and `application` by service as the first move (highest bloat reduction, lowest risk), (b) decide whether `protobuf` keeps its conversion helpers or becomes a pure generated leaf, (c) then the module structure decision becomes a clean choice between a single-module monorepo with per-service subpackages vs. a `go.work` multi-module with a shared `core`+`config`+`protobuf` module and per-service modules — the evidence here is compatible with either, provided (a) is done first.
