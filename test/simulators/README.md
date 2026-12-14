# Prueba end-to-end con simuladores

Esta guía levanta un broker, un simulador por protocolo, el Edge Node y el
Primary Host, y comprueba lecturas, escrituras (DCMD), hot reload, caídas de
dispositivos y store & forward. Es el procedimiento con el que se validó el
proyecto.

| Simulador | Protocolo | Endpoint | Configuración del Edge |
|---|---|---|---|
| `modbus_server.py` | Modbus TCP (esclavo 1) | `127.0.0.1:5020` | `config/modbus_devices.yaml` |
| `opcua_server.py` | OPC-UA (sin seguridad) | `opc.tcp://127.0.0.1:49320` | `config/opcua_devices.yaml` |
| `s7_server.py` | Siemens S7 (snap7) | `0.0.0.0:102` | `config/s7_config.yaml` (cambiar `ip` a `127.0.0.1`) |
| `edge/tools/dnp3-outstation` | DNP3 TCP (outstation 10) | `127.0.0.1:20000` | `config/dnp3_devices.yaml` |

## Requisitos

```bash
pip install "pymodbus>=3.6,<3.9" asyncua "python-snap7>=2"
docker run -d --name broker -p 1883:1883 eclipse-mosquitto:2 mosquitto -c /mosquitto-no-auth.conf
make build
```

`pymodbus` 3.9+ marca como obsoleta la API de datastore que usa el simulador; fíjalo a `<3.9`.
S7 usa siempre el puerto 102, por lo que `s7_server.py` necesita root (o `CAP_NET_BIND_SERVICE`).

## 1. Simuladores

Cada uno en su terminal:

```bash
cd test/simulators
python modbus_server.py
python opcua_server.py
sudo python s7_server.py
(cd ../../edge && go run ./tools/dnp3-outstation)   # -listen 127.0.0.1:20000 -address 10
```

- **Modbus**: registros de entrada y entradas discretas cambian cada 2 s; los holding registers arrancan con valores conocidos (100, 200, …, 70000, 3.5, -12.25) y conservan lo que se escriba.
- **OPC-UA**: `ns=2;s=SIDESAL.despacho.{ALCOHOL_FT02_TOTAL, ESTACION_A_COMANDO_ACCION, Temperature, Pressure, FlowRate, Status}`.
- **S7**: DB1 (Temperature, Pressure, MotorSpeed), DB2 (ProductionCount, BatchNumber STRING[20]), DB3 (AlarmCode), entradas I0.x, salidas Q0.x y marcas.
- **DNP3**: responde integrity polls (BI, BO, contadores, AI y AO en float) y Direct Operate de CROB (grupo 12) y salidas analógicas (grupo 41).

## 2. Edge Node y Primary Host

Usa un directorio de trabajo con `config/config.yaml` copiado de [config.example.yaml](../../config/config.example.yaml), con `edge_node.enabled: true` y los cuatro drivers descomentados:

```bash
SPARKPLUG_AUTH_ADMIN_PASSWORD=admin-secret ./build/sparkplug-host   # consola, REST y WS en :8080
./build/edge-node
```

La primera vez, `SPARKPLUG_AUTH_ADMIN_PASSWORD` crea el usuario `admin` (solo si no existe ninguno). La API acepta la cookie de sesión de la consola o credenciales Basic, que es lo que usan los `curl` de abajo (`A=admin:admin-secret`).

En el log del Edge deben aparecer los cuatro drivers `started`, el NBIRTH y un DBIRTH por dispositivo (`modsim001`, `demo_server`, `S7-1200`, `substation_01`).

## 3. Verificaciones

### Lecturas

```bash
A=admin:admin-secret
curl -s -u $A localhost:8080/api/summary
curl -s -u $A localhost:8080/api/nodes
curl -s -u $A localhost:8080/api/devices
curl -s -u $A "localhost:8080/api/metrics?device=modsim001&writable=true"
```

Los cuatro dispositivos deben estar `ONLINE` y las métricas deben coincidir con los simuladores (por ejemplo `holding_reg09 = 70000`, `BatchNumber = BATCH-001`). El estado de cada driver está en las métricas de nodo `Drivers/<nombre>/{Type,Status,Connected,LastError}`.

### Escrituras (DCMD)

```bash
cmd() { curl -s -u $A -X POST localhost:8080/api/devices/command -H 'Content-Type: application/json' \
  -d "{\"group_id\":\"SparkplugGroup\",\"node_id\":\"EdgeNode1\",\"device_id\":\"$1\",\"metrics\":[{\"name\":\"$2\",\"dataType\":\"$3\",\"value\":$4}]}"; }
cmd modsim001     holding_reg01      UInt16  4321
cmd S7-1200       BatchNumber        String  '"LOT-77"'
cmd demo_server   status             String  '"Stopped"'
cmd substation_01 breaker_52_control Boolean true
cmd substation_01 voltage_setpoint   Float   241.5
```

Unos segundos después, `/api/metrics` muestra los valores escritos. Solo se aceptan métricas que el DBIRTH declaró `writable` (respuesta 422 si no); cada comando queda en `GET /api/audit`.

### Historial

`GET /api/metrics/{id}/history?from=...&to=...` devuelve las muestras registradas (BBolt, retención `history.retention`); `&format=csv` las descarga.

### Caída y recuperación de dispositivos

Detén cualquier simulador: en ≤10 s su driver pasa a `Status = DISCONNECTED` y `Connected = false`. Al levantarlo de nuevo, el driver reconecta solo y vuelve a `RUNNING`; S7 republica todos sus tags al reconectar.

### Hot reload

Con `edge_node.hot_reload: true`, edita `config/modbus_devices.yaml`:

- Un cambio válido (por ejemplo agregar un holding register) se aplica sin reiniciar y se re-anuncia con DBIRTH.
- Un archivo inválido se rechaza: el driver sigue con la configuración anterior y el motivo queda en `Drivers/<nombre>/LastError`.

### Store & forward

Con `edge_node.store_forward.enabled: true`, detén el broker unos segundos (`docker stop broker`, luego `docker start broker`). El Edge reconecta con un `bdSeq` nuevo, publica NBIRTH/DBIRTH y reenvía en orden los DDATA encolados con su timestamp original (`StoreForward: flushed N`).

### Reinicio del Primary Host

Reinicia `sparkplug-host`: carga el estado persistido (BBolt), publica `STATE` online y, al recibir datos de una sesión que no conoce, solicita `Node Control/Rebirth`.

### WebSocket

`ws://localhost:8080/ws` (misma sesión o Basic, mismo origen) emite `{"type":"METRIC","payload":{...}}` en cada actualización. Tras `{"type":"SUBSCRIBE","payload":{"batch_ms":250,"device":"modsim001"}}` recibe `METRIC_BATCH` con el último valor de cada métrica por intervalo.

## Problemas comunes

- **`StatusBadNodeIDUnknown`** (OPC-UA): el `node_id` del YAML debe ser `s=SIDESAL.despacho.<Nombre>` con `namespace: 2`.
- **S7 `connection refused`**: el simulador no corre como root o `ip` del YAML no es `127.0.0.1`.
- **Modbus `illegal data address`**: las direcciones del YAML son direcciones PDU crudas (40000 = registro 40000); el simulador cubre 0–40099.
- **No llegan datos al host**: el host y el Edge deben usar el mismo `group_id` y broker.

Más detalles en [TESTING_DRIVERS.md](../../docs/TESTING_DRIVERS.md) y [DRIVER_ARCHITECTURE.md](../../docs/DRIVER_ARCHITECTURE.md).
