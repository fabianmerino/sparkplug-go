package drivers

import (
	"context"
	"log"
	"path/filepath"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
	"github.com/fsnotify/fsnotify"
)

// ConfigWatcher monitors configuration files for changes and triggers hot-reload
type ConfigWatcher struct {
	watcher       *fsnotify.Watcher
	drivers       map[string]ports.IndustrialDriver // configPath -> driver
	mu            sync.RWMutex
	ctx           context.Context
	cancel        context.CancelFunc
	debounceDelay time.Duration
}

// NewConfigWatcher creates a new configuration watcher
func NewConfigWatcher() (*ConfigWatcher, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithCancel(context.Background())

	return &ConfigWatcher{
		watcher:       watcher,
		drivers:       make(map[string]ports.IndustrialDriver),
		ctx:           ctx,
		cancel:        cancel,
		debounceDelay: 500 * time.Millisecond, // Debounce to avoid multiple reloads
	}, nil
}

// AddDriver registers a driver and its config file for watching
func (w *ConfigWatcher) AddDriver(configPath string, driver ports.IndustrialDriver) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	absPath, err := filepath.Abs(configPath)
	if err != nil {
		return err
	}

	w.drivers[absPath] = driver

	if err := w.watcher.Add(absPath); err != nil {
		return err
	}

	log.Printf("ConfigWatcher: Watching %s for changes (driver: %s)", absPath, driver.Name())
	return nil
}

// Start begins watching for configuration changes
func (w *ConfigWatcher) Start() {
	go w.watchLoop()
}

// Stop stops the configuration watcher
func (w *ConfigWatcher) Stop() error {
	w.cancel()
	return w.watcher.Close()
}

// watchLoop is the main event loop for file system changes
func (w *ConfigWatcher) watchLoop() {
	debounceTimers := make(map[string]*time.Timer)

	for {
		select {
		case <-w.ctx.Done():
			return

		case event, ok := <-w.watcher.Events:
			if !ok {
				return
			}

			if event.Op&(fsnotify.Write|fsnotify.Create) != 0 {
				absPath, err := filepath.Abs(event.Name)
				if err != nil {
					log.Printf("ConfigWatcher: Error resolving path %s: %v", event.Name, err)
					continue
				}

				// Debounce: only reload after no changes for debounceDelay
				if timer, exists := debounceTimers[absPath]; exists {
					timer.Stop()
				}

				debounceTimers[absPath] = time.AfterFunc(w.debounceDelay, func() {
					w.reloadConfig(absPath)
					delete(debounceTimers, absPath)
				})
			}

		case err, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
			log.Printf("ConfigWatcher: Error: %v", err)
		}
	}
}

// reloadConfig reloads the configuration for a specific driver
func (w *ConfigWatcher) reloadConfig(configPath string) {
	w.mu.RLock()
	driver, exists := w.drivers[configPath]
	w.mu.RUnlock()

	if !exists {
		log.Printf("ConfigWatcher: No driver registered for config file %s", configPath)
		return
	}

	log.Printf("ConfigWatcher: Detected change in %s, reloading driver %s...", configPath, driver.Name())

	if err := driver.ReloadConfig(configPath); err != nil {
		log.Printf("ConfigWatcher: Error reloading config for driver %s: %v", driver.Name(), err)
		return
	}

	log.Printf("ConfigWatcher: Successfully reloaded driver %s", driver.Name())
}
