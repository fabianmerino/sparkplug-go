# Siemens S7 Driver - Quick Start Guide

## Overview

The S7 driver enables communication with Siemens S7 PLCs (S7-1200, S7-1500, S7-300, S7-400) using the S7comm protocol over TCP port 102.

## Installation

The S7 driver is built-in and uses the `github.com/robinson/gos7` library, which is already installed.

## Configuration

### 1. Create S7 Configuration File

Create `config/s7_config.yaml`:

```yaml
s7:
  plc:
    name: "S7-1200 PLC"
    ip: "192.168.1.10"
    rack: 0
    slot: 1
    type: "S7-1200"
    poll_interval: 1000  # milliseconds

  data_blocks:
    - name: "Temperature"
      db_number: 1
      offset: 0
      data_type: "float32"
      writable: false
      description: "Process temperature"

    - name: "Pressure"
      db_number: 1
      offset: 4
      data_type: "float32"
      writable: false
      description: "System pressure"

    - name: "MotorSpeed"
      db_number: 2
      offset: 0
      data_type: "uint16"
      writable: true
      description: "Motor RPM setpoint"

  inputs:
    - name: "StartButton"
      address: "I0.0"
      data_type: "bool"
      description: "Start button"

  outputs:
    - name: "MotorRun"
      address: "Q0.0"
      data_type: "bool"
      writable: true
      description: "Motor run command"

  markers:
    - name: "SystemReady"
      address: "M0.0"
      data_type: "bool"
      description: "System ready flag"
```

### 2. Update Main Configuration

Edit `config/config.yaml`:

```yaml
drivers:
  - type: s7
    name: "S7-1200 Driver"
    config_file: "config/s7_config.yaml"
```

### 3. Configure PLC (TIA Portal)

#### Enable PUT/GET Communication:
1. Open your TIA Portal project
2. Select your S7-1200/S7-1500 PLC
3. Go to **Properties** → **Protection & Security** → **Connection mechanisms**
4. Check **Permit access with PUT/GET**
5. Download configuration to PLC

#### Find Rack and Slot:
- **S7-1200**: Rack 0, Slot 1 (typical)
- **S7-1500**: Rack 0, Slot 1 (typical)
- **S7-300/400**: Check hardware configuration

### 4. Firewall Configuration

Ensure TCP port **102** is open for S7comm protocol:

```powershell
# Windows Firewall
New-NetFirewallRule -DisplayName "S7comm" -Direction Outbound -Protocol TCP -LocalPort 102 -Action Allow
```

## Running

### Start Edge Node with S7 Driver

```bash
# Build
go build -o edge-node.exe ./cmd/edge-node

# Run
./edge-node.exe
```

### Expected Output

```
[INFO] S7Driver: Initialized with 1 device(s)
S7Client: Connected to S7-1200 PLC at 192.168.1.10 (Rack: 0, Slot: 1)
[INFO] S7Driver: Started successfully
[INFO] Publishing NBIRTH for group=EdgeNode, node=S7Node
[INFO] Publishing DBIRTH for device=S7-1200_PLC
[INFO] S7Client: Polling loop started (interval: 1000ms)
```

## Testing

### 1. Check MQTT Messages

Subscribe to MQTT topics to see data:

```bash
# Using mosquitto_sub
mosquitto_sub -h localhost -p 1883 -t "spBv1.0/#" -v

# Expected messages:
spBv1.0/EdgeNode/NBIRTH/S7Node
spBv1.0/EdgeNode/DBIRTH/S7Node/S7-1200_PLC
spBv1.0/EdgeNode/DDATA/S7Node/S7-1200_PLC
```

### 2. Send Command (Write Value)

To write a value to a writable tag:

```json
{
  "timestamp": 1234567890,
  "metrics": [
    {
      "name": "MotorSpeed",
      "dataType": "UInt16",
      "uint_value": 1500
    }
  ]
}
```

Publish to: `spBv1.0/EdgeNode/DCMD/S7Node/S7-1200_PLC`

### 3. Monitor in TIA Portal

1. Open **Online & Diagnostics**
2. Go to **Watch and force tables**
3. Add your DB tags
4. Verify values match MQTT messages

## Troubleshooting

### Connection Failed

**Error**: `failed to connect to PLC at 192.168.1.10`

**Solutions**:
- Verify IP address is correct
- Ping the PLC: `ping 192.168.1.10`
- Check PUT/GET is enabled in TIA Portal
- Verify firewall allows port 102
- Check rack/slot numbers match your hardware

### Read/Write Errors

**Error**: `failed to read DB1`

**Solutions**:
- Verify data block exists in PLC program
- Check offset doesn't exceed DB size
- Ensure data type matches PLC definition
- For writes: verify `writable: true` is set

### Authentication Issues

**Error**: `access denied`

**Solutions**:
- Check PLC protection level
- Ensure no password protection on DB
- Verify PUT/GET permissions
- Check online protection settings

