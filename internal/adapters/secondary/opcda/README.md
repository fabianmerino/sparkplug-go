# OPC-DA Driver

Driver implementation for OPC-DA (OLE for Process Control - Data Access) protocol using the `github.com/huskar-t/opcda` library.

## Important: Windows Only

**OPC-DA only works on Windows** because it relies on COM/DCOM (Component Object Model) technology. This driver will **not** work on Linux or macOS.

## Features

- ✅ Connect to OPC-DA servers using ProgID
- ✅ Support for multiple groups with different update rates
- ✅ Subscribe to data changes (push-based updates)
- ✅ Synchronous tag reading
- ✅ Write to writable tags
- ✅ Automatic type conversion to Sparkplug B
- ✅ Quality and timestamp handling
- ✅ Dead band configuration per group

## Configuration

Configuration file: `config/opcda_config.yaml`

```yaml
server:
  host: "localhost"
  prog_id: "Matrikon.OPC.Simulation.1"
  update_rate: 1000  # milliseconds

groups:
  - name: "Simulation_Group"
    id: "sim_group_1"
    update_rate: 1000
    dead_band: 0.0

    tags:
      - name: "Random.Boolean"
        address: "Random.Boolean"
        data_type: "boolean"
        description: "Random boolean value"

      - name: "Random.Real8"
        address: "Random.Real8"
        data_type: "float64"
        description: "Random 64-bit float"
        writable: true
```

### Configuration Fields

#### Server
- `host` (required): OPC server host ("localhost" or remote machine name)
- `prog_id` (required): OPC server ProgID (e.g., "Matrikon.OPC.Simulation.1")
- `update_rate` (optional): Default group update rate in milliseconds (default: 1000)

#### Groups
- `name` (required): Human-readable group name
- `id` (required): Unique group identifier
- `update_rate` (optional): Override server default update rate for this group
- `dead_band` (optional): Dead band percentage (0.0-100.0) for change detection

#### Tags
- `name` (required): Metric name in Sparkplug
- `address` (required): OPC item ID (e.g., "Random.Boolean")
- `data_type` (optional): Data type hint (boolean, int8, int16, int32, uint8, uint16, uint32, float32, float64, string, datetime)
- `description` (optional): Human-readable description
- `writable` (optional): Can this tag be written to? (default: false)

## Supported Data Types

- `boolean` - Boolean values
- `int8`, `int16`, `int32`, `int64` - Signed integers
- `uint8`, `uint16`, `uint32`, `uint64` - Unsigned integers
- `float32`, `float64` - Floating point numbers
- `string` - Text values
- `datetime` - Timestamps

## Usage Example

```go
import (
    "github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/opcda"
)

// Create driver
driver, err := opcda.NewOPCDADriver("config/opcda_config.yaml")
if err != nil {
    log.Fatal(err)
}

// Initialize
if err := driver.Init(context.Background()); err != nil {
    log.Fatal(err)
}

// Register data handler
driver.RegisterDataHandler(func(deviceID string, metrics []ports.MetricPayload) error {
    for _, metric := range metrics {
        log.Printf("Device: %s, Metric: %s, Value: %v", deviceID, metric.Name, metric.Value)
    }
    return nil
})

// Start processing
if err := driver.Start(); err != nil {
    log.Fatal(err)
}

// Write to a tag
err = driver.ExecuteCommand("sim_group_1", "Random.Real8", 123.45)
if err != nil {
    log.Printf("Error writing: %v", err)
}

// Stop when done
defer driver.Stop()
```

## Architecture

### Components

1. **OPCDADriver** (`opcda_driver.go`)
   - Implements `ports.IndustrialDriver` interface
   - Manages lifecycle and coordinates data flow
   - Converts OPC-DA events to Sparkplug metrics

2. **OPCDAClient** (`opcda_client.go`)
   - Manages connection to OPC-DA server
   - Creates groups and adds items
   - Processes data change callbacks
   - Handles synchronous read/write operations

