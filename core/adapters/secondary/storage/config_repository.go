package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"go.etcd.io/bbolt"
)

const (
	// Config bucket name
	configBucket = "config_settings"
	// Config change log bucket name
	configChangeLogBucket = "config_change_log"
)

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

// SaveConfigSetting saves or updates a configuration setting (without an
// audit record; see SaveConfigSettingWithChange).
func (r *BoltConfigRepository) SaveConfigSetting(setting *domain.ConfigSetting) error {
	setting.UpdatedAt = time.Now()
	return r.db.Update(func(tx *bbolt.Tx) error { return putSetting(tx, setting) })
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
		if data == nil || key == versionKey {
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
			if string(k) == versionKey {
				return nil
			}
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
			if string(k) == versionKey {
				return nil
			}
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

// versionKey stores the configuration version inside the settings bucket.
const versionKey = "__version__"

// putSetting writes a setting within tx.
func putSetting(tx *bbolt.Tx, setting *domain.ConfigSetting) error {
	if setting.Key == "" {
		return errors.New("configuration key cannot be empty")
	}
	if setting.Key == versionKey {
		return fmt.Errorf("configuration key %q is reserved", versionKey)
	}
	data, err := json.Marshal(setting)
	if err != nil {
		return fmt.Errorf("failed to marshal setting: %w", err)
	}
	return tx.Bucket([]byte(configBucket)).Put([]byte(setting.Key), data)
}

// putChange writes an audit record within tx. IDs are unique even for
// successive changes of the same key in the same second: they combine the
// key, the time in nanoseconds and the bucket sequence. Records written by
// earlier versions ("<key>_<unix seconds>") stay readable.
func putChange(tx *bbolt.Tx, change *domain.ConfigChangeLog) error {
	if change.SettingKey == "" {
		return errors.New("setting key cannot be empty")
	}
	b := tx.Bucket([]byte(configChangeLogBucket))
	if change.ChangedAt.IsZero() {
		change.ChangedAt = time.Now()
	}
	if change.ID == "" {
		seq, err := b.NextSequence()
		if err != nil {
			return err
		}
		change.ID = fmt.Sprintf("%s_%d_%d", change.SettingKey, change.ChangedAt.UnixNano(), seq)
	} else if b.Get([]byte(change.ID)) != nil {
		return fmt.Errorf("audit record %s already exists", change.ID)
	}
	data, err := json.Marshal(change)
	if err != nil {
		return fmt.Errorf("failed to marshal change log: %w", err)
	}
	return b.Put([]byte(change.ID), data)
}

// SaveConfigSettingWithChange stores a setting and its audit record in one
// transaction.
func (r *BoltConfigRepository) SaveConfigSettingWithChange(setting *domain.ConfigSetting, change *domain.ConfigChangeLog) error {
	if change == nil {
		return errors.New("change log is required")
	}
	return r.db.Update(func(tx *bbolt.Tx) error {
		if err := putSetting(tx, setting); err != nil {
			return err
		}
		return putChange(tx, change)
	})
}

// DeleteConfigSettingWithChange deletes a setting and records the audit
// entry in one transaction.
func (r *BoltConfigRepository) DeleteConfigSettingWithChange(key string, change *domain.ConfigChangeLog) error {
	if key == "" || key == versionKey {
		return fmt.Errorf("invalid configuration key %q", key)
	}
	if change == nil {
		return errors.New("change log is required")
	}
	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(configBucket))
		if b.Get([]byte(key)) == nil {
			return errors.New("configuration setting not found")
		}
		if err := b.Delete([]byte(key)); err != nil {
			return err
		}
		return putChange(tx, change)
	})
}

// LogConfigChange records an audit entry on its own.
func (r *BoltConfigRepository) LogConfigChange(change *domain.ConfigChangeLog) error {
	return r.db.Update(func(tx *bbolt.Tx) error { return putChange(tx, change) })
}

// readChanges returns the audit records accepted by keep, newest first,
// at most limit (all when limit <= 0).
func (r *BoltConfigRepository) readChanges(keep func(*domain.ConfigChangeLog) bool, limit int) ([]domain.ConfigChangeLog, error) {
	var changes []domain.ConfigChangeLog
	err := r.db.View(func(tx *bbolt.Tx) error {
		return tx.Bucket([]byte(configChangeLogBucket)).ForEach(func(k, v []byte) error {
			var change domain.ConfigChangeLog
			if err := json.Unmarshal(v, &change); err != nil {
				return fmt.Errorf("failed to unmarshal change log %s: %w", k, err)
			}
			if keep(&change) {
				changes = append(changes, change)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(changes, func(i, j int) bool {
		if !changes[i].ChangedAt.Equal(changes[j].ChangedAt) {
			return changes[i].ChangedAt.After(changes[j].ChangedAt)
		}
		return changes[i].ID > changes[j].ID
	})
	if limit > 0 && len(changes) > limit {
		changes = changes[:limit]
	}
	return changes, nil
}

// GetConfigChangeLog retrieves the change log of a setting, newest first.
func (r *BoltConfigRepository) GetConfigChangeLog(settingKey string, limit int) ([]domain.ConfigChangeLog, error) {
	return r.readChanges(func(c *domain.ConfigChangeLog) bool { return c.SettingKey == settingKey }, limit)
}

// GetAllConfigChangeLogs retrieves all change logs, newest first.
func (r *BoltConfigRepository) GetAllConfigChangeLogs(limit int) ([]domain.ConfigChangeLog, error) {
	return r.readChanges(func(*domain.ConfigChangeLog) bool { return true }, limit)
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

// GetConfigVersion returns the current configuration version.
func (r *BoltConfigRepository) GetConfigVersion() (int64, error) {
	var version int64
	err := r.db.View(func(tx *bbolt.Tx) error {
		var err error
		version, err = readVersion(tx)
		return err
	})
	return version, err
}

func readVersion(tx *bbolt.Tx) (int64, error) {
	data := tx.Bucket([]byte(configBucket)).Get([]byte(versionKey))
	if data == nil {
		return 0, nil
	}
	var version int64
	err := json.Unmarshal(data, &version)
	return version, err
}

// UpdateConfigVersion increments the configuration version. The read and
// the write happen in the same transaction.
func (r *BoltConfigRepository) UpdateConfigVersion() error {
	return r.db.Update(func(tx *bbolt.Tx) error {
		current, err := readVersion(tx)
		if err != nil {
			return err
		}
		data, err := json.Marshal(current + 1)
		if err != nil {
			return err
		}
		return tx.Bucket([]byte(configBucket)).Put([]byte(versionKey), data)
	})
}

// Close closes the database connection
func (r *BoltConfigRepository) Close() error {
	return r.db.Close()
}