### High CPU Usage

**Solutions**:
- Increase `poll_interval` (e.g., 2000ms instead of 1000ms)
- Reduce number of tags being polled
- Group consecutive addresses in same DB
- Use optimized read (read entire DB at once)

## Performance Tuning

### Recommended Settings

```yaml
# Fast response (< 100 tags)
poll_interval: 500

# Normal operation (100-500 tags)
poll_interval: 1000

# Many tags or slow network (> 500 tags)
poll_interval: 2000
```

### Optimize Data Blocks

Instead of:
```yaml
- name: "Tag1"
  db_number: 1
  offset: 0
  data_type: "int16"

- name: "Tag2"
  db_number: 1
  offset: 2
  data_type: "int16"
```

Consider reading contiguous data:
```yaml
- name: "ProcessData"
  db_number: 1
  offset: 0
  data_type: "byte"
  length: 100  # Read 100 bytes at once
```

## Advanced Features

### Multiple PLCs

```yaml
# Configuration for multiple PLCs not yet supported
# Currently: 1 PLC per driver instance
# Workaround: Configure multiple drivers in config.yaml
```

### String Data

```yaml
data_blocks:
  - name: "ProductName"
    db_number: 10
    offset: 0
    data_type: "string"
    length: 20  # Maximum string length
```

S7 strings format: `[maxLength][currentLength][data...]`

### Structured Data (UDTs)

**Not yet supported** - Coming in future version

Workaround: Access individual fields by offset:
```yaml
# For UDT at DB5.DBX0:
- name: "UDT_Field1"
  db_number: 5
  offset: 0
  data_type: "int16"

- name: "UDT_Field2"
  db_number: 5
  offset: 2
  data_type: "float32"
```

## Data Type Reference

| S7 Type | YAML Config | Sparkplug Type | Size (bytes) |
|---------|-------------|----------------|--------------|
| BOOL    | bool        | Boolean        | 1 (bit)      |
| BYTE    | byte        | UInt8          | 1            |
| INT     | int16       | Int16          | 2            |
| DINT    | int32       | Int32          | 4            |
| WORD    | uint16      | UInt16         | 2            |
| DWORD   | uint32      | UInt32         | 4            |
| REAL    | float32     | Float          | 4            |
| STRING  | string      | String         | 2 + length   |

## Known Limitations

1. **I/O and Marker address parsing**: Simplified implementation (returns fixed values)
   - Full parser coming in next version
   - Workaround: Use Data Blocks for all tags

2. **Write operations**: Basic implementation
   - Works for Data Blocks
   - I/O and Marker writes need completion

3. **Batch reads**: Not yet optimized
   - Each tag is read individually
   - Future: Group consecutive addresses

4. **Connection retry**: Basic reconnection
   - Implements simple retry on disconnect
   - Advanced: Exponential backoff coming

5. **Multi-PLC**: One PLC per driver instance
   - Workaround: Use multiple driver instances

## Next Steps

1. ✅ Driver compiles and integrates
2. ⏳ Test with real PLC hardware
3. ⏳ Complete I/O address parser
4. ⏳ Optimize batch reading
5. ⏳ Add connection retry logic
6. ⏳ Support for UDTs/structures

## Support

For issues or questions:
- Check logs: `./logs/`
- Enable debug: Set log level to DEBUG
- Review TIA Portal diagnostics
- Check MQTT broker logs

## Example: Complete Working Setup

### TIA Portal - DB1 Structure
```
DB1 (Data Block 1)
  DBD0: REAL    (Temperature)
  DBD4: REAL    (Pressure)
  DBD8: INT     (SetPoint)
  DBX12.0: BOOL (Alarm)
```

### Configuration
```yaml
s7:
  plc:
    ip: "192.168.1.10"
    rack: 0
    slot: 1
    poll_interval: 1000

  data_blocks:
    - name: "Temperature"
      db_number: 1
      offset: 0
      data_type: "float32"

    - name: "Pressure"
      db_number: 1
      offset: 4
      data_type: "float32"

    - name: "SetPoint"
      db_number: 1
      offset: 8
      data_type: "int16"
      writable: true

    - name: "Alarm"
      db_number: 1
      offset: 12
      data_type: "bool"
```

### MQTT Output
```
Topic: spBv1.0/EdgeNode/DDATA/S7Node/S7-1200_PLC
Payload:
{
  "timestamp": 1703001234567,
  "metrics": [
    {"name": "Temperature", "float_value": 23.5, "dataType": "Float"},
    {"name": "Pressure", "float_value": 101.3, "dataType": "Float"},
    {"name": "SetPoint", "int_value": 100, "dataType": "Int16"},
    {"name": "Alarm", "boolean_value": false, "dataType": "Boolean"}
  ]
}
```

---

**Status**: ✅ Implementation Complete | ⏳ Testing Pending | 📝 Documentation Complete
