# Testing Industrial Protocol Drivers

Esta guía explica cómo probar cada driver implementado en el Edge Node.

## Modbus TCP/RTU

### Opción 1: ModSim (Windows)
1. Descargar [ModSim](https://www.modsim.com/)
2. Configurar como servidor TCP en puerto 5020
3. Agregar registros según la configuración en `config/modbus_devices.yaml`
4. Ejecutar el edge-node

### Opción 2: pymodbus simulator (Python)
```bash
pip install pymodbus
```

Crear `modbus_server.py`:
```python
from pymodbus.server.sync import StartTcpServer
from pymodbus.device import ModbusDeviceIdentification
from pymodbus.datastore import ModbusSequentialDataBlock, ModbusSlaveContext, ModbusServerContext

# Crear bloques de datos
store = ModbusSlaveContext(
    di=ModbusSequentialDataBlock(0, [0]*100),
    co=ModbusSequentialDataBlock(0, [0]*100),
    hr=ModbusSequentialDataBlock(0, [0]*100),
    ir=ModbusSequentialDataBlock(0, [0]*100)
)
context = ModbusServerContext(slaves=store, single=True)

# Iniciar servidor
StartTcpServer(context, address=("127.0.0.1", 5020))
```

Ejecutar:
```bash
python modbus_server.py
```

### Opción 3: Docker
```bash
docker run -p 5020:502 oitc/modbus-server
```

## OPC-UA

### Opción 1: Prosys OPC UA Simulation Server
1. Descargar [Prosys OPC UA Simulation Server](https://www.prosysopc.com/products/opc-ua-simulation-server/)
2. Ejecutar el servidor
3. Verificar el endpoint: `opc.tcp://localhost:53530/OPCUA/SimulationServer`
4. Actualizar `config/opcua_devices.yaml` con el endpoint correcto

### Opción 2: open62541 (C)
```bash
git clone https://github.com/open62541/open62541.git
cd open62541
mkdir build && cd build
cmake ..
make
./bin/examples/server
```

### Opción 3: Python opcua-asyncio
```bash
pip install asyncua
```

Crear `opcua_server.py`:
```python
import asyncio
from asyncua import Server

async def main():
    server = Server()
    await server.init()
    server.set_endpoint("opc.tcp://127.0.0.1:49320/freeopcua/server/")
    
    # Configurar namespace
    uri = "http://examples.freeopcua.github.io"
    idx = await server.register_namespace(uri)
    
    # Crear objeto
    myobj = await server.nodes.objects.add_object(idx, "MyObject")
    
    # Agregar variables
    temp_var = await myobj.add_variable(idx, "Temperature", 20.5)
    await temp_var.set_writable()
    
    pressure_var = await myobj.add_variable(idx, "Pressure", 1013.25)
    await pressure_var.set_writable()
    
    async with server:
        while True:
            await asyncio.sleep(1)
            # Simular cambios
            current = await temp_var.read_value()
            await temp_var.write_value(current + 0.1)

if __name__ == "__main__":
    asyncio.run(main())
```

## DNP3

### Nota Importante
El driver DNP3 actual es un **stub/skeleton**. Para pruebas reales necesitas:

### Opción 1: OpenDNP3 Outstation Simulator
```bash
# Instalar opendnp3 (requiere C++)
git clone https://github.com/dnp3/opendnp3.git
cd opendnp3
mkdir build && cd build
cmake ..
make
sudo make install

# Ejecutar outstation demo
./outstation-demo
```

### Opción 2: DNP3 Simulator (Java)
Descargar [Triangle MicroWorks DNP3 Simulator](https://www.trianglemicroworks.com/products/source-code-libraries/dnp3-scada-library)

### Opción 3: Simulador Simple Go (Mock)

Crear `test/dnp3_mock_server.go`:
```go
package main

import (
    "log"
    "net"
    "time"
)

func main() {
    listener, err := net.Listen("tcp", "127.0.0.1:20000")
    if err != nil {
        log.Fatalf("Failed to start DNP3 mock server: %v", err)
    }
    defer listener.Close()
    
    log.Println("DNP3 Mock Server listening on 127.0.0.1:20000")
    
    for {
        conn, err := listener.Accept()
        if err != nil {
            log.Printf("Accept error: %v", err)
            continue
        }
        
        go handleConnection(conn)
    }
}

func handleConnection(conn net.Conn) {
    defer conn.Close()
    log.Printf("Client connected: %s", conn.RemoteAddr())
    
    buffer := make([]byte, 1024)
    for {
        conn.SetReadDeadline(time.Now().Add(30 * time.Second))
        n, err := conn.Read(buffer)
        if err != nil {
            log.Printf("Connection closed: %v", err)
            return
        }
        
        // Log received data
        log.Printf("Received %d bytes: %x", n, buffer[:n])
        
        // TODO: Parse DNP3 frame and respond
        // For now, just keep connection alive
    }
}
```

Ejecutar:
```bash
cd test
go run dnp3_mock_server.go
```

## Pruebas del Edge Node

### 1. Configurar drivers

Editar `cmd/edge-node/config/config.yaml`:
```yaml
edge_node:
  enabled: true
  hot_reload: true
  drivers:
    - type: modbus
      config_file: "config/modbus_devices.yaml"
    - type: opcua
      config_file: "config/opcua_devices.yaml"
    # - type: dnp3
    #   config_file: "config/dnp3_devices.yaml"
```

### 2. Iniciar simuladores

Terminal 1 - Modbus:
```bash
python modbus_server.py
```

Terminal 2 - OPC-UA:
```bash
python opcua_server.py
```

Terminal 3 - MQTT Broker:
```bash
docker run -d -p 1883:1883 eclipse-mosquitto
```

### 3. Ejecutar Edge Node

```bash
go run ./cmd/edge-node
```

### 4. Verificar datos en MQTT

```bash
mosquitto_sub -h localhost -t "spBv1.0/#" -v
```

Deberías ver mensajes Sparkplug B:
- `spBv1.0/culqui/NBIRTH/primary-host-app` - Node birth
- `spBv1.0/culqui/DBIRTH/primary-host-app/modsim001` - Device birth
- `spBv1.0/culqui/DDATA/primary-host-app/modsim001` - Device data

### 5. Monitorear logs

Los logs mostrarán:
```
ModbusDriver: Connected to tcp://127.0.0.1:5020 (tcp)
ModbusDriver: Started polling 1 devices
OPCUADriver: Initialized and connected to opc.tcp://127.0.0.1:49320
OPCUADriver: Started polling 1 devices
```

## Hot-Reload Testing

### 1. Modificar configuración en runtime

Editar `config/modbus_devices.yaml` (cambiar poll_interval, agregar registros, etc.)

### 2. Observar logs

```
ConfigWatcher: Detected change in config/modbus_devices.yaml, reloading driver modbus-127.0.0.1:5020...
ModbusDriver: Configuration reloaded successfully
```

### 3. Verificar nuevos datos

Los nuevos registros/puntos deberían aparecer en los mensajes DDATA.

## Troubleshooting

### Modbus
**Error**: `Failed to connect to modbus: dial tcp 127.0.0.1:5020: connect: connection refused`
- Verificar que el servidor Modbus esté ejecutándose
- Verificar el puerto en la configuración

### OPC-UA
**Error**: `StatusBadNodeIDUnknown`
- Verificar que el node_id existe en el servidor
- Usar herramienta de browsing (UaExpert) para explorar el servidor
- Verificar el namespace correcto

### DNP3
**Error**: `DNP3 client not connected`
- El driver actual es un stub, requiere implementación completa del protocolo
- Usar como referencia de arquitectura para implementación futura

### General
**Error**: `Failed to publish device data`
- Verificar que el broker MQTT esté ejecutándose
- Verificar credenciales MQTT
- Verificar topic Sparkplug correcto

## Herramientas Útiles

### MQTT
- **MQTT Explorer**: GUI para visualizar topics
- **mosquitto_sub/pub**: CLI para suscribirse/publicar

### Modbus
- **ModScan**: Cliente Modbus para testing (Windows)
- **pymodbus-repl**: REPL interactivo para Modbus

### OPC-UA
- **UaExpert**: Cliente OPC-UA profesional (Unified Automation)
- **opcua-client-gui**: GUI Python para OPC-UA

### DNP3
- **Triangle MicroWorks DNP3 Test Harness**: Herramienta profesional
- **DNP3 Outstation Simulator**: Simulador gratuito

## Próximos Pasos

Para implementación completa de DNP3:
1. Integrar librería DNP3 (como automatak/opendnp3 con cgo)
2. Implementar parsing de frames DNP3
3. Manejar CRC16
4. Implementar object groups (Binary, Analog, Counter)
5. Soporte para eventos y unsolicited responses
6. Time synchronization

Ver [DRIVER_ARCHITECTURE.md](DRIVER_ARCHITECTURE.md) para más detalles sobre la implementación de drivers.
