package domain

import (
	"time"
)

// ConfigSetting represents a single configuration setting that can be managed via web interface
type ConfigSetting struct {
	Key         string                 `json:"key"`
	Value       interface{}            `json:"value"`
	Type        ConfigType             `json:"type"`
	Category    ConfigCategory         `json:"category"`
	Description string                 `json:"description"`
	Validation  ConfigValidation       `json:"validation,omitempty"`
	Metadata    map[string]interface{} `json:"metadata,omitempty"`
	CreatedAt   time.Time              `json:"created_at"`
	UpdatedAt   time.Time              `json:"updated_at"`
	UpdatedBy   string                 `json:"updated_by"`
	Version     int                    `json:"version"`
	IsSecret    bool                   `json:"is_secret"`
	IsReadOnly  bool                   `json:"is_read_only"`
}

// ConfigType defines the data type of a configuration setting
type ConfigType string

const (
	ConfigTypeString   ConfigType = "string"
	ConfigTypeInt      ConfigType = "int"
	ConfigTypeFloat    ConfigType = "float"
	ConfigTypeBool     ConfigType = "bool"
	ConfigTypeJSON     ConfigType = "json"
	ConfigTypeArray    ConfigType = "array"
	ConfigTypeSelect   ConfigType = "select"
	ConfigTypeURL      ConfigType = "url"
	ConfigTypeEmail    ConfigType = "email"
	ConfigTypeIP       ConfigType = "ip"
	ConfigTypePort     ConfigType = "port"
	ConfigTypePath     ConfigType = "path"
	ConfigTypeTime     ConfigType = "time"
	ConfigTypeDuration ConfigType = "duration"
)

// ConfigCategory groups configuration settings by functionality
type ConfigCategory string

const (
	ConfigCategoryMQTT      ConfigCategory = "mqtt"
	ConfigCategoryStorage   ConfigCategory = "storage"
	ConfigCategorySparkplug ConfigCategory = "sparkplug"
	ConfigCategoryServer    ConfigCategory = "server"
	ConfigCategorySecurity  ConfigCategory = "security"
	ConfigCategoryDrivers   ConfigCategory = "drivers"
	ConfigCategoryLogging   ConfigCategory = "logging"
	ConfigCategoryMetrics   ConfigCategory = "metrics"
	ConfigCategoryGeneral   ConfigCategory = "general"
)

// ConfigValidation defines validation rules for configuration settings
type ConfigValidation struct {
	Required   bool        `json:"required,omitempty"`
	Min        interface{} `json:"min,omitempty"`
	Max        interface{} `json:"max,omitempty"`
	Pattern    string      `json:"pattern,omitempty"`
	Options    []string    `json:"options,omitempty"`
	CustomRule string      `json:"custom_rule,omitempty"`
}

// ConfigChangeLog represents a log entry for configuration changes
type ConfigChangeLog struct {
	ID         string                 `json:"id"`
	SettingKey string                 `json:"setting_key"`
	OldValue   interface{}            `json:"old_value"`
	NewValue   interface{}            `json:"new_value"`
	ChangedBy  string                 `json:"changed_by"`
	ChangedAt  time.Time              `json:"changed_at"`
	ChangeType ConfigChangeType       `json:"change_type"`
	Reason     string                 `json:"reason,omitempty"`
	Metadata   map[string]interface{} `json:"metadata,omitempty"`
}

// ConfigChangeType defines the type of configuration change
type ConfigChangeType string

const (
	ConfigChangeTypeCreate ConfigChangeType = "create"
	ConfigChangeTypeUpdate ConfigChangeType = "update"
	ConfigChangeTypeDelete ConfigChangeType = "delete"
	ConfigChangeTypeReset  ConfigChangeType = "reset"
)

// ConfigSettingsResponse represents a paginated response for configuration settings
type ConfigSettingsResponse struct {
	Settings    []ConfigSetting `json:"settings"`
	Total       int             `json:"total"`
	Page        int             `json:"page"`
	PageSize    int             `json:"page_size"`
	HasNext     bool            `json:"has_next"`
	HasPrevious bool            `json:"has_previous"`
}

