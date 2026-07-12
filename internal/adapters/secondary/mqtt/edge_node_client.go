package mqtt

import (
	"context"
	"fmt"
	"log"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"
	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
	"github.com/fabianmerino/sparkplug-go/internal/shared/mqtt/protobuf"
	"google.golang.org/protobuf/proto"
)

// EdgeNodeClient implementa la interfaz EdgeNodeService para un Edge Node de Sparkplug
type EdgeNodeClient struct {
	ports.Sealed
	cm              *autopaho.ConnectionManager
	router          *paho.StandardRouter
	brokerURL       *url.URL
	clientID        string
	username        string
	password        string
	groupID         string
	nodeID          string
	qos             byte
	mu              sync.Mutex
	lastSeq         map[string]uint64
	ctx             context.Context
	cancel          context.CancelFunc
	connected       chan struct{}
	metrics         map[string]ports.MetricPayload
	devices         map[string]map[string]ports.MetricPayload // deviceID -> metricName -> metric
	metricHandlers  []func(groupID, nodeID, name string, dataType domain.MetricDataType, value any) error
	deviceHandlers  map[string]func(metrics []*domain.Metric) error // deviceID -> handler
	nodeCommandSubs map[string]struct{}
	bdSeq           uint64 // Valor de bdSeq para cumplir con la especificación
}

