package gofr

import (
	"fmt"
	"strings"

	"github.com/fabianmerino/sparkplug-go/config-server/internal/application"
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"gofr.dev/pkg/gofr"
)

// ConfigHandler handles configuration management HTTP requests
type ConfigHandler struct {
	configService application.ConfigService
}

// NewConfigHandler creates a new ConfigHandler
func NewConfigHandler(configService application.ConfigService) *ConfigHandler {
	return &ConfigHandler{
		configService: configService,
	}
}

// GetConfigSetting handles GET /api/config/settings/:key
func (h *ConfigHandler) GetConfigSetting(ctx *gofr.Context) (interface{}, error) {
	key := ctx.PathParam("key")
	if key == "" {
		return nil, fmt.Errorf("configuration key is required")
	}

	setting, err := h.configService.GetConfigSetting(key)
	if err != nil {
		return nil, fmt.Errorf("configuration setting not found: %w", err)
	}

	// Hide secret values
	if setting.IsSecret && setting.Value != nil {
		setting.Value = "***SECRET***"
	}

	return setting, nil
}

// GetAllConfigSettings handles GET /api/config/settings
func (h *ConfigHandler) GetAllConfigSettings(_ *gofr.Context) (interface{}, error) {
	var settings []domain.ConfigSetting
	var err error

	settings, err = h.configService.GetAllConfigSettings()

	if err != nil {
		return nil, fmt.Errorf("failed to retrieve settings: %w", err)
	}

	// Hide secret values
	for i := range settings {
		if settings[i].IsSecret && settings[i].Value != nil {
			settings[i].Value = "***SECRET***"
		}
	}

	return domain.ConfigSettingsResponse{
		Settings: settings,
		Total:    len(settings),
	}, nil
}

// CreateConfigSetting handles POST /api/config/settings
func (h *ConfigHandler) CreateConfigSetting(ctx *gofr.Context) (interface{}, error) {
	var setting domain.ConfigSetting
	if err := ctx.Bind(&setting); err != nil {
		return nil, fmt.Errorf("invalid request body: %w", err)
	}

	// Set updated by from context (could be extracted from auth)
	setting.UpdatedBy = "admin" // TODO: Extract from authentication

	// Validate the setting
	validationResult, err := h.configService.ValidateConfigSetting(&setting)
	if err != nil {
		return nil, fmt.Errorf("validation error: %w", err)
	}

	if !validationResult.IsValid {
		return map[string]interface{}{
			"error":   "Validation failed",
			"details": validationResult.Errors,
		}, fmt.Errorf("configuration validation failed")
	}

	if err := h.configService.CreateConfigSetting(&setting); err != nil {
		return nil, fmt.Errorf("failed to create setting: %w", err)
	}

	return setting, nil
}

// UpdateConfigSetting handles PUT /api/config/settings/:key
func (h *ConfigHandler) UpdateConfigSetting(ctx *gofr.Context) (interface{}, error) {
	key := ctx.PathParam("key")
	if key == "" {
		return nil, fmt.Errorf("configuration key is required")
	}

	var request struct {
		Value interface{} `json:"value"`
	}

	if err := ctx.Bind(&request); err != nil {
		return nil, fmt.Errorf("invalid request body: %w", err)
	}

	// TODO: Extract from authentication
	updatedBy := "admin"

	if err := h.configService.UpdateConfigSetting(key, request.Value, updatedBy); err != nil {
		return nil, fmt.Errorf("failed to update setting: %w", err)
	}

	// Return the updated setting
	setting, err := h.configService.GetConfigSetting(key)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve updated setting: %w", err)
	}

	// Hide secret values
	if setting.IsSecret && setting.Value != nil {
		setting.Value = "***SECRET***"
	}

	return setting, nil
}

// DeleteConfigSetting handles DELETE /api/config/settings/:key
func (h *ConfigHandler) DeleteConfigSetting(ctx *gofr.Context) (interface{}, error) {
	key := ctx.PathParam("key")
	if key == "" {
		return nil, fmt.Errorf("configuration key is required")
	}

	if err := h.configService.DeleteConfigSetting(key); err != nil {
		return nil, fmt.Errorf("failed to delete setting: %w", err)
	}

	return map[string]string{"message": "Configuration setting deleted successfully"}, nil
}

