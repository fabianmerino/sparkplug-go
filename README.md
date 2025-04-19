# Sparkplug Host Application

Una aplicación para actuar como Primary Application Host de acuerdo con la especificación Sparkplug v3.0.

## Descripción

Esta aplicación implementa un Primary Application Host según la especificación Sparkplug v3.0. Se encarga de:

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

## Arquitectura

La aplicación utiliza arquitectura hexagonal (puertos y adaptadores) para separar claramente las capas:

- **Core (Dominio)**: Contiene los modelos y la lógica de negocio
- **Puertos**: Interfaces para interactuar con el dominio
- **Adaptadores**: Implementaciones concretas de los puertos

### Estructura de Directorios

```
.
├── cmd
│   └── sparkplug-host       # Punto de entrada de la aplicación
├── config                   # Archivos de configuración
├── data                     # Datos persistentes (BBolt)
├── internal
│   ├── config               # Manejo de configuración
│   ├── core                 # Capa de dominio
│   │   ├── domain           # Modelos de dominio
│   │   └── ports            # Interfaces (puertos)
│   └── adapters             # Implementaciones de adaptadores
│       ├── primary          # Adaptadores de entrada (API, WebSockets)
│       │   ├── rest
│       │   └── websocket
│       └── secondary        # Adaptadores de salida (MQTT, repositorios)
│           ├── mqtt
│           └── storage      # Persistencia (BBolt y memoria)
└── go.mod                   # Dependencias Go
```

## Requisitos

- Go 1.21 o superior
- Acceso a un broker MQTT

## Instalación

1. Clonar el repositorio:
```bash
git clone https://github.com/fabianmerino/sparkplug-host-app.git
cd sparkplug-host-app
```

2. Compilar la aplicación:
```bash
go build -o sparkplug-host ./cmd/sparkplug-host
```

## Configuración

La aplicación se puede configurar de tres formas:

1. **Archivo config.yaml**: Se busca en los siguientes directorios en orden:
   - `./config/config.yaml` (directorio actual)
   - `/etc/sparkplug-host-app/config.yaml` (directorio del sistema)

2. **Variables de entorno**:
   - `SPARKPLUG_SERVER_PORT`: Puerto del servidor HTTP
   - `SPARKPLUG_MQTT_BROKER_URL`: URL del broker MQTT
   - `SPARKPLUG_MQTT_CLIENT_ID`: ID de cliente MQTT
   - `SPARKPLUG_MQTT_USERNAME`: Usuario para conexión MQTT
   - `SPARKPLUG_MQTT_PASSWORD`: Contraseña para conexión MQTT
   - `SPARKPLUG_MQTT_QOS`: Calidad de servicio (0, 1 o 2)
   - `SPARKPLUG_STORAGE_TYPE`: Tipo de almacenamiento ("bbolt" o "memory")
   - `SPARKPLUG_STORAGE_PATH`: Ruta al archivo de base de datos BBolt
   - `SPARKPLUG_STORAGE_STALE_THRESHOLD`: Tiempo para marcar como STALE
   - `SPARKPLUG_GROUP_ID`: ID de grupo Sparkplug
   - `SPARKPLUG_EDGE_NODE_ID`: ID de nodo Edge para el host primario
   - `SPARKPLUG_HOST_APP_ID`: ID único para esta instancia de la aplicación host
   - `SPARKPLUG_AUTO_DISCOVERABLE`: Habilita el descubrimiento automático de nodos (`true` o `false`)

3. **Argumentos de línea de comandos** (se prioriza sobre las opciones anteriores)

## Uso

Ejecutar la aplicación:

```bash
./sparkplug-host
```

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