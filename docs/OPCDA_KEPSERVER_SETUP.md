# KEPServerEX Configuration Guide for OPC-DA Driver

Este documento explica cómo configurar el driver OPC-DA con KEPServerEX, uno de los servidores OPC más utilizados en la industria.

## Requisitos Previos

### Software Necesario
- **Windows OS** (Windows 10/11 o Windows Server)
- **KEPServerEX** (versión 5 o 6) instalado y con licencia
- **Go 1.24+** para compilar el edge-node
- **Permisos de Administrador** para DCOM

### KEPServerEX Instalación
1. Descargar desde [PTC Kepware website](https://www.kepware.com/)
2. Instalar como Administrador
3. Iniciar KEPServerEX Runtime
4. Configurar al menos un Channel y Device

## Estructura de Direcciones en KEPServerEX

KEPServerEX usa una estructura jerárquica para direcciones OPC:

```
Channel.Device.Tag
```

### Ejemplo de Jerarquía

```
KEPServerEX
├── Channel1 (Allen-Bradley Ethernet/IP)
│   ├── Device1 (PLC Model: 1769-L33ER)
│   │   ├── Line1_Running (BOOL)
│   │   ├── Line1_Speed (REAL)
│   │   └── Line1_ProductCount (DINT)
│   └── Device2 (HMI)
│       └── Operator_Name (STRING)
├── Channel2 (Modbus TCP/IP)
│   └── Device1 (Temperature Sensor)
│       └── Temperature (REAL)
└── Channel3 (Siemens S7)
    └── Device1 (PLC S7-1200)
        └── DB1.DBW0 (INT)
```

## Configuración Paso a Paso

### 1. Verificar el ProgID de KEPServerEX

El ProgID varía según la versión instalada:

| Versión KEPServerEX | ProgID |
|---------------------|--------|
| Version 5.x | `Kepware.KEPServerEX.V5` |
| Version 6.x | `Kepware.KEPServerEX.V6` |

Para verificar en Windows:
```powershell
# Abrir Registry Editor (regedit)
# Navegar a: HKEY_CLASSES_ROOT\Kepware.KEPServerEX.V6
```

### 2. Configurar DCOM (Importante!)

KEPServerEX requiere permisos DCOM correctos:

#### Paso 2.1: Abrir Component Services
```
1. Win + R → escribir "dcomcnfg" → Enter
2. Component Services → Computers → My Computer → DCOM Config
3. Buscar "KEPware.KEPServerEX.V6"
```

#### Paso 2.2: Configurar Permisos
```
1. Click derecho en KEPware.KEPServerEX.V6 → Properties
2. Security tab:
   - Launch and Activation Permissions: Add tu usuario → Allow Local Launch/Local Activation
   - Access Permissions: Add tu usuario → Allow Local Access
   - Configuration Permissions: Add tu usuario → Allow Full Control
3. Identity tab: Seleccionar "The interactive user"
4. Click OK
```

### 3. Crear Proyecto en KEPServerEX

#### 3.1 Crear un Channel
```
1. Abrir KEPServerEX Configuration
2. Click derecho en "Connectivity" → New Channel
3. Seleccionar driver (ej: Simulator, Allen-Bradley Ethernet/IP, Modbus TCP/IP)
4. Nombrar: "Channel1"
5. Configurar parámetros de comunicación
```

#### 3.2 Crear un Device
```
1. Click derecho en Channel1 → New Device
2. Nombrar: "Device1"
3. Configurar dirección IP/parámetros según protocolo
4. Test connection
```

#### 3.3 Crear Tags
```
1. Click derecho en Device1 → New Tag
2. Nombrar: "Line1_Running"
3. Data Type: Boolean
4. Address: Según el protocolo (ej: "B3:0/0" para Allen-Bradley)
5. Access: Read/Write según necesidad
6. Repetir para todos los tags necesarios
```

### 4. Probar Conexión OPC

Usa el **OPC Quick Client** incluido con KEPServerEX:

```
1. KEPServerEX → Tools → OPC Quick Client
2. Server: Kepware.KEPServerEX.V6 @ localhost
3. Connect
4. Browse → Seleccionar tags
5. Add to subscription
6. Verificar que los valores se actualizan
```

### 5. Configurar el Driver OPC-DA

Editar `config/opcda_config.yaml`:

```yaml
server:
  host: "localhost"
  prog_id: "Kepware.KEPServerEX.V6"  # Cambiar según tu versión
  update_rate: 500

groups:
  - name: "Production_Data"
    id: "prod_data"
    update_rate: 250
    dead_band: 0.5

    tags:
      # Usar las direcciones exactas de KEPServerEX
      - name: "Line_Running"
        address: "Channel1.Device1.Line1_Running"
        data_type: "boolean"
        description: "Production line status"

      - name: "Line_Speed"
        address: "Channel1.Device1.Line1_Speed"
        data_type: "float32"
        description: "Line speed"
```

### 6. Ejecutar el Edge Node

```bash
# Desde el directorio del proyecto
cd E:\projects\sparkplug-host-app

# Compilar
go build ./cmd/edge-node

# Ejecutar (como Administrador si hay problemas DCOM)
.\edge-node.exe
```

## Ejemplos de Configuración por Protocolo

### Allen-Bradley (Logix 5000)

```yaml
tags:
  - name: "Tag_Bool"
    address: "Channel1.Device1.Program:MainProgram.Tag_Bool"
    data_type: "boolean"

  - name: "Tag_DINT"
    address: "Channel1.Device1.Program:MainProgram.Tag_DINT"
    data_type: "int32"

  - name: "Tag_REAL"
    address: "Channel1.Device1.Program:MainProgram.Tag_REAL"
    data_type: "float32"
```

### Modbus TCP/IP

```yaml
tags:
  - name: "Coil_0"
    address: "Channel1.Device1.00001"  # Coil 0
    data_type: "boolean"

  - name: "HoldingReg_0"
    address: "Channel1.Device1.40001"  # Holding Register 0
    data_type: "int16"
```

### Siemens S7

```yaml
tags:
  - name: "DB1_Bool"
    address: "Channel1.Device1.DB1.DBX0.0"
    data_type: "boolean"

  - name: "DB1_Int"
    address: "Channel1.Device1.DB1.DBW2"
    data_type: "int16"

  - name: "DB1_Real"
    address: "Channel1.Device1.DB1.DBD4"
    data_type: "float32"
```

## Troubleshooting

### Error: "Failed to connect to OPC server"

**Solución 1: Verificar que KEPServerEX está corriendo**
```powershell
Get-Process -Name *kep* -ErrorAction SilentlyContinue
```

**Solución 2: Verificar DCOM permissions**
```
dcomcnfg → DCOM Config → Kepware.KEPServerEX.V6 → Properties → Security
```

**Solución 3: Ejecutar como Administrador**
```powershell
# PowerShell como Administrador
cd E:\projects\sparkplug-host-app
.\edge-node.exe
```

### Error: "Failed to add items"

**Causa**: Direcciones de tags incorrectas

**Solución**: Usar OPC Quick Client para verificar las direcciones exactas:
```
1. KEPServerEX → Tools → OPC Quick Client
2. Browse el árbol de tags
3. Copiar las direcciones exactas (incluyendo Channel.Device.Tag)
```

### Error: "Failed to initialize COM"

**Causa**: Aplicación no puede inicializar COM/DCOM

**Solución**:
```powershell
# Ejecutar como Administrador
# O verificar que el servicio COM está activo
Get-Service -Name RpcSs | Restart-Service
```

### No se reciben actualizaciones de datos

**Verificar**:
1. `update_rate` no es demasiado alto (probar con 500ms)
2. `dead_band` no es demasiado grande (probar con 0.0)
3. Tags están activos en KEPServerEX (no en error)
4. Quality code es GOOD (192 = 0xC0)

```yaml
# Configuración para debug
groups:
  - name: "Debug_Group"
    update_rate: 100   # Muy rápido
    dead_band: 0.0     # Sin dead band
```

## Optimización de Performance

### Update Rates Recomendados

| Tipo de Dato | Update Rate | Dead Band |
|--------------|-------------|-----------|
| Alarmas críticas | 100ms | 0.0% |
| Control loops | 250ms | 0.1% |
| Process variables | 500ms | 0.5% |
| Setpoints | 1000ms | 1.0% |
| Totalizadores | 5000ms | 0.0% |

### Grupos Múltiples

Separar tags por velocidad de actualización:

```yaml
groups:
  - name: "Fast_Group"        # Alarmas y control
    update_rate: 100

  - name: "Medium_Group"      # Variables de proceso
    update_rate: 500

  - name: "Slow_Group"        # Totales y estados
    update_rate: 5000
```

### Dead Band Configuration

Dead band reduce el tráfico de red al filtrar cambios pequeños:

```yaml
dead_band: 0.5  # Solo notifica si cambia > 0.5%
```

**Ejemplo**:
- Valor actual: 100.0
- Dead band: 0.5%
- Rango de silencio: 99.5 - 100.5
- Solo notifica si sale de este rango

## Logs y Debugging

### Habilitar Logs en KEPServerEX
```
1. KEPServerEX → Tools → Event Log
2. Ver errores de comunicación
3. Verificar calidad de tags (GOOD/BAD/UNCERTAIN)
```

### Logs del Driver OPC-DA
El driver imprime logs detallados:
```
OPCDAClient: Connected to Kepware.KEPServerEX.V6 at localhost
OPCDAClient: Group Production_Data created with 5 items
OPCDAClient: Data change - Group: prod_data, Tag: Line_Running, Value: true, Quality: 192
```

## Referencias

- [KEPServerEX Documentation](https://www.kepware.com/getattachment/Products/KEPServerEX/KEPServerEX-Manual.pdf)
- [OPC-DA Specification](https://opcfoundation.org/developer-tools/specifications-classic/data-access)
- [KEPServerEX Training Videos](https://www.kepware.com/en-us/support/videos/)
