package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
	"go.etcd.io/bbolt"
)

const (
	// Config bucket name
	configBucket = "config_settings"
	// Config change log bucket name
	configChangeLogBucket = "config_change_log"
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
}

// BoltConfigRepository implements ConfigRepository using BBolt
type BoltConfigRepository struct {
	ports.Sealed
	db *bbolt.DB
}

// NewBoltConfigRepository creates a new BoltConfigRepository
func NewBoltConfigRepository(dbPath string) (*BoltConfigRepository, error) {
	// Open the database (reuse existing connection if already open)
	db, err := bbolt.Open(dbPath, 0600, &bbolt.Options{Timeout: 1 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("failed to open bolt database: %w", err)
	}

	// Create buckets if they don't exist
	err = db.Update(func(tx *bbolt.Tx) error {
		buckets := []string{configBucket, configChangeLogBucket}
		for _, bucket := range buckets {
			_, err := tx.CreateBucketIfNotExists([]byte(bucket))
			if err != nil {
				return fmt.Errorf("failed to create '%s' bucket: %w", bucket, err)
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, err
	}

	return &BoltConfigRepository{db: db}, nil
}

// SaveConfigSetting saves or updates a configuration setting
func (r *BoltConfigRepository) SaveConfigSetting(setting *domain.ConfigSetting) error {
	if setting.Key == "" {
		return errors.New("configuration key cannot be empty")
	}

	setting.UpdatedAt = time.Now()

	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configBucket))

		settingData, err := json.Marshal(setting)
		if err != nil {
			return fmt.Errorf("failed to marshal setting: %w", err)
		}

		return b.Put([]byte(setting.Key), settingData)
	})
}

// GetConfigSetting retrieves a configuration setting by key
func (r *BoltConfigRepository) GetConfigSetting(key string) (*domain.ConfigSetting, error) {
	if key == "" {
		return nil, errors.New("configuration key cannot be empty")
	}

	var setting domain.ConfigSetting
	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configBucket))
		data := b.Get([]byte(key))
		if data == nil {
			return errors.New("configuration setting not found")
		}
		return json.Unmarshal(data, &setting)
	})

	if err != nil {
		return nil, err
	}

	return &setting, nil
}

// GetAllConfigSettings retrieves all configuration settings
func (r *BoltConfigRepository) GetAllConfigSettings() ([]domain.ConfigSetting, error) {
	var settings []domain.ConfigSetting
	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configBucket))
		return b.ForEach(func(k, v []byte) error {
			var setting domain.ConfigSetting
			if err := json.Unmarshal(v, &setting); err != nil {
				return fmt.Errorf("failed to unmarshal setting: %w", err)
			}
			settings = append(settings, setting)
			return nil
		})
	})

	if err != nil {
		return nil, err
	}

	return settings, nil
}

// GetConfigSettingsByCategory retrieves configuration settings by category
func (r *BoltConfigRepository) GetConfigSettingsByCategory(category domain.ConfigCategory) ([]domain.ConfigSetting, error) {
	var settings []domain.ConfigSetting
	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configBucket))
		return b.ForEach(func(k, v []byte) error {
			var setting domain.ConfigSetting
			if err := json.Unmarshal(v, &setting); err != nil {
				return fmt.Errorf("failed to unmarshal setting: %w", err)
			}
			if setting.Category == category {
				settings = append(settings, setting)
			}
			return nil
		})
	})

	if err != nil {
		return nil, err
	}

	return settings, nil
}

// DeleteConfigSetting deletes a configuration setting
func (r *BoltConfigRepository) DeleteConfigSetting(key string) error {
	if key == "" {
		return errors.New("configuration key cannot be empty")
	}

	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configBucket))
		return b.Delete([]byte(key))
	})
}

// LogConfigChange logs a configuration change
func (r *BoltConfigRepository) LogConfigChange(change *domain.ConfigChangeLog) error {
	if change.SettingKey == "" {
		return errors.New("setting key cannot be empty")
	}

	change.ChangedAt = time.Now()
	if change.ID == "" {
		change.ID = fmt.Sprintf("%s_%d", change.SettingKey, change.ChangedAt.Unix())
	}

	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configChangeLogBucket))

		changeData, err := json.Marshal(change)
		if err != nil {
			return fmt.Errorf("failed to marshal change log: %w", err)
		}

		return b.Put([]byte(change.ID), changeData)
	})
}

// GetConfigChangeLog retrieves change log for a specific setting
func (r *BoltConfigRepository) GetConfigChangeLog(settingKey string, limit int) ([]domain.ConfigChangeLog, error) {
	var changes []domain.ConfigChangeLog
	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configChangeLogBucket))

		count := 0
		return b.ForEach(func(k, v []byte) error {
			if limit > 0 && count >= limit {
				return nil
			}

			var change domain.ConfigChangeLog
			if err := json.Unmarshal(v, &change); err != nil {
				return fmt.Errorf("failed to unmarshal change log: %w", err)
			}

			if change.SettingKey == settingKey {
				changes = append(changes, change)
				count++
			}
			return nil
		})
	})

	if err != nil {
		return nil, err
	}

	return changes, nil
}

// GetAllConfigChangeLogs retrieves all change logs with optional limit
func (r *BoltConfigRepository) GetAllConfigChangeLogs(limit int) ([]domain.ConfigChangeLog, error) {
	var changes []domain.ConfigChangeLog
	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configChangeLogBucket))

		count := 0
		return b.ForEach(func(k, v []byte) error {
			if limit > 0 && count >= limit {
				return nil
			}

			var change domain.ConfigChangeLog
			if err := json.Unmarshal(v, &change); err != nil {
				return fmt.Errorf("failed to unmarshal change log: %w", err)
			}

			changes = append(changes, change)
			count++
			return nil
		})
	})

	if err != nil {
		return nil, err
	}

	return changes, nil
}

// InitializeDefaultSettings initializes the database with default configuration settings
func (r *BoltConfigRepository) InitializeDefaultSettings() error {
	defaultSettings := domain.DefaultConfigSettings()

	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configBucket))

		for _, setting := range defaultSettings {
			// Check if setting already exists
			existing := b.Get([]byte(setting.Key))
			if existing != nil {
				continue // Skip if already exists
			}

			// Set timestamps
			now := time.Now()
			setting.CreatedAt = now
			setting.UpdatedAt = now

			settingData, err := json.Marshal(setting)
			if err != nil {
				return fmt.Errorf("failed to marshal default setting %s: %w", setting.Key, err)
			}

			if err := b.Put([]byte(setting.Key), settingData); err != nil {
				return fmt.Errorf("failed to save default setting %s: %w", setting.Key, err)
			}
		}

		return nil
	})
}

// GetConfigVersion returns the current configuration version
func (r *BoltConfigRepository) GetConfigVersion() (int64, error) {
	var version int64
	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configBucket))
		data := b.Get([]byte("__version__"))
		if data == nil {
			version = 0
			return nil
		}

		return json.Unmarshal(data, &version)
	})

	return version, err
}

// UpdateConfigVersion updates the configuration version
func (r *BoltConfigRepository) UpdateConfigVersion() error {
	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configBucket))

		currentVersion, _ := r.GetConfigVersion()
		newVersion := currentVersion + 1

		versionData, err := json.Marshal(newVersion)
		if err != nil {
			return fmt.Errorf("failed to marshal version: %w", err)
		}

		return b.Put([]byte("__version__"), versionData)
	})
}

// Close closes the database connection
func (r *BoltConfigRepository) Close() error {
	return r.db.Close()
}
