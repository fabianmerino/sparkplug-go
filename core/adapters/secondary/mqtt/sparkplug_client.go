package mqtt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/eclipse/paho.golang/autopaho"
	"github.com/eclipse/paho.golang/paho"
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/core/shared/mqtt/protobuf"
	"google.golang.org/protobuf/proto"
)

// MessageType represents Sparkplug MQTT message types
type MessageType string

const (
	// NBIRTH is the Node BIRTH certificate
	NBIRTH MessageType = "NBIRTH"
	// NDEATH is the Node DEATH certificate
	NDEATH MessageType = "NDEATH"
	// DBIRTH is the Device BIRTH certificate
	DBIRTH MessageType = "DBIRTH"
	// DDEATH is the Device DEATH certificate
	DDEATH MessageType = "DDEATH"
	// DDATA is Device DATA
	DDATA MessageType = "DDATA"
	// NDATA is Node DATA
	NDATA MessageType = "NDATA"
	// NCMD is Node Command
	NCMD MessageType = "NCMD"
	// DCMD is Device Command
	DCMD MessageType = "DCMD"
)

// TopicPrefix is the Sparkplug topic prefix
const TopicPrefix = "spBv1.0"

// StatePayload defines the structure for STATE messages
type StatePayload struct {
	Online    bool  `json:"online"`
	Timestamp int64 `json:"timestamp"` // Milliseconds since epoch
}

// PayloadMessage represents the message payload structure
type PayloadMessage struct {
	Timestamp int64                 `json:"timestamp"`
	Metrics   []ports.MetricPayload `json:"metrics"`
}

// SparkplugClient implements the SparkplugService interface
type SparkplugClient struct {
	ports.Sealed
	cm                 *autopaho.ConnectionManager
	router             *paho.StandardRouter
	brokerURL          *url.URL
	clientID           string
	username           string // MQTT username
	password           string // MQTT password
	hostAppID          string
	nodeRepository     ports.NodeRepository
	deviceRepository   ports.DeviceRepository
	metricRepository   ports.MetricRepository
	metricsPublisher   ports.MetricsPublisher
	qos                byte
	groupID            string
	edgeNodeID         string
	mu                 sync.Mutex
	lastSeq            map[string]uint64
	currentLWTimestamp int64
	ctx                context.Context
	cancel             context.CancelFunc
	connected          chan struct{} // channel closed when connection is up
	// autoDiscoverable enables creating nodes on NBIRTH
	autoDiscoverable bool
}

