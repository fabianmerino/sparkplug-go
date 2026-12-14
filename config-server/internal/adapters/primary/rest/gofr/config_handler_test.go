package gofr

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/fabianmerino/sparkplug-go/config-server/internal/application"
	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/storage"
	"github.com/fabianmerino/sparkplug-go/core/config"
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gofr.dev/pkg/gofr"
)

// fakeRequest implements gofr.Request for handler tests.
type fakeRequest struct {
	path map[string]string
	body any
}

func (r fakeRequest) Context() context.Context  { return context.Background() }
func (r fakeRequest) Param(string) string       { return "" }
func (r fakeRequest) PathParam(k string) string { return r.path[k] }
func (r fakeRequest) HostName() string          { return "test" }
func (r fakeRequest) Params(string) []string    { return nil }
func (r fakeRequest) Bind(v any) error {
	b, err := json.Marshal(r.body)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func gctx(path map[string]string, body any) *gofr.Context {
	return &gofr.Context{Context: context.Background(), Request: fakeRequest{path: path, body: body}}
}

// newHandler wires the handler as config-server does: BBolt repository,
// config service and a reloader without connected adapters.
func newHandler(t *testing.T) *ConfigHandler {
	t.Helper()
	repo, err := storage.NewBoltConfigRepository(filepath.Join(t.TempDir(), "config.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = repo.Close() })
	require.NoError(t, repo.InitializeDefaultSettings())

	reloader := application.NewConfigReloader(&config.ConfigBase{}, nil)
	svc := application.NewConfigService(repo, reloader)
	reloader.SetConfigService(svc)
	return NewConfigHandler(svc)
}

func TestConfigHandler_UpdateAndAuditTrail(t *testing.T) {
	h := newHandler(t)
	key := map[string]string{"key": "mqtt.client_id"}

	for _, v := range []string{"client-a", "client-b"} {
		res, err := h.UpdateConfigSetting(gctx(key, map[string]any{"value": v}))
		require.NoError(t, err)
		assert.Equal(t, v, res.(*domain.ConfigSetting).Value)
	}

	got, err := h.GetConfigSetting(gctx(key, nil))
	require.NoError(t, err)
	assert.Equal(t, "client-b", got.(*domain.ConfigSetting).Value)

	// Both changes are in the audit trail, newest first, even when they
	// happen within the same second.
	logs, err := h.GetConfigChangeLog(gctx(key, nil))
	require.NoError(t, err)
	changes := logs.([]domain.ConfigChangeLog)
	require.Len(t, changes, 2)
	assert.Equal(t, "client-b", changes[0].NewValue)
	assert.Equal(t, "client-a", changes[1].NewValue)

	// A rejected value leaves neither a change nor an audit entry.
	_, err = h.UpdateConfigSetting(gctx(key, map[string]any{"value": "x"})) // shorter than min length 3
	require.Error(t, err)
	logs, _ = h.GetConfigChangeLog(gctx(key, nil))
	assert.Len(t, logs.([]domain.ConfigChangeLog), 2)

	all, err := h.GetAllConfigSettings(gctx(nil, nil))
	require.NoError(t, err)
	assert.Equal(t, len(domain.DefaultConfigSettings()), all.(domain.ConfigSettingsResponse).Total)
}

func TestConfigHandler_ReloadWithoutAdaptersIsExplicit(t *testing.T) {
	h := newHandler(t)

	for _, keys := range [][]string{nil, {"mqtt.client_id"}, {"sparkplug.auto_discoverable"}} {
		res, err := h.ReloadConfiguration(gctx(nil, map[string]any{"keys": keys}))
		require.NoError(t, err, "the route keeps its response format")
		result := res.(*domain.ConfigReloadResult)
		assert.False(t, result.Success, "keys %v", keys)
		assert.Contains(t, result.Message, "saved but not applied")
		assert.Empty(t, result.Components)
		require.NotEmpty(t, result.Errors)
		assert.Contains(t, result.Errors[0], "no adapter connected")
	}
}

func TestConfigHandler_CreateAndDelete(t *testing.T) {
	h := newHandler(t)
	body := map[string]any{"key": "custom.flag", "value": true, "type": "bool", "category": "general", "description": "x"}
	_, err := h.CreateConfigSetting(gctx(nil, body))
	require.NoError(t, err)
	_, err = h.CreateConfigSetting(gctx(nil, body))
	assert.Error(t, err, "creating an existing key fails")

	key := map[string]string{"key": "custom.flag"}
	_, err = h.DeleteConfigSetting(gctx(key, nil))
	require.NoError(t, err)
	_, err = h.GetConfigSetting(gctx(key, nil))
	assert.Error(t, err)
	logs, err := h.GetConfigChangeLog(gctx(key, nil))
	require.NoError(t, err)
	changes := logs.([]domain.ConfigChangeLog)
	require.Len(t, changes, 2)
	assert.Equal(t, domain.ConfigChangeTypeDelete, changes[0].ChangeType)
	assert.Equal(t, domain.ConfigChangeTypeCreate, changes[1].ChangeType)
}
