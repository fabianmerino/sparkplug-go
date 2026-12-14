# Sparkplug Host Application

Una aplicación para actuar como Primary Application Host y Edge Node según la especificación Sparkplug v3.0.

## Descripción

Esta aplicación implementa:

### Host Application (Primary Application Host)
- Suscribirse a los topics MQTT de Sparkplug
- Procesar los mensajes BIRTH y DEATH de nodos y dispositivos
- Almacenar y actualizar métricas de dispositivos
- Exponer una API REST para consultar nodos, dispositivos y métricas
- Proporcionar actualizaciones en tiempo real mediante WebSockets
- Enviar comandos a nodos y dispositivos utilizando Protocol Buffers (Protobuf)
- Soportar tanto mensajes en formato Protobuf como JSON (para compatibilidad)
- Persistir datos usando BBolt para mantener el estado entre reinicios
- Marcar nodos y dispositivos como STALE si no se reciben actualizaciones
- Solicitar rebirth a los nodos para recuperar el estado

### Edge Node (Edge of Network Node)
- Sistema extensible de drivers para múltiples protocolos industriales
- Conversión de datos de protocolos industriales a Sparkplug B
- Hot-reload de configuraciones sin reinicio
- Store & forward: buffer en disco (BBolt) que conserva los datos durante cortes de conexión y los reenvía en orden al reconectar
- Soporte actual para:
  - **Modbus** (TCP/RTU) - ✅ Implementado
  - **OPC-UA** - ✅ Implementado
  - **OPC-DA** (KEPServerEX, solo Windows) - ✅ Implementado
  - **DNP3** (maestro por polling, lecturas y comandos CROB/analógicos) - ✅ Implementado
  - **Siemens S7** (DBs, entradas/salidas y marcas, lectura y escritura) - ✅ Implementado
  - **EtherNet/IP** - 📋 Planificado

## Arquitectura

La aplicación utiliza arquitectura hexagonal (puertos y adaptadores) para separar claramente las capas:

- **Core (Dominio)**: Contiene los modelos y la lógica de negocio
- **Puertos**: Interfaces para interactuar con el dominio
- **Adaptadores**: Implementaciones concretas de los puertos

### Módulos

El repositorio es un workspace de Go (`go.work`) con cuatro módulos:

```
.
├── core/            # Dominio, puertos, cliente MQTT Sparkplug (host y edge),
│                    # almacenamiento (BBolt/memoria), configuración, protobuf
│   └── testutil/mqtttest  # Broker MQTT en proceso para pruebas de integración
├── host/            # Primary Host Application: REST (Gin), WebSocket
│   └── cmd/sparkplug-host
├── edge/            # Edge Node: drivers industriales, sesión Sparkplug,
│   │                # ciclo de vida de drivers, store & forward
│   └── cmd/edge-node
├── config-server/   # Servidor de administración de configuración (GoFr) + dashboard
│   └── cmd/config-server
├── config/          # config.example.yaml y archivos de dispositivos
├── test/simulators/ # Simuladores Modbus, OPC-UA, DNP3 y S7
└── docs/            # Arquitectura de drivers, pruebas, ADRs
```

Cada servicio (`host`, `edge`, `config-server`) fija en su `go.mod` una versión publicada de `core`. En desarrollo local `go.work` hace que se use la copia local de `core`; en CI cada módulo se valida además de forma aislada (`GOWORK=off`).

## Requisitos

- Go 1.26 o superior
- Un broker MQTT 3.1.1/5 (por ejemplo Mosquitto)
- Docker (opcional)

## Instalación y compilación

```bash
git clone https://github.com/fabianmerino/sparkplug-go.git
cd sparkplug-go
make build        # build/sparkplug-host, build/edge-node, build/config-server
```

Objetivos útiles del `Makefile`:

| Objetivo | Descripción |
|---|---|
| `make build` | Compila los tres binarios en `build/` |
| `make run` / `run-edge` / `run-config-server` | Compila y ejecuta cada servicio |
| `make test` / `make test-race` | Pruebas de los cuatro módulos (con el workspace) |
| `make verify` | Igual que CI: cada módulo con `GOWORK=off` (mod verify, build, vet, test) |
| `make fmt` / `make fmt-check` / `make vet` | Formato y análisis estático |
| `make tidy` | `go mod tidy` en cada módulo |
| `make docker-build` / `make docker-run` | Imagen del Primary Host |

### Publicar una nueva versión de `core`

Los servicios dependen de una versión etiquetada de `core`. Cuando un cambio en `core` deba ser consumido:

