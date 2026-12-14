package application

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
)

// ConfigService defines the interface for configuration management
type ConfigService interface {
	// Configuration CRUD operations
	GetConfigSetting(key string) (*domain.ConfigSetting, error)
	GetAllConfigSettings() ([]domain.ConfigSetting, error)
	GetConfigSettingsByCategory(category domain.ConfigCategory) ([]domain.ConfigSetting, error)
	CreateConfigSetting(setting *domain.ConfigSetting) error
	UpdateConfigSetting(key string, value interface{}, updatedBy string) error
	DeleteConfigSetting(key string) error

	// Validation and business logic
	ValidateConfigSetting(setting *domain.ConfigSetting) (*domain.ConfigValidationResult, error)
	ValidateConfigValue(setting *domain.ConfigSetting, value interface{}) (*domain.ConfigValidationResult, error)

	// Configuration management
	InitializeDefaultSettings() error
	ResetConfigSetting(key string, updatedBy string) error
	GetConfigChangeLog(settingKey string, limit int) ([]domain.ConfigChangeLog, error)

	// Runtime configuration reload
	ReloadConfiguration(keys []string) (*domain.ConfigReloadResult, error)
	GetConfigVersion() (int64, error)
	UpdateConfigVersion() error

	// Configuration export/import
	ExportConfiguration() (map[string]interface{}, error)
	ImportConfiguration(data map[string]interface{}, importedBy string) error
}

// ConfigServiceImpl implements ConfigService
type ConfigServiceImpl struct {
	configRepo ports.ConfigRepository
	reloader   ConfigReloader
}

// ConfigReloader defines the interface for reloading configuration
type ConfigReloader interface {
	Reload(keys []string) (*domain.ConfigReloadResult, error)
}

// NewConfigService creates a new ConfigService
//
// Deprecated: the configuration server owns its use cases in
// github.com/fabianmerino/sparkplug-go/config-server/internal/application.
// This copy is kept frozen for compatibility and will be removed in a
// future core release.
func NewConfigService(configRepo ports.ConfigRepository, reloader ConfigReloader) ConfigService {
	return &ConfigServiceImpl{
		configRepo: configRepo,
		reloader:   reloader,
	}
}

// GetConfigSetting retrieves a configuration setting
func (s *ConfigServiceImpl) GetConfigSetting(key string) (*domain.ConfigSetting, error) {
	if key == "" {
		return nil, fmt.Errorf("configuration key cannot be empty")
	}

	return s.configRepo.GetConfigSetting(key)
}

// GetAllConfigSettings retrieves all configuration settings
func (s *ConfigServiceImpl) GetAllConfigSettings() ([]domain.ConfigSetting, error) {
	return s.configRepo.GetAllConfigSettings()
}

// GetConfigSettingsByCategory retrieves configuration settings by category
func (s *ConfigServiceImpl) GetConfigSettingsByCategory(category domain.ConfigCategory) ([]domain.ConfigSetting, error) {
	return s.configRepo.GetConfigSettingsByCategory(category)
}

// CreateConfigSetting creates a new configuration setting
func (s *ConfigServiceImpl) CreateConfigSetting(setting *domain.ConfigSetting) error {
	if setting == nil {
		return fmt.Errorf("configuration setting cannot be nil")
	}

	// Validate the setting
	validationResult, err := s.ValidateConfigSetting(setting)
	if err != nil {
		return fmt.Errorf("validation error: %w", err)
	}

	if !validationResult.IsValid {
		return fmt.Errorf("validation failed: %v", validationResult.Errors)
	}

	if _, err := s.configRepo.GetConfigSetting(setting.Key); err == nil {
		return fmt.Errorf("configuration setting %s already exists", setting.Key)
	}

	// Set default values
	now := time.Now()
	setting.CreatedAt = now
	setting.UpdatedAt = now
	setting.Version = 1

	// Log the creation
	change := &domain.ConfigChangeLog{
		SettingKey: setting.Key,
		NewValue:   setting.Value,
		ChangedBy:  setting.UpdatedBy,
		ChangeType: domain.ConfigChangeTypeCreate,
		Reason:     "Initial creation",
	}

	return s.configRepo.SaveConfigSettingWithChange(setting, change)
}

