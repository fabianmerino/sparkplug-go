package ports

import "github.com/fabian/sparkplug-host-app/internal/core/domain"

// ApplicationService define los casos de uso principales de la aplicación.
type ApplicationService interface {
	// Operaciones sobre nodos
	GetAllNodes() ([]*domain.Node, error)
	GetNodeByID(id string) (*domain.Node, error)
	SendNodeCommand(groupID, nodeID string, metrics []MetricPayload) error

	// Operaciones sobre dispositivos
	GetAllDevices() ([]*domain.Device, error)
	GetDeviceByID(id string) (*domain.Device, error)
	GetDevicesByNodeID(nodeID string) ([]*domain.Device, error)
	SendDeviceCommand(groupID, nodeID, deviceID string, metrics []MetricPayload) error

	// Operaciones sobre métricas
	GetAllMetrics() ([]*domain.Metric, error)
	GetMetricByID(id string) (*domain.Metric, error)
	GetMetricsByDeviceID(deviceID string) ([]*domain.Metric, error)
}
