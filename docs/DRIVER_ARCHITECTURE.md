# Driver Architecture

## Overview

The Sparkplug Host App uses an extensible driver architecture to support multiple industrial communication protocols. This document explains how the driver system works and how to add new protocols.

## Architecture

### Core Components

1. **IndustrialDriver Interface** ([ports/drivers.go](../internal/core/ports/drivers.go))
   - Defines the contract that all protocol drivers must implement
   - Provides lifecycle management (Init, Start, Stop)
   - Supports data collection and command execution
   - Enables hot-reload of configuration

2. **DriverFactory** ([drivers/factory.go](../internal/adapters/secondary/drivers/factory.go))
   - Factory pattern for creating drivers by type
   - Registers driver constructors at startup
   - Creates driver instances from configuration

3. **ConfigWatcher** ([drivers/config_watcher.go](../internal/adapters/secondary/drivers/config_watcher.go))
   - Monitors driver configuration files for changes
   - Debounces file change events (500ms)
   - Triggers hot-reload when configs change

### Driver Interface

```go
type IndustrialDriver interface {
    // Lifecycle
    Init(ctx context.Context) error
    Start() error
    Stop() error
    IsConnected() bool

    // Device Management
    GetDevices() []DeviceInfo

    // Data Handling
    RegisterDataHandler(handler DataHandler)

    // Command Execution
    ExecuteCommand(deviceID, metricName string, value any) error

    // Configuration
    ReloadConfig(configPath string) error

    // Metadata
    Name() string
    Type() string
}
```

## Supported Protocols

### Modbus (TCP/RTU)

**Status**: ✅ Implemented

**Configuration**: `config/modbus_devices.yaml`

**Features**:
- TCP and RTU connections
- Read/Write support for all register types (Coils, Discrete Inputs, Holding, Input)
- Multiple data types (INT16, UINT16, FLOAT32-IEEE, STRING, FIXED)
- Configurable byte order
- Hot-reload support

**Example Configuration**:
```yaml
connection:
  type: tcp
  address: "127.0.0.1:502"
  timeout: 5s
  transmission_mode: auto

devices:
  - id: meter1
    name: "Energy Meter"
    slave_id: 1
    poll_interval: 2s
    registers:
      holding_registers:
        - name: voltage_l1
          address: 0
          data_type: FLOAT32-IEEE
          unit: "V"
```

### OPC-UA

**Status**: ✅ Implemented

**Configuration**: `config/opcua_devices.yaml`

**Features**:
- Client/Server communication
- Security policies (None, Basic128Rsa15, Basic256, etc.)
- Multiple authentication modes (Anonymous, Username, Certificate)
- Read/Write nodes with data type conversion
- Namespace-aware node ID parsing
- Polling-based data collection
- Hot-reload support

**Example Configuration**:
```yaml
connection:
  endpoint: "opc.tcp://127.0.0.1:49320"
  security_policy: "None"
  security_mode: "None"
  auth_mode: "Anonymous"
  timeout: 10s
  request_timeout: 5s

devices:
  - id: demo_server
    name: "Demo OPC-UA Server"
    namespace: 2
    poll_interval: 2s
    nodes:
      - name: temperature
        node_id: "s=PLC1.Temperature"
        data_type: Float
        unit: "°C"
        writable: false
```

### DNP3

**Status**: ✅ Implemented (Stub)

**Configuration**: `config/dnp3_devices.yaml`

**Features**:
- TCP and serial communication support
- Master/Outstation architecture
- Binary inputs/outputs (status and control)
- Analog inputs/outputs (measurements and setpoints)
- Counter points (accumulated values)
- Integrity polling
- Unsolicited response support
- Scale and offset transformations
- Hot-reload support

**Note**: Current implementation is a stub/skeleton. Full DNP3 protocol stack requires integration with a DNP3 library or custom implementation.