// UpdateConfigSetting updates an existing configuration setting
func (s *ConfigServiceImpl) UpdateConfigSetting(key string, value interface{}, updatedBy string) error {
	if key == "" {
		return fmt.Errorf("configuration key cannot be empty")
	}

	// Get existing setting
	existing, err := s.configRepo.GetConfigSetting(key)
	if err != nil {
		return fmt.Errorf("failed to get existing setting: %w", err)
	}

	if existing.IsReadOnly {
		return fmt.Errorf("configuration setting %s is read-only", key)
	}

	// Store old value for logging
	oldValue := existing.Value

	// Validate new value
	existing.Value = value
	validationResult, err := s.ValidateConfigValue(existing, value)
	if err != nil {
		return fmt.Errorf("validation error: %w", err)
	}

	if !validationResult.IsValid {
		return fmt.Errorf("validation failed: %v", validationResult.Errors)
	}

	// Update the setting
	existing.Value = value
	existing.UpdatedAt = time.Now()
	existing.Version++
	existing.UpdatedBy = updatedBy

	// Log the change
	change := &domain.ConfigChangeLog{
		SettingKey: key,
		OldValue:   oldValue,
		NewValue:   value,
		ChangedBy:  updatedBy,
		ChangeType: domain.ConfigChangeTypeUpdate,
		Reason:     "Configuration update",
	}

	return s.configRepo.SaveConfigSettingWithChange(existing, change)
}

// DeleteConfigSetting deletes a configuration setting
func (s *ConfigServiceImpl) DeleteConfigSetting(key string) error {
	if key == "" {
		return fmt.Errorf("configuration key cannot be empty")
	}

	// Get existing setting for logging
	existing, err := s.configRepo.GetConfigSetting(key)
	if err != nil {
		return fmt.Errorf("failed to get existing setting: %w", err)
	}

	// Log the deletion
	change := &domain.ConfigChangeLog{
		SettingKey: key,
		OldValue:   existing.Value,
		ChangedBy:  existing.UpdatedBy,
		ChangeType: domain.ConfigChangeTypeDelete,
		Reason:     "Configuration deletion",
	}

	return s.configRepo.DeleteConfigSettingWithChange(key, change)
}

// ValidateConfigSetting validates a complete configuration setting
func (s *ConfigServiceImpl) ValidateConfigSetting(setting *domain.ConfigSetting) (*domain.ConfigValidationResult, error) {
	return s.ValidateConfigValue(setting, setting.Value)
}

// ValidateConfigValue validates a configuration value against its setting definition
func (s *ConfigServiceImpl) ValidateConfigValue(setting *domain.ConfigSetting, value interface{}) (*domain.ConfigValidationResult, error) {
	result := &domain.ConfigValidationResult{
		IsValid: true,
		Errors:  make(map[string]string),
	}

	validation := setting.Validation

	// Check if value is required
	if validation.Required && s.isEmptyValue(value) {
		result.IsValid = false
		result.Errors["value"] = "Value is required"
		return result, nil
	}

	// Skip further validation if value is empty and not required
	if s.isEmptyValue(value) && !validation.Required {
		return result, nil
	}

	// Type-specific validation
	switch setting.Type {
	case domain.ConfigTypeString, domain.ConfigTypeEmail, domain.ConfigTypeURL, domain.ConfigTypeIP, domain.ConfigTypePath:
		result = s.validateStringValue(value, validation, setting.Type)
	case domain.ConfigTypeInt, domain.ConfigTypePort:
		result = s.validateIntValue(value, validation)
	case domain.ConfigTypeFloat:
		result = s.validateFloatValue(value, validation)
	case domain.ConfigTypeBool:
		result = s.validateBoolValue(value)
	case domain.ConfigTypeDuration:
		result = s.validateDurationValue(value, validation)
	case domain.ConfigTypeArray, domain.ConfigTypeJSON:
		result = s.validateJSONValue(value)
	case domain.ConfigTypeSelect:
		result = s.validateSelectValue(value, validation)
	default:
		// Unknown type, skip validation
	}

	return result, nil
}

// isEmptyValue checks if a value is empty
func (s *ConfigServiceImpl) isEmptyValue(value interface{}) bool {
	if value == nil {
		return true
	}

	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v) == ""
	case []interface{}:
		return len(v) == 0
	case map[string]interface{}:
		return len(v) == 0
	default:
		return false
	}
}

