package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func loadFrom(t *testing.T, yaml string) (*Config, error) {
	t.Helper()
	viper.Reset()
	t.Cleanup(viper.Reset)
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	t.Setenv("SPARKPLUG_CONFIG_FILE", path)
	return LoadEdgeNodeConfig()
}

const base = `
mqtt:
  broker_url: tcp://localhost:1883
  client_id: test
sparkplug:
  group_id: G
  edge_node_id: N
  host_app_id: H
`

// A disabled Edge Node must load, so the binary can say it is disabled
// instead of failing validation (a bool cannot be "required").
func TestLoadEdgeNodeConfig_Disabled(t *testing.T) {
	cfg, err := loadFrom(t, base+"edge_node:\n  enabled: false\n")
	require.NoError(t, err)
	assert.False(t, cfg.EdgeNode.Enabled)
}

func TestLoadEdgeNodeConfig_Enabled(t *testing.T) {
	cfg, err := loadFrom(t, base+"edge_node:\n  enabled: true\n  drivers:\n    - type: modbus\n      config_file: m.yaml\n")
	require.NoError(t, err)
	assert.True(t, cfg.EdgeNode.Enabled)
	require.Len(t, cfg.EdgeNode.Drivers, 1)
	assert.Equal(t, "modbus", cfg.EdgeNode.Drivers[0].Type)
}

func TestLoadEdgeNodeConfig_RemoteConfig(t *testing.T) {
	cfg, err := loadFrom(t, base+"edge_node:\n  enabled: true\n  remote_config: write\n")
	require.NoError(t, err)
	assert.Equal(t, "write", cfg.EdgeNode.RemoteConfig)

	_, err = loadFrom(t, base+"edge_node:\n  enabled: true\n  remote_config: maybe\n")
	assert.Error(t, err)

	t.Setenv("SPARKPLUG_EDGE_NODE_REMOTE_CONFIG", "read")
	cfg, err = loadFrom(t, base+"edge_node:\n  enabled: true\n")
	require.NoError(t, err)
	assert.Equal(t, "read", cfg.EdgeNode.RemoteConfig)
}