// NewSparkplugClient creates a new SparkplugClient
func NewSparkplugClient(
	brokerURL string,
	clientID string,
	username string,
	password string,
	groupID string,
	edgeNodeID string,
	hostAppID string,
	nodeRepository ports.NodeRepository,
	deviceRepository ports.DeviceRepository,
	metricRepository ports.MetricRepository,
	metricsPublisher ports.MetricsPublisher,
	autoDiscoverable bool,
) (*SparkplugClient, error) {
	parsedURL, err := url.Parse(brokerURL)
	if err != nil {
		return nil, fmt.Errorf("invalid broker URL: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())

	c := &SparkplugClient{
		brokerURL:        parsedURL,
		clientID:         clientID,
		username:         username,
		password:         password,
		groupID:          groupID,
		edgeNodeID:       edgeNodeID,
		hostAppID:        hostAppID,
		nodeRepository:   nodeRepository,
		deviceRepository: deviceRepository,
		metricRepository: metricRepository,
		metricsPublisher: metricsPublisher,
		qos:              1,
		lastSeq:          make(map[string]uint64),
		router:           paho.NewStandardRouter(),
		ctx:              ctx,
		cancel:           cancel,
		connected:        make(chan struct{}), // init channel
		autoDiscoverable: autoDiscoverable,
	}

	c.router.RegisterHandler(fmt.Sprintf("%s/#", TopicPrefix), c.messageHandler)
	c.router.RegisterHandler(fmt.Sprintf("%s/STATE/%s", TopicPrefix, c.hostAppID), c.stateMessageHandler)

	return c, nil
}

// Connected returns a channel that is closed when the MQTT connection is established
func (c *SparkplugClient) Connected() <-chan struct{} {
	return c.connected
}

// Connect establishes a connection to the MQTT broker using autopaho
func (c *SparkplugClient) Connect() error {
	stateTopic := fmt.Sprintf("%s/STATE/%s", TopicPrefix, c.hostAppID)

	c.mu.Lock()
	c.currentLWTimestamp = time.Now().UnixMilli()
	c.mu.Unlock()

	deathPayload := StatePayload{
		Online:    false,
		Timestamp: c.currentLWTimestamp,
	}
	deathPayloadBytes, err := json.Marshal(deathPayload)
	if err != nil {
		log.Printf("CRITICAL: Failed to marshal death certificate payload for LWT: %v", err)
		return fmt.Errorf("failed to marshal death certificate payload: %w", err)
	}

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
		WillMessage:                   &paho.WillMessage{Topic: stateTopic, Payload: deathPayloadBytes, QoS: c.qos, Retain: true},
		WillProperties:                &paho.WillProperties{ContentType: "application/json; charset=utf-8"},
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

	log.Printf("MQTT connection manager initiated for %s, connecting...", c.clientID)
	return nil
}

// Disconnect disconnects from the MQTT broker
func (c *SparkplugClient) Disconnect() error {
	if c.cm == nil {
		log.Printf("MQTT client for %s already disconnected or not initialized.", c.clientID)
		return nil
	}

	c.mu.Lock()
	c.currentLWTimestamp = time.Now().UnixMilli()
	c.mu.Unlock()

	c.publishStateMessage(false, c.currentLWTimestamp)

	c.cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := c.cm.Disconnect(shutdownCtx); err != nil {
		log.Printf("Error disconnecting connection manager: %v", err)
	}

	c.cm = nil
	log.Printf("Disconnected MQTT client for %s", c.clientID)
	return nil
}

// onConnectionUp is called by autopaho when the connection is established
func (c *SparkplugClient) onConnectionUp(cm *autopaho.ConnectionManager, connAck *paho.Connack) {
	log.Println("onConnectionUp handler triggered: Connected to MQTT broker")

	// signal connection ready only once
	select {
	case <-c.connected:
		log.Printf("Connection already established for %s", c.clientID)
		return
	default:
		close(c.connected)
	}

	// Subscribe to the host's STATE topic
	stateTopic := fmt.Sprintf("%s/STATE/%s", TopicPrefix, c.hostAppID)
	if _, err := c.cm.Subscribe(c.ctx, &paho.Subscribe{
		Subscriptions: []paho.SubscribeOptions{
			{Topic: stateTopic, QoS: 1},
		},
	}); err != nil {
		log.Printf("Error subscribing to topic %s: %v", stateTopic, err)
		return
	}
	log.Printf("Subscribed to topic %s", stateTopic)

	// Subscribe to all other sparkplug topics
	if _, err := c.cm.Subscribe(c.ctx, &paho.Subscribe{
		Subscriptions: []paho.SubscribeOptions{
			{Topic: fmt.Sprintf("%s/#", TopicPrefix), QoS: 0},
		},
	}); err != nil {
		log.Printf("Error subscribing to sparkplug topics: %v", err)
		return
	}
	log.Printf("Subscribed to all sparkplug topics")

	c.publishStateMessage(true, c.currentLWTimestamp)
}

func (c *SparkplugClient) publishStateMessage(online bool, timestamp int64) {
	stateTopic := fmt.Sprintf("%s/STATE/%s", TopicPrefix, c.hostAppID)
	statePayload := StatePayload{
		Online:    online,
		Timestamp: timestamp,
	}
	statePayloadBytes, err := json.Marshal(statePayload)
	if err != nil {
		log.Printf("CRITICAL: Error marshalling state certificate payload: %v. State message will not be published.", err)
		return
	}

	pubCtx, pubCancel := context.WithTimeout(c.ctx, 5*time.Second)
	defer pubCancel()

	pr, err := c.cm.Publish(pubCtx, &paho.Publish{
		Topic:   stateTopic,
		Payload: statePayloadBytes,
		QoS:     1,
		Retain:  true,
	})

	if err != nil {
		log.Printf("Error publishing State Certificate to %s: %v", stateTopic, err)
	} else if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != 16 {
		log.Printf("Error publishing State Certificate to %s, reason code: %d", stateTopic, pr.ReasonCode)
	} else {
		log.Printf("Published State Certificate to %s: %s", stateTopic, string(statePayloadBytes))
	}
}

// stateMessageHandler handles messages received on the host's STATE topic
func (c *SparkplugClient) stateMessageHandler(publish *paho.Publish) {
	statePayload := &StatePayload{}
	if err := json.Unmarshal(publish.Payload, statePayload); err != nil {
		log.Printf("Error extracting state payload: %v", err)
		return
	}
	log.Printf("Received state payload: %+v", statePayload)
	if !statePayload.Online {
		log.Printf("Device is offline, handling accordingly...")
		c.publishStateMessage(true, c.currentLWTimestamp)
		log.Printf("State message published with online status: %v and timestamp: %d", true, c.currentLWTimestamp)
	} else {
		log.Printf("Device is online, no action needed.")
	}

}

// messageHandler processes incoming MQTT messages
func (c *SparkplugClient) messageHandler(publish *paho.Publish) {
	topic := publish.Topic
	payload := publish.Payload

	if !strings.HasPrefix(topic, TopicPrefix+"/") {
		log.Printf("Ignoring message on unexpected topic: %s", topic)
		return
	}

	parts := strings.Split(topic, "/")
	if len(parts) == 3 && parts[1] == "STATE" {
		return
	}

	if len(parts) < 4 {
		log.Printf("Invalid Sparkplug topic format: %s", topic)
		return
	}

	groupID := parts[1]
	messageTypeStr := parts[2]
	nodeID := parts[3]
	var deviceID string
	if len(parts) > 4 {
		deviceID = parts[4]
	}

	messageType := MessageType(messageTypeStr)

	protoPayload := &protobuf.Payload{}
	var metrics []ports.MetricPayload

	if err := proto.Unmarshal(payload, protoPayload); err == nil {
		var seq uint64
		if protoPayload.Seq != nil {
			seq = *protoPayload.Seq
		}
		log.Printf("Received protobuf payload on topic %s seq:%d with %d metrics", topic, seq, len(protoPayload.Metrics))
		if protoPayload.Seq != nil {
			seq := *protoPayload.Seq
			c.mu.Lock()
			last, known := c.lastSeq[topic]

			// Validate sequence number (0-255 with wrap-around)
			// NBIRTH always resets sequence.
			// If not known (first message), accept it.
			isValid := true
			if messageType == NBIRTH {
				isValid = true
			} else if !known {
				isValid = true
			} else {
				if seq == last {
					isValid = false // Duplicate
				} else if seq < last {
					// Check for wrap-around (e.g. last=255, seq=0)
					// If difference is large (e.g. > 128), it's likely a wrap-around (new)
					// If difference is small, it's an old message
					if last-seq < 128 {
						isValid = false
					}
				}
			}

			if !isValid {
				log.Printf("Ignoring out-of-order or duplicate message for topic %s seq %d (last %d)", topic, seq, last)
				c.mu.Unlock()
				return
			}
			c.lastSeq[topic] = seq
			c.mu.Unlock()
		}
		domainMetrics, err := protobuf.ExtractDomainMetrics(protoPayload, groupID, nodeID, deviceID)
		if err != nil {
			log.Printf("Error extracting metrics from protobuf payload: %v", err)
			return
		}
		metrics = make([]ports.MetricPayload, len(domainMetrics))
		for i, m := range domainMetrics {
			metrics[i] = ports.MetricPayload{
				Name:      m.Name,
				DataType:  string(m.DataType),
				Value:     m.Value,
				Timestamp: m.Timestamp.UnixMilli(),
			}
		}
	} else {
		var payloadMessage PayloadMessage
		if err := json.Unmarshal(payload, &payloadMessage); err != nil {
			log.Printf("Error parsing payload (neither protobuf nor JSON): %v", err)
			return
		}
		metrics = payloadMessage.Metrics
	}

	switch messageType {
	case NBIRTH:
		err := c.HandleNodeBirth(groupID, nodeID)
		if err != nil {
			log.Printf("Error handling node birth: %v", err)
		}
	case NDEATH:
		err := c.HandleNodeDeath(groupID, nodeID)
		if err != nil {
			log.Printf("Error handling node death: %v", err)
		}
	case DBIRTH:
		err := c.HandleDeviceBirth(groupID, nodeID, deviceID)
		if err != nil {
			log.Printf("Error handling device birth: %v", err)
		}
		c.processMetrics(groupID, nodeID, deviceID, metrics)
	case DDEATH:
		err := c.HandleDeviceDeath(groupID, nodeID, deviceID)
		if err != nil {
			log.Printf("Error handling device death: %v", err)
		}
	case DDATA:
		c.processMetrics(groupID, nodeID, deviceID, metrics)
	case NCMD, DCMD:
		// Host application ignores its own commands or commands from other hosts
		log.Printf("Ignoring command message %s on topic %s", messageType, topic)
	default:
		if messageType != "STATE" {
			log.Printf("Unknown or unhandled message type: %s on topic %s", messageType, topic)
		}
	}
}

// HandleNodeBirth handles a node birth event
func (c *SparkplugClient) HandleNodeBirth(groupID, nodeID string) error {
	node, err := c.nodeRepository.FindByGroupAndNodeID(groupID, nodeID)
	if err != nil {
		if !c.autoDiscoverable {
			// Skip unknown nodes when auto-discovery disabled
			return nil
		}
		node = domain.NewNode(groupID, nodeID)
	}

	node.UpdateStatus(domain.NodeStatusOnline)
	if err := c.nodeRepository.Save(node); err != nil {
		return err
	}

	if err := c.metricsPublisher.PublishNodeUpdate(node); err != nil {
		return err
	}

	return nil
}

// HandleNodeDeath handles a node death event
func (c *SparkplugClient) HandleNodeDeath(groupID, nodeID string) error {
	node, err := c.nodeRepository.FindByGroupAndNodeID(groupID, nodeID)
	if err != nil {
		return err
	}

	node.UpdateStatus(domain.NodeStatusOffline)
	if err := c.nodeRepository.Save(node); err != nil {
		return err
	}

	devices, err := c.deviceRepository.FindByNodeID(node.ID)
	if err != nil {
		return err
	}

	for _, device := range devices {
		device.UpdateStatus(domain.DeviceStatusOffline)
		if err := c.deviceRepository.Save(device); err != nil {
			return err
		}
		if err := c.metricsPublisher.PublishDeviceUpdate(device); err != nil {
			return err
		}
	}

	metrics, err := c.metricRepository.FindByNodeID(nodeID)
	if err != nil {
		return err
	}
	for _, m := range metrics {
		m.UpdateQuality(domain.MetricQualityStale)
		if err := c.metricRepository.Save(m); err != nil {
			return err
		}
		if err := c.metricsPublisher.PublishMetricUpdate(m); err != nil {
			return err
		}
	}

	return c.metricsPublisher.PublishNodeUpdate(node)
}

// HandleDeviceBirth handles a device birth event
func (c *SparkplugClient) HandleDeviceBirth(groupID, nodeID, deviceID string) error {
	node, err := c.nodeRepository.FindByGroupAndNodeID(groupID, nodeID)
	if err != nil {
		node = domain.NewNode(groupID, nodeID)
		node.UpdateStatus(domain.NodeStatusOnline)
		if err := c.nodeRepository.Save(node); err != nil {
			return err
		}
		log.Printf("Device %s has been successfully registered.", deviceID)
	}

	device, err := c.deviceRepository.FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID)
	if err != nil {
		device = domain.NewDevice(groupID, nodeID, deviceID)
	}

	device.UpdateStatus(domain.DeviceStatusOnline)
	if err := c.deviceRepository.Save(device); err != nil {
		return err
	}
	log.Printf("Device %s has come online in node %s of group %s", deviceID, nodeID, groupID)

	node.AddDevice(device.ID)
	if err := c.nodeRepository.Save(node); err != nil {
		return err
	}
	log.Printf("Node %s has been updated with device %s", nodeID, deviceID)

	if err := c.metricsPublisher.PublishDeviceUpdate(device); err != nil {
		return err
	}

	return nil
}

// HandleDeviceDeath handles a device death event
func (c *SparkplugClient) HandleDeviceDeath(groupID, nodeID, deviceID string) error {
	device, err := c.deviceRepository.FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID)
	if err != nil {
		return err
	}

	device.UpdateStatus(domain.DeviceStatusOffline)
	if err := c.deviceRepository.Save(device); err != nil {
		return err
	}

	return c.metricsPublisher.PublishDeviceUpdate(device)
}

