package application

import (
	"log"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
)

// edgeNodeService implementa la interfaz EdgeNodeService
type edgeNodeService struct {
	ports.Sealed
	edgeNodeClient ports.EdgeNodeService
	nodeRepo       ports.NodeRepository
	deviceRepo     ports.DeviceRepository
	metricRepo     ports.MetricRepository
}

// NewEdgeNodeService crea un nuevo servicio de Edge Node
//
// Deprecated: the Edge Node uses
// github.com/fabianmerino/sparkplug-go/edge/application/session, which
// guarantees NBIRTH/DBIRTH before any DDATA. This service is kept for
// compatibility and will be removed in a future core release.
func NewEdgeNodeService(
	edgeNodeClient ports.EdgeNodeService,
	nodeRepo ports.NodeRepository,
	deviceRepo ports.DeviceRepository,
	metricRepo ports.MetricRepository,
) ports.EdgeNodeService {
	service := &edgeNodeService{
		edgeNodeClient: edgeNodeClient,
		nodeRepo:       nodeRepo,
		deviceRepo:     deviceRepo,
		metricRepo:     metricRepo,
	}

	// Registrar el handler para los comandos recibidos
	edgeNodeClient.RegisterMetricHandler(service.handleMetricCommand)

	return service
}

// Connect conecta el Edge Node al broker MQTT
func (s *edgeNodeService) Connect() error {
	return s.edgeNodeClient.Connect()
}

// Disconnect desconecta el Edge Node del broker MQTT
func (s *edgeNodeService) Disconnect() error {
	return s.edgeNodeClient.Disconnect()
}

// PublishNodeBirth publica un mensaje NBIRTH para el Edge Node
func (s *edgeNodeService) PublishNodeBirth() error {
	return s.edgeNodeClient.PublishNodeBirth()
}

// PublishNodeDeath publica un mensaje NDEATH para el Edge Node
func (s *edgeNodeService) PublishNodeDeath() error {
	return s.edgeNodeClient.PublishNodeDeath()
}

// PublishDeviceBirth publica un mensaje DBIRTH para un dispositivo
func (s *edgeNodeService) PublishDeviceBirth(deviceID string, metrics []ports.MetricPayload) error {
	return s.edgeNodeClient.PublishDeviceBirth(deviceID, metrics)
}

// PublishDeviceDeath publica un mensaje DDEATH para un dispositivo
func (s *edgeNodeService) PublishDeviceDeath(deviceID string) error {
	return s.edgeNodeClient.PublishDeviceDeath(deviceID)
}

// PublishDeviceData publica un mensaje DDATA para un dispositivo
func (s *edgeNodeService) PublishDeviceData(deviceID string, metrics []ports.MetricPayload) error {
	return s.edgeNodeClient.PublishDeviceData(deviceID, metrics)
}

// RegisterMetricHandler registra un handler para procesar comandos recibidos
func (s *edgeNodeService) RegisterMetricHandler(handler func(groupID, nodeID, name string, dataType domain.MetricDataType, value any) error) {
	s.edgeNodeClient.RegisterMetricHandler(handler)
}

// RegisterDeviceCommandHandler registra un handler para procesar comandos de dispositivo
func (s *edgeNodeService) RegisterDeviceCommandHandler(deviceID string, handler func(metrics []*domain.Metric) error) {
	s.edgeNodeClient.RegisterDeviceCommandHandler(deviceID, handler)
}

// AddDevice añade un dispositivo al Edge Node
func (s *edgeNodeService) AddDevice(deviceID string) error {
	return s.edgeNodeClient.AddDevice(deviceID)
}

// RemoveDevice elimina un dispositivo del Edge Node
func (s *edgeNodeService) RemoveDevice(deviceID string) error {
	return s.edgeNodeClient.RemoveDevice(deviceID)
}

// Connected devuelve un canal que se cierra cuando la conexión MQTT está establecida
func (s *edgeNodeService) Connected() <-chan struct{} {
	return s.edgeNodeClient.Connected()
}

// handleMetricCommand procesa los comandos de métrica recibidos
func (s *edgeNodeService) handleMetricCommand(groupID, nodeID, name string, dataType domain.MetricDataType, value any) error {
	log.Printf("Received command: %s = %v (%s) for node %s/%s", name, value, dataType, groupID, nodeID)

	// Aquí puedes implementar la lógica específica para procesar los comandos
	// Por ejemplo, puedes actualizar tu estado local, activar alguna acción, etc.

	// Para este ejemplo, simplemente creamos una métrica y la guardamos
	metric := domain.NewMetric(groupID, nodeID, "", name, dataType, value)
	metric.Timestamp = time.Now()

	return s.metricRepo.Save(metric)
}
