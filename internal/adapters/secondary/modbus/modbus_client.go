package modbus

import (
	"context"
	"encoding/binary"
	"fmt"
	"log"
	"math"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-host-app/internal/core/ports"
	"github.com/grid-x/modbus"
)

// DeviceType representa el tipo de dispositivo Modbus
type DeviceType string

const (
	// DeviceTypeMeter representa un medidor de energía
	DeviceTypeMeter DeviceType = "meter"
	// DeviceTypeRecloser representa un recloser
	DeviceTypeRecloser DeviceType = "recloser"
)

// ModbusDeviceConfig almacena la configuración para un dispositivo Modbus
type ModbusDeviceConfig struct {
	ID           string
	Name         string
	Type         DeviceType
	SlaveID      byte
	PollInterval time.Duration
	Registers    []RegisterConfig
}

// RegisterConfig define la configuración para un registro Modbus
type RegisterConfig struct {
	Name      string
	Address   uint16
	Quantity  uint16
	Type      string // "coil", "discrete", "holding", "input"
	DataType  string // "int16", "uint16", "int32", "uint32", "float32", etc.
	Scale     float64
	Offset    float64
	Unit      string
	Writable  bool
	ByteOrder string // "big-endian", "little-endian"
}

// ModbusClient implementa la comunicación con dispositivos Modbus
type ModbusClient struct {
	tcpHandler      *modbus.TCPClientHandler
	rtuHandler      *modbus.RTUClientHandler
	tcpClient       modbus.Client
	rtuClient       modbus.Client
	devices         map[string]*ModbusDeviceConfig
	deviceValues    map[string]map[string]any
	deviceHandlers  map[string]func(deviceID string, metrics []ports.MetricPayload) error
	commandHandlers map[string]func(deviceID string, command string, value any) error
	ctx             context.Context
	cancel          context.CancelFunc
	mu              sync.RWMutex
	isConnected     bool
	connectionType  string // "tcp" or "rtu"
}

// NewModbusTCPClient crea un nuevo cliente Modbus TCP
func NewModbusTCPClient(address string) (*ModbusClient, error) {
	handler := modbus.NewTCPClientHandler(address)
	handler.Timeout = 10 * time.Second
	handler.SlaveID = 1 // default, override per request
	if err := handler.Connect(); err != nil {
		return nil, fmt.Errorf("error conectando al servidor Modbus TCP %s: %w", address, err)
	}
	client := modbus.NewClient(handler)
	ctx, cancel := context.WithCancel(context.Background())
	return &ModbusClient{
		tcpHandler:      handler,
		tcpClient:       client,
		devices:         make(map[string]*ModbusDeviceConfig),
		deviceValues:    make(map[string]map[string]any),
		deviceHandlers:  make(map[string]func(string, []ports.MetricPayload) error),
		commandHandlers: make(map[string]func(string, string, any) error),
		ctx:             ctx,
		cancel:          cancel,
		isConnected:     false,
		connectionType:  "tcp",
	}, nil
}

// NewModbusRTUClient crea un nuevo cliente Modbus RTU
func NewModbusRTUClient(port string, baudRate int, dataBits int, parity string, stopBits int) (*ModbusClient, error) {
	handler := modbus.NewRTUClientHandler(port)
	handler.BaudRate = baudRate
	handler.DataBits = dataBits
	handler.Parity = parity
	handler.StopBits = stopBits
	handler.Timeout = 5 * time.Second
	handler.SlaveID = 1
	if err := handler.Connect(); err != nil {
		return nil, fmt.Errorf("error conectando al puerto serie %s: %w", port, err)
	}
	client := modbus.NewClient(handler)
	ctx, cancel := context.WithCancel(context.Background())
	return &ModbusClient{
		rtuHandler:      handler,
		rtuClient:       client,
		devices:         make(map[string]*ModbusDeviceConfig),
		deviceValues:    make(map[string]map[string]any),
		deviceHandlers:  make(map[string]func(string, []ports.MetricPayload) error),
		commandHandlers: make(map[string]func(string, string, any) error),
		ctx:             ctx,
		cancel:          cancel,
		isConnected:     false,
		connectionType:  "rtu",
	}, nil
}

