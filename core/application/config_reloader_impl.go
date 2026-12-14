package application

import (
	"errors"
	"fmt"
	"log"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/config"
	"github.com/fabianmerino/sparkplug-go/core/domain"
)

// ConfigReloaderImpl implements ConfigReloader interface
type ConfigReloaderImpl struct {
	config          *config.ConfigBase
	configService   ConfigService
	mqttReloader    MQTTReloader
	storageReloader StorageReloader
	serverReloader  ServerReloader
	// sparkplugReloader applies Sparkplug settings; nil when no host runs
	// in this process.
	sparkplugReloader SparkplugReloader
}

// ErrReloadAdapterUnavailable means no adapter able to apply the settings
// of a component runs in this process: the settings are saved, but they
// take effect only when the service that owns them loads them (at start).
var ErrReloadAdapterUnavailable = errors.New("not applied: no adapter connected for component")

// SparkplugReloader applies Sparkplug settings to a running host.
type SparkplugReloader interface {
	ReloadSparkplugConfig(autoDiscoverable bool) error
}

// MQTTReloader interface for reloading MQTT configuration
type MQTTReloader interface {
	ReloadMQTTConfig(brokerURL, clientID, username, password string, qos byte) error
	GetMQTTStatus() (bool, error)
}

// StorageReloader interface for reloading storage configuration
type StorageReloader interface {
	ReloadStorageConfig(storageType, path string, staleThreshold time.Duration) error
	GetStorageStatus() (bool, error)
}

// ServerReloader interface for reloading server configuration
type ServerReloader interface {
	ReloadServerConfig(port int) error
	GetServerStatus() (bool, error)
}

// NewConfigReloader creates a new ConfigReloaderImpl
//
// Deprecated: the configuration server owns its use cases in
// github.com/fabianmerino/sparkplug-go/config-server/internal/application.
// This copy is kept frozen for compatibility and will be removed in a
// future core release.
func NewConfigReloader(config *config.ConfigBase, configService ConfigService) *ConfigReloaderImpl {
	return &ConfigReloaderImpl{
		config:        config,
		configService: configService,
	}
}

func (r *ConfigReloaderImpl) SetConfigService(configService ConfigService) {
	r.configService = configService
}

// SetMQTTReloader sets the MQTT reloader
func (r *ConfigReloaderImpl) SetMQTTReloader(reloader MQTTReloader) {
	r.mqttReloader = reloader
}

// SetStorageReloader sets the storage reloader
func (r *ConfigReloaderImpl) SetStorageReloader(reloader StorageReloader) {
	r.storageReloader = reloader
}

// SetSparkplugReloader sets the Sparkplug reloader
func (r *ConfigReloaderImpl) SetSparkplugReloader(reloader SparkplugReloader) {
	r.sparkplugReloader = reloader
}

// SetServerReloader sets the server reloader
func (r *ConfigReloaderImpl) SetServerReloader(reloader ServerReloader) {
	r.serverReloader = reloader
}

