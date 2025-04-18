package services

import (
	"github.com/fabian/sparkplug-host-app/internal/core/domain"
	"github.com/fabian/sparkplug-host-app/internal/core/ports"
)

type applicationService struct {
	nodeRepo      ports.NodeRepository
	deviceRepo    ports.DeviceRepository
	metricRepo    ports.MetricRepository
	sparkplugPort ports.SparkplugService
}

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