// Close cierra la conexión Modbus
func (c *ModbusClient) Close() {
	c.cancel()
	c.isConnected = false
}

// AddDevice agrega un dispositivo Modbus al cliente
func (c *ModbusClient) AddDevice(config ModbusDeviceConfig) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.devices[config.ID]; exists {
		return fmt.Errorf("ya existe un dispositivo con ID %s", config.ID)
	}

	c.devices[config.ID] = &config
	c.deviceValues[config.ID] = make(map[string]any)

	return nil
}

// RegisterDeviceHandler registra un manejador para cuando los datos del dispositivo cambian
func (c *ModbusClient) RegisterDeviceHandler(deviceID string, handler func(deviceID string, metrics []ports.MetricPayload) error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.deviceHandlers[deviceID] = handler
}

// RegisterCommandHandler registra un manejador para comandos específicos de dispositivos
func (c *ModbusClient) RegisterCommandHandler(deviceID string, handler func(deviceID string, command string, value any) error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.commandHandlers[deviceID] = handler
}

// StartPolling inicia el polling periódico de los dispositivos Modbus
func (c *ModbusClient) StartPolling() {
	for deviceID, device := range c.devices {
		go c.pollDevice(deviceID, device)
	}
}

// pollDevice lee periódicamente los registros de un dispositivo Modbus
func (c *ModbusClient) pollDevice(deviceID string, config *ModbusDeviceConfig) {
	ticker := time.NewTicker(config.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			metrics, err := c.readDeviceRegisters(deviceID)
			if err != nil {
				log.Printf("Error leyendo registros del dispositivo %s: %v", deviceID, err)
				continue
			}

			// Notificar a los manejadores registrados
			c.mu.RLock()
			handler, exists := c.deviceHandlers[deviceID]
			c.mu.RUnlock()

			if exists {
				if err := handler(deviceID, metrics); err != nil {
					log.Printf("Error en el manejador para el dispositivo %s: %v", deviceID, err)
				}
			}

		case <-c.ctx.Done():
			log.Printf("Polling terminado para el dispositivo %s", deviceID)
			return
		}
	}
}