// HandleMetricUpdate handles a metric update
func (c *SparkplugClient) HandleMetricUpdate(groupID, nodeID, deviceID, name string, dataType domain.MetricDataType, value any) error {
	device, err := c.deviceRepository.FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID)
	if err != nil {
		return err
	}

	metric, err := c.metricRepository.FindByName(device.ID, name)
	if err != nil {
		metric = domain.NewMetric(groupID, nodeID, deviceID, name, dataType, value)
		device.AddMetric(metric.ID)
		if err := c.deviceRepository.Save(device); err != nil {
			return err
		}
	} else {
		metric.UpdateValue(value)
	}

	if err := c.metricRepository.Save(metric); err != nil {
		return err
	}

	return c.metricsPublisher.PublishMetricUpdate(metric)
}

// processMetrics processes metrics from a DDATA message
func (c *SparkplugClient) processMetrics(groupID, nodeID, deviceID string, metrics []ports.MetricPayload) {
	// Check if device exists before processing metrics to avoid multiple errors and request rebirth if needed
	if deviceID != "" {
		_, err := c.deviceRepository.FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID)
		if err != nil {
			log.Printf("Device %s/%s/%s not found during DDATA processing", groupID, nodeID, deviceID)
			if c.autoDiscoverable {
				log.Printf("Auto-discovery enabled. Requesting Node Rebirth for %s/%s to discover device", groupID, nodeID)
				if err := c.SendNodeRebirthCommand(groupID, nodeID); err != nil {
					log.Printf("Failed to send Node Rebirth command: %v", err)
				}
			}
			return
		}
	}

	for _, metricPayload := range metrics {
		dataType := mapDataType(metricPayload.DataType)
		err := c.HandleMetricUpdate(
			groupID,
			nodeID,
			deviceID,
			metricPayload.Name,
			dataType,
			metricPayload.Value,
		)
		if err != nil {
			log.Printf("Error handling metric update: %v", err)
		}
	}
}