3. **OPCDAConfig** (`opcda_config.go`)
   - Loads and validates YAML configuration
   - Provides structured configuration objects

### Data Flow

```
OPC-DA Server
    ↓
OPCDAClient (receives data change callbacks)
    ↓
DataChangeEvent channel
    ↓
OPCDADriver.processDataChanges()
    ↓
Convert to MetricPayload
    ↓
DataHandler callback
    ↓
Sparkplug B publishing
```

### Push-Based Updates

Unlike Modbus (polling), OPC-DA uses **push-based updates**:
- Groups subscribe to data changes
- Server notifies client when values change
- Dead band prevents excessive updates
- More efficient than continuous polling

## Testing Options

### Option 1: KEPServerEX (Production Grade - Recommended)

KEPServerEX is the industry-standard OPC server used in real production environments.

**Setup Guide**: See [OPCDA_KEPSERVER_SETUP.md](../../../../docs/OPCDA_KEPSERVER_SETUP.md) for detailed configuration

**Quick Start**:
```yaml
server:
  host: "localhost"
  prog_id: "Kepware.KEPServerEX.V6"  # or V5

groups:
  - name: "Production_Data"
    id: "prod_data"
    tags:
      - name: "Line_Running"
        address: "Channel1.Device1.Line1_Running"
        data_type: "boolean"
```

**Example Config**: `config/opcda_kepserver_example.yaml`

### Option 2: Matrikon OPC Simulation Server (Testing Only)

1. **Download** from MatrikonOPC website (free)
2. **ProgID**: `Matrikon.OPC.Simulation.1`
3. **Config Example**: `config/opcda_config.yaml`

```yaml
server:
  host: "localhost"
  prog_id: "Matrikon.OPC.Simulation.1"
```

## Common OPC-DA ProgIDs

| OPC Server | ProgID | Manufacturer |
|------------|--------|--------------|
| **KEPServerEX v6** | `Kepware.KEPServerEX.V6` | PTC/Kepware ⭐ |
| **KEPServerEX v5** | `Kepware.KEPServerEX.V5` | PTC/Kepware |
| Matrikon Simulation | `Matrikon.OPC.Simulation.1` | MatrikonOPC |
| RSLinx Classic | `RSLinx OPC Server` | Rockwell Automation |
| SIMATIC NET | `OPC.SimaticNET` | Siemens |
| Ignition OPC-DA | `Ignition OPC-DA Server` | Inductive Automation |

⭐ = Most commonly used in production environments

## Troubleshooting

### "Failed to initialize COM"
- Ensure running on Windows
- Run with Administrator privileges
- Check DCOM configuration

### "Failed to connect to OPC server"
- Verify ProgID is correct
- Check server is running
- Verify DCOM permissions
- For remote: configure DCOM security

### "Failed to add items"
- Check tag addresses exist on server
- Use OPC browsing tool to verify addresses
- Check case sensitivity of addresses

### No data changes received
- Verify update_rate is reasonable
- Check dead_band isn't too large
- Ensure tags are active in OPC server
- Check OPC server quality codes

## Limitations

- **Windows only** - Cannot run on Linux/macOS
- **COM dependencies** - Requires proper DCOM configuration
- **Single-threaded COM** - Go runtime manages COM threading
- **No OPC-UA support** - This is classic OPC-DA only

## Migration from OPC-DA to OPC-UA

For cross-platform support, consider migrating to OPC-UA:
- Use `internal/adapters/secondary/opcua` driver
- OPC-UA works on Linux/Windows/macOS
- No COM dependencies
- Better security and performance

## References

- [OPC Foundation](https://opcfoundation.org/)
- [huskar-t/opcda GitHub](https://github.com/huskar-t/opcda)
- [OPC-DA Specification](https://opcfoundation.org/developer-tools/specifications-classic)