// readDeviceRegisters lee todos los registros configurados para un dispositivo
func (c *ModbusClient) readDeviceRegisters(deviceID string) ([]ports.MetricPayload, error) {
	c.mu.RLock()
	device, exists := c.devices[deviceID]
	c.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("dispositivo no encontrado: %s", deviceID)
	}

	// Seleccionar el cliente adecuado según el tipo de conexión
	var client modbus.Client
	if c.connectionType == "tcp" {
		c.tcpHandler.SlaveID = device.SlaveID
		client = c.tcpClient
	} else {
		c.rtuHandler.SlaveID = device.SlaveID
		client = c.rtuClient
	}

	var metrics []ports.MetricPayload

	for _, reg := range device.Registers {
		var value any
		var err error

		switch reg.Type {
		case "coil":
			var results []byte
			results, err = client.ReadCoils(reg.Address, reg.Quantity)
			if err == nil {
				if reg.Quantity == 1 {
					value = results[0] == 1
				} else {
					boolValues := make([]bool, reg.Quantity)
					for i := uint16(0); i < reg.Quantity; i++ {
						byteIdx := i / 8
						bitIdx := i % 8
						boolValues[i] = (results[byteIdx] & (1 << bitIdx)) != 0
					}
					value = boolValues
				}
			}

		case "discrete":
			var results []byte
			results, err = client.ReadDiscreteInputs(reg.Address, reg.Quantity)
			if err == nil {
				if reg.Quantity == 1 {
					value = results[0] == 1
				} else {
					boolValues := make([]bool, reg.Quantity)
					for i := uint16(0); i < reg.Quantity; i++ {
						byteIdx := i / 8
						bitIdx := i % 8
						boolValues[i] = (results[byteIdx] & (1 << bitIdx)) != 0
					}
					value = boolValues
				}
			}

		case "holding":
			var results []byte
			results, err = client.ReadHoldingRegisters(reg.Address, reg.Quantity)
			if err == nil {
				value = c.parseRegisterValue(results, reg)
			}

		case "input":
			var results []byte
			results, err = client.ReadInputRegisters(reg.Address, reg.Quantity)
			if err == nil {
				value = c.parseRegisterValue(results, reg)
			}

		default:
			err = fmt.Errorf("tipo de registro desconocido: %s", reg.Type)
		}

		if err != nil {
			log.Printf("Error leyendo registro %s del dispositivo %s: %v", reg.Name, deviceID, err)
			continue
		}

		// Aplicar escala y offset
		if reg.Scale != 0 && reg.DataType != "string" && reg.DataType != "bool" {
			switch v := value.(type) {
			case int16:
				value = float64(v)*reg.Scale + reg.Offset
			case uint16:
				value = float64(v)*reg.Scale + reg.Offset
			case int32:
				value = float64(v)*reg.Scale + reg.Offset
			case uint32:
				value = float64(v)*reg.Scale + reg.Offset
			case float32:
				value = float64(v)*reg.Scale + reg.Offset
			case float64:
				value = v*reg.Scale + reg.Offset
			}
		}

		// Guardar el valor actual
		c.mu.Lock()
		deviceValues, ok := c.deviceValues[deviceID]
		if ok {
			deviceValues[reg.Name] = value
		}
		c.mu.Unlock()

		// Crear la métrica SparkplugB
		var metricDataType string
		switch v := value.(type) {
		case bool:
			metricDataType = "Boolean"
		case int16, int32:
			metricDataType = "Int32"
		case uint16, uint32:
			metricDataType = "UInt32"
		case float32, float64:
			metricDataType = "Float"
		case string:
			metricDataType = "String"
		case []bool:
			metricDataType = "BoolArray"
		default:
			log.Printf("Tipo de dato no soportado para %s: %T", reg.Name, v)
			continue
		}

		metrics = append(metrics, ports.MetricPayload{
			Name:      reg.Name,
			DataType:  metricDataType,
			Value:     value,
			Timestamp: time.Now().UnixMilli(),
		})
	}

	return metrics, nil
}

// parseRegisterValue convierte los bytes leídos en un valor según el tipo de datos
func (c *ModbusClient) parseRegisterValue(data []byte, reg RegisterConfig) any {
	if len(data) == 0 {
		return nil
	}

	isBigEndian := reg.ByteOrder != "little-endian"

	switch reg.DataType {
	case "int16":
		if len(data) >= 2 {
			if isBigEndian {
				return int16(uint16(data[0])<<8 | uint16(data[1]))
			}
			return int16(uint16(data[1])<<8 | uint16(data[0]))
		}

	case "uint16":
		if len(data) >= 2 {
			if isBigEndian {
				return uint16(data[0])<<8 | uint16(data[1])
			}
			return uint16(data[1])<<8 | uint16(data[0])
		}

	case "int32":
		if len(data) >= 4 {
			if isBigEndian {
				return int32(uint32(data[0])<<24 | uint32(data[1])<<16 | uint32(data[2])<<8 | uint32(data[3]))
			}
			return int32(uint32(data[3])<<24 | uint32(data[2])<<16 | uint32(data[1])<<8 | uint32(data[0]))
		}

	case "uint32":
		if len(data) >= 4 {
			if isBigEndian {
				return uint32(data[0])<<24 | uint32(data[1])<<16 | uint32(data[2])<<8 | uint32(data[3])
			}
			return uint32(uint32(data[3])<<24 | uint32(data[2])<<16 | uint32(data[1])<<8 | uint32(data[0]))
		}

	case "float32":
		if len(data) >= 4 {
			bits := binary.BigEndian.Uint32(data)
			return math.Float32frombits(bits)
		}

	case "string":
		return string(data)
	}

	return nil
}