**Example Configuration**:
```yaml
connection:
  type: tcp
  address: "127.0.0.1:20000"
  timeout: 10s

master:
  address: 1
  response_timeout: 5s
  enable_unsolicited: true

outstations:
  - id: substation_01
    name: "Distribution Substation 01"
    address: 10
    poll_interval: 5s
    points:
      binary_inputs:
        - name: breaker_status
          index: 0
          description: "Main breaker status"
      analog_inputs:
        - name: voltage_phase_a
          index: 0
          data_type: Float
          unit: "V"
```

### Siemens S7

**Status**: 📋 Planned

**Configuration**: `config/s7_devices.yaml`

**Features** (Planned):
- S7-300/400/1200/1500 support
- Read/Write DB, Merker, Input, Output
- PLC lifecycle monitoring

### EtherNet/IP

**Status**: 📋 Planned

**Configuration**: `config/ethernetip_devices.yaml`

**Features** (Planned):
- Implicit/Explicit messaging
- Class 1/Class 3 connections
- CIP object browsing

## Adding a New Protocol

### Step 1: Define Configuration Structure

Create `internal/adapters/secondary/<protocol>/<protocol>_yaml_config.go`:

```go
type ProtocolFileConfig struct {
    Connection ProtocolConnection `yaml:"connection" validate:"required"`
    Devices    []ProtocolDevice   `yaml:"devices" validate:"required,dive"`
}

type ProtocolConnection struct {
    // Connection-specific fields
}

type ProtocolDevice struct {
    ID           string        `yaml:"id" validate:"required"`
    Name         string        `yaml:"name"`
    PollInterval time.Duration `yaml:"poll_interval" validate:"required"`
    // Device-specific fields
}

func LoadProtocolConfig(path string) (*ProtocolFileConfig, []ports.DeviceInfo, error) {
    // Load and validate YAML
    // Convert to DeviceInfo structs
    // Return config and device list
}
```

### Step 2: Implement Driver

Create `internal/adapters/secondary/<protocol>/<protocol>_driver.go`:

```go
type ProtocolDriver struct {
    name         string
    configPath   string
    config       *ProtocolFileConfig
    devices      []ports.DeviceInfo
    client       *ProtocolClient // Your protocol client
    dataHandler  ports.DataHandler
    mu           sync.RWMutex
    stopChan     chan struct{}
    wg           sync.WaitGroup
}

func NewProtocolDriver(configPath string) (ports.IndustrialDriver, error) {
    config, devices, err := LoadProtocolConfig(configPath)
    if err != nil {
        return nil, err
    }

    return &ProtocolDriver{
        name:       "Protocol Driver",
        configPath: configPath,
        config:     config,
        devices:    devices,
        stopChan:   make(chan struct{}),
    }, nil
}

// Implement all IndustrialDriver interface methods
func (d *ProtocolDriver) Init(ctx context.Context) error {
    // Initialize protocol client
    // Connect to devices
    return nil
}

func (d *ProtocolDriver) Start() error {
    // Start polling goroutines for each device
    for _, device := range d.devices {
        d.wg.Add(1)
        go d.pollDevice(device)
    }
    return nil
}

func (d *ProtocolDriver) pollDevice(device ports.DeviceInfo) {
    defer d.wg.Done()
    ticker := time.NewTicker(device.PollInterval)
    defer ticker.Stop()

    for {
        select {
        case <-ticker.C:
            metrics := d.readDevice(device.ID)
            if d.dataHandler != nil {
                d.dataHandler(device.ID, metrics)
            }
        case <-d.stopChan:
            return
        }
    }
}

func (d *ProtocolDriver) Stop() error {
    close(d.stopChan)
    d.wg.Wait()
    // Disconnect client
    return nil
}

func (d *ProtocolDriver) ExecuteCommand(deviceID, metricName string, value any) error {
    // Write value to device
    return nil
}

func (d *ProtocolDriver) ReloadConfig(configPath string) error {
    // Reload configuration
    // Restart polling with new config
    return nil
}
```

