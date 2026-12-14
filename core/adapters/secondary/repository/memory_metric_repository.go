package repository

import (
	"errors"
	"sync"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
)

// MemoryMetricRepository implements the MetricRepository interface using an in-memory map
type MemoryMetricRepository struct {
	ports.Sealed
	metrics map[string]*domain.Metric
	mutex   sync.RWMutex
}

// NewMemoryMetricRepository creates a new MemoryMetricRepository
func NewMemoryMetricRepository() *MemoryMetricRepository {
	return &MemoryMetricRepository{
		metrics: make(map[string]*domain.Metric),
	}
}

// Save stores a metric in the repository
func (r *MemoryMetricRepository) Save(metric *domain.Metric) error {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.metrics[metric.ID] = metric.Clone()
	return nil
}

// FindByID retrieves a metric by its ID
func (r *MemoryMetricRepository) FindByID(id string) (*domain.Metric, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	metric, exists := r.metrics[id]
	if !exists {
		return nil, errors.New("metric not found")
	}
	return metric.Clone(), nil
}

// FindByDeviceID retrieves all metrics for a device
func (r *MemoryMetricRepository) FindByDeviceID(deviceID string) ([]*domain.Metric, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	var metrics []*domain.Metric
	for _, metric := range r.metrics {
		if metric.DeviceID == deviceID {
			metrics = append(metrics, metric.Clone())
		}
	}
	return metrics, nil
}

// FindByNodeID retrieves all metrics for a node
func (r *MemoryMetricRepository) FindByNodeID(nodeID string) ([]*domain.Metric, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	var metrics []*domain.Metric
	for _, metric := range r.metrics {
		if metric.NodeID == nodeID {
			metrics = append(metrics, metric.Clone())
		}
	}
	return metrics, nil
}

// FindByName retrieves a metric by device ID and name
func (r *MemoryMetricRepository) FindByName(deviceID, name string) (*domain.Metric, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	for _, metric := range r.metrics {
		if metric.DeviceID == deviceID && metric.Name == name {
			return metric.Clone(), nil
		}
	}
	return nil, errors.New("metric not found")
}

// FindAll retrieves all metrics from the repository
func (r *MemoryMetricRepository) FindAll() ([]*domain.Metric, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	metrics := make([]*domain.Metric, 0, len(r.metrics))
	for _, metric := range r.metrics {
		metrics = append(metrics, metric.Clone())
	}
	return metrics, nil
}

// Delete removes a metric from the repository
func (r *MemoryMetricRepository) Delete(id string) error {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	if _, exists := r.metrics[id]; !exists {
		return errors.New("metric not found")
	}

	delete(r.metrics, id)
	return nil
}
