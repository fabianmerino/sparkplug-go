// Package config reads the settings that only the Primary Host uses (web
// console, authentication, history, commands). They extend the shared
// configuration loaded by core/config, from the same file and environment.
package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	coreconfig "github.com/fabianmerino/sparkplug-go/core/config"
	"github.com/spf13/viper"
)

// Config holds the host-specific settings.
type Config struct {
	Web     WebConfig     `mapstructure:"web"`
	Auth    AuthConfig    `mapstructure:"auth"`
	Console ConsoleConfig `mapstructure:"console"`
	History HistoryConfig `mapstructure:"history"`
	Alarms  AlarmsConfig  `mapstructure:"alarms"`
	// ConfigServer is the base URL of the configuration server
	// (http://host:port); empty disables the configuration screens.
	ConfigServer ConfigServerConfig `mapstructure:"config_server"`
	Commands     CommandsConfig     `mapstructure:"commands"`
}

// WebConfig controls the embedded web console.
type WebConfig struct {
	Enabled bool   `mapstructure:"enabled"`
	Title   string `mapstructure:"title"`
	// AllowedOrigins lists extra origins (scheme://host:port) allowed to open
	// the WebSocket, e.g. the Vite dev server. Same-origin is always allowed.
	AllowedOrigins []string `mapstructure:"allowed_origins"`
}

// AuthConfig controls authentication.
type AuthConfig struct {
	// Enabled requires a login for the API and WebSocket (default true).
	Enabled    bool          `mapstructure:"enabled"`
	SessionTTL time.Duration `mapstructure:"session_ttl"`
	// SecureCookie marks the session cookie Secure (set it behind HTTPS).
	SecureCookie bool `mapstructure:"secure_cookie"`
	// AdminUsername/AdminPassword create the first admin when no user exists.
	AdminUsername string `mapstructure:"admin_username"`
	AdminPassword string `mapstructure:"admin_password"`
}

// ConsoleConfig locates the console database (users, sessions, audit).
type ConsoleConfig struct {
	Path        string `mapstructure:"path"`
	AuditMaxLen int    `mapstructure:"audit_max_entries"`
}

// HistoryConfig controls the metric history.
type HistoryConfig struct {
	Enabled bool `mapstructure:"enabled"`
	// Backend is "bbolt" (default, embedded file) or "timescale"
	// (TimescaleDB, or plain PostgreSQL when the extension is missing).
	Backend   string        `mapstructure:"backend"`
	Path      string        `mapstructure:"path"` // bbolt file
	URL       string        `mapstructure:"url"`  // timescale: postgres://user:pass@host/db
	Retention time.Duration `mapstructure:"retention"`
	// CompressAfter compresses older chunks (timescale; default 48h, 0 keeps
	// the default, negative disables).
	CompressAfter time.Duration `mapstructure:"compress_after"`
}

// AlarmsConfig controls the alarm engine.
type AlarmsConfig struct {
	Enabled bool `mapstructure:"enabled"`
	// MaxHistory bounds the closed alarms kept (default 5000).
	MaxHistory int `mapstructure:"max_history"`
}

// ConfigServerConfig locates the configuration server.
type ConfigServerConfig struct {
	URL string `mapstructure:"url"`
}

// CommandsConfig controls command validation.
type CommandsConfig struct {
	// RequireWritable rejects writes to metrics whose birth did not declare
	// them writable (default true). Node Control/* metrics are always allowed.
	RequireWritable bool `mapstructure:"require_writable"`
}

// Load reads the host settings. core/config.LoadConfig (or ReadViperConfig)
// must have run first, so the file and environment are already loaded.
func Load(base *coreconfig.ConfigBase) (*Config, error) {
	dataDir := "data"
	if base != nil && base.Storage.Path != "" {
		dataDir = filepath.Dir(base.Storage.Path)
	}
	viper.SetDefault("web.enabled", true)
	viper.SetDefault("web.title", "Sparkplug Console")
	viper.SetDefault("auth.enabled", true)
	viper.SetDefault("auth.session_ttl", "12h")
	viper.SetDefault("auth.secure_cookie", false)
	viper.SetDefault("auth.admin_username", "admin")
	viper.SetDefault("console.path", filepath.Join(dataDir, "console.db"))
	viper.SetDefault("console.audit_max_entries", 100000)
	viper.SetDefault("history.enabled", true)
	viper.SetDefault("history.backend", "bbolt")
	viper.SetDefault("history.path", filepath.Join(dataDir, "history.db"))
	viper.SetDefault("history.retention", "168h")
	viper.SetDefault("alarms.enabled", true)
	viper.SetDefault("alarms.max_history", 5000)
	viper.SetDefault("commands.require_writable", true)

	for key, env := range map[string]string{
		"web.enabled":               "SPARKPLUG_WEB_ENABLED",
		"web.title":                 "SPARKPLUG_WEB_TITLE",
		"auth.enabled":              "SPARKPLUG_AUTH_ENABLED",
		"auth.session_ttl":          "SPARKPLUG_AUTH_SESSION_TTL",
		"auth.secure_cookie":        "SPARKPLUG_AUTH_SECURE_COOKIE",
		"auth.admin_username":       "SPARKPLUG_AUTH_ADMIN_USERNAME",
		"auth.admin_password":       "SPARKPLUG_AUTH_ADMIN_PASSWORD",
		"console.path":              "SPARKPLUG_CONSOLE_PATH",
		"history.enabled":           "SPARKPLUG_HISTORY_ENABLED",
		"history.backend":           "SPARKPLUG_HISTORY_BACKEND",
		"history.path":              "SPARKPLUG_HISTORY_PATH",
		"history.url":               "SPARKPLUG_HISTORY_URL",
		"history.compress_after":    "SPARKPLUG_HISTORY_COMPRESS_AFTER",
		"alarms.enabled":            "SPARKPLUG_ALARMS_ENABLED",
		"alarms.max_history":        "SPARKPLUG_ALARMS_MAX_HISTORY",
		"config_server.url":         "SPARKPLUG_CONFIG_SERVER_URL",
		"history.retention":         "SPARKPLUG_HISTORY_RETENTION",
		"commands.require_writable": "SPARKPLUG_COMMANDS_REQUIRE_WRITABLE",
	} {
		_ = viper.BindEnv(key, env)
	}

	var cfg Config
	if err := viper.Unmarshal(&cfg); err != nil {
		return nil, err
	}
	cfg.History.Backend = strings.ToLower(strings.TrimSpace(cfg.History.Backend))
	switch cfg.History.Backend {
	case "bbolt":
	case "timescale":
		if cfg.History.URL == "" && cfg.History.Enabled {
			return nil, errors.New("history.backend=timescale needs history.url (SPARKPLUG_HISTORY_URL)")
		}
	default:
		return nil, fmt.Errorf("invalid history.backend %q (bbolt or timescale)", cfg.History.Backend)
	}
	return &cfg, nil
}