### Step 3: Register Driver

In `cmd/edge-node/main.go`, register your driver:

```go
import (
    "github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/protocol"
)

func main() {
    // ...
    factory := drivers.NewDriverFactory()

    // Register all drivers
    factory.Register("modbus", modbus.NewModbusDriver)
    factory.Register("protocol", protocol.NewProtocolDriver) // ← Add this

    // ...
}
```

### Step 4: Add Configuration

Create `config/<protocol>_devices.yaml`:

```yaml
connection:
  # Connection parameters

devices:
  - id: device1
    name: "Device 1"
    poll_interval: 2s
    # Device-specific parameters
```

Update `config/config.yaml`:

```yaml
edge_node:
  enabled: true
  hot_reload: true
  drivers:
    - type: modbus
      config_file: "config/modbus_devices.yaml"
    - type: protocol
      config_file: "config/protocol_devices.yaml"  # ← Add this
```

### Step 5: Test

```bash
# Build
make build

# Run edge-node
.\build\edge-node.exe

# Check logs for:
# - "Registered driver: protocol"
# - "Initializing driver: protocol"
# - "Started driver: protocol"
# - "Connected to <protocol>..."
```

## Hot-Reload

When `hot_reload: true` is enabled:

1. ConfigWatcher monitors all driver config files
2. On file change (with 500ms debounce):
   - Calls `driver.ReloadConfig(path)`
   - Driver reloads configuration
   - Restarts polling with new parameters
3. No downtime - existing connections maintained during reload

**Note**: Main `config.yaml` changes require application restart.

## Data Flow

```
┌──────────────┐
│ Protocol     │
│ Device       │
└──────┬───────┘
       │
       ▼
┌──────────────┐      ┌──────────────┐
│ Protocol     │─────▶│ Data Handler │
│ Driver       │      │ (callback)   │
└──────────────┘      └──────┬───────┘
       ▲                     │
       │                     ▼
       │              ┌──────────────┐
       │              │ EdgeNode     │
       │              │ Service      │
       │              └──────┬───────┘
       │                     │
       │                     ▼
       │              ┌──────────────┐
       │              │ EdgeNode     │
       │              │ MQTT Client  │
       │              └──────┬───────┘
       │                     │
       │                     ▼
┌──────┴───────┐      ┌──────────────┐
│ Command      │◀─────│ MQTT Broker  │
│ Handler      │      │ (Sparkplug B)│
└──────────────┘      └──────────────┘
```

## Best Practices

### Error Handling

- Log errors but don't crash
- Use exponential backoff for reconnection
- Validate all configuration on load

### Performance

- Use goroutines for parallel device polling
- Implement connection pooling if protocol supports it
- Cache device metadata to reduce round-trips

### Configuration

- Use validation tags (`validate:"required"`)
- Provide sensible defaults
- Support both absolute and relative paths

### Testing

```go
func TestProtocolDriver_Init(t *testing.T) {
    driver, err := NewProtocolDriver("testdata/config.yaml")
    require.NoError(t, err)

    err = driver.Init(context.Background())
    assert.NoError(t, err)
    assert.True(t, driver.IsConnected())
}
```

## Troubleshooting

### Driver not loading

Check:
- Driver registered in `main.go`
- Config file path correct in `config.yaml`
- YAML syntax valid
- Validation passing

### Connection fails

Check:
- Network connectivity
- Device address/port correct
- Credentials (if required)
- Firewall rules

### Hot-reload not working

Check:
- `hot_reload: true` in `config.yaml`
- File save actually triggers OS file events
- No syntax errors in updated config
- Check logs for reload errors

## References

- [IndustrialDriver Interface](../internal/core/ports/drivers.go)
- [Modbus Driver Implementation](../internal/adapters/secondary/modbus/modbus_driver.go)
- [Factory Pattern](../internal/adapters/secondary/drivers/factory.go)
- [Configuration Schema](../internal/config/config.go)
