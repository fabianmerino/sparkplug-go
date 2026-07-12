package ports

import (
	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
)

// ConfigRepository defines the interface for configuration management
type ConfigRepository interface {
	// Configuration settings
	SaveConfigSetting(setting *domain.ConfigSetting) error
	GetConfigSetting(key string) (*domain.ConfigSetting, error)
	GetAllConfigSettings() ([]domain.ConfigSetting, error)
	GetConfigSettingsByCategory(category domain.ConfigCategory) ([]domain.ConfigSetting, error)
	DeleteConfigSetting(key string) error
	
	// Configuration change log
	LogConfigChange(change *domain.ConfigChangeLog) error
	GetConfigChangeLog(settingKey string, limit int) ([]domain.ConfigChangeLog, error)
	GetAllConfigChangeLogs(limit int) ([]domain.ConfigChangeLog, error)
	
	// Configuration management
	InitializeDefaultSettings() error
	GetConfigVersion() (int64, error)
	UpdateConfigVersion() error
	
	// Close the repository
	Close() error

	private()
}