// Reload reloads configuration for specified keys
func (r *ConfigReloaderImpl) Reload(keys []string) (*domain.ConfigReloadResult, error) {
	result := &domain.ConfigReloadResult{
		Success:    true,
		Message:    "Configuration reloaded successfully",
		ReloadedAt: time.Now(),
		Errors:     []string{},
		Warnings:   []string{},
		Components: []string{},
	}

	// If no specific keys provided, reload all configuration
	if len(keys) == 0 {
		keys = r.getAllConfigKeys()
	}

	unavailable := 0

	// Group keys by component for efficient reloading
	componentGroups := r.groupKeysByComponent(keys)

	// Reload each component group, in a stable order
	components := make([]string, 0, len(componentGroups))
	for component := range componentGroups {
		components = append(components, component)
	}
	sort.Strings(components)
	for _, component := range components {
		componentKeys := componentGroups[component]
		switch component {
		case "mqtt":
			if err := r.reloadMQTTConfig(componentKeys); err != nil {
				if errors.Is(err, ErrReloadAdapterUnavailable) {
					unavailable++
				}
				result.Errors = append(result.Errors, fmt.Sprintf("MQTT reload failed: %v", err))
				result.Success = false
			} else {
				result.Components = append(result.Components, "mqtt")
			}
		case "storage":
			if err := r.reloadStorageConfig(componentKeys); err != nil {
				if errors.Is(err, ErrReloadAdapterUnavailable) {
					unavailable++
				}
				result.Errors = append(result.Errors, fmt.Sprintf("Storage reload failed: %v", err))
				result.Success = false
			} else {
				result.Components = append(result.Components, "storage")
			}
		case "server":
			if err := r.reloadServerConfig(componentKeys); err != nil {
				if errors.Is(err, ErrReloadAdapterUnavailable) {
					unavailable++
				}
				result.Errors = append(result.Errors, fmt.Sprintf("Server reload failed: %v", err))
				result.Success = false
			} else {
				result.Components = append(result.Components, "server")
			}
		case "sparkplug":
			if err := r.reloadSparkplugConfig(componentKeys); err != nil {
				if errors.Is(err, ErrReloadAdapterUnavailable) {
					unavailable++
				}
				result.Errors = append(result.Errors, fmt.Sprintf("Sparkplug reload failed: %v", err))
				result.Success = false
			} else {
				result.Components = append(result.Components, "sparkplug")
			}
		default:
			result.Warnings = append(result.Warnings, fmt.Sprintf("Unknown component '%s' - configuration not reloaded", component))
		}
	}

	// Update configuration version
	if result.Success {
		if err := r.configService.UpdateConfigVersion(); err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Failed to update configuration version: %v", err))
		}
	}

	// Generate appropriate message
	if len(result.Components) == 0 && len(result.Errors) == 0 {
		result.Success = false
		result.Errors = append(result.Errors, "no known component in the requested keys")
	}
	if unavailable > 0 && unavailable == len(result.Errors) {
		result.Message = "Configuration saved but not applied: no adapter is connected in this process for the requested components; each service applies its saved configuration when it starts"
	} else if len(result.Errors) > 0 {
		result.Message = "Configuration reload completed with errors"
	} else if len(result.Warnings) > 0 {
		result.Message = "Configuration reload completed with warnings"
	}

	return result, nil
}

// groupKeysByComponent groups configuration keys by their component
func (r *ConfigReloaderImpl) groupKeysByComponent(keys []string) map[string][]string {
	groups := make(map[string][]string)

	for _, key := range keys {
		parts := strings.Split(key, ".")
		if len(parts) > 0 {
			component := parts[0]
			groups[component] = append(groups[component], key)
		}
	}

	return groups
}

// getAllConfigKeys returns all available configuration keys
func (r *ConfigReloaderImpl) getAllConfigKeys() []string {
	// This would typically come from the configuration service
	// For now, return common configuration keys
	return []string{
		"mqtt.broker_url",
		"mqtt.client_id",
		"mqtt.username",
		"mqtt.password",
		"mqtt.qos",
		"server.port",
		"storage.type",
		"storage.path",
		"storage.stale_threshold",
		"sparkplug.auto_discoverable",
		"sparkplug.rebirth_interval",
	}
}

