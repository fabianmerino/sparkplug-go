package opcua

import (
	"fmt"
	"os"
	"time"

	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
	"github.com/go-playground/validator/v10"
	"gopkg.in/yaml.v3"
)

// OPCUAFileConfig represents the root configuration for OPC-UA devices
type OPCUAFileConfig struct {
	Connection OPCUAConnection `yaml:"connection" validate:"required"`
	Devices    []OPCUADevice   `yaml:"devices" validate:"required,dive"`
}

// OPCUAConnection contains OPC-UA server connection parameters
type OPCUAConnection struct {
	Endpoint       string        `yaml:"endpoint" validate:"required"`
	SecurityPolicy string        `yaml:"security_policy" validate:"oneof=None Basic128Rsa15 Basic256 Basic256Sha256 Aes128_Sha256_RsaOaep Aes256_Sha256_RsaPss"`
	SecurityMode   string        `yaml:"security_mode" validate:"oneof=None Sign SignAndEncrypt"`
	AuthMode       string        `yaml:"auth_mode" validate:"oneof=Anonymous Username Certificate"`
	Username       string        `yaml:"username"`
	Password       string        `yaml:"password"`
	CertFile       string        `yaml:"cert_file"`
	KeyFile        string        `yaml:"key_file"`
	Timeout        time.Duration `yaml:"timeout"`
	RequestTimeout time.Duration `yaml:"request_timeout"`
}

// OPCUADevice represents an OPC-UA device configuration
type OPCUADevice struct {
	ID           string        `yaml:"id" validate:"required"`
	Name         string        `yaml:"name"`
	Namespace    uint16        `yaml:"namespace" validate:"required"`
	PollInterval time.Duration `yaml:"poll_interval" validate:"required"`
	Nodes        []OPCUANode   `yaml:"nodes" validate:"required,dive"`
}

// OPCUANode represents an OPC-UA node configuration
type OPCUANode struct {
	Name       string  `yaml:"name" validate:"required"`
	NodeID     string  `yaml:"node_id" validate:"required"`
	DataType   string  `yaml:"data_type" validate:"required,oneof=Boolean Int8 Uint8 Int16 Uint16 Int32 Uint32 Int64 Uint64 Float Double String DateTime ByteString"`
	Scale      float64 `yaml:"scale"`
	Offset     float64 `yaml:"offset"`
	Unit       string  `yaml:"unit"`
	Writable   bool    `yaml:"writable"`
	UseMonitor bool    `yaml:"use_monitor"` // Use subscription instead of polling
}

// LoadOPCUAConfig loads and validates OPC-UA configuration from a YAML file
func LoadOPCUAConfig(path string) (*OPCUAFileConfig, []ports.DeviceInfo, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var config OPCUAFileConfig
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, nil, fmt.Errorf("failed to parse YAML: %w", err)
	}

	// Set defaults
	if config.Connection.Timeout == 0 {
		config.Connection.Timeout = 10 * time.Second
	}
	if config.Connection.RequestTimeout == 0 {
		config.Connection.RequestTimeout = 5 * time.Second
	}
	if config.Connection.SecurityPolicy == "" {
		config.Connection.SecurityPolicy = "None"
	}
	if config.Connection.SecurityMode == "" {
		config.Connection.SecurityMode = "None"
	}
	if config.Connection.AuthMode == "" {
		config.Connection.AuthMode = "Anonymous"
	}

	// Validate with validator
	validate := validator.New()
	if err := validate.Struct(&config); err != nil {
		return nil, nil, fmt.Errorf("validation failed: %w", err)
	}

	// Validate auth mode requirements
	if config.Connection.AuthMode == "Username" {
		if config.Connection.Username == "" || config.Connection.Password == "" {
			return nil, nil, fmt.Errorf("username and password required for Username auth mode")
		}
	}
	if config.Connection.AuthMode == "Certificate" {
		if config.Connection.CertFile == "" || config.Connection.KeyFile == "" {
			return nil, nil, fmt.Errorf("cert_file and key_file required for Certificate auth mode")
		}
	}

	// Convert to DeviceInfo
	devices := make([]ports.DeviceInfo, len(config.Devices))
	for i, dev := range config.Devices {
		metrics := make([]ports.MetricInfo, len(dev.Nodes))
		for j, node := range dev.Nodes {
			metrics[j] = ports.MetricInfo{
				Name:     node.Name,
				DataType: convertOPCUADataType(node.DataType),
				Unit:     node.Unit,
				Writable: node.Writable,
			}
		}

		devices[i] = ports.DeviceInfo{
			ID:           dev.ID,
			Name:         dev.Name,
			PollInterval: dev.PollInterval,
			Metrics:      metrics,
		}
	}

	return &config, devices, nil
}

// convertOPCUADataType converts OPC-UA data type string to domain.MetricDataType
func convertOPCUADataType(dataType string) domain.MetricDataType {
	switch dataType {
	case "Boolean":
		return domain.MetricDataTypeBoolean
	case "Int8":
		return domain.MetricDataTypeInt8
	case "Uint8":
		return domain.MetricDataTypeUInt8
	case "Int16":
		return domain.MetricDataTypeInt16
	case "Uint16":
		return domain.MetricDataTypeUInt16
	case "Int32":
		return domain.MetricDataTypeInt32
	case "Uint32":
		return domain.MetricDataTypeUInt32
	case "Int64":
		return domain.MetricDataTypeInt64
	case "Uint64":
		return domain.MetricDataTypeUInt64
	case "Float":
		return domain.MetricDataTypeFloat
	case "Double":
		return domain.MetricDataTypeDouble
	case "String":
		return domain.MetricDataTypeString
	case "DateTime":
		return domain.MetricDataTypeString // DateTime as ISO8601 string
	case "ByteString":
		return domain.MetricDataTypeBytes
	default:
		return domain.MetricDataTypeString
	}
}
