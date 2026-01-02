# Siemens S7 Driver

Driver para comunicación con PLCs Siemens S7 (S7-200, S7-300, S7-400, S7-1200, S7-1500) usando el protocolo S7comm.

## Características

### PLCs Soportados
- **S7-200**: PLC compacto (limitaciones en acceso directo)
- **S7-300**: PLC modular para aplicaciones medianas
- **S7-400**: PLC de alto rendimiento
- **S7-1200**: PLC compacto de nueva generación
- **S7-1500**: PLC avanzado de alta performance

### Tipos de Datos
- **bool**: Booleano (1 bit)
- **byte**: Byte sin signo (8 bits)
- **int16**: Entero con signo (16 bits)
- **int32**: Entero con signo (32 bits)
- **uint16**: Entero sin signo (16 bits)
- **uint32**: Entero sin signo (32 bits)
- **float32**: Punto flotante (32 bits, REAL en S7)
- **string**: Cadena de texto (longitud variable)

### Áreas de Memoria
- **Data Blocks (DB)**: Bloques de datos definidos por el usuario
- **Inputs (I)**: Entradas digitales (Process Input Image)
- **Outputs (Q)**: Salidas digitales (Process Output Image)
- **Markers (M)**: Memoria de marcas (flags internos)

## Configuración

### Estructura del Archivo YAML

```yaml
s7:
  plc:
    name: "S7-1200"              # Nombre del dispositivo
    ip: "192.168.1.10"           # Dirección IP del PLC
    rack: 0                      # Número de rack (usualmente 0)
    slot: 1                      # Número de slot (1 para S7-1200/1500)
    type: "S7-1200"              # Tipo de PLC
    poll_interval: 1000          # Intervalo de polling en ms

  data_blocks:
    - name: "Temperature"
      db_number: 1               # Número de DB (DB1)
      offset: 0                  # Offset en bytes dentro del DB
      data_type: "float32"       # Tipo de dato
      writable: false
      description: "Sensor de temperatura"

  inputs:
    - name: "StartButton"
      address: "I0.0"            # Input 0, Bit 0
      data_type: "bool"
      description: "Botón de inicio"

  outputs:
    - name: "MotorRun"
      address: "Q0.0"            # Output 0, Bit 0
      data_type: "bool"
      writable: true
      description: "Comando de arranque motor"

  markers:
    - name: "SystemReady"
      address: "M0.0"            # Marker 0, Bit 0
      data_type: "bool"
      writable: true
      description: "Sistema listo"
```

### Configuración de Rack y Slot

| PLC Model | Rack | Slot | Notas |
|-----------|------|------|-------|
| S7-1200   | 0    | 1    | Configuración estándar |
| S7-1500   | 0    | 1    | Configuración estándar |
| S7-300    | 0    | 2    | Slot depende de la posición en el rack |
| S7-400    | 0    | 2-18 | Varía según configuración del rack |

### Direccionamiento de Memoria

#### Data Blocks (DB)
```
DB1.DBX0.0  - Bit 0 del byte 0 en DB1
DB1.DBB0    - Byte 0 en DB1
DB1.DBW0    - Word (16 bits) en offset 0 en DB1
DB1.DBD0    - Double Word (32 bits) en offset 0 en DB1
```

#### Inputs/Outputs
```
I0.0   - Input byte 0, bit 0
IB0    - Input byte 0
IW0    - Input word en byte 0
Q0.0   - Output byte 0, bit 0
QB0    - Output byte 0
QW0    - Output word en byte 0
```

#### Markers
```
M0.0   - Marker byte 0, bit 0
MB0    - Marker byte 0
MW0    - Marker word en byte 0
MD0    - Marker double word en byte 0
```

## Ejemplo de Configuración Completa

### Aplicación de Control de Proceso

```yaml
s7:
  plc:
    name: "ProcessControl_PLC"
    ip: "192.168.1.100"
    rack: 0
    slot: 1
    type: "S7-1500"
    poll_interval: 500

  data_blocks:
    # Sensores analógicos
    - name: "TankLevel"
      db_number: 10
      offset: 0
      data_type: "float32"
      description: "Nivel del tanque (0-100%)"

    - name: "FlowRate"
      db_number: 10
      offset: 4
      data_type: "float32"
      description: "Caudal (L/min)"

    # Setpoints
    - name: "TargetLevel"
      db_number: 20
      offset: 0
      data_type: "float32"
      writable: true
      description: "Nivel objetivo"

    # Contadores
    - name: "CycleCounter"
      db_number: 30
      offset: 0
      data_type: "uint32"
      description: "Contador de ciclos"

    # Alarmas
    - name: "AlarmStatus"
      db_number: 40
      offset: 0
      data_type: "uint16"
      description: "Estado de alarmas (bits)"

  inputs:
    - name: "HighLevelSwitch"
      address: "I0.0"
      data_type: "bool"
      description: "Interruptor de nivel alto"

    - name: "LowLevelSwitch"
      address: "I0.1"
      data_type: "bool"
      description: "Interruptor de nivel bajo"

    - name: "PumpFeedback"
      address: "I1.0"
      data_type: "bool"
      description: "Feedback de bomba en marcha"

  outputs:
    - name: "PumpControl"
      address: "Q0.0"
      data_type: "bool"
      writable: true
      description: "Control de bomba"

    - name: "ValveControl"
      address: "Q0.1"
      data_type: "bool"
      writable: true
      description: "Control de válvula"

    - name: "AlarmBeacon"
      address: "Q1.0"
      data_type: "bool"
      writable: true
      description: "Baliza de alarma"

  markers:
    - name: "AutoMode"
      address: "M0.0"
      data_type: "bool"
      writable: true
      description: "Modo automático activo"

    - name: "SystemEnabled"
      address: "M0.1"
      data_type: "bool"
      writable: true
      description: "Sistema habilitado"
```