// reloadMQTTConfig reloads MQTT configuration
func (r *ConfigReloaderImpl) reloadMQTTConfig(keys []string) error {
	if r.mqttReloader == nil {
		return fmt.Errorf("%w: mqtt", ErrReloadAdapterUnavailable)
	}

	// Get current MQTT configuration
	brokerURL := r.config.MQTT.BrokerURL
	clientID := r.config.MQTT.ClientID
	username := r.config.MQTT.Username
	password := r.config.MQTT.Password
	qos := r.config.MQTT.QoS

	// Override with new values from configuration service
	if r.configService != nil {
		for _, key := range keys {
			setting, err := r.configService.GetConfigSetting(key)
			if err != nil {
				log.Printf("Warning: Failed to get setting %s: %v", key, err)
				continue
			}

			switch key {
			case "mqtt.broker_url":
				if val, ok := setting.Value.(string); ok {
					brokerURL = val
				}
			case "mqtt.client_id":
				if val, ok := setting.Value.(string); ok {
					clientID = val
				}
			case "mqtt.username":
				if val, ok := setting.Value.(string); ok {
					username = val
				}
			case "mqtt.password":
				if val, ok := setting.Value.(string); ok && val != "***SECRET***" {
					password = val
				}
			case "mqtt.qos":
				if val, ok := setting.Value.(float64); ok {
					qos = byte(val)
				} else if val, ok := setting.Value.(int); ok {
					qos = byte(val)
				}
			}
		}
	}

	// Apply the new configuration
	if err := r.mqttReloader.ReloadMQTTConfig(brokerURL, clientID, username, password, qos); err != nil {
		return fmt.Errorf("failed to reload MQTT config: %w", err)
	}

	// Update in-memory configuration
	r.config.MQTT.BrokerURL = brokerURL
	r.config.MQTT.ClientID = clientID
	r.config.MQTT.Username = username
	r.config.MQTT.Password = password
	r.config.MQTT.QoS = qos

	log.Printf("MQTT configuration reloaded successfully")
	return nil
}

// reloadStorageConfig reloads storage configuration
func (r *ConfigReloaderImpl) reloadStorageConfig(keys []string) error {
	if r.storageReloader == nil {
		return fmt.Errorf("%w: storage", ErrReloadAdapterUnavailable)
	}

	// Get current storage configuration
	storageType := r.config.Storage.Type
	path := r.config.Storage.Path
	staleThreshold := r.config.Storage.StaleThreshold

	// Override with new values from configuration service
	if r.configService != nil {
		for _, key := range keys {
			setting, err := r.configService.GetConfigSetting(key)
			if err != nil {
				log.Printf("Warning: Failed to get setting %s: %v", key, err)
				continue
			}

			switch key {
			case "storage.type":
				if val, ok := setting.Value.(string); ok {
					storageType = val
				}
			case "storage.path":
				if val, ok := setting.Value.(string); ok {
					path = val
				}
			case "storage.stale_threshold":
				if val, ok := setting.Value.(string); ok {
					if duration, err := time.ParseDuration(val); err == nil {
						staleThreshold = duration
					}
				}
			}
		}
	}

	// Apply the new configuration
	if err := r.storageReloader.ReloadStorageConfig(storageType, path, staleThreshold); err != nil {
		return fmt.Errorf("failed to reload storage config: %w", err)
	}

	// Update in-memory configuration
	r.config.Storage.Type = storageType
	r.config.Storage.Path = path
	r.config.Storage.StaleThreshold = staleThreshold

	log.Printf("Storage configuration reloaded successfully")
	return nil
}

// reloadServerConfig reloads server configuration
func (r *ConfigReloaderImpl) reloadServerConfig(keys []string) error {
	if r.serverReloader == nil {
		return fmt.Errorf("%w: server", ErrReloadAdapterUnavailable)
	}

	// Get current server configuration
	port := r.config.Server.Port

	// Override with new values from configuration service
	if r.configService != nil {
		for _, key := range keys {
			setting, err := r.configService.GetConfigSetting(key)
			if err != nil {
				log.Printf("Warning: Failed to get setting %s: %v", key, err)
				continue
			}

			switch key {
			case "server.port":
				if val, ok := setting.Value.(float64); ok {
					port = int(val)
				} else if val, ok := setting.Value.(int); ok {
					port = val
				}
			}
		}
	}

	// Apply the new configuration
	if err := r.serverReloader.ReloadServerConfig(port); err != nil {
		return fmt.Errorf("failed to reload server config: %w", err)
	}

	// Update in-memory configuration
	r.config.Server.Port = port

	log.Printf("Server configuration reloaded successfully")
	return nil
}

