package storage

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/bbolt"
)

func newConfigRepo(t *testing.T) (*BoltConfigRepository, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.db")
	r, err := NewBoltConfigRepository(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })
	return r, path
}

func setting(key string, value any) *domain.ConfigSetting {
	return &domain.ConfigSetting{Key: key, Value: value, Type: domain.ConfigTypeString, Category: domain.ConfigCategoryGeneral}
}

func change(key string, oldV, newV any) *domain.ConfigChangeLog {
	return &domain.ConfigChangeLog{SettingKey: key, OldValue: oldV, NewValue: newV, ChangeType: domain.ConfigChangeTypeUpdate}
}

func TestConfigRepo_SettingAndAuditAreAtomic(t *testing.T) {
	r, _ := newConfigRepo(t)
	require.NoError(t, r.SaveConfigSettingWithChange(setting("a", "v1"), change("a", nil, "v1")))

	// The setting cannot be stored (value not serializable): no audit entry.
	err := r.SaveConfigSettingWithChange(setting("a", make(chan int)), change("a", "v1", "bad"))
	require.Error(t, err)
	logs, err := r.GetConfigChangeLog("a", 0)
	require.NoError(t, err)
	assert.Len(t, logs, 1)

	// The audit entry cannot be stored: the setting keeps its value.
	bad := change("a", "v1", "v2")
	bad.Metadata = map[string]any{"x": make(chan int)}
	require.Error(t, r.SaveConfigSettingWithChange(setting("a", "v2"), bad))
	got, err := r.GetConfigSetting("a")
	require.NoError(t, err)
	assert.Equal(t, "v1", got.Value)
	logs, _ = r.GetConfigChangeLog("a", 0)
	assert.Len(t, logs, 1)

	// Delete with a failing audit entry: the setting stays.
	require.Error(t, r.DeleteConfigSettingWithChange("a", bad))
	_, err = r.GetConfigSetting("a")
	require.NoError(t, err)
	require.NoError(t, r.DeleteConfigSettingWithChange("a", change("a", "v1", nil)))
	_, err = r.GetConfigSetting("a")
	assert.Error(t, err)
	logs, _ = r.GetConfigChangeLog("a", 0)
	assert.Len(t, logs, 2)
}

func TestConfigRepo_ChangesInTheSameSecondAreAllKept(t *testing.T) {
	r, _ := newConfigRepo(t)
	at := time.Now().Truncate(time.Second)
	for i := 0; i < 5; i++ {
		c := change("k", i, i+1)
		c.ChangedAt = at // same instant: IDs must still be unique
		require.NoError(t, r.SaveConfigSettingWithChange(setting("k", i+1), c))
	}
	logs, err := r.GetConfigChangeLog("k", 0)
	require.NoError(t, err)
	require.Len(t, logs, 5)
	ids := map[string]bool{}
	for _, l := range logs {
		ids[l.ID] = true
	}
	assert.Len(t, ids, 5)

	limited, err := r.GetConfigChangeLog("k", 2)
	require.NoError(t, err)
	assert.Len(t, limited, 2)
}

func TestConfigRepo_ChangeLogIsNewestFirst(t *testing.T) {
	r, _ := newConfigRepo(t)
	base := time.Now()
	for i, key := range []string{"z", "a", "m"} {
		c := change(key, nil, i)
		c.ChangedAt = base.Add(time.Duration(i) * time.Minute)
		require.NoError(t, r.LogConfigChange(c))
	}
	all, err := r.GetAllConfigChangeLogs(2)
	require.NoError(t, err)
	require.Len(t, all, 2)
	assert.Equal(t, "m", all[0].SettingKey)
	assert.Equal(t, "a", all[1].SettingKey)
}

func TestConfigRepo_VersionDoesNotBreakListings(t *testing.T) {
	r, _ := newConfigRepo(t)
	require.NoError(t, r.InitializeDefaultSettings())
	require.NoError(t, r.UpdateConfigVersion())
	require.NoError(t, r.UpdateConfigVersion())
	v, err := r.GetConfigVersion()
	require.NoError(t, err)
	assert.Equal(t, int64(2), v)

	all, err := r.GetAllConfigSettings()
	require.NoError(t, err, "the version entry is not a setting")
	assert.Len(t, all, len(domain.DefaultConfigSettings()))
	_, err = r.GetConfigSetting(versionKey)
	assert.Error(t, err)
	assert.Error(t, r.SaveConfigSettingWithChange(setting(versionKey, 1), change(versionKey, nil, 1)))
}

// Data written by the previous version (audit IDs "<key>_<unix seconds>",
// version stored in the settings bucket) stays readable and is extended.
func TestConfigRepo_ReadsDataOfThePreviousVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := bbolt.Open(path, 0o600, nil)
	require.NoError(t, err)
	legacyTime := time.Unix(1700000000, 0).UTC()
	require.NoError(t, db.Update(func(tx *bbolt.Tx) error {
		sb, err := tx.CreateBucketIfNotExists([]byte(configBucket))
		if err != nil {
			return err
		}
		lb, err := tx.CreateBucketIfNotExists([]byte(configChangeLogBucket))
		if err != nil {
			return err
		}
		s, _ := json.Marshal(setting("mqtt.client_id", "old-client"))
		if err := sb.Put([]byte("mqtt.client_id"), s); err != nil {
			return err
		}
		if err := sb.Put([]byte(versionKey), []byte("7")); err != nil {
			return err
		}
		l, _ := json.Marshal(domain.ConfigChangeLog{ID: "mqtt.client_id_1700000000", SettingKey: "mqtt.client_id",
			NewValue: "old-client", ChangedAt: legacyTime, ChangeType: domain.ConfigChangeTypeUpdate})
		return lb.Put([]byte("mqtt.client_id_1700000000"), l)
	}))
	require.NoError(t, db.Close())

	r, err := NewBoltConfigRepository(path)
	require.NoError(t, err)
	defer r.Close()

	v, err := r.GetConfigVersion()
	require.NoError(t, err)
	assert.Equal(t, int64(7), v)
	s, err := r.GetConfigSetting("mqtt.client_id")
	require.NoError(t, err)
	assert.Equal(t, "old-client", s.Value)

	require.NoError(t, r.SaveConfigSettingWithChange(setting("mqtt.client_id", "new-client"), change("mqtt.client_id", "old-client", "new-client")))
	logs, err := r.GetConfigChangeLog("mqtt.client_id", 0)
	require.NoError(t, err)
	require.Len(t, logs, 2)
	assert.Equal(t, "new-client", logs[0].NewValue)
	assert.Equal(t, "mqtt.client_id_1700000000", logs[1].ID)
}
