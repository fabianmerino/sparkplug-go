package dnp3

import (
	"fmt"
	"os"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/go-playground/validator/v10"
	"gopkg.in/yaml.v3"
)

// DNP3FileConfig represents the root configuration for DNP3 devices
type DNP3FileConfig struct {
	Connection  DNP3Connection   `yaml:"connection" validate:"required"`
	Master      DNP3Master       `yaml:"master" validate:"required"`
	Outstations []DNP3Outstation `yaml:"outstations" validate:"required,dive"`
}

// DNP3Connection contains DNP3 connection parameters
type DNP3Connection struct {
	Type       string        `yaml:"type" validate:"required,oneof=tcp serial"`
	Address    string        `yaml:"address" validate:"required_if=Type tcp"` // IP:Port for TCP
	SerialPort string        `yaml:"serial_port" validate:"required_if=Type serial"`
	BaudRate   int           `yaml:"baud_rate"`
	DataBits   int           `yaml:"data_bits"`
	Parity     string        `yaml:"parity" validate:"omitempty,oneof=N E O"`
	StopBits   int           `yaml:"stop_bits"`
	Timeout    time.Duration `yaml:"timeout"`
}

// DNP3Master contains master station configuration
type DNP3Master struct {
	Address           uint16        `yaml:"address" validate:"required,min=0,max=65519"`
	ResponseTimeout   time.Duration `yaml:"response_timeout"`
	EnableUnsolicited bool          `yaml:"enable_unsolicited"`
}

// DNP3Outstation represents a DNP3 outstation (slave) configuration
type DNP3Outstation struct {
	ID           string        `yaml:"id" validate:"required"`
	Name         string        `yaml:"name"`
	Address      uint16        `yaml:"address" validate:"required,min=0,max=65519"`
	PollInterval time.Duration `yaml:"poll_interval" validate:"required"`
	Points       DNP3Points    `yaml:"points"`
}

// DNP3Points contains all DNP3 point types
type DNP3Points struct {
	BinaryInputs  []DNP3Point `yaml:"binary_inputs" validate:"dive"`
	BinaryOutputs []DNP3Point `yaml:"binary_outputs" validate:"dive"`
	AnalogInputs  []DNP3Point `yaml:"analog_inputs" validate:"dive"`
	AnalogOutputs []DNP3Point `yaml:"analog_outputs" validate:"dive"`
	Counters      []DNP3Point `yaml:"counters" validate:"dive"`
}

// DNP3Point represents a single DNP3 point configuration
type DNP3Point struct {
	Name        string  `yaml:"name" validate:"required"`
	Index       uint16  `yaml:"index" validate:"required"`
	Group       uint8   `yaml:"group"`     // DNP3 object group (optional, can be inferred from type)
	Variation   uint8   `yaml:"variation"` // DNP3 object variation (optional, use default if 0)
	DataType    string  `yaml:"data_type" validate:"omitempty,oneof=Boolean Int16 Int32 Float Double"`
	Scale       float64 `yaml:"scale"`
	Offset      float64 `yaml:"offset"`
	Unit        string  `yaml:"unit"`
	Writable    bool    `yaml:"writable"`
	Description string  `yaml:"description"`
}

