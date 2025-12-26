package drivers

import (
	"fmt"
	"sync"

	"github.com/fabianmerino/sparkplug-go/internal/config"
	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
)

// DriverConstructor is a function that creates a new driver instance
type DriverConstructor func(configPath string) (ports.IndustrialDriver, error)

// DriverFactory creates industrial protocol drivers based on type
type DriverFactory struct {
	registry map[string]DriverConstructor
	mu       sync.RWMutex
}

// NewDriverFactory creates a new driver factory
func NewDriverFactory() *DriverFactory {
	return &DriverFactory{
		registry: make(map[string]DriverConstructor),
	}
}

// Register registers a driver constructor for a given type
func (f *DriverFactory) Register(driverType string, constructor DriverConstructor) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.registry[driverType] = constructor
}

// Create creates a driver instance of the specified type
func (f *DriverFactory) Create(driverType, configPath string) (ports.IndustrialDriver, error) {
	f.mu.RLock()
	constructor, exists := f.registry[driverType]
	f.mu.RUnlock()

	if !exists {
		return nil, fmt.Errorf("driver type '%s' is not registered", driverType)
	}

	return constructor(configPath)
}

// CreateFromConfig creates multiple drivers from configuration entries
func (f *DriverFactory) CreateFromConfig(entries []config.DriverEntry) ([]ports.IndustrialDriver, error) {
	drivers := make([]ports.IndustrialDriver, 0, len(entries))

	for _, entry := range entries {
		driver, err := f.Create(entry.Type, entry.ConfigFile)
		if err != nil {
			return nil, fmt.Errorf("failed to create driver '%s': %w", entry.Type, err)
		}
		drivers = append(drivers, driver)
	}

	return drivers, nil
}

// GetRegisteredTypes returns all registered driver types
func (f *DriverFactory) GetRegisteredTypes() []string {
	f.mu.RLock()
	defer f.mu.RUnlock()

	types := make([]string, 0, len(f.registry))
	for driverType := range f.registry {
		types = append(types, driverType)
	}
	return types
}
