package ports

import (
	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
)

// EdgeNodeService define la interfaz para las operaciones de un Edge Node de Sparkplug
type EdgeNodeService interface {
	// Connect conecta el Edge Node al broker MQTT y publica el NBIRTH
	Connect() error

	// Disconnect desconecta el Edge Node del broker MQTT y publica el NDEATH
	Disconnect() error

	// PublishNodeBirth publica un mensaje NBIRTH para el Edge Node
	PublishNodeBirth() error

	// PublishNodeDeath publica un mensaje NDEATH para el Edge Node
	PublishNodeDeath() error

	// PublishDeviceBirth publica un mensaje DBIRTH para un dispositivo
	PublishDeviceBirth(deviceID string, metrics []MetricPayload) error

	// PublishDeviceDeath publica un mensaje DDEATH para un dispositivo
	PublishDeviceDeath(deviceID string) error

	// PublishDeviceData publica un mensaje DDATA para un dispositivo
	PublishDeviceData(deviceID string, metrics []MetricPayload) error

	// RegisterMetricHandler registra un handler para procesar comandos recibidos
	RegisterMetricHandler(handler func(groupID, nodeID, name string, dataType domain.MetricDataType, value any) error)

	// RegisterDeviceCommandHandler registra un handler para procesar comandos de dispositivo
	RegisterDeviceCommandHandler(deviceID string, handler func(metrics []*domain.Metric) error)

	// AddDevice añade un dispositivo al Edge Node
	AddDevice(deviceID string) error

	// RemoveDevice elimina un dispositivo del Edge Node
	RemoveDevice(deviceID string) error

	// Connected devuelve un canal que se cierra cuando la conexión MQTT está establecida
	Connected() <-chan struct{}

	private()
}