// validateStringValue validates string values
func (s *ConfigServiceImpl) validateStringValue(value interface{}, validation domain.ConfigValidation, configType domain.ConfigType) *domain.ConfigValidationResult {
	result := &domain.ConfigValidationResult{IsValid: true, Errors: make(map[string]string)}

	strValue, ok := value.(string)
	if !ok {
		result.IsValid = false
		result.Errors["value"] = "Value must be a string"
		return result
	}

	// Length validation
	if validation.Min != nil {
		if minLength, ok := boundInt(validation.Min); ok && len(strValue) < minLength {
			result.IsValid = false
			result.Errors["min_length"] = fmt.Sprintf("Value must be at least %d characters long", minLength)
		}
	}

	if validation.Max != nil {
		if maxLength, ok := boundInt(validation.Max); ok && len(strValue) > maxLength {
			result.IsValid = false
			result.Errors["max_length"] = fmt.Sprintf("Value must be at most %d characters long", maxLength)
		}
	}

	// Pattern validation
	if validation.Pattern != "" {
		matched, err := regexp.MatchString(validation.Pattern, strValue)
		if err != nil || !matched {
			result.IsValid = false
			result.Errors["pattern"] = "Value does not match required pattern"
		}
	}

	// Type-specific pattern validation
	switch configType {
	case domain.ConfigTypeEmail:
		emailPattern := `^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$`
		matched, _ := regexp.MatchString(emailPattern, strValue)
		if !matched {
			result.IsValid = false
			result.Errors["email"] = "Invalid email format"
		}
	case domain.ConfigTypeURL:
		urlPattern := `^(https?|tcp|udp|ws|wss)://[^\s/$.?#].[^\s]*$`
		matched, _ := regexp.MatchString(urlPattern, strValue)
		if !matched {
			result.IsValid = false
			result.Errors["url"] = "Invalid URL format"
		}
	case domain.ConfigTypeIP:
		ipPattern := `^(\d{1,3}\.){3}\d{1,3}$|^[0-9a-fA-F:]+$`
		matched, _ := regexp.MatchString(ipPattern, strValue)
		if !matched {
			result.IsValid = false
			result.Errors["ip"] = "Invalid IP address format"
		}
	case domain.ConfigTypePort:
		port, err := strconv.Atoi(strValue)
		if err != nil || port < 1 || port > 65535 {
			result.IsValid = false
			result.Errors["port"] = "Invalid port number (must be 1-65535)"
		}
	}

	return result
}

// validateIntValue validates integer values
func (s *ConfigServiceImpl) validateIntValue(value interface{}, validation domain.ConfigValidation) *domain.ConfigValidationResult {
	result := &domain.ConfigValidationResult{IsValid: true, Errors: make(map[string]string)}

	var intValue int64
	switch v := value.(type) {
	case int:
		intValue = int64(v)
	case int64:
		intValue = v
	case float64:
		intValue = int64(v)
	case string:
		parsed, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			result.IsValid = false
			result.Errors["value"] = "Value must be a valid integer"
			return result
		}
		intValue = parsed
	default:
		result.IsValid = false
		result.Errors["value"] = "Value must be an integer"
		return result
	}

	// Min validation
	if validation.Min != nil {
		if minVal, ok := boundInt(validation.Min); ok && intValue < int64(minVal) {
			result.IsValid = false
			result.Errors["min"] = fmt.Sprintf("Value must be at least %d", minVal)
		}
	}

	// Max validation
	if validation.Max != nil {
		if maxVal, ok := boundInt(validation.Max); ok && intValue > int64(maxVal) {
			result.IsValid = false
			result.Errors["max"] = fmt.Sprintf("Value must be at most %d", maxVal)
		}
	}

	return result
}

// validateFloatValue validates float values
func (s *ConfigServiceImpl) validateFloatValue(value interface{}, validation domain.ConfigValidation) *domain.ConfigValidationResult {
	result := &domain.ConfigValidationResult{IsValid: true, Errors: make(map[string]string)}

	var floatValue float64
	switch v := value.(type) {
	case float64:
		floatValue = v
	case int:
		floatValue = float64(v)
	case string:
		parsed, err := strconv.ParseFloat(v, 64)
		if err != nil {
			result.IsValid = false
			result.Errors["value"] = "Value must be a valid number"
			return result
		}
		floatValue = parsed
	default:
		result.IsValid = false
		result.Errors["value"] = "Value must be a number"
		return result
	}

	// Min validation
	if validation.Min != nil {
		if minVal, ok := boundFloat(validation.Min); ok && floatValue < minVal {
			result.IsValid = false
			result.Errors["min"] = fmt.Sprintf("Value must be at least %f", minVal)
		}
	}

	// Max validation
	if validation.Max != nil {
		if maxVal, ok := boundFloat(validation.Max); ok && floatValue > maxVal {
			result.IsValid = false
			result.Errors["max"] = fmt.Sprintf("Value must be at most %f", maxVal)
		}
	}

	return result
}