## Integración en la Aplicación

### 1. Habilitar el Driver en config.yaml

```yaml
edge_node:
  drivers:
    - type: s7
      name: "S7 Driver"
      config_file: "config/s7_config.yaml"
```

### 2. Compilar y Ejecutar

```bash
go build ./cmd/edge-node
./edge-node
```

### 3. Enviar Comandos via MQTT

```bash
# Escribir un valor booleano
mosquitto_pub -t 'spBv1.0/culqui/DCMD/primary-host-app/S7-1200' \
  -m '{"metrics":[{"name":"PumpControl","value":true,"datatype":"Boolean"}]}'

# Escribir un valor numérico
mosquitto_pub -t 'spBv1.0/culqui/DCMD/primary-host-app/S7-1200' \
  -m '{"metrics":[{"name":"TargetLevel","value":75.5,"datatype":"Float"}]}'
```

## Requisitos de Red

### Firewall
- **Puerto TCP 102**: S7comm (debe estar abierto)

### Configuración del PLC

#### S7-1200/1500 (TIA Portal)
1. Abrir TIA Portal
2. Seleccionar el PLC en la vista de proyecto
3. Ir a **Properties → Protection & Security**
4. En **Connection mechanisms**:
   - ✅ Permit access with PUT/GET communication
   - ✅ Permit access with HMI communication
5. Descargar configuración al PLC

#### S7-300/400 (STEP 7)
1. Abrir STEP 7
2. Configurar módulo CP (Communication Processor)
3. Habilitar acceso S7
4. Configurar dirección IP
5. Descargar configuración

### Prueba de Conectividad

```bash
# Ping al PLC
ping 192.168.1.10

# Verificar puerto S7 abierto (en Windows)
Test-NetConnection -ComputerName 192.168.1.10 -Port 102

# Verificar puerto S7 abierto (en Linux)
nc -zv 192.168.1.10 102
```

## Resolución de Problemas

### Error: "Connection timeout"
- Verificar conectividad de red (ping)
- Verificar puerto 102 abierto
- Verificar firewall del PLC y del PC

### Error: "Access denied"
- Verificar configuración de protección en TIA Portal
- Habilitar PUT/GET communication
- Verificar que el PLC no esté en modo protegido

### Error: "Invalid data type"
- Verificar que el tipo de dato coincida con el configurado en el PLC
- Verificar offset y longitud correctos

### Error: "DB not found"
- Verificar que el DB existe en el PLC
- Verificar número de DB correcto
- DB debe estar en memoria de carga (Load Memory)

### Datos no actualizados
- Verificar `poll_interval` en configuración
- Verificar logs del driver
- Aumentar intervalo si hay muchos tags

## Performance y Optimización

### Intervalos Recomendados
- **Alta frecuencia** (crítico): 100-500 ms
- **Frecuencia normal**: 500-1000 ms
- **Baja frecuencia**: 1000-5000 ms

### Límites
- **Máximo tags por lectura**: ~100-200 (depende del PLC)
- **Tamaño máximo de lectura**: ~240 bytes por operación
- **Conexiones simultáneas**: S7-1200/1500 soporta hasta 8 conexiones

### Best Practices
1. Agrupar tags por DB cuando sea posible
2. Usar polling inteligente (solo leer lo necesario)
3. Evitar lecturas muy frecuentes de datos que cambian poco
4. Monitorear carga de CPU del PLC
5. Usar escrituras por excepción, no cíclicas

## Mapeo a Sparkplug B

| S7 Type   | Sparkplug Type | Notas |
|-----------|----------------|-------|
| bool      | Boolean        | 1 bit |
| byte      | UInt8          | 8 bits sin signo |
| int16     | Int16          | 16 bits con signo |
| int32     | Int32          | 32 bits con signo |
| uint16    | UInt16         | 16 bits sin signo |
| uint32    | UInt32         | 32 bits sin signo |
| float32   | Float          | 32 bits IEEE 754 |
| string    | String         | Longitud variable |

## Referencias

- [gos7 Library](https://github.com/robinson/gos7)
- [S7comm Protocol](https://wiki.wireshark.org/S7comm)
- [TIA Portal Documentation](https://support.industry.siemens.com/cs/document/109794282)
- [Sparkplug Specification](https://www.eclipse.org/tahu/spec/Sparkplug%20Topic%20Namespace%20and%20State%20ManagementV2.2-with%20appendix%20B%20format%20-%20Eclipse.pdf)