1. Fusionar el cambio en `main`.
2. Etiquetar el módulo: `git tag core/vX.Y.Z && git push origin core/vX.Y.Z`.
3. En cada servicio: `cd host && GOWORK=off go get github.com/fabianmerino/sparkplug-go/core@vX.Y.Z && GOWORK=off go mod tidy` (igual para `edge` y `config-server`).
4. `make verify` y commit de los `go.mod`/`go.sum`.

### Docker

```bash
make docker-build
docker run --rm -p 8080:8080 \
  -e SPARKPLUG_MQTT_BROKER_URL=tcp://broker:1883 \
  -v $(pwd)/data:/app/data sparkplug-host:latest
```

La imagen incluye `config/config.example.yaml` como configuración por defecto; cualquier valor puede sobrescribirse con variables de entorno o montando otro archivo y apuntando `SPARKPLUG_CONFIG_FILE` a él.

## Configuración

La aplicación se puede configurar de tres formas (de mayor a menor prioridad):

1. **Argumentos de línea de comandos**
2. **Variables de entorno** (prefijo `SPARKPLUG_`):
   - `SPARKPLUG_CONFIG_FILE`: Ruta explícita al archivo de configuración
   - `SPARKPLUG_SERVER_PORT`: Puerto del servidor HTTP
   - `SPARKPLUG_MQTT_BROKER_URL`: URL del broker MQTT
   - `SPARKPLUG_MQTT_CLIENT_ID`: ID de cliente MQTT
   - `SPARKPLUG_MQTT_USERNAME` / `SPARKPLUG_MQTT_PASSWORD`: Credenciales MQTT
   - `SPARKPLUG_MQTT_QOS`: Calidad de servicio (0, 1 o 2)
   - `SPARKPLUG_STORAGE_TYPE`: Tipo de almacenamiento (`bbolt` o `memory`)
   - `SPARKPLUG_STORAGE_PATH`: Ruta al archivo de base de datos BBolt
   - `SPARKPLUG_STORAGE_STALE_THRESHOLD`: Tiempo para marcar como STALE
   - `SPARKPLUG_GROUP_ID`: ID de grupo Sparkplug
   - `SPARKPLUG_EDGE_NODE_ID`: ID del Edge Node
   - `SPARKPLUG_HOST_APP_ID`: ID único de esta instancia del Primary Host (topic `spBv1.0/STATE/<id>`)
   - `SPARKPLUG_AUTO_DISCOVERABLE`: Descubrimiento automático de nodos (`true`/`false`)
   - `SPARKPLUG_EDGE_NODE_ENABLED`, `SPARKPLUG_EDGE_NODE_HOT_RELOAD`
   - `SPARKPLUG_STORE_FORWARD_ENABLED`, `SPARKPLUG_STORE_FORWARD_PATH`, `SPARKPLUG_STORE_FORWARD_MAX_MESSAGES`, `SPARKPLUG_STORE_FORWARD_FLUSH_INTERVAL`
3. **Archivo `config.yaml`**, buscado en `./config/` y `/etc/sparkplug-host-app/`. Ver [config/config.example.yaml](config/config.example.yaml).

## Uso

### Host Application

```bash
make run
# o
./build/sparkplug-host
```

El Primary Host cumple el ciclo de vida de Sparkplug 3.0: publica `STATE` retenido (JSON `{online,timestamp}`) con *will*, valida `bdSeq` y `seq` por nodo, resuelve aliases y solicita *rebirth* cuando detecta huecos de secuencia, sesiones desconocidas o aliases no registrados.

### Edge Node

```bash
make run-edge
# o
./build/edge-node
```

Los drivers se habilitan en `edge_node.drivers` del `config.yaml`; cada uno apunta a su archivo de dispositivos. Con `edge_node.hot_reload: true` los cambios de esos archivos se aplican sin reiniciar. El estado de cada driver se publica como métricas del nodo `Drivers/<nombre>/{Type,Status,Connected,LastError}`.

### Servidor de configuración

```bash
make run-config-server
```

### Protocolos Soportados

El Edge Node soporta múltiples protocolos industriales:

- **Modbus TCP/RTU**: lectura y escritura (coils, holding registers)
- **OPC-UA**: cliente con soporte para múltiples políticas de seguridad
- **Siemens S7**: áreas DB, M, I, Q; bits, enteros, reales y strings; escrituras vía DCMD
- **OPC-DA**: solo Windows (por ejemplo con KEPServerEX)
- **DNP3**: maestro por *polling* (integrity poll, escrituras CROB/salida analógica con Direct Operate)

