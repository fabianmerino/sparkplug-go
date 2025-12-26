# Guía Rápida de Testing

## Requisitos Previos

### Python (para simuladores Modbus y OPC-UA)
```bash
pip install pymodbus asyncua
```

### Go (para simulador DNP3)
Ya instalado en tu sistema

### MQTT Broker
```bash
# Opción 1: Docker
docker run -d -p 1883:1883 --name mosquitto eclipse-mosquitto

# Opción 2: Instalación local
# Windows: Descargar de https://mosquitto.org/download/
# Linux: sudo apt-get install mosquitto
```

## Paso a Paso - Prueba Completa

### 1. Iniciar MQTT Broker

Terminal 1:
```bash
# Si usas Docker
docker start mosquitto

# O iniciar Mosquitto localmente
mosquitto -v
```

### 2. Iniciar Simulador Modbus

Terminal 2:
```bash
cd test/simulators
python modbus_server.py
```

Deberías ver:
```
==================================================
Modbus TCP Server Simulator
==================================================
Address: 127.0.0.1:5020
Slave ID: 1
Values update every 2 seconds
==================================================
```

### 3. Iniciar Simulador OPC-UA

Terminal 3:
```bash
cd test/simulators
python opcua_server.py
```

Deberías ver:
```
==================================================
OPC-UA Server Simulator
==================================================
Endpoint: opc.tcp://127.0.0.1:49320/freeopcua/server/
Namespace: 2 (http://sparkplug.test/opcua)
Server started. Press Ctrl+C to stop.
==================================================
```

### 4. (Opcional) Iniciar Simulador DNP3

Terminal 4:
```bash
cd test/simulators
go run dnp3_mock_server.go
```

**Nota**: El simulador DNP3 es un stub que acepta conexiones pero no implementa el protocolo completo.

### 5. Ejecutar Edge Node

Terminal 5:
```bash
cd ../../
go run ./cmd/edge-node
```

Deberías ver logs como:
```
Initializing 2 driver(s)...
Initializing driver: modbus-127.0.0.1:5020 (modbus)
ModbusDriver: Connected to tcp://127.0.0.1:5020 (tcp)
Initializing driver: OPC-UA Driver (opcua)
OPCUADriver: Connected to opc.tcp://127.0.0.1:49320/freeopcua/server/
Started driver: modbus-127.0.0.1:5020
ModbusDriver: Started polling 1 devices
Started driver: OPC-UA Driver
OPCUADriver: Started polling 1 devices
```

### 6. Monitorear Mensajes Sparkplug

Terminal 6:
```bash
# Suscribirse a todos los topics Sparkplug
mosquitto_sub -h localhost -t "spBv1.0/#" -v

# O solo ver datos de dispositivos
mosquitto_sub -h localhost -t "spBv1.0/+/DDATA/#" -v
```

Deberías ver mensajes cada 2-5 segundos con métricas actualizadas.

## Verificación de Funcionamiento

### Modbus
Los siguientes registros deberían aparecer en DDATA:
- `coil01-08`: Boolean
- `di01-08`: Boolean  
- `input_reg01` a `input_reg14`: Numeric values
- `holding_reg01` a `holding_reg14`: Numeric values

### OPC-UA
Las siguientes variables deberían aparecer:
- `int32_value`: UInt32 (incrementa cada 2s)
- Si descomentas más nodos en la config, también aparecerán

### Validar Hot-Reload

1. Modificar `config/modbus_devices.yaml` (por ejemplo, cambiar `poll_interval: 2s` a `5s`)
2. Guardar el archivo
3. Observar logs:
```
ConfigWatcher: Detected change in config/modbus_devices.yaml, reloading...
ModbusDriver: Configuration reloaded successfully
```

## Troubleshooting Común

### Error: "Failed to connect to modbus"
✓ Verificar que `modbus_server.py` esté ejecutándose
✓ Verificar puerto 5020 disponible: `netstat -an | findstr 5020`

### Error: "Failed to connect to OPC-UA server"  
✓ Verificar que `opcua_server.py` esté ejecutándose
✓ Verificar endpoint correcto en config
✓ Verificar puerto 49320 disponible

### Error: "StatusBadNodeIDUnknown"
✓ El node_id en el config debe coincidir con el servidor
✓ Verificar namespace correcto (debe ser `2`)
✓ En el simulador, el formato es: `s=SIDESAL.despacho.VARIABLE_NAME`

### Error: "Failed to publish device data"
✓ Verificar que Mosquitto esté ejecutándose
✓ Verificar puerto 1883: `netstat -an | findstr 1883`
✓ Verificar configuración MQTT en `config.yaml`

### No veo datos en mosquitto_sub
✓ Verificar topic correcto: `spBv1.0/#`
✓ Verificar que edge-node esté ejecutándose
✓ Verificar logs de edge-node para errores

## Herramientas Adicionales Útiles

### MQTT Explorer (GUI)
- Descarga: http://mqtt-explorer.com/
- Permite visualizar todos los topics en una jerarquía
- Útil para inspeccionar payloads Sparkplug

### UaExpert (OPC-UA Client)
- Descarga: https://www.unified-automation.com/downloads/opc-ua-clients.html
- Permite explorar el address space del servidor OPC-UA
- Útil para verificar node IDs y namespaces

### ModScan (Modbus Client)  
- Windows: https://www.modscan.com/
- Permite leer/escribir registros Modbus manualmente
- Útil para verificar que el simulador funciona

## Próximos Pasos

Una vez que todo funcione:

1. **Agregar más dispositivos**: Edita los YAML configs
2. **Probar comandos**: Usa la API REST o WebSocket para enviar comandos
3. **Implementar drivers reales**: Conecta a PLCs/dispositivos reales
4. **Configurar persistencia**: Usa BBolt en lugar de memoria
5. **Desplegar en producción**: Usa Docker o binarios compilados

Para más detalles, ver:
- [DRIVER_ARCHITECTURE.md](../../docs/DRIVER_ARCHITECTURE.md)
- [TESTING_DRIVERS.md](../../docs/TESTING_DRIVERS.md)