// NewEdgeNodeClient crea un nuevo cliente Edge Node para Sparkplug
func NewEdgeNodeClient(
	brokerURL string,
	clientID string,
	username string,
	password string,
	groupID string,
	nodeID string,
) (*EdgeNodeClient, error) {
	parsedURL, err := url.Parse(brokerURL)
	if err != nil {
		return nil, fmt.Errorf("invalid broker URL: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	c := &EdgeNodeClient{
		brokerURL:       parsedURL,
		clientID:        clientID,
		username:        username,
		password:        password,
		groupID:         groupID,
		nodeID:          nodeID,
		qos:             1, // QoS de 1 según la especificación
		lastSeq:         make(map[string]uint64),
		router:          paho.NewStandardRouter(),
		ctx:             ctx,
		cancel:          cancel,
		connected:       make(chan struct{}),
		metrics:         make(map[string]ports.MetricPayload),
		devices:         make(map[string]map[string]ports.MetricPayload),
		deviceHandlers:  make(map[string]func(metrics []*domain.Metric) error),
		nodeCommandSubs: make(map[string]struct{}),
		bdSeq:           0, // Inicializar bdSeq en 0
	}

	// Configurar handlers para los mensajes MQTT
	// NCMD handler para comandos de nodo
	ncmdTopic := fmt.Sprintf("%s/%s/%s/%s", TopicPrefix, groupID, NCMD, nodeID)
	c.router.RegisterHandler(ncmdTopic, c.handleNodeCommand)
	c.nodeCommandSubs[ncmdTopic] = struct{}{}

	return c, nil
}

// Connected devuelve un canal que se cierra cuando la conexión MQTT está establecida
func (c *EdgeNodeClient) Connected() <-chan struct{} {
	return c.connected
}

// Connect establece una conexión con el broker MQTT
func (c *EdgeNodeClient) Connect() error {
	// Crear el will message (mensaje de muerte) según especificación
	willPayload, err := c.createNodeDeathPayload()
	if err != nil {
		return fmt.Errorf("error creating death payload: %w", err)
	}

	willTopic := fmt.Sprintf("%s/%s/%s/%s", TopicPrefix, c.groupID, NDEATH, c.nodeID)

	cliCfg := autopaho.ClientConfig{
		ServerUrls:                    []*url.URL{c.brokerURL},
		KeepAlive:                     20,
		ConnectRetryDelay:             5 * time.Second,
		ConnectTimeout:                5 * time.Second,
		OnConnectionUp:                c.onConnectionUp,
		OnConnectError:                func(err error) { log.Printf("Error connecting to MQTT broker: %s", err) },
		SessionExpiryInterval:         0,
		CleanStartOnInitialConnection: true,
		ConnectUsername:               c.username,
		ConnectPassword:               []byte(c.password),
		WillMessage: &paho.WillMessage{
			Topic:   willTopic,
			Payload: willPayload,
			QoS:     c.qos, // QoS de 1 según la especificación
			Retain:  false, // Retain false según la especificación
		},
		ClientConfig: paho.ClientConfig{
			ClientID: c.clientID,
			OnPublishReceived: []func(paho.PublishReceived) (bool, error){
				func(p paho.PublishReceived) (bool, error) {
					c.router.Route(p.Packet.Packet())
					return false, nil
				},
			},
		},
	}

	cm, err := autopaho.NewConnection(c.ctx, cliCfg)
	if err != nil {
		log.Printf("Failed to create connection manager: %v", err)
		return fmt.Errorf("failed to create connection manager: %w", err)
	}
	c.cm = cm

	log.Printf("MQTT Edge Node connection manager initiated for %s, connecting...", c.clientID)
	return nil
}

// Disconnect desconecta del broker MQTT
func (c *EdgeNodeClient) Disconnect() error {
	if c.cm == nil {
		log.Printf("MQTT Edge Node client for %s already disconnected or not initialized.", c.clientID)
		return nil
	}

	// Publicar NDEATH antes de desconectarse
	if err := c.PublishNodeDeath(); err != nil {
		log.Printf("Error publishing node death before disconnection: %v", err)
	}

	c.cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := c.cm.Disconnect(shutdownCtx); err != nil {
		log.Printf("Error disconnecting connection manager: %v", err)
	}

	c.cm = nil
	log.Printf("Disconnected MQTT Edge Node client for %s", c.clientID)
	return nil
}

// onConnectionUp es llamado por autopaho cuando se establece la conexión
func (c *EdgeNodeClient) onConnectionUp(cm *autopaho.ConnectionManager, connAck *paho.Connack) {
	log.Println("Edge Node: onConnectionUp handler triggered - Connected to MQTT broker")

	// Señalar que la conexión está lista solo una vez
	select {
	case <-c.connected:
		log.Printf("Edge Node: Connection already established for %s", c.clientID)
	default:
		close(c.connected)
	}

	// Suscribirse a NCMD para recibir comandos
	ncmdTopic := fmt.Sprintf("%s/%s/%s/%s", TopicPrefix, c.groupID, NCMD, c.nodeID)
	if _, err := c.cm.Subscribe(c.ctx, &paho.Subscribe{
		Subscriptions: []paho.SubscribeOptions{
			{Topic: ncmdTopic, QoS: 1},
		},
	}); err != nil {
		log.Printf("Error subscribing to NCMD topic %s: %v", ncmdTopic, err)
		return
	}
	log.Printf("Subscribed to NCMD topic %s", ncmdTopic)

	// Suscribirse a DCMD para cada dispositivo
	for deviceID := range c.devices {
		dcmdTopic := fmt.Sprintf("%s/%s/%s/%s/%s", TopicPrefix, c.groupID, DCMD, c.nodeID, deviceID)
		if _, err := c.cm.Subscribe(c.ctx, &paho.Subscribe{
			Subscriptions: []paho.SubscribeOptions{
				{Topic: dcmdTopic, QoS: 1},
			},
		}); err != nil {
			log.Printf("Error subscribing to DCMD topic %s: %v", dcmdTopic, err)
			continue
		}
		log.Printf("Subscribed to DCMD topic %s", dcmdTopic)
	}

	// Publicar NBIRTH al conectar
	if err := c.PublishNodeBirth(); err != nil {
		log.Printf("Error publishing node birth: %v", err)
	}
}

// PublishNodeBirth publica un mensaje NBIRTH para el Edge Node
func (c *EdgeNodeClient) PublishNodeBirth() error {
	if c.cm == nil {
		return fmt.Errorf("MQTT client is not connected")
	}

	// Crear las métricas para el NBIRTH
	var metrics []ports.MetricPayload

	// Añadir métricas del nodo
	for _, metric := range c.metrics {
		metrics = append(metrics, metric)
	}

	// Métrica obligatoria bdSeq
	// Reutilizamos el mismo valor que usamos para el will message
	// Aseguramos que bdSeq esté en el rango 0-255
	currentBdSeq := atomic.LoadUint64(&c.bdSeq) % 256
	metrics = append(metrics, ports.MetricPayload{
		Name:      "bdSeq",
		DataType:  string(domain.MetricDataTypeUInt64),
		Value:     currentBdSeq,
		Timestamp: time.Now().UnixMilli(),
	})

	topic := fmt.Sprintf("%s/%s/%s/%s", TopicPrefix, c.groupID, NBIRTH, c.nodeID)

	payload, err := protobuf.CreateSparkplugPayload(metrics)
	if err != nil {
		return fmt.Errorf("error creating NBIRTH payload: %w", err)
	}

	payloadBytes, err := proto.Marshal(payload)
	if err != nil {
		return fmt.Errorf("error serializing NBIRTH payload: %w", err)
	}

	pubCtx, pubCancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer pubCancel()
	pr, err := c.cm.Publish(pubCtx, &paho.Publish{
		Topic:   topic,
		Payload: payloadBytes,
		QoS:     c.qos,
		Retain:  false,
	})

	if err != nil {
		return fmt.Errorf("error publishing NBIRTH: %w", err)
	} else if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != 16 {
		return fmt.Errorf("error publishing NBIRTH, reason code: %d", pr.ReasonCode)
	}

	log.Printf("Published NBIRTH for node %s/%s with %d metrics", c.groupID, c.nodeID, len(metrics))

	// Publicar DBIRTH para cada dispositivo
	for deviceID, deviceMetrics := range c.devices {
		deviceMetricsList := make([]ports.MetricPayload, 0, len(deviceMetrics))
		for _, m := range deviceMetrics {
			deviceMetricsList = append(deviceMetricsList, m)
		}

		if err := c.PublishDeviceBirth(deviceID, deviceMetricsList); err != nil {
			log.Printf("Error publishing birth for device %s: %v", deviceID, err)
		}
	}

	return nil
}

// PublishNodeDeath publica un mensaje NDEATH para el Edge Node
func (c *EdgeNodeClient) PublishNodeDeath() error {
	if c.cm == nil {
		return fmt.Errorf("MQTT client is not connected")
	}

	payloadBytes, err := c.createNodeDeathPayload()
	if err != nil {
		return fmt.Errorf("error creating NDEATH payload: %w", err)
	}

	topic := fmt.Sprintf("%s/%s/%s/%s", TopicPrefix, c.groupID, NDEATH, c.nodeID)

	pubCtx, pubCancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer pubCancel()
	pr, err := c.cm.Publish(pubCtx, &paho.Publish{
		Topic:   topic,
		Payload: payloadBytes,
		QoS:     c.qos,
		Retain:  false,
	})

	if err != nil {
		return fmt.Errorf("error publishing NDEATH: %w", err)
	} else if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != 16 {
		return fmt.Errorf("error publishing NDEATH, reason code: %d", pr.ReasonCode)
	}

	log.Printf("Published NDEATH for node %s/%s", c.groupID, c.nodeID)
	return nil
}

// createNodeDeathPayload crea el payload para un mensaje NDEATH según especificación
func (c *EdgeNodeClient) createNodeDeathPayload() ([]byte, error) {
	// Incrementar bdSeq antes de crear el payload
	// Según especificación, si supera 255 vuelve a 0
	newBdSeq := atomic.AddUint64(&c.bdSeq, 1)
	if newBdSeq > 255 {
		atomic.StoreUint64(&c.bdSeq, 0)
		newBdSeq = 0
	}

	// Para NDEATH, el payload debe incluir obligatoriamente bdSeq
	metrics := []ports.MetricPayload{
		{
			Name:      "bdSeq",
			DataType:  "UInt64",
			Value:     newBdSeq,
			Timestamp: time.Now().UnixMilli(),
		},
	}

	payload, err := protobuf.CreateSparkplugPayload(metrics)
	if err != nil {
		return nil, fmt.Errorf("error creating NDEATH payload: %w", err)
	}

	return proto.Marshal(payload)
}

// PublishDeviceBirth publica un mensaje DBIRTH para un dispositivo
func (c *EdgeNodeClient) PublishDeviceBirth(deviceID string, metrics []ports.MetricPayload) error {
	if c.cm == nil {
		return fmt.Errorf("MQTT client is not connected")
	}

	topic := fmt.Sprintf("%s/%s/%s/%s/%s", TopicPrefix, c.groupID, DBIRTH, c.nodeID, deviceID)

	// Almacenar métricas del dispositivo
	if _, exists := c.devices[deviceID]; !exists {
		c.devices[deviceID] = make(map[string]ports.MetricPayload)
	}

	for _, metric := range metrics {
		c.devices[deviceID][metric.Name] = metric
	}

	// Añadir bdSeq a las métricas
	hasSeq := false
	for i := range metrics {
		if metrics[i].Name == "bdSeq" {
			hasSeq = true
			break
		}
	}

	if !hasSeq {
		metrics = append(metrics, ports.MetricPayload{
			Name:      "bdSeq",
			DataType:  "UInt64",
			Value:     uint64(0),
			Timestamp: time.Now().UnixMilli(),
		})
	}

	payload, err := protobuf.CreateSparkplugPayload(metrics)
	if err != nil {
		return fmt.Errorf("error creating DBIRTH payload: %w", err)
	}

	payloadBytes, err := proto.Marshal(payload)
	if err != nil {
		return fmt.Errorf("error serializing DBIRTH payload: %w", err)
	}

	pubCtx, pubCancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer pubCancel()
	pr, err := c.cm.Publish(pubCtx, &paho.Publish{
		Topic:   topic,
		Payload: payloadBytes,
		QoS:     c.qos,
		Retain:  false,
	})

	if err != nil {
		return fmt.Errorf("error publishing DBIRTH: %w", err)
	} else if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != 16 {
		return fmt.Errorf("error publishing DBIRTH, reason code: %d", pr.ReasonCode)
	}

	log.Printf("Published DBIRTH for device %s/%s/%s with %d metrics", c.groupID, c.nodeID, deviceID, len(metrics))

	// Suscribirse a los comandos de este dispositivo
	dcmdTopic := fmt.Sprintf("%s/%s/%s/%s/%s", TopicPrefix, c.groupID, DCMD, c.nodeID, deviceID)
	c.router.RegisterHandler(dcmdTopic, func(p *paho.Publish) {
		c.handleDeviceCommand(p, deviceID)
	})

	// Si ya estamos conectados, realizar la suscripción ahora
	if c.cm != nil {
		if _, err := c.cm.Subscribe(c.ctx, &paho.Subscribe{
			Subscriptions: []paho.SubscribeOptions{
				{Topic: dcmdTopic, QoS: 1},
			},
		}); err != nil {
			log.Printf("Error subscribing to DCMD topic %s: %v", dcmdTopic, err)
		} else {
			log.Printf("Subscribed to DCMD topic %s", dcmdTopic)
		}
	}

	return nil
}

// PublishDeviceDeath publica un mensaje DDEATH para un dispositivo
func (c *EdgeNodeClient) PublishDeviceDeath(deviceID string) error {
	if c.cm == nil {
		return fmt.Errorf("MQTT client is not connected")
	}

	topic := fmt.Sprintf("%s/%s/%s/%s/%s", TopicPrefix, c.groupID, DDEATH, c.nodeID, deviceID)

	// Para DDEATH, el payload de Sparkplug es un payload Empty
	payload, err := protobuf.CreateSparkplugPayload(nil)
	if err != nil {
		return fmt.Errorf("error creating empty payload: %w", err)
	}

	payloadBytes, err := proto.Marshal(payload)
	if err != nil {
		return fmt.Errorf("error serializing DDEATH payload: %w", err)
	}

	pubCtx, pubCancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer pubCancel()
	pr, err := c.cm.Publish(pubCtx, &paho.Publish{
		Topic:   topic,
		Payload: payloadBytes,
		QoS:     c.qos,
		Retain:  false,
	})

	if err != nil {
		return fmt.Errorf("error publishing DDEATH: %w", err)
	} else if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != 16 {
		return fmt.Errorf("error publishing DDEATH, reason code: %d", pr.ReasonCode)
	}

	log.Printf("Published DDEATH for device %s/%s/%s", c.groupID, c.nodeID, deviceID)

	// Eliminar las métricas del dispositivo pero mantener el registro del dispositivo
	delete(c.devices, deviceID)

	return nil
}

// PublishDeviceData publica un mensaje DDATA para un dispositivo
func (c *EdgeNodeClient) PublishDeviceData(deviceID string, metrics []ports.MetricPayload) error {
	if c.cm == nil {
		return fmt.Errorf("MQTT client is not connected")
	}

	topic := fmt.Sprintf("%s/%s/%s/%s/%s", TopicPrefix, c.groupID, DDATA, c.nodeID, deviceID)

	// Actualizar las métricas almacenadas
	if _, exists := c.devices[deviceID]; !exists {
		c.devices[deviceID] = make(map[string]ports.MetricPayload)
	}

	for _, metric := range metrics {
		c.devices[deviceID][metric.Name] = metric
	}

	payload, err := protobuf.CreateSparkplugPayload(metrics)
	if err != nil {
		return fmt.Errorf("error creating DDATA payload: %w", err)
	}

	payloadBytes, err := proto.Marshal(payload)
	if err != nil {
		return fmt.Errorf("error serializing DDATA payload: %w", err)
	}

	pubCtx, pubCancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer pubCancel()
	pr, err := c.cm.Publish(pubCtx, &paho.Publish{
		Topic:   topic,
		Payload: payloadBytes,
		QoS:     c.qos,
		Retain:  false,
	})

	if err != nil {
		return fmt.Errorf("error publishing DDATA: %w", err)
	} else if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != 16 {
		return fmt.Errorf("error publishing DDATA, reason code: %d", pr.ReasonCode)
	}

	log.Printf("Published DDATA for device %s/%s/%s with %d metrics", c.groupID, c.nodeID, deviceID, len(metrics))
	return nil
}

// RegisterMetricHandler registra un handler para procesar comandos recibidos
func (c *EdgeNodeClient) RegisterMetricHandler(handler func(groupID, nodeID, name string, dataType domain.MetricDataType, value any) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.metricHandlers = append(c.metricHandlers, handler)
}

// RegisterDeviceCommandHandler registra un handler para procesar comandos de dispositivo
func (c *EdgeNodeClient) RegisterDeviceCommandHandler(deviceID string, handler func(metrics []*domain.Metric) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deviceHandlers[deviceID] = handler
}

// handleNodeCommand procesa los comandos recibidos para el Edge Node
func (c *EdgeNodeClient) handleNodeCommand(publish *paho.Publish) {
	log.Printf("Received node command on topic: %s", publish.Topic)

	protoPayload := &protobuf.Payload{}
	if err := proto.Unmarshal(publish.Payload, protoPayload); err != nil {
		log.Printf("Error unmarshalling node command: %v", err)
		return
	}

	// Extraer métricas del mensaje
	nodeMetrics, err := protobuf.ExtractDomainMetrics(protoPayload, c.groupID, c.nodeID, "")
	if err != nil {
		log.Printf("Error extracting metrics from node command: %v", err)
		return
	}

	// Buscar el comando de rebirth
	for _, m := range nodeMetrics {
		if m.Name == "Node Control/Rebirth" && m.DataType == domain.MetricDataTypeBoolean {
			boolVal, ok := m.Value.(bool)
			if ok && boolVal {
				log.Printf("Received rebirth request for node %s/%s", c.groupID, c.nodeID)
				if err := c.PublishNodeBirth(); err != nil {
					log.Printf("Error publishing rebirth: %v", err)
				}
				continue
			}
		}

		// Invocar handlers de métricas para cada métrica recibida
		c.mu.Lock()
		handlers := c.metricHandlers
		c.mu.Unlock()

		for _, handler := range handlers {
			if err := handler(c.groupID, c.nodeID, m.Name, m.DataType, m.Value); err != nil {
				log.Printf("Error handling metric %s: %v", m.Name, err)
			}
		}
	}
}

// handleDeviceCommand procesa los comandos recibidos para los dispositivos
func (c *EdgeNodeClient) handleDeviceCommand(publish *paho.Publish, deviceID string) {
	log.Printf("Received device command for %s on topic: %s", deviceID, publish.Topic)

	protoPayload := &protobuf.Payload{}
	if err := proto.Unmarshal(publish.Payload, protoPayload); err != nil {
		log.Printf("Error unmarshalling device command: %v", err)
		return
	}

	// Extraer métricas del mensaje
	deviceMetrics, err := protobuf.ExtractDomainMetrics(protoPayload, c.groupID, c.nodeID, deviceID)
	if err != nil {
		log.Printf("Error extracting metrics from device command: %v", err)
		return
	}

	// Buscar el comando de rebirth
	for _, m := range deviceMetrics {
		if m.Name == "Device Control/Rebirth" && m.DataType == domain.MetricDataTypeBoolean {
			boolVal, ok := m.Value.(bool)
			if ok && boolVal {
				log.Printf("Received rebirth request for device %s", deviceID)

				// Obtener métricas actuales del dispositivo
				deviceMetricsList := make([]ports.MetricPayload, 0)
				if metrics, exists := c.devices[deviceID]; exists {
					for _, m := range metrics {
						deviceMetricsList = append(deviceMetricsList, m)
					}
				}

				if err := c.PublishDeviceBirth(deviceID, deviceMetricsList); err != nil {
					log.Printf("Error publishing device rebirth: %v", err)
				}
				continue
			}
		}
	}

	// Invocar handler del dispositivo si existe
	c.mu.Lock()
	handler, exists := c.deviceHandlers[deviceID]
	c.mu.Unlock()

	if exists {
		if err := handler(deviceMetrics); err != nil {
			log.Printf("Error handling device command for %s: %v", deviceID, err)
		}
	} else {
		log.Printf("No handler registered for device %s", deviceID)
	}
}

// AddDevice añade un dispositivo al Edge Node
func (c *EdgeNodeClient) AddDevice(deviceID string) error {
	c.mu.Lock()
	if _, exists := c.devices[deviceID]; !exists {
		c.devices[deviceID] = make(map[string]ports.MetricPayload)

		// Registrar handler para comandos del dispositivo
		dcmdTopic := fmt.Sprintf("%s/%s/%s/%s/%s", TopicPrefix, c.groupID, DCMD, c.nodeID, deviceID)
		c.router.RegisterHandler(dcmdTopic, func(p *paho.Publish) {
			c.handleDeviceCommand(p, deviceID)
		})

		// Si ya estamos conectados, realizar la suscripción ahora
		if c.cm != nil {
			pubCtx, pubCancel := context.WithTimeout(c.ctx, 5*time.Second)
			defer pubCancel()

			if _, err := c.cm.Subscribe(pubCtx, &paho.Subscribe{
				Subscriptions: []paho.SubscribeOptions{
					{Topic: dcmdTopic, QoS: 1},
				},
			}); err != nil {
				c.mu.Unlock()
				return fmt.Errorf("error subscribing to device command topic: %w", err)
			}
			log.Printf("Subscribed to DCMD topic %s", dcmdTopic)
		}
	}
	c.mu.Unlock()

	return nil
}

// RemoveDevice elimina un dispositivo del Edge Node
func (c *EdgeNodeClient) RemoveDevice(deviceID string) error {
	c.mu.Lock()
	if _, exists := c.devices[deviceID]; exists {
		// Enviar DDEATH antes de eliminar
		c.mu.Unlock()
		if err := c.PublishDeviceDeath(deviceID); err != nil {
			return fmt.Errorf("error publishing device death: %w", err)
		}
		c.mu.Lock()

		// Eliminar el dispositivo
		delete(c.devices, deviceID)
		delete(c.deviceHandlers, deviceID)

		// Si estamos conectados, desuscribirse de los comandos
		if c.cm != nil {
			dcmdTopic := fmt.Sprintf("%s/%s/%s/%s/%s", TopicPrefix, c.groupID, DCMD, c.nodeID, deviceID)
			pubCtx, pubCancel := context.WithTimeout(c.ctx, 5*time.Second)
			defer pubCancel()

			if _, err := c.cm.Unsubscribe(pubCtx, &paho.Unsubscribe{
				Topics: []string{dcmdTopic},
			}); err != nil {
				log.Printf("Error unsubscribing from device command topic: %v", err)
			}
		}
	}
	c.mu.Unlock()

	return nil
}