// WriteCoil escribe un valor a una bobina (coil)
func (c *ModbusClient) WriteCoil(deviceID string, address uint16, value bool) error {
	c.mu.RLock()
	device, exists := c.devices[deviceID]
	c.mu.RUnlock()

	if !exists {
		return fmt.Errorf("dispositivo no encontrado: %s", deviceID)
	}

	// Seleccionar el cliente adecuado según el tipo de conexión
	var client modbus.Client
	if c.connectionType == "tcp" {
		c.tcpHandler.SlaveID = device.SlaveID
		client = c.tcpClient
	} else {
		c.rtuHandler.SlaveID = device.SlaveID
		client = c.rtuClient
	}

	var valueInt uint16
	if value {
		valueInt = 0xFF00
	}

	_, err := client.WriteSingleCoil(address, valueInt)
	if err != nil {
		return fmt.Errorf("error escribiendo coil %d del dispositivo %s: %w", address, deviceID, err)
	}

	return nil
}

// WriteRegister escribe un valor a un registro holding
func (c *ModbusClient) WriteRegister(deviceID string, address uint16, value uint16) error {
	c.mu.RLock()
	device, exists := c.devices[deviceID]
	c.mu.RUnlock()

	if !exists {
		return fmt.Errorf("dispositivo no encontrado: %s", deviceID)
	}

	// Seleccionar el cliente adecuado según el tipo de conexión
	var client modbus.Client
	if c.connectionType == "tcp" {
		c.tcpHandler.SlaveID = device.SlaveID
		client = c.tcpClient
	} else {
		c.rtuHandler.SlaveID = device.SlaveID
		client = c.rtuClient
	}

	_, err := client.WriteSingleRegister(address, value)
	if err != nil {
		return fmt.Errorf("error escribiendo registro %d del dispositivo %s: %w", address, deviceID, err)
	}

	return nil
}

// ExecuteCommand ejecuta un comando en un dispositivo
func (c *ModbusClient) ExecuteCommand(deviceID string, command string, value any) error {
	c.mu.RLock()
	device, exists := c.devices[deviceID]
	handler, handlerExists := c.commandHandlers[deviceID]
	c.mu.RUnlock()

	if !exists {
		return fmt.Errorf("dispositivo no encontrado: %s", deviceID)
	}

	if handlerExists {
		return handler(deviceID, command, value)
	}

	// Buscar un registro que coincida con el comando
	for _, reg := range device.Registers {
		if reg.Name == command && reg.Writable {
			switch reg.Type {
			case "coil":
				boolValue, ok := value.(bool)
				if !ok {
					return fmt.Errorf("tipo de valor incorrecto para coil, se esperaba bool")
				}
				return c.WriteCoil(deviceID, reg.Address, boolValue)

			case "holding":
				switch reg.DataType {
				case "int16", "uint16":
					var uint16Value uint16
					switch v := value.(type) {
					case int:
						uint16Value = uint16(v)
					case int32:
						uint16Value = uint16(v)
					case int64:
						uint16Value = uint16(v)
					case float32:
						uint16Value = uint16(v)
					case float64:
						uint16Value = uint16(v)
					case uint16:
						uint16Value = v
					default:
						return fmt.Errorf("tipo de valor incorrecto para registro, se esperaba valor numérico")
					}
					return c.WriteRegister(deviceID, reg.Address, uint16Value)
				}
			}
		}
	}

	return fmt.Errorf("comando no soportado: %s", command)
}

