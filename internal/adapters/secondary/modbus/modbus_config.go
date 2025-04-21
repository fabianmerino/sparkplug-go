package modbus

import (
	"fmt"
	"io/ioutil"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// ModbusRegisterConfig representa la configuración completa de registros Modbus
type ModbusRegisterConfig struct {
	Devices []DeviceConfig `toml:"devices"`
}

// DeviceConfig representa la configuración de un dispositivo Modbus
type DeviceConfig struct {
	ID               string               `toml:"id"`
	Name             string               `toml:"name"`
	Type             string               `toml:"type"`
	SlaveID          int                  `toml:"slave_id"`
	PollInterval     string               `toml:"poll_interval"`
	DiscreteInputs   []RegisterDefinition `toml:"discrete_inputs"`
	Coils            []RegisterDefinition `toml:"coils"`
	InputRegisters   []RegisterDefinition `toml:"input_registers"`
	HoldingRegisters []RegisterDefinition `toml:"holding_registers"`
}

// RegisterDefinition representa un registro Modbus individual
type RegisterDefinition struct {
	Name        string  `toml:"name"`
	Address     []int   `toml:"address"`
	ByteOrder   string  `toml:"byte_order"`
	DataType    string  `toml:"data_type"`
	Scale       float64 `toml:"scale"`
	Unit        string  `toml:"unit"`
	Description string  `toml:"description"`
	Writable    bool    `toml:"writable"`
}

// LoadModbusRegisterConfig carga la configuración de registros Modbus desde un archivo TOML
func LoadModbusRegisterConfig(configPath string) (*ModbusRegisterConfig, error) {
	var config ModbusRegisterConfig

	// Leer archivo de configuración
	data, err := ioutil.ReadFile(configPath)
	if err != nil {
		return nil, fmt.Errorf("error leyendo archivo de configuración: %w", err)
	}

	// Decodificar TOML
	if _, err := toml.Decode(string(data), &config); err != nil {
		return nil, fmt.Errorf("error decodificando configuración TOML: %w", err)
	}

	return &config, nil
}

// ConvertToModbusDeviceConfig convierte la configuración del archivo TOML a la estructura ModbusDeviceConfig
func (c *ModbusRegisterConfig) ConvertToModbusDeviceConfig() ([]ModbusDeviceConfig, error) {
	var devices []ModbusDeviceConfig

	for _, deviceCfg := range c.Devices {
		// Parsear el tipo de dispositivo
		deviceType := DeviceType(deviceCfg.Type)
		if deviceType != DeviceTypeMeter && deviceType != DeviceTypeRecloser {
			// Si no es un tipo conocido, usar meter como default
			log.Printf("Tipo de dispositivo desconocido %s, usando 'meter' como predeterminado", deviceCfg.Type)
			deviceType = DeviceTypeMeter
		}

		// Parsear intervalo de polling
		pollInterval, err := time.ParseDuration(deviceCfg.PollInterval)
		if err != nil {
			return nil, fmt.Errorf("error parseando intervalo de polling '%s' para dispositivo %s: %w",
				deviceCfg.PollInterval, deviceCfg.ID, err)
		}

		// Convertir registros
		var registers []RegisterConfig

		// Procesar discrete inputs
		for _, reg := range deviceCfg.DiscreteInputs {
			if len(reg.Address) == 0 {
				continue
			}
			registers = append(registers, RegisterConfig{
				Name:     reg.Name,
				Address:  uint16(reg.Address[0]),
				Quantity: 1,
				Type:     "discrete",
				DataType: "bool",
				Writable: false,
			})
		}

		// Procesar coils
		for _, reg := range deviceCfg.Coils {
			if len(reg.Address) == 0 {
				continue
			}
			registers = append(registers, RegisterConfig{
				Name:     reg.Name,
				Address:  uint16(reg.Address[0]),
				Quantity: 1,
				Type:     "coil",
				DataType: "bool",
				Writable: reg.Writable,
			})
		}

		// Procesar input registers
		for _, reg := range deviceCfg.InputRegisters {
			if len(reg.Address) == 0 {
				continue
			}

			regConfig := RegisterConfig{
				Name:      reg.Name,
				Address:   uint16(reg.Address[0]),
				Quantity:  uint16(len(reg.Address)),
				Type:      "input",
				Scale:     reg.Scale,
				Unit:      reg.Unit,
				Writable:  false,
				ByteOrder: convertByteOrder(reg.ByteOrder),
			}

			regConfig.DataType = convertDataType(reg.DataType)
			registers = append(registers, regConfig)
		}

		// Procesar holding registers
		for _, reg := range deviceCfg.HoldingRegisters {
			if len(reg.Address) == 0 {
				continue
			}

			regConfig := RegisterConfig{
				Name:      reg.Name,
				Address:   uint16(reg.Address[0]),
				Quantity:  uint16(len(reg.Address)),
				Type:      "holding",
				Scale:     reg.Scale,
				Unit:      reg.Unit,
				Writable:  reg.Writable,
				ByteOrder: convertByteOrder(reg.ByteOrder),
			}

			regConfig.DataType = convertDataType(reg.DataType)
			registers = append(registers, regConfig)
		}

		// Crear la configuración del dispositivo
		deviceConfig := ModbusDeviceConfig{
			ID:           deviceCfg.ID,
			Name:         deviceCfg.Name,
			Type:         deviceType,
			SlaveID:      byte(deviceCfg.SlaveID),
			PollInterval: pollInterval,
			Registers:    registers,
		}

		devices = append(devices, deviceConfig)
	}

	return devices, nil
}

// convertByteOrder convierte los formatos de orden de bytes del archivo de configuración al formato usado por el cliente
func convertByteOrder(byteOrder string) string {
	switch strings.ToUpper(byteOrder) {
	case "AB", "ABCD":
		return "big-endian"
	case "BA", "DCBA":
		return "little-endian"
	default:
		return "big-endian" // Default a big-endian si no se especifica
	}
}

// convertDataType convierte los tipos de datos del archivo de configuración al formato usado por el cliente
func convertDataType(dataType string) string {
	switch strings.ToUpper(dataType) {
	case "INT16":
		return "int16"
	case "UINT16":
		return "uint16"
	case "INT32":
		return "int32"
	case "UINT32":
		return "uint32"
	case "FLOAT32", "FLOAT32-IEEE":
		return "float32"
	case "STRING":
		return "string"
	case "FIXED": // Valores con signo en formato fixed-point
		return "int16"
	case "UFIXED": // Valores sin signo en formato fixed-point
		return "uint16"
	default:
		return "uint16" // Default a uint16 si no se reconoce el tipo
	}
}

// ConfigFileName devuelve la ruta al archivo de configuración de registros Modbus
func ConfigFileName() string {
	// Búsqueda en diferentes ubicaciones en orden de prioridad
	paths := []string{
		"./modbus_register_config.toml",
		"./config/modbus_register_config.toml",
		"/etc/sparkplug-host-app/modbus_register_config.toml",
	}

	for _, path := range paths {
		if _, err := ioutil.ReadFile(path); err == nil {
			return path
		}
	}

	// Si no se encuentra, devolver la ruta default
	return "config/modbus_register_config.toml"
}