// mapDataType maps the string data type to the domain MetricDataType
func mapDataType(dataType string) domain.MetricDataType {
	switch dataType {
	case "Int8":
		return domain.MetricDataTypeInt8
	case "Int16":
		return domain.MetricDataTypeInt16
	case "Int32":
		return domain.MetricDataTypeInt32
	case "Int64":
		return domain.MetricDataTypeInt64
	case "UInt8":
		return domain.MetricDataTypeUInt8
	case "UInt16":
		return domain.MetricDataTypeUInt16
	case "UInt32":
		return domain.MetricDataTypeUInt32
	case "UInt64":
		return domain.MetricDataTypeUInt64
	case "Float":
		return domain.MetricDataTypeFloat
	case "Double":
		return domain.MetricDataTypeDouble
	case "Boolean":
		return domain.MetricDataTypeBoolean
	case "String":
		return domain.MetricDataTypeString
	case "Bytes":
		return domain.MetricDataTypeBytes
	default:
		return domain.MetricDataTypeUnknown
	}
}

// SendNodeCommand sends a command to a node using the connection manager
func (c *SparkplugClient) SendNodeCommand(groupID, nodeID string, metrics []ports.MetricPayload) error {
	if c.cm == nil {
		return fmt.Errorf("MQTT client is not connected")
	}

	node, err := c.nodeRepository.FindByGroupAndNodeID(groupID, nodeID)
	if err != nil {
		return fmt.Errorf("node not found: %w", err)
	}

	if node.Status != domain.NodeStatusOnline {
		return fmt.Errorf("node %s/%s is not online, current status: %s", groupID, nodeID, node.Status)
	}

	topic := fmt.Sprintf("%s/%s/%s/%s", TopicPrefix, groupID, NCMD, nodeID)

	payload, err := protobuf.CreateSparkplugPayload(metrics)
	if err != nil {
		return fmt.Errorf("error creating protobuf payload: %w", err)
	}

	payloadBytes, err := proto.Marshal(payload)
	if err != nil {
		return fmt.Errorf("error serializing protobuf command payload: %w", err)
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
		c.metricsPublisher.PublishCommandResult(false, fmt.Sprintf("Failed to send command to node %s/%s: %v", groupID, nodeID, err))
		return err
	} else if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != 16 {
		msg := fmt.Sprintf("Failed to send command to node %s/%s, reason code: %d", groupID, nodeID, pr.ReasonCode)
		c.metricsPublisher.PublishCommandResult(false, msg)
		return errors.New(msg)
	}

	log.Printf("Sent command to node %s/%s with %d metrics using protobuf", groupID, nodeID, len(metrics))
	c.metricsPublisher.PublishCommandResult(true, fmt.Sprintf("Command sent successfully to node %s/%s", groupID, nodeID))
	return nil
}