// validateBoolValue validates boolean values
func (s *ConfigServiceImpl) validateBoolValue(value interface{}) *domain.ConfigValidationResult {
	result := &domain.ConfigValidationResult{IsValid: true, Errors: make(map[string]string)}

	switch value.(type) {
	case bool:
		// Valid boolean
	case string:
		strVal := strings.ToLower(value.(string))
		if strVal != "true" && strVal != "false" && strVal != "1" && strVal != "0" && strVal != "yes" && strVal != "no" {
			result.IsValid = false
			result.Errors["value"] = "Value must be a valid boolean (true/false, 1/0, yes/no)"
		}
	default:
		result.IsValid = false
		result.Errors["value"] = "Value must be a boolean"
	}

	return result
}

// validateDurationValue validates duration values
func (s *ConfigServiceImpl) validateDurationValue(value interface{}, validation domain.ConfigValidation) *domain.ConfigValidationResult {
	result := &domain.ConfigValidationResult{IsValid: true, Errors: make(map[string]string)}

	var durationStr string
	switch v := value.(type) {
	case string:
		durationStr = v
	default:
		result.IsValid = false
		result.Errors["value"] = "Value must be a string duration (e.g., '5m', '1h')"
		return result
	}

	// Parse duration
	duration, err := time.ParseDuration(durationStr)
	if err != nil {
		result.IsValid = false
		result.Errors["value"] = "Invalid duration format (use Go duration format, e.g., '5m', '1h30m')"
		return result
	}

	// Min validation
	if validation.Min != nil {
		if minStr, ok := validation.Min.(string); ok {
			minDuration, err := time.ParseDuration(minStr)
			if err == nil && duration < minDuration {
				result.IsValid = false
				result.Errors["min"] = fmt.Sprintf("Duration must be at least %s", minStr)
			}
		}
	}

	// Max validation
	if validation.Max != nil {
		if maxStr, ok := validation.Max.(string); ok {
			maxDuration, err := time.ParseDuration(maxStr)
			if err == nil && duration > maxDuration {
				result.IsValid = false
				result.Errors["max"] = fmt.Sprintf("Duration must be at most %s", maxStr)
			}
		}
	}

	return result
}

// validateJSONValue validates JSON/array values
func (s *ConfigServiceImpl) validateJSONValue(value interface{}) *domain.ConfigValidationResult {
	result := &domain.ConfigValidationResult{IsValid: true, Errors: make(map[string]string)}

	// Try to marshal to JSON to validate structure
	_, err := json.Marshal(value)
	if err != nil {
		result.IsValid = false
		result.Errors["value"] = "Value must be valid JSON"
	}

	return result
}

// validateSelectValue validates select values
func (s *ConfigServiceImpl) validateSelectValue(value interface{}, validation domain.ConfigValidation) *domain.ConfigValidationResult {
	result := &domain.ConfigValidationResult{IsValid: true, Errors: make(map[string]string)}

	var strValue string
	switch v := value.(type) {
	case string:
		strValue = v
	default:
		strValue = fmt.Sprintf("%v", value)
	}

	// Check if value is in allowed options
	if len(validation.Options) > 0 {
		found := false
		for _, option := range validation.Options {
			if option == strValue {
				found = true
				break
			}
		}

		if !found {
			result.IsValid = false
			result.Errors["options"] = fmt.Sprintf("Value must be one of: %v", validation.Options)
		}
	}

	return result
}

// ResetConfigSetting resets a configuration setting to its default value
func (s *ConfigServiceImpl) ResetConfigSetting(key string, updatedBy string) error {
	if key == "" {
		return fmt.Errorf("configuration key cannot be empty")
	}

	// Get existing setting
	existing, err := s.configRepo.GetConfigSetting(key)
	if err != nil {
		return fmt.Errorf("failed to get existing setting: %w", err)
	}

	// Find default value from default settings
	defaultSettings := domain.DefaultConfigSettings()
	var defaultValue interface{}

	for _, defaultSetting := range defaultSettings {
		if defaultSetting.Key == key {
			defaultValue = defaultSetting.Value
			break
		}
	}

	if defaultValue == nil {
		return fmt.Errorf("no default value found for key: %s", key)
	}

	// Store old value for logging
	oldValue := existing.Value

	// Update the setting with default value
	existing.Value = defaultValue
	existing.UpdatedAt = time.Now()
	existing.Version++
	existing.UpdatedBy = updatedBy

	// Log the reset
	change := &domain.ConfigChangeLog{
		SettingKey: key,
		OldValue:   oldValue,
		NewValue:   defaultValue,
		ChangedBy:  updatedBy,
		ChangeType: domain.ConfigChangeTypeReset,
		Reason:     "Reset to default value",
	}

	return s.configRepo.SaveConfigSettingWithChange(existing, change)
}

