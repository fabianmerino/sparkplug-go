package repository

import (
	"errors"
	"sync"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
)

// MemoryDeviceRepository implements the DeviceRepository interface using an in-memory map
type MemoryDeviceRepository struct {
	ports.Sealed
	devices map[string]*domain.Device
	mutex   sync.RWMutex
}

// NewMemoryDeviceRepository creates a new MemoryDeviceRepository
func NewMemoryDeviceRepository() *MemoryDeviceRepository {
	return &MemoryDeviceRepository{
		devices: make(map[string]*domain.Device),
	}
}

// Save stores a device in the repository
func (r *MemoryDeviceRepository) Save(device *domain.Device) error {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.devices[device.ID] = device.Clone()
	return nil
}

// FindByID retrieves a device by its ID
func (r *MemoryDeviceRepository) FindByID(id string) (*domain.Device, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	device, exists := r.devices[id]
	if !exists {
		return nil, errors.New("device not found")
	}
	return device.Clone(), nil
}

// FindByGroupNodeAndDeviceID retrieves a device by its group ID, node ID, and device ID
func (r *MemoryDeviceRepository) FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID string) (*domain.Device, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	for _, device := range r.devices {
		if device.GroupID == groupID && device.NodeID == nodeID && device.DeviceID == deviceID {
			return device.Clone(), nil
		}
	}
	return nil, errors.New("device not found")
}

// FindByNodeID retrieves all devices for a node
func (r *MemoryDeviceRepository) FindByNodeID(nodeID string) ([]*domain.Device, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	var devices []*domain.Device
	for _, device := range r.devices {
		if device.NodeID == nodeID {
			devices = append(devices, device.Clone())
		}
	}
	return devices, nil
}

// FindAll retrieves all devices from the repository
func (r *MemoryDeviceRepository) FindAll() ([]*domain.Device, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	devices := make([]*domain.Device, 0, len(r.devices))
	for _, device := range r.devices {
		devices = append(devices, device.Clone())
	}
	return devices, nil
}

// Delete removes a device from the repository
func (r *MemoryDeviceRepository) Delete(id string) error {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	if _, exists := r.devices[id]; !exists {
		return errors.New("device not found")
	}

	delete(r.devices, id)
	return nil
}
