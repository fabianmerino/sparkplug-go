package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func load(t *testing.T, yaml string) (*Config, error) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	path := filepath.Join(t.TempDir(), "c.yaml")
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	viper.SetConfigFile(path)
	require.NoError(t, viper.ReadInConfig())
	return Load(nil)
}

func TestHistoryBackendDefaultsToBBolt(t *testing.T) {
	cfg, err := load(t, "history:\n  retention: 24h\n")
	require.NoError(t, err)
	assert.Equal(t, "bbolt", cfg.History.Backend)
}

func TestHistoryTimescaleNeedsURL(t *testing.T) {
	_, err := load(t, "history:\n  backend: Timescale\n")
	assert.ErrorContains(t, err, "history.url")

	cfg, err := load(t, "history:\n  backend: Timescale\n  url: postgres://u:p@db/sp\n  compress_after: 72h\n")
	require.NoError(t, err)
	assert.Equal(t, "timescale", cfg.History.Backend)
	assert.Equal(t, "postgres://u:p@db/sp", cfg.History.URL)
	assert.Equal(t, 72.0, cfg.History.CompressAfter.Hours())

	// Disabled history needs no database.
	_, err = load(t, "history:\n  enabled: false\n  backend: timescale\n")
	assert.NoError(t, err)
}

func TestHistoryRejectsUnknownBackend(t *testing.T) {
	_, err := load(t, "history:\n  backend: influx\n")
	assert.ErrorContains(t, err, "invalid history.backend")
}

func TestHistoryBackendFromEnvironment(t *testing.T) {
	t.Setenv("SPARKPLUG_HISTORY_BACKEND", "timescale")
	t.Setenv("SPARKPLUG_HISTORY_URL", "postgres://x")
	cfg, err := load(t, "web:\n  enabled: true\n")
	require.NoError(t, err)
	assert.Equal(t, "timescale", cfg.History.Backend)
}
