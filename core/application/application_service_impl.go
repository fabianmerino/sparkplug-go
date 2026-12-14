package application

import (
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
)

type applicationService struct {
	ports.Sealed
	nodeRepo      ports.NodeRepository
	deviceRepo    ports.DeviceRepository
	metricRepo    ports.MetricRepository
	sparkplugPort ports.SparkplugService
}

// NewApplicationService creates the Primary Host use cases.
//
// Deprecated: the Primary Host owns its use cases in
// github.com/fabianmerino/sparkplug-go/host/application. This copy is kept
// frozen for compatibility and will be removed in a future core release.
func NewApplicationService(
	nodeRepo ports.NodeRepository,
	deviceRepo ports.DeviceRepository,
	metricRepo ports.MetricRepository,
	sparkplugPort ports.SparkplugService,
) ports.ApplicationService {
	return &applicationService{
		nodeRepo:      nodeRepo,
		deviceRepo:    deviceRepo,
		metricRepo:    metricRepo,
		sparkplugPort: sparkplugPort,
	}
}

// --- Node Operations ---
func (s *applicationService) GetAllNodes() ([]*domain.Node, error) {
	return s.nodeRepo.FindAll()
}

func (s *applicationService) GetNodeByID(id string) (*domain.Node, error) {
	return s.nodeRepo.FindByID(id)
}

func (s *applicationService) SendNodeCommand(groupID, nodeID string, metrics []ports.MetricPayload) error {
	return s.sparkplugPort.SendNodeCommand(groupID, nodeID, metrics)
}

// AddNode registers a new node and requests its rebirth
func (s *applicationService) AddNode(groupID, nodeID string) (*domain.Node, error) {
	// Save or create node
	node, err := s.nodeRepo.FindByGroupAndNodeID(groupID, nodeID)
	if err != nil {
		node = domain.NewNode(groupID, nodeID)
	}
	if err := s.nodeRepo.Save(node); err != nil {
		return nil, err
	}
	// Send rebirth command
	err = s.sparkplugPort.SendNodeRebirthCommand(groupID, nodeID)
	if err != nil {
		return nil, err
	}
	return node, nil
}

// --- Device Operations ---
func (s *applicationService) GetAllDevices() ([]*domain.Device, error) {
	return s.deviceRepo.FindAll()
}

func (s *applicationService) GetDeviceByID(id string) (*domain.Device, error) {
	return s.deviceRepo.FindByID(id)
}

func (s *applicationService) GetDevicesByNodeID(nodeID string) ([]*domain.Device, error) {
	return s.deviceRepo.FindByNodeID(nodeID)
}

func (s *applicationService) SendDeviceCommand(groupID, nodeID, deviceID string, metrics []ports.MetricPayload) error {
	return s.sparkplugPort.SendDeviceCommand(groupID, nodeID, deviceID, metrics)
}

// AddDevice registers a new device and requests its rebirth
func (s *applicationService) AddDevice(groupID, nodeID, deviceID string) (*domain.Device, error) {
	// Save or create device
	device, err := s.deviceRepo.FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID)
	if err != nil {
		device = domain.NewDevice(groupID, nodeID, deviceID)
	}
	if err := s.deviceRepo.Save(device); err != nil {
		return nil, err
	}
	// Send rebirth command for device
	err = s.sparkplugPort.SendDeviceRebirthCommand(groupID, nodeID, deviceID)
	if err != nil {
		return nil, err
	}
	return device, nil
}

// --- Metric Operations ---
func (s *applicationService) GetAllMetrics() ([]*domain.Metric, error) {
	return s.metricRepo.FindAll()
}

func (s *applicationService) GetMetricByID(id string) (*domain.Metric, error) {
	return s.metricRepo.FindByID(id)
}

func (s *applicationService) GetMetricsByDeviceID(deviceID string) ([]*domain.Metric, error) {
	return s.metricRepo.FindByDeviceID(deviceID)
}

func (s *applicationService) GetMetricsByNodeID(nodeID string) ([]*domain.Metric, error) {
	return s.metricRepo.FindByNodeID(nodeID)
}

func (s *applicationService) GetMetricsByName(deviceID, name string) (*domain.Metric, error) {
	return s.metricRepo.FindByName(deviceID, name)
}