// SendDeviceCommand sends a command to a device using the connection manager
func (c *SparkplugClient) SendDeviceCommand(groupID, nodeID, deviceID string, metrics []ports.MetricPayload) error {
	if c.cm == nil {
		return fmt.Errorf("MQTT client is not connected")
	}

	node, err := c.nodeRepository.FindByGroupAndNodeID(groupID, nodeID)
	if err != nil {
		return fmt.Errorf("node not found: %w", err)
	}

	if node.Status != domain.NodeStatusOnline {
		return fmt.Errorf("node %s/%s is not online, current status: %s", groupID, nodeID, node.Status)
	}

	device, err := c.deviceRepository.FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID)
	if err != nil {
		return fmt.Errorf("device not found: %w", err)
	}

	if device.Status != domain.DeviceStatusOnline {
		return fmt.Errorf("device %s/%s/%s is not online, current status: %s", groupID, nodeID, deviceID, device.Status)
	}

	topic := fmt.Sprintf("%s/%s/%s/%s/%s", TopicPrefix, groupID, DCMD, nodeID, deviceID)

	payload, err := protobuf.CreateSparkplugPayload(metrics)
	if err != nil {
		return fmt.Errorf("error creating protobuf payload: %w", err)
	}

	payloadBytes, err := proto.Marshal(payload)
	if err != nil {
		return fmt.Errorf("error serializing protobuf command payload: %w", err)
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
		c.metricsPublisher.PublishCommandResult(false, fmt.Sprintf("Failed to send command to device %s/%s/%s: %v", groupID, nodeID, deviceID, err))
	} else if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != 16 {
		msg := fmt.Sprintf("Failed to send command to device %s/%s/%s, reason code: %d", groupID, nodeID, deviceID, pr.ReasonCode)
		c.metricsPublisher.PublishCommandResult(false, msg)
		return errors.New(msg)
	}

	log.Printf("Sent command to device %s/%s/%s with %d metrics using protobuf", groupID, nodeID, deviceID, len(metrics))
	c.metricsPublisher.PublishCommandResult(true, fmt.Sprintf("Command sent successfully to device %s/%s/%s", groupID, nodeID, deviceID))
	return nil
}