// ValidateConfigSetting handles POST /api/config/settings/validate
func (h *ConfigHandler) ValidateConfigSetting(ctx *gofr.Context) (interface{}, error) {
	var setting domain.ConfigSetting
	if err := ctx.Bind(&setting); err != nil {
		return nil, fmt.Errorf("invalid request body: %w", err)
	}

	validationResult, err := h.configService.ValidateConfigSetting(&setting)
	if err != nil {
		return nil, fmt.Errorf("validation error: %w", err)
	}

	return validationResult, nil
}

// ResetConfigSetting handles POST /api/config/settings/:key/reset
func (h *ConfigHandler) ResetConfigSetting(ctx *gofr.Context) (interface{}, error) {
	key := ctx.PathParam("key")
	if key == "" {
		return nil, fmt.Errorf("configuration key is required")
	}

	// TODO: Extract from authentication
	updatedBy := "admin"

	if err := h.configService.ResetConfigSetting(key, updatedBy); err != nil {
		return nil, fmt.Errorf("failed to reset setting: %w", err)
	}

	// Return the reset setting
	setting, err := h.configService.GetConfigSetting(key)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve reset setting: %w", err)
	}

	// Hide secret values
	if setting.IsSecret && setting.Value != nil {
		setting.Value = "***SECRET***"
	}

	return setting, nil
}

// GetConfigChangeLog handles GET /api/config/settings/:key/changelog
func (h *ConfigHandler) GetConfigChangeLog(ctx *gofr.Context) (interface{}, error) {
	key := ctx.PathParam("key")
	if key == "" {
		return nil, fmt.Errorf("configuration key is required")
	}

	limit := 50

	changes, err := h.configService.GetConfigChangeLog(key, limit)
	if err != nil {
		return nil, fmt.Errorf("failed to retrieve change log: %w", err)
	}

	return changes, nil
}

// ReloadConfiguration handles POST /api/config/reload
func (h *ConfigHandler) ReloadConfiguration(ctx *gofr.Context) (interface{}, error) {
	var request struct {
		Keys []string `json:"keys"`
	}

	// GoFr reports an empty key list ({"keys": []}) as "no fields were
	// set"; it means "all keys", like an empty body.
	if err := ctx.Bind(&request); err != nil && !strings.Contains(err.Error(), "no fields were set") {
		return nil, fmt.Errorf("invalid request body: %w", err)
	}

	result, err := h.configService.ReloadConfiguration(request.Keys)
	if err != nil {
		return nil, fmt.Errorf("failed to reload configuration: %w", err)
	}

	return result, nil
}

// ExportConfiguration handles GET /api/config/export
func (h *ConfigHandler) ExportConfiguration(ctx *gofr.Context) (interface{}, error) {
	configData, err := h.configService.ExportConfiguration()
	if err != nil {
		return nil, fmt.Errorf("failed to export configuration: %w", err)
	}

	return configData, nil
}

// ImportConfiguration handles POST /api/config/import
func (h *ConfigHandler) ImportConfiguration(ctx *gofr.Context) (interface{}, error) {
	var configData map[string]interface{}
	if err := ctx.Bind(&configData); err != nil {
		return nil, fmt.Errorf("invalid request body: %w", err)
	}

	// TODO: Extract from authentication
	importedBy := "admin"

	if err := h.configService.ImportConfiguration(configData, importedBy); err != nil {
		return nil, fmt.Errorf("failed to import configuration: %w", err)
	}

	return map[string]string{"message": "Configuration imported successfully"}, nil
}

// SetupConfigRoutes sets up the configuration management routes
func (h *ConfigHandler) SetupConfigRoutes(app *gofr.App) {
	// Configuration settings routes
	app.GET("/api/config/settings", h.GetAllConfigSettings)
	app.GET("/api/config/settings/{key}", h.GetConfigSetting)
	app.POST("/api/config/settings", h.CreateConfigSetting)
	app.PUT("/api/config/settings/{key}", h.UpdateConfigSetting)
	app.DELETE("/api/config/settings/{key}", h.DeleteConfigSetting)
	app.POST("/api/config/settings/validate", h.ValidateConfigSetting)
	app.POST("/api/config/settings/{key}/reset", h.ResetConfigSetting)
	app.GET("/api/config/settings/{key}/changelog", h.GetConfigChangeLog)

	// Configuration management routes
	app.POST("/api/config/reload", h.ReloadConfiguration)
	app.GET("/api/config/export", h.ExportConfiguration)
	app.POST("/api/config/import", h.ImportConfiguration)
}