Para habilitar/deshabilitar Edge Node, editar `config/config.yaml`:

```yaml
edge_node:
  enabled: true  # true para habilitar Edge Node
  hot_reload: true
  drivers:
    - type: modbus
      config_file: "config/modbus_devices.yaml"
    - type: opcua
      config_file: "config/opcua_devices.yaml"
    - type: dnp3
      config_file: "config/dnp3_devices.yaml"
```

### Desarrollo de Nuevos Drivers

Ver [docs/DRIVER_ARCHITECTURE.md](docs/DRIVER_ARCHITECTURE.md) para una guía completa sobre:
- Estructura de la arquitectura de drivers
- Protocolos soportados y su estado
- Cómo implementar un nuevo protocolo
- Patrones de configuración
- Testing y debugging

Para usar una configuración específica:

```bash
SPARKPLUG_MQTT_BROKER_URL=tcp://mqtt.example.com:1883 ./sparkplug-host
```

## Persistencia de Datos

Por defecto, la aplicación utiliza BBolt como base de datos de clave-valor para almacenar:
- Nodos
- Dispositivos
- Métricas

Los datos se guardan en el archivo especificado en `storage.path` (por defecto `data/sparkplug.db`).

La aplicación marca automáticamente como STALE los nodos y dispositivos que no se han actualizado en el tiempo definido por `storage.stale_threshold` (por defecto 5 minutos).

Al iniciar, la aplicación:
1. Carga los datos existentes
2. Marca como STALE los nodos que no se han actualizado
3. Envía comandos de REBIRTH para recuperar el estado actual

## API REST

La aplicación expone las siguientes rutas:

- `GET /health`: Estado de salud de la aplicación
- `GET /api/nodes`: Lista todos los nodos
- `GET /api/nodes/:nodeID`: Obtiene un nodo por ID
- `POST /api/nodes`: Registra un nuevo nodo y solicita su estado (rebirth).
  - **Body**: `{"group_id": "<group_id>", "node_id": "<node_id>"}`
  - **Ejemplo**: `curl -X POST -H "Content-Type: application/json" -d '{"group_id":"myGroup","node_id":"myNode"}' http://localhost:8080/api/nodes`
- `POST /api/nodes/command`: Envía un comando a un nodo
- `GET /api/devices`: Lista todos los dispositivos
- `GET /api/devices/:deviceID`: Obtiene un dispositivo por ID
- `GET /api/devices/node/:nodeID`: Lista todos los dispositivos de un nodo
- `POST /api/devices`: Registra un nuevo dispositivo y solicita su estado (rebirth).
  - **Body**: `{"group_id": "<group_id>", "node_id": "<node_id>", "device_id": "<device_id>"}`
  - **Ejemplo**: `curl -X POST -H "Content-Type: application/json" -d '{"group_id":"myGroup","node_id":"myNode","device_id":"myDevice"}' http://localhost:8080/api/devices`
- `POST /api/devices/command`: Envía un comando a un dispositivo
- `GET /api/metrics`: Lista todas las métricas
- `GET /api/metrics/:metricID`: Obtiene una métrica por ID
- `GET /api/metrics/device/:deviceID`: Lista todas las métricas de un dispositivo

## WebSockets

La aplicación expone una interfaz WebSocket para recibir actualizaciones en tiempo real y enviar comandos:

- `GET /ws`: Conexión WebSocket para recibir actualizaciones y enviar comandos

### Mensajes de actualización (servidor → cliente)

Los mensajes de actualización tienen el siguiente formato:

```json
{
  "type": "NODE|DEVICE|METRIC|COMMAND_RESULT",
  "payload": { ... }
}
```

### Comandos (cliente → servidor)

Para enviar un comando a un nodo:

```json
{
  "type": "COMMAND_REQUEST",
  "payload": {
    "command_type": "node",
    "group_id": "grupo1",
    "node_id": "nodo1",
    "metrics": [
      {
        "name": "comando1",
        "dataType": "String",
        "value": "ejecutar"
      }
    ]
  }
}
```

Para enviar un comando a un dispositivo:

```json
{
  "type": "COMMAND_REQUEST",
  "payload": {
    "command_type": "device",
    "group_id": "grupo1",
    "node_id": "nodo1",
    "device_id": "dispositivo1",
    "metrics": [
      {
        "name": "comando1",
        "dataType": "Boolean",
        "value": true
      }
    ]
  }
}
```

## Licencia

MIT