// ConfigValidationResult represents the result of configuration validation
type ConfigValidationResult struct {
	IsValid bool              `json:"is_valid"`
	Errors  map[string]string `json:"errors,omitempty"`
}

// ConfigReloadResult represents the result of a configuration reload operation
type ConfigReloadResult struct {
	Success    bool      `json:"success"`
	Message    string    `json:"message"`
	ReloadedAt time.Time `json:"reloaded_at"`
	Errors     []string  `json:"errors,omitempty"`
	Warnings   []string  `json:"warnings,omitempty"`
	Components []string  `json:"components,omitempty"`
}

// DefaultConfigSettings returns the default configuration settings
func DefaultConfigSettings() []ConfigSetting {
	return []ConfigSetting{
		{
			Key:         "mqtt.broker_url",
			Value:       "tcp://localhost:1883",
			Type:        ConfigTypeURL,
			Category:    ConfigCategoryMQTT,
			Description: "MQTT broker URL",
			Validation: ConfigValidation{
				Required: true,
				Pattern:  `^tcp://[^:]+:\d+$`,
			},
			IsSecret:   false,
			IsReadOnly: false,
		},
		{
			Key:         "mqtt.client_id",
			Value:       "sparkplug-host-app",
			Type:        ConfigTypeString,
			Category:    ConfigCategoryMQTT,
			Description: "MQTT client ID",
			Validation: ConfigValidation{
				Required: true,
				Min:      3,
				Max:      50,
			},
			IsSecret:   false,
			IsReadOnly: false,
		},
		{
			Key:         "mqtt.username",
			Value:       "",
			Type:        ConfigTypeString,
			Category:    ConfigCategoryMQTT,
			Description: "MQTT username (optional)",
			IsSecret:    false,
			IsReadOnly:  false,
		},
		{
			Key:         "mqtt.password",
			Value:       "",
			Type:        ConfigTypeString,
			Category:    ConfigCategoryMQTT,
			Description: "MQTT password (optional)",
			IsSecret:    true,
			IsReadOnly:  false,
		},
		{
			Key:         "mqtt.qos",
			Value:       1,
			Type:        ConfigTypeInt,
			Category:    ConfigCategoryMQTT,
			Description: "MQTT Quality of Service level",
			Validation: ConfigValidation{
				Required: true,
				Min:      0,
				Max:      2,
			},
			IsSecret:   false,
			IsReadOnly: false,
		},
		{
			Key:         "server.port",
			Value:       8080,
			Type:        ConfigTypePort,
			Category:    ConfigCategoryServer,
			Description: "HTTP server port",
			Validation: ConfigValidation{
				Required: true,
				Min:      1024,
				Max:      65535,
			},
			IsSecret:   false,
			IsReadOnly: false,
		},
		{
			Key:         "sparkplug.auto_discoverable",
			Value:       false,
			Type:        ConfigTypeBool,
			Category:    ConfigCategorySparkplug,
			Description: "Enable automatic discovery of Sparkplug nodes",
			IsSecret:    false,
			IsReadOnly:  false,
		},
		{
			Key:         "sparkplug.rebirth_interval",
			Value:       "5m",
			Type:        ConfigTypeDuration,
			Category:    ConfigCategorySparkplug,
			Description: "Interval between rebirth requests",
			Validation: ConfigValidation{
				Required: true,
				Min:      "1m",
				Max:      "1h",
			},
			IsSecret:   false,
			IsReadOnly: false,
		},
		{
			Key:         "storage.stale_threshold",
			Value:       "5m",
			Type:        ConfigTypeDuration,
			Category:    ConfigCategoryStorage,
			Description: "Time after which entities are marked as stale",
			Validation: ConfigValidation{
				Required: true,
				Min:      "1m",
				Max:      "24h",
			},
			IsSecret:   false,
			IsReadOnly: false,
		},
		{
			Key:         "logging.level",
			Value:       "info",
			Type:        ConfigTypeSelect,
			Category:    ConfigCategoryLogging,
			Description: "Application logging level",
			Validation: ConfigValidation{
				Required: true,
				Options:  []string{"debug", "info", "warn", "error"},
			},
			IsSecret:   false,
			IsReadOnly: false,
		},
	}
}