// GetDeviceValue obtiene el valor actual de una métrica específica
func (c *ModbusClient) GetDeviceValue(deviceID, metricName string) (any, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	deviceValues, exists := c.deviceValues[deviceID]
	if !exists {
		return nil, fmt.Errorf("dispositivo no encontrado: %s", deviceID)
	}

	value, exists := deviceValues[metricName]
	if !exists {
		return nil, fmt.Errorf("métrica no encontrada: %s", metricName)
	}

	return value, nil
}

// Connect establece o restablece la conexión TCP
func (c *ModbusClient) Connect() error {
	var err error
	if c.connectionType != "tcp" {
		err = c.rtuHandler.Connect()
	} else {
		err = c.tcpHandler.Connect()
	}
	c.isConnected = err == nil
	return err
}

// Disconnect cierra la conexión subyacente
func (c *ModbusClient) Disconnect() error {
	c.isConnected = false
	var err error
	if c.connectionType == "tcp" {
		err = c.tcpHandler.Close()
	} else {
		err = c.rtuHandler.Close()
	}
	return err
}

// ReadHoldingRegisters lee registros holding y devuelve un slice de uint16
func (c *ModbusClient) ReadHoldingRegisters(slaveID byte, address, quantity uint16) ([]uint16, error) {
	var clientInst modbus.Client
	if c.connectionType == "tcp" {
		c.tcpHandler.SlaveID = slaveID
		clientInst = c.tcpClient
	} else {
		c.rtuHandler.SlaveID = slaveID
		clientInst = c.rtuClient
	}
	bytes, err := clientInst.ReadHoldingRegisters(address, quantity)
	if err != nil {
		return nil, err
	}
	results := make([]uint16, quantity)
	for i := 0; i < int(quantity); i++ {
		results[i] = uint16(bytes[2*i])<<8 | uint16(bytes[2*i+1])
	}
	return results, nil
}

// WriteSingleCoil escribe en un único coil usando el slaveID
func (c *ModbusClient) WriteSingleCoil(slaveID byte, address uint16, value bool) error {
	var clientInst modbus.Client
	if c.connectionType == "tcp" {
		c.tcpHandler.SlaveID = slaveID
		clientInst = c.tcpClient
	} else {
		c.rtuHandler.SlaveID = slaveID
		clientInst = c.rtuClient
	}
	var v uint16
	if value {
		v = 0xFF00
	}
	_, err := clientInst.WriteSingleCoil(address, v)
	return err
}

// LoadDevicesFromConfig carga los dispositivos desde el archivo de configuración TOML
func (c *ModbusClient) LoadDevicesFromConfig(configPath string) error {
	log.Printf("Cargando configuración de registros Modbus desde %s", configPath)
	config, err := LoadModbusRegisterConfig(configPath)
	if err != nil {
		return fmt.Errorf("error cargando configuración Modbus: %w", err)
	}

	devices, err := config.ConvertToModbusDeviceConfig()
	if err != nil {
		return fmt.Errorf("error convirtiendo configuración Modbus: %w", err)
	}

	log.Printf("Se encontraron %d dispositivos en la configuración", len(devices))

	for _, device := range devices {
		log.Printf("Registrando dispositivo Modbus: %s (%s)", device.ID, device.Name)
		if err := c.AddDevice(device); err != nil {
			log.Printf("Error registrando dispositivo %s: %v", device.ID, err)
			continue
		}
		log.Printf("Dispositivo %s registrado correctamente con %d registros", device.ID, len(device.Registers))
	}

	return nil
}

// GetAllDevices devuelve un mapa con todos los dispositivos configurados en el cliente
func (c *ModbusClient) GetAllDevices() map[string]*ModbusDeviceConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()

	// Crear una copia del mapa para evitar problemas de concurrencia
	devicesCopy := make(map[string]*ModbusDeviceConfig, len(c.devices))
	for id, device := range c.devices {
		devicesCopy[id] = device
	}

	return devicesCopy
}