// reloadSparkplugConfig reloads Sparkplug configuration
func (r *ConfigReloaderImpl) reloadSparkplugConfig(keys []string) error {
	if r.sparkplugReloader == nil {
		return fmt.Errorf("%w: sparkplug", ErrReloadAdapterUnavailable)
	}
	// Get current Sparkplug configuration
	autoDiscoverable := r.config.Sparkplug.AutoDiscoverable

	// Override with new values from configuration service
	if r.configService != nil {
		for _, key := range keys {
			setting, err := r.configService.GetConfigSetting(key)
			if err != nil {
				log.Printf("Warning: Failed to get setting %s: %v", key, err)
				continue
			}

			switch key {
			case "sparkplug.auto_discoverable":
				if val, ok := setting.Value.(bool); ok {
					autoDiscoverable = val
				}
			}
		}
	}

	if err := r.sparkplugReloader.ReloadSparkplugConfig(autoDiscoverable); err != nil {
		return fmt.Errorf("failed to reload sparkplug config: %w", err)
	}
	// Update in-memory configuration
	r.config.Sparkplug.AutoDiscoverable = autoDiscoverable

	log.Printf("Sparkplug configuration reloaded successfully")
	return nil
}

// GetCurrentConfig returns the current configuration
func (r *ConfigReloaderImpl) GetCurrentConfig() *config.ConfigBase {
	return r.config
}

// UpdateConfigValue updates a specific configuration value in memory
func (r *ConfigReloaderImpl) UpdateConfigValue(key string, value interface{}) error {
	// Use reflection to update the config struct
	return r.setConfigValue(key, value)
}

// setConfigValue uses reflection to set configuration values
func (r *ConfigReloaderImpl) setConfigValue(key string, value interface{}) error {
	parts := strings.Split(key, ".")
	if len(parts) < 2 {
		return fmt.Errorf("invalid configuration key format: %s", key)
	}

	// Get the main config section
	sectionName := parts[0]
	fieldName := parts[1]

	configValue := reflect.ValueOf(r.config).Elem()
	sectionValue := configValue.FieldByName(sectionName)

	if !sectionValue.IsValid() {
		return fmt.Errorf("unknown configuration section: %s", sectionName)
	}

	if !sectionValue.CanAddr() {
		return fmt.Errorf("cannot modify configuration section: %s", sectionName)
	}

	// Get the field within the section
	fieldValue := sectionValue.FieldByName(toCamelCase(fieldName))
	if !fieldValue.IsValid() {
		return fmt.Errorf("unknown configuration field: %s", fieldName)
	}

	if !fieldValue.CanSet() {
		return fmt.Errorf("cannot set configuration field: %s", fieldName)
	}

	// Convert and set the value
	convertedValue, err := r.convertValue(value, fieldValue.Type())
	if err != nil {
		return fmt.Errorf("failed to convert value: %w", err)
	}

	fieldValue.Set(convertedValue)
	return nil
}

// convertValue converts a value to the target type
func (r *ConfigReloaderImpl) convertValue(value interface{}, targetType reflect.Type) (reflect.Value, error) {
	valueType := reflect.TypeOf(value)

	// If types match, return as-is
	if valueType == targetType {
		return reflect.ValueOf(value), nil
	}

	// Handle type conversions
	switch targetType.Kind() {
	case reflect.String:
		return reflect.ValueOf(fmt.Sprintf("%v", value)), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if floatVal, ok := value.(float64); ok {
			return reflect.ValueOf(int64(floatVal)), nil
		} else if intVal, ok := value.(int); ok {
			return reflect.ValueOf(int64(intVal)), nil
		}
	case reflect.Bool:
		if boolVal, ok := value.(bool); ok {
			return reflect.ValueOf(boolVal), nil
		}
	case reflect.Uint8:
		if floatVal, ok := value.(float64); ok {
			return reflect.ValueOf(byte(floatVal)), nil
		} else if intVal, ok := value.(int); ok {
			return reflect.ValueOf(byte(intVal)), nil
		}
	}

	return reflect.Value{}, fmt.Errorf("cannot convert %v to %v", valueType, targetType)
}

// toCamelCase converts snake_case to CamelCase
func toCamelCase(s string) string {
	parts := strings.Split(s, "_")
	for i := range parts {
		if len(parts[i]) > 0 {
			parts[i] = strings.ToUpper(parts[i][:1]) + parts[i][1:]
		}
	}
	return strings.Join(parts, "")
}