// LoadDNP3Config loads and validates DNP3 configuration from a YAML file
func LoadDNP3Config(path string) (*DNP3FileConfig, []ports.DeviceInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var config DNP3FileConfig
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, nil, fmt.Errorf("failed to parse YAML: %w", err)
	}

	// Set defaults
	if config.Connection.Timeout == 0 {
		config.Connection.Timeout = 10 * time.Second
	}
	if config.Master.ResponseTimeout == 0 {
		config.Master.ResponseTimeout = 5 * time.Second
	}
	if config.Connection.Type == "serial" {
		if config.Connection.BaudRate == 0 {
			config.Connection.BaudRate = 9600
		}
		if config.Connection.DataBits == 0 {
			config.Connection.DataBits = 8
		}
		if config.Connection.Parity == "" {
			config.Connection.Parity = "N"
		}
		if config.Connection.StopBits == 0 {
			config.Connection.StopBits = 1
		}
	}

	// Set default scale to 1.0 if not specified
	for i := range config.Outstations {
		outstation := &config.Outstations[i]
		for j := range outstation.Points.BinaryInputs {
			if outstation.Points.BinaryInputs[j].Scale == 0 {
				outstation.Points.BinaryInputs[j].Scale = 1.0
			}
		}
		for j := range outstation.Points.BinaryOutputs {
			if outstation.Points.BinaryOutputs[j].Scale == 0 {
				outstation.Points.BinaryOutputs[j].Scale = 1.0
			}
		}
		for j := range outstation.Points.AnalogInputs {
			if outstation.Points.AnalogInputs[j].Scale == 0 {
				outstation.Points.AnalogInputs[j].Scale = 1.0
			}
		}
		for j := range outstation.Points.AnalogOutputs {
			if outstation.Points.AnalogOutputs[j].Scale == 0 {
				outstation.Points.AnalogOutputs[j].Scale = 1.0
			}
		}
		for j := range outstation.Points.Counters {
			if outstation.Points.Counters[j].Scale == 0 {
				outstation.Points.Counters[j].Scale = 1.0
			}
		}
	}

	// Validate with validator
	validate := validator.New()
	if err := validate.Struct(&config); err != nil {
		return nil, nil, fmt.Errorf("validation failed: %w", err)
	}

	// Validate connection requirements
	if config.Connection.Type == "tcp" && config.Connection.Address == "" {
		return nil, nil, fmt.Errorf("address required for TCP connection")
	}
	if config.Connection.Type == "serial" && config.Connection.SerialPort == "" {
		return nil, nil, fmt.Errorf("serial_port required for serial connection")
	}

	// Convert to DeviceInfo
	devices := make([]ports.DeviceInfo, len(config.Outstations))
	for i, outstation := range config.Outstations {
		metrics := make([]ports.MetricInfo, 0)

		// Add binary inputs
		for _, point := range outstation.Points.BinaryInputs {
			metrics = append(metrics, ports.MetricInfo{
				Name:        point.Name,
				DataType:    domain.MetricDataTypeBoolean,
				Address:     fmt.Sprintf("BI:%d", point.Index),
				Unit:        point.Unit,
				Description: point.Description,
				Writable:    false,
			})
		}

		// Add binary outputs
		for _, point := range outstation.Points.BinaryOutputs {
			metrics = append(metrics, ports.MetricInfo{
				Name:        point.Name,
				DataType:    domain.MetricDataTypeBoolean,
				Address:     fmt.Sprintf("BO:%d", point.Index),
				Unit:        point.Unit,
				Description: point.Description,
				Writable:    point.Writable,
			})
		}

		// Add analog inputs
		for _, point := range outstation.Points.AnalogInputs {
			dataType := convertDNP3DataType(point.DataType)
			metrics = append(metrics, ports.MetricInfo{
				Name:        point.Name,
				DataType:    dataType,
				Address:     fmt.Sprintf("AI:%d", point.Index),
				Unit:        point.Unit,
				Description: point.Description,
				Writable:    false,
			})
		}

		// Add analog outputs
		for _, point := range outstation.Points.AnalogOutputs {
			dataType := convertDNP3DataType(point.DataType)
			metrics = append(metrics, ports.MetricInfo{
				Name:        point.Name,
				DataType:    dataType,
				Address:     fmt.Sprintf("AO:%d", point.Index),
				Unit:        point.Unit,
				Description: point.Description,
				Writable:    point.Writable,
			})
		}

		// Add counters
		for _, point := range outstation.Points.Counters {
			metrics = append(metrics, ports.MetricInfo{
				Name:        point.Name,
				DataType:    convertDNP3DataType(counterDataType(point)),
				Address:     fmt.Sprintf("CTR:%d", point.Index),
				Unit:        point.Unit,
				Description: point.Description,
				Writable:    false,
			})
		}

		devices[i] = ports.DeviceInfo{
			ID:           outstation.ID,
			Name:         outstation.Name,
			Type:         "dnp3_outstation",
			Status:       "configured",
			PollInterval: outstation.PollInterval,
			Metrics:      metrics,
		}
	}

	return &config, devices, nil
}

// convertDNP3DataType converts DNP3 data type string to domain.MetricDataType
// counterDataType is the Sparkplug type of a counter: UInt32 for raw counts,
// Double when a scale or offset makes the value fractional, unless the
// configuration names a type.
func counterDataType(p DNP3Point) string {
	switch {
	case p.DataType != "":
		return p.DataType
	case p.Scale == 1 && p.Offset == 0:
		return "UInt32"
	default:
		return "Double"
	}
}

func convertDNP3DataType(dataType string) domain.MetricDataType {
	if dataType == "" {
		return domain.MetricDataTypeFloat // Default for analog values
	}
	switch dataType {
	case "Boolean":
		return domain.MetricDataTypeBoolean
	case "Int16":
		return domain.MetricDataTypeInt16
	case "Int32":
		return domain.MetricDataTypeInt32
	case "Float":
		return domain.MetricDataTypeFloat
	case "Double":
		return domain.MetricDataTypeDouble
	case "UInt32":
		return domain.MetricDataTypeUInt32
	default:
		return domain.MetricDataTypeFloat
	}
}