// GetConfigChangeLog retrieves the change log for a configuration setting
func (s *ConfigServiceImpl) GetConfigChangeLog(settingKey string, limit int) ([]domain.ConfigChangeLog, error) {
	return s.configRepo.GetConfigChangeLog(settingKey, limit)
}

// ReloadConfiguration reloads configuration for specified keys
func (s *ConfigServiceImpl) ReloadConfiguration(keys []string) (*domain.ConfigReloadResult, error) {
	if s.reloader == nil {
		return &domain.ConfigReloadResult{
			Success: false,
			Message: "Configuration saved but not applied: no reloader is connected to this process",
			Errors:  []string{"configuration reloader not configured"},
		}, nil
	}

	return s.reloader.Reload(keys)
}

// GetConfigVersion returns the current configuration version
func (s *ConfigServiceImpl) GetConfigVersion() (int64, error) {
	return s.configRepo.GetConfigVersion()
}

func (s *ConfigServiceImpl) UpdateConfigVersion() error {
	return s.configRepo.UpdateConfigVersion()
}

// ExportConfiguration exports all configuration settings
func (s *ConfigServiceImpl) ExportConfiguration() (map[string]interface{}, error) {
	settings, err := s.configRepo.GetAllConfigSettings()
	if err != nil {
		return nil, fmt.Errorf("failed to get all settings: %w", err)
	}

	export := make(map[string]interface{})
	for _, setting := range settings {
		if !setting.IsSecret {
			export[setting.Key] = setting.Value
		} else {
			export[setting.Key] = "***SECRET***"
		}
	}

	return export, nil
}

// ImportConfiguration imports configuration settings
func (s *ConfigServiceImpl) ImportConfiguration(data map[string]interface{}, importedBy string) error {
	if len(data) == 0 {
		return fmt.Errorf("no configuration data to import")
	}

	var errors []string
	successCount := 0

	for key, value := range data {
		// Check if setting exists
		_, err := s.configRepo.GetConfigSetting(key)
		if err != nil {
			// Setting doesn't exist, create it with a basic structure
			newSetting := &domain.ConfigSetting{
				Key:         key,
				Value:       value,
				Type:        s.inferConfigType(value),
				Category:    domain.ConfigCategoryGeneral,
				Description: "Imported configuration",
				UpdatedBy:   importedBy,
				IsSecret:    false,
				IsReadOnly:  false,
			}

			if err := s.CreateConfigSetting(newSetting); err != nil {
				errors = append(errors, fmt.Sprintf("Failed to create setting %s: %v", key, err))
			} else {
				successCount++
			}
		} else {
			// Setting exists, update it
			if err := s.UpdateConfigSetting(key, value, importedBy); err != nil {
				errors = append(errors, fmt.Sprintf("Failed to update setting %s: %v", key, err))
			} else {
				successCount++
			}
		}
	}

	if len(errors) > 0 {
		return fmt.Errorf("import completed with errors: %v", errors)
	}

	return nil
}

// InitializeDefaultSettings initializes default configuration settings
func (s *ConfigServiceImpl) InitializeDefaultSettings() error {
	return s.configRepo.InitializeDefaultSettings()
}

// inferConfigType infers the configuration type from a value
func (s *ConfigServiceImpl) inferConfigType(value interface{}) domain.ConfigType {
	switch value.(type) {
	case bool:
		return domain.ConfigTypeBool
	case int, int64, float64:
		return domain.ConfigTypeInt
	case string:
		return domain.ConfigTypeString
	case []interface{}, map[string]interface{}:
		return domain.ConfigTypeJSON
	default:
		return domain.ConfigTypeString
	}
}

// boundInt reads a validation bound. Bounds are ints when built in code and
// float64 once they went through JSON (API requests, BBolt storage).
func boundInt(v interface{}) (int, bool) {
	f, ok := boundFloat(v)
	return int(f), ok
}

func boundFloat(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case float32:
		return float64(n), true
	default:
		return 0, false
	}
}