// SendDeviceRebirthCommand sends a rebirth command to a device using the connection manager
func (c *SparkplugClient) SendDeviceRebirthCommand(groupID, nodeID, deviceID string) error {
	if c.cm == nil {
		return fmt.Errorf("MQTT client is not connected")
	}

	_, err := c.deviceRepository.FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID)
	if err != nil {
		return fmt.Errorf("device not found: %w", err)
	}

	topic := fmt.Sprintf("%s/%s/%s/%s/%s", TopicPrefix, groupID, DCMD, nodeID, deviceID)

	metrics := []ports.MetricPayload{
		{
			Name:      "Device Control/Rebirth",
			DataType:  "Boolean",
			Value:     true,
			Timestamp: time.Now().UnixMilli(),
		},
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
	})

	if err != nil {
		c.metricsPublisher.PublishCommandResult(false, fmt.Sprintf("Failed to send rebirth command to device %s/%s/%s: %v", groupID, nodeID, deviceID, err))
	} else if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != 16 {
		msg := fmt.Sprintf("Failed to send rebirth command to device %s/%s/%s, reason code: %d", groupID, nodeID, deviceID, pr.ReasonCode)
		c.metricsPublisher.PublishCommandResult(false, msg)
		return errors.New(msg)
	}

	log.Printf("Sent rebirth command to device %s/%s/%s using protobuf", groupID, nodeID, deviceID)
	c.metricsPublisher.PublishCommandResult(true, fmt.Sprintf("Rebirth command sent successfully to device %s/%s/%s", groupID, nodeID, deviceID))
	return nil
}

// SendNodeRebirthCommand sends a rebirth command to a node using the connection manager
func (c *SparkplugClient) SendNodeRebirthCommand(groupID, nodeID string) error {
	if c.cm == nil {
		return fmt.Errorf("MQTT client is not connected")
	}

	topic := fmt.Sprintf("%s/%s/%s/%s", TopicPrefix, groupID, NCMD, nodeID)

	metrics := []ports.MetricPayload{
		{
			Name:      "Node Control/Rebirth",
			DataType:  "Boolean",
			Value:     true,
			Timestamp: time.Now().UnixMilli(),
		},
	}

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
	})

	if err != nil {
		c.metricsPublisher.PublishCommandResult(false, fmt.Sprintf("Failed to send rebirth command to node %s/%s: %v", groupID, nodeID, err))
	} else if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != 16 {
		msg := fmt.Sprintf("Failed to send rebirth command to node %s/%s, reason code: %d", groupID, nodeID, pr.ReasonCode)
		c.metricsPublisher.PublishCommandResult(false, msg)
		return errors.New(msg)
	}

	log.Printf("Sent rebirth command to node %s/%s using protobuf", groupID, nodeID)
	c.metricsPublisher.PublishCommandResult(true, fmt.Sprintf("Rebirth command sent successfully to node %s/%s", groupID, nodeID))
	return nil
}
