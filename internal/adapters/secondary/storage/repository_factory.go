package storage

import (
	"fmt"

	"github.com/fabianmerino/sparkplug-go/internal/config"
	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
	"github.com/fabianmerino/sparkplug-go/internal/core/ports"

	// Importar el paquete que contiene los repositorios en memoria
	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/repository"
)

// RepositoryFactory creates and returns repositories based on configuration
type RepositoryFactory struct {
	config *config.ConfigBase
}

// NewRepositoryFactory creates a new repository factory
func NewRepositoryFactory(config *config.ConfigBase) *RepositoryFactory {
	return &RepositoryFactory{
		config: config,
	}
}

// CreateRepositories creates and returns node, device, and metric repositories
func (f *RepositoryFactory) CreateRepositories() (ports.NodeRepository, ports.DeviceRepository, ports.MetricRepository, error) {
	switch f.config.Storage.Type {
	case "bbolt":
		// Create BBolt repository
		boltRepo, err := NewBoltRepository(
			f.config.Storage.Path,
			f.config.Storage.StaleThreshold,
		)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("failed to create BBolt repository: %w", err)
		}

		// Mark entities as stale
		if err := boltRepo.MarkStaleEntities(); err != nil {
			return nil, nil, nil, fmt.Errorf("failed to mark stale entities: %w", err)
		}

		// Create adapter repositories that implement the required interfaces
		nodeRepo := &BoltNodeRepositoryAdapter{repo: boltRepo}
		deviceRepo := &BoltDeviceRepositoryAdapter{repo: boltRepo}
		metricRepo := &BoltMetricRepositoryAdapter{repo: boltRepo}

		return nodeRepo, deviceRepo, metricRepo, nil

	case "memory":
		// Use in-memory repositories (for testing or lightweight usage)
		return repository.NewMemoryNodeRepository(),
			repository.NewMemoryDeviceRepository(),
			repository.NewMemoryMetricRepository(),
			nil

	default:
		return nil, nil, nil, fmt.Errorf("unsupported storage type: %s", f.config.Storage.Type)
	}
}

// CreateConfigRepository creates and returns a configuration repository
func (f *RepositoryFactory) CreateConfigRepository() (ports.ConfigRepository, error) {
	switch f.config.Storage.Type {
	case "bbolt":
		// Create BBolt configuration repository
		return NewBoltConfigRepository(f.config.Storage.Path)
	case "memory":
		// For memory storage, we'll use a simple in-memory implementation
		// This would need to be implemented separately
		return nil, fmt.Errorf("memory config repository not yet implemented")
	default:
		return nil, fmt.Errorf("unsupported storage type for config: %s", f.config.Storage.Type)
	}
}

// BoltNodeRepositoryAdapter adapts the BoltRepository to implement NodeRepository interface
type BoltNodeRepositoryAdapter struct {
	ports.Sealed
	repo *BoltRepository
}

func (a *BoltNodeRepositoryAdapter) Save(node *domain.Node) error {
	return a.repo.SaveNode(node)
}

func (a *BoltNodeRepositoryAdapter) FindByID(id string) (*domain.Node, error) {
	return a.repo.FindNodeByID(id)
}

func (a *BoltNodeRepositoryAdapter) FindByGroupAndNodeID(groupID, nodeID string) (*domain.Node, error) {
	return a.repo.FindNodeByGroupAndNodeID(groupID, nodeID)
}

func (a *BoltNodeRepositoryAdapter) FindAll() ([]*domain.Node, error) {
	return a.repo.FindAllNodes()
}

func (a *BoltNodeRepositoryAdapter) Delete(id string) error {
	return a.repo.DeleteNode(id)
}

// BoltDeviceRepositoryAdapter adapts the BoltRepository to implement DeviceRepository interface
type BoltDeviceRepositoryAdapter struct {
	ports.Sealed
	repo *BoltRepository
}

func (a *BoltDeviceRepositoryAdapter) Save(device *domain.Device) error {
	return a.repo.SaveDevice(device)
}

func (a *BoltDeviceRepositoryAdapter) FindByID(id string) (*domain.Device, error) {
	return a.repo.FindDeviceByID(id)
}

func (a *BoltDeviceRepositoryAdapter) FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID string) (*domain.Device, error) {
	return a.repo.FindDeviceByGroupNodeAndDeviceID(groupID, nodeID, deviceID)
}

func (a *BoltDeviceRepositoryAdapter) FindByNodeID(nodeID string) ([]*domain.Device, error) {
	return a.repo.FindDevicesByNodeID(nodeID)
}

func (a *BoltDeviceRepositoryAdapter) FindAll() ([]*domain.Device, error) {
	return a.repo.FindAllDevices()
}

func (a *BoltDeviceRepositoryAdapter) Delete(id string) error {
	return a.repo.DeleteDevice(id)
}

// BoltMetricRepositoryAdapter adapts the BoltRepository to implement MetricRepository interface
type BoltMetricRepositoryAdapter struct {
	ports.Sealed
	repo *BoltRepository
}

func (a *BoltMetricRepositoryAdapter) Save(metric *domain.Metric) error {
	return a.repo.SaveMetric(metric)
}

func (a *BoltMetricRepositoryAdapter) FindByID(id string) (*domain.Metric, error) {
	return a.repo.FindMetricByID(id)
}

func (a *BoltMetricRepositoryAdapter) FindByDeviceID(deviceID string) ([]*domain.Metric, error) {
	return a.repo.FindMetricsByDeviceID(deviceID)
}

func (a *BoltMetricRepositoryAdapter) FindByNodeID(nodeID string) ([]*domain.Metric, error) {
	return a.repo.FindMetricsByNodeID(nodeID)
}

func (a *BoltMetricRepositoryAdapter) FindByName(deviceID, name string) (*domain.Metric, error) {
	return a.repo.FindMetricByName(deviceID, name)
}

func (a *BoltMetricRepositoryAdapter) FindAll() ([]*domain.Metric, error) {
	return a.repo.FindAllMetrics()
}

func (a *BoltMetricRepositoryAdapter) Delete(id string) error {
	return a.repo.DeleteMetric(id)
}
