# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

Go implementation of a Sparkplug v3.0 **Primary Host Application** and **Edge of Network (EoN) Node** for industrial IoT over MQTT (Sparkplug B). Module path is `github.com/fabianmerino/sparkplug-go` (repo folder is `sparkplug-host-app`).

## Commands

```bash
make build          # Build host app to ./build/sparkplug-host (via the host module)
make run            # Build and run the host app (creates data/ dir)
make test           # Loops core, host, edge, config-server with GOWORK=off go test -v ./...
make deps           # Loops core, host, edge, config-server with GOWORK=off go mod tidy && go mod download
make docker-build   # Build Docker image
make docker-run     # Run container with mounted config/ and data/
```

This is a multi-module workspace (`go.work` at the repo root, `use`-ing `core/`, `host/`, `edge/`, `config-server/`). Local dev works across modules without `replace` directives. Each service's `go.mod` pins `core` to a tagged version (e.g. `core/v0.1.0`); CI/per-module builds use `GOWORK=off` so they validate against that published `core` requirement rather than the local workspace copy.

Other entry points (not covered by the Makefile):

```bash
go build -o build/edge-node ./edge/cmd/edge-node                  # Edge Node with industrial drivers
go build -o build/config-server ./config-server/cmd/config-server # GoFr-based config admin server + dashboard
```

Run a single test:

```bash
cd host && GOWORK=off go test -v -run TestName ./adapters/primary/rest/gin/
```

`.air.toml` exists for live-reload development with [air](https://github.com/air-verse/air) (`air` from the repo root).

## Architecture

Hexagonal (ports and adapters). Interfaces live in `core/ports/`, implementations in `internal/adapters/`.

```
cmd/                    → Entry points: sparkplug-host (Primary Host), edge-node (EoN), config-server
core/
  domain/               → Domain models: Node, Device, Metric (status ONLINE/OFFLINE/STALE), Config
  ports/                → Interfaces: repositories, ApplicationService, SparkplugService, IndustrialDriver
  application/          → Use case implementations
internal/
  adapters/
    primary/            → Inbound: REST (Gin), WebSocket (real-time updates)
    secondary/          → Outbound: mqtt, storage (BBolt/memory), drivers (factory + hot-reload),
                          modbus, opcua, opcda, dnp3, s7
  config/               → Viper-based config (priority: CLI args > env vars > config/config.yaml)
  shared/mqtt/protobuf/ → Sparkplug B protobuf definitions and conversion helpers
```

### Key data flows

1. **Host App (MQTT → Domain)**: `SparkplugClient` receives NBIRTH/NDEATH/DBIRTH/DDEATH/DDATA → updates repositories → pushes to WebSocket clients via `MetricsPublisher`.
2. **Host App (REST/WS → MQTT)**: Commands flow through `ApplicationService` → `SparkplugService.SendNodeCommand/SendDeviceCommand` → NCMD/DCMD topics.
3. **Edge Node (driver → MQTT)**: Drivers poll industrial devices → `EdgeNodeService` converts to metrics → publishes DBIRTH/DDATA.
4. **Rebirth**: `RebirthManager` requests `Node Control/Rebirth` on stale/offline nodes; on startup the host loads persisted state, marks stale entries, and requests rebirth.

### Driver system

`internal/adapters/secondary/drivers/factory.go` holds a registry (`Register(driverType, constructor)`); each protocol package (modbus, opcua, opcda, dnp3, s7) implements the `IndustrialDriver` port. Drivers are enabled per-type in `config/config.yaml` under `edge_node.drivers`, each pointing to its own device config file (YAML/TOML). Hot-reload of device configs uses fsnotify — no restart needed. See [docs/DRIVER_ARCHITECTURE.md](docs/DRIVER_ARCHITECTURE.md) before adding a protocol, and [docs/TESTING_DRIVERS.md](docs/TESTING_DRIVERS.md) for driver testing.

### Sparkplug conventions

- Topic format: `spBv1.0/{groupID}/{messageType}/{nodeID}[/{deviceID}]`; host state on `spBv1.0/STATE/{hostAppID}`.
- Payloads are Protobuf (primary) with JSON fallback for compatibility.
- MQTT client is `paho.golang/autopaho` with auto-reconnect.

### Persistence

Storage factory (`internal/adapters/secondary/storage/repository_factory.go`) selects BBolt (persistent, default `data/sparkplug.db`) or in-memory per `SPARKPLUG_STORAGE_TYPE`. The Edge Node always uses in-memory repositories. All repositories implement the interfaces in `ports/repositories.go`.

### Store & forward

When `edge_node.store_forward.enabled` is set, `StoreForwardService` ([store_forward_service.go](core/application/store_forward_service.go)) decorates the Edge Node service: DDATA that can't reach the broker is queued in a BBolt-backed FIFO ([bbolt_metric_buffer.go](internal/adapters/secondary/storage/bbolt_metric_buffer.go), port `ports.MetricBuffer`) and replayed in order after reconnection, preserving metric timestamps. New data queues behind any pending backlog so ordering is never violated.

### Driver status

Modbus (TCP/RTU), OPC-UA, OPC-DA (Windows only) and Siemens S7 are fully implemented (reads and writes). DNP3 is a polling master (integrity poll per interval, CROB/analog-output writes via Direct Operate) built on `nblair2/go-dnp3`; unsolicited responses between polls are not processed. EtherNet/IP is not implemented.

## Conventions

- Comments and identifiers in English (some Spanish legacy exists; README is in Spanish).
- REST layer uses DTOs ([gin/dto.go](internal/adapters/primary/rest/gin/dto.go), [gofr config handlers](internal/adapters/primary/rest/gofr/config_handler.go)) mapped from domain models — don't expose domain structs directly. The `rest/gin` and `rest/gofr` subpackages are kept separate so the host binary does not pull in `gofr` and the config-server does not pull in `gin`.
- Domain entities generate UUID ids via constructors (e.g. `domain.NewNode(groupID, nodeID)`).
- Tests use `testify` assertions and mocks implementing the port interfaces; see [gin/handler_test.go](internal/adapters/primary/rest/gin/handler_test.go) for the pattern.
- Config env vars are prefixed `SPARKPLUG_` (e.g. `SPARKPLUG_MQTT_BROKER_URL`, `SPARKPLUG_STORAGE_TYPE`).

## Agent skills

### Issue tracker

Issues live in this repo's GitHub Issues (`fabianmerino/sparkplug-go`), operated via the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

Five canonical triage roles, labels equal to their names (`needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`). See `docs/agents/triage-labels.md`.

### Domain docs

Single-context layout: `CONTEXT.md` at the repo root and ADRs under `docs/adr/`. See `docs/agents/domain.md`.
