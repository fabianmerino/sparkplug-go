# Copilot Instructions for Sparkplug Host App

## Architecture Overview

This is a **Go hexagonal architecture** application implementing a Sparkplug v3.0 Primary Host Application. It manages MQTT-based industrial IoT communication using the Sparkplug B specification.

### Layer Structure
```
cmd/                    → Entry points (sparkplug-host, edge-node)
internal/
  core/
    domain/             → Domain models: Node, Device, Metric (with statuses)
    ports/              → Interfaces: repositories, services (ApplicationService, SparkplugService)
  adapters/
    primary/            → Inbound: REST (Gin), WebSocket (real-time updates)
    secondary/          → Outbound: MQTT (paho.golang/autopaho), Storage (BBolt/memory), Modbus
  application/          → Use case implementations
  config/               → Viper-based configuration
  shared/mqtt/protobuf/ → Sparkplug B protobuf definitions and helpers
```

### Key Data Flow
1. **Host App (MQTT → Domain)**: `SparkplugClient` receives BIRTH/DEATH/DATA messages → updates repositories → publishes via `MetricsPublisher` to WebSocket clients
2. **Host App (REST/WS → MQTT)**: Commands flow through `ApplicationService` → `SparkplugService.SendNodeCommand/SendDeviceCommand` → MQTT NCMD/DCMD topics
3. **Edge Node (Modbus → MQTT)**: `ModbusClient` polls devices → `EdgeNodeService` converts to metrics → `EdgeNodeClient` publishes DDATA
4. **Rebirth Pattern**: `RebirthManager` requests node rebirth via `Node Control/Rebirth` metric on stale/offline nodes

## Edge Node Architecture

The `cmd/edge-node` application acts as a Sparkplug B Edge of Network (EoN) Node.

- **State Management**: Uses in-memory repositories (`NewMemoryNodeRepository`) as it doesn't require persistence across restarts.
- **Modbus Integration**:
  - Configured via TOML (`config/modbus_register_config.toml`) or hardcoded fallback.
  - `ModbusClient` handles TCP/RTU connections and register polling.
  - Maps Modbus registers (Coils, Holding, etc.) to Sparkplug metrics.
- **Lifecycle**:
  1. Connects to MQTT & Modbus
  2. Publishes NBIRTH (Node Birth)
  3. Publishes DBIRTH (Device Birth) for configured Modbus devices
  4. Enters polling loop to publish DDATA (Device Data) on change/interval

## Conventions

### Code Style
- **Language**: Go 1.24+, comments in English (some Spanish legacy exists)
- **Naming**: camelCase variables, PascalCase structs, snake_case JSON keys
- **Interfaces**: Defined in `internal/core/ports/`, implemented in adapters
- **DTOs**: REST layer uses separate DTOs ([gin/dto.go](internal/adapters/primary/rest/gin/dto.go), [gofr/config_handler.go](internal/adapters/primary/rest/gofr/config_handler.go)) mapped from domain models

### Domain Model Patterns
```go
// Status constants follow ONLINE/OFFLINE/STALE pattern
type NodeStatus string
const (
    NodeStatusOnline  NodeStatus = "ONLINE"
    NodeStatusOffline NodeStatus = "OFFLINE"
    NodeStatusStale   NodeStatus = "STALE"
)

// Domain entities use UUID-based IDs
node := domain.NewNode(groupID, nodeID)  // Auto-generates UUID
```

### MQTT/Sparkplug Patterns
- **Topic format**: `spBv1.0/{groupID}/{messageType}/{nodeID}[/{deviceID}]`
- **Message types**: NBIRTH, NDEATH, DBIRTH, DDEATH, DDATA, NCMD, DCMD
- **Payloads**: Protobuf (primary) with JSON fallback for compatibility
- **STATE topic**: `spBv1.0/STATE/{hostAppID}` for host online/offline announcements

### Repository Pattern
All repositories implement interfaces in `ports/repositories.go`:
```go
type NodeRepository interface {
    Save(node *domain.Node) error
    FindByID(id string) (*domain.Node, error)
    FindByGroupAndNodeID(groupID, nodeID string) (*domain.Node, error)
    FindAll() ([]*domain.Node, error)
    Delete(id string) error
}
```

## Development Commands

```bash
make build          # Build to ./build/sparkplug-host
make run            # Build and run with data/ directory
make test           # Run all tests with -v
make deps           # go mod tidy && download
make docker-build   # Build Docker image
make docker-run     # Run container with mounted config/data
```

## Configuration

Priority: CLI args > Environment vars > config.yaml

Key environment variables:
- `SPARKPLUG_MQTT_BROKER_URL` - MQTT broker connection
- `SPARKPLUG_STORAGE_TYPE` - "bbolt" (persistent) or "memory"
- `SPARKPLUG_AUTO_DISCOVERABLE` - Enable/disable auto node discovery on NBIRTH

### Modbus Configuration
Defined in `config/modbus_register_config.toml`:
- **Structure**: `[[devices]]` array containing register definitions.
- **Register Types**: `discrete_inputs`, `coils`, `input_registers`, `holding_registers`.
- **Data Types**: `INT16`, `UINT16`, `FLOAT32`, `FIXED` (scaled integer), `STRING`.
- **Byte Order**: Configurable per register (e.g., "ABCD", "CDAB").

## Testing Patterns

Uses `testify` for assertions and mocks. Mock services implement port interfaces:
```go
type mockAppService struct{ mock.Mock }
// See internal/adapters/primary/rest/gin/handler_test.go for patterns
```

## Key Integration Points

- **MQTT Client**: `paho.golang/autopaho` with auto-reconnect via `ConnectionManager`
- **Protobuf**: Generated from `sparkplug_b.proto`, helpers in `sparkplug_b.go`
- **WebSocket**: Real-time updates via `MetricsPublisher` interface
- **Storage**: Factory pattern in `repository_factory.go` selects BBolt or memory

## Important Files

- [sparkplug_client.go](internal/adapters/secondary/mqtt/sparkplug_client.go) - Main MQTT handler, message routing
- [edge_node_client.go](internal/adapters/secondary/mqtt/edge_node_client.go) - Edge Node MQTT client implementation
- [modbus_client.go](internal/adapters/secondary/modbus/modbus_client.go) - Modbus TCP/RTU communication
- [application_service_impl.go](internal/application/application_service_impl.go) - Core business logic
- [bbolt_repository.go](internal/adapters/secondary/storage/bbolt_repository.go) - Persistent storage with caching
- [protobuf/sparkplug_b.go](internal/shared/mqtt/protobuf/sparkplug_b.go) - Metric conversion helpers
