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

// SparkplugClient implements the SparkplugService interface: the Sparkplug
// 3.0 Primary Host Application side of the MQTT connection.
type SparkplugClient struct {
	ports.Sealed
	cm               *autopaho.ConnectionManager
	router           *paho.StandardRouter
	brokerURL        *url.URL
	clientID         string
	username         string // MQTT username
	password         string // MQTT password
	hostAppID        string
	nodeRepository   ports.NodeRepository
	deviceRepository ports.DeviceRepository
	metricRepository ports.MetricRepository
	metricsPublisher ports.MetricsPublisher
	qos              byte
	groupID          string
	edgeNodeID       string
	ctx              context.Context
	cancel           context.CancelFunc
	connected        chan struct{} // closed when the first connection is up
	// autoDiscoverable enables creating nodes on NBIRTH
	autoDiscoverable bool
	// rebirthInterval is the minimum time between two rebirth requests
	// sent automatically to the same Edge Node.
	rebirthInterval time.Duration

	mu           sync.Mutex // guards the fields below
	stateTS      int64      // timestamp of the STATE will of the current connection
	online       bool
	shuttingDown bool
	sessions     map[nodeKey]*nodeSession
	lastRebirth  map[nodeKey]time.Time
	metricIndex  map[metricKey]*domain.Metric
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
		router:           paho.NewStandardRouter(),
		ctx:              ctx,
		cancel:           cancel,
		connected:        make(chan struct{}),
		autoDiscoverable: autoDiscoverable,
		rebirthInterval:  5 * time.Second,
		sessions:         make(map[nodeKey]*nodeSession),
		lastRebirth:      make(map[nodeKey]time.Time),
		metricIndex:      make(map[metricKey]*domain.Metric),
	}

	c.router.RegisterHandler(fmt.Sprintf("%s/#", TopicPrefix), c.messageHandler)
	c.router.RegisterHandler(c.stateTopic(), c.stateMessageHandler)

	return c, nil
}

// SetRebirthInterval sets the minimum time between automatic rebirth
// requests to the same Edge Node (default 5s).
func (c *SparkplugClient) SetRebirthInterval(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rebirthInterval = d
}

func (c *SparkplugClient) stateTopic() string {
	return fmt.Sprintf("%s/STATE/%s", TopicPrefix, c.hostAppID)
}

// Connected returns a channel that is closed when the MQTT connection is established
func (c *SparkplugClient) Connected() <-chan struct{} {
	return c.connected
}

// IsOnline reports whether the MQTT connection is currently up.
func (c *SparkplugClient) IsOnline() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.online
}

// Connect starts the connection manager. Every (re)connection gets a new
// STATE will timestamp, and the STATE birth published after it carries the
// same timestamp, as Sparkplug 3.0 requires.
func (c *SparkplugClient) Connect() error {
	cliCfg := autopaho.ClientConfig{
		ServerUrls:                    []*url.URL{c.brokerURL},
		KeepAlive:                     20,
		ConnectRetryDelay:             5 * time.Second,
		ConnectTimeout:                5 * time.Second,
		OnConnectionUp:                c.onConnectionUp,
		OnConnectionDown:              c.onConnectionDown,
		OnConnectError:                func(err error) { log.Printf("Error connecting to MQTT broker: %s", err) },
		SessionExpiryInterval:         0,
		CleanStartOnInitialConnection: true,
		ConnectUsername:               c.username,
		ConnectPassword:               []byte(c.password),
		ConnectPacketBuilder:          c.buildConnectPacket,
		ClientConfig: paho.ClientConfig{
			ClientID: c.clientID,
			OnPublishReceived: []func(paho.PublishReceived) (bool, error){
				func(p paho.PublishReceived) (bool, error) {
					c.router.Route(p.Packet.Packet())
					return true, nil
				},
			},
		},
	}

	cm, err := autopaho.NewConnection(c.ctx, cliCfg)
	if err != nil {
		return fmt.Errorf("failed to create connection manager: %w", err)
	}
	c.mu.Lock()
	if c.cm == nil { // onConnectionUp may already have set it
		c.cm = cm
	}
	c.mu.Unlock()

	log.Printf("MQTT connection manager initiated for %s, connecting...", c.clientID)
	return nil
}

// buildConnectPacket installs the STATE death certificate (will) with a new
// timestamp for each connection attempt.
func (c *SparkplugClient) buildConnectPacket(cp *paho.Connect, _ *url.URL) (*paho.Connect, error) {
	ts := time.Now().UnixMilli()
	c.mu.Lock()
	if ts <= c.stateTS {
		ts = c.stateTS + 1
	}
	c.stateTS = ts
	c.mu.Unlock()

	payload, err := json.Marshal(StatePayload{Online: false, Timestamp: ts})
	if err != nil {
		return nil, err
	}
	cp.CleanStart = true
	cp.WillMessage = &paho.WillMessage{Topic: c.stateTopic(), Payload: payload, QoS: 1, Retain: true}
	cp.WillProperties = &paho.WillProperties{ContentType: "application/json; charset=utf-8"}
	return cp, nil
}

// Disconnect publishes the STATE death certificate and disconnects.
func (c *SparkplugClient) Disconnect() error {
	cm := c.connMgr()
	if cm == nil {
		return nil
	}

	c.mu.Lock()
	c.shuttingDown = true
	ts := c.stateTS
	online := c.online
	c.mu.Unlock()

	if online {
		c.publishStateMessage(false, ts)
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := cm.Disconnect(shutdownCtx); err != nil {
		log.Printf("Error disconnecting connection manager: %v", err)
	}
	c.cancel()

	c.mu.Lock()
	c.cm = nil
	c.mu.Unlock()
	log.Printf("Disconnected MQTT client for %s", c.clientID)
	return nil
}

// onConnectionUp runs on every (re)connection: the subscriptions and the
// STATE birth are renewed each time (the session is clean).
func (c *SparkplugClient) onConnectionUp(cm *autopaho.ConnectionManager, _ *paho.Connack) {
	c.mu.Lock()
	c.cm = cm // Connect may not have stored it yet
	c.online = true
	ts := c.stateTS
	c.mu.Unlock()
	log.Printf("Host: connected to MQTT broker")

	// OnConnectionUp must not block the connection manager.
	go func() {
		ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
		defer cancel()
		// Sparkplug 3.0: subscribe to the own STATE topic and the namespace
		// before publishing the STATE birth.
		if _, err := cm.Subscribe(ctx, &paho.Subscribe{
			Subscriptions: []paho.SubscribeOptions{
				{Topic: c.stateTopic(), QoS: 1},
				{Topic: fmt.Sprintf("%s/#", TopicPrefix), QoS: 1},
			},
		}); err != nil {
			log.Printf("Host: error subscribing: %v", err)
			return
		}
		c.publishStateMessage(true, ts)

		select {
		case <-c.connected:
		default:
			close(c.connected)
		}
	}()
}

func (c *SparkplugClient) onConnectionDown() bool {
	c.mu.Lock()
	c.online = false
	c.mu.Unlock()
	log.Printf("Host: connection to MQTT broker lost")
	return true
}

func (c *SparkplugClient) publishStateMessage(online bool, timestamp int64) {
	statePayloadBytes, err := json.Marshal(StatePayload{Online: online, Timestamp: timestamp})
	if err != nil {
		log.Printf("Error marshalling STATE payload: %v", err)
		return
	}

	cm := c.connMgr()
	if cm == nil {
		log.Printf("Error publishing STATE to %s: not connected", c.stateTopic())
		return
	}
	pubCtx, pubCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer pubCancel()

	pr, err := cm.Publish(pubCtx, &paho.Publish{
		Topic:   c.stateTopic(),
		Payload: statePayloadBytes,
		QoS:     1,
		Retain:  true,
	})

	if err != nil {
		log.Printf("Error publishing STATE to %s: %v", c.stateTopic(), err)
	} else if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != 16 {
		log.Printf("Error publishing STATE to %s, reason code: %d", c.stateTopic(), pr.ReasonCode)
	} else {
		log.Printf("Published STATE to %s: %s", c.stateTopic(), string(statePayloadBytes))
	}
}

// stateMessageHandler handles messages on the host's own STATE topic. If
// another party (e.g. a stale retained will) declares this host offline
// while it is connected, the STATE birth is published again.
func (c *SparkplugClient) stateMessageHandler(publish *paho.Publish) {
	var state StatePayload
	if err := json.Unmarshal(publish.Payload, &state); err != nil {
		log.Printf("Host: invalid STATE payload: %v", err)
		return
	}
	c.mu.Lock()
	ts, online, shuttingDown := c.stateTS, c.online, c.shuttingDown
	c.mu.Unlock()
	if !state.Online && online && !shuttingDown {
		if state.Timestamp == ts {
			// The broker published this session's own will: the connection
			// is going down, and onConnectionUp publishes a new STATE birth.
			log.Printf("Host: broker published this session's STATE will; awaiting reconnection")
			return
		}
		log.Printf("Host: own STATE reported offline (timestamp %d); republishing STATE birth", state.Timestamp)
		go c.publishStateMessage(true, ts)
	}
}

// messageHandler decodes Sparkplug messages and hands them to the session
// logic in host_session.go.
func (c *SparkplugClient) messageHandler(publish *paho.Publish) {
	topic := publish.Topic
	parts := strings.Split(topic, "/")
	if len(parts) < 2 || parts[0] != TopicPrefix || parts[1] == "STATE" {
		return
	}
	if len(parts) < 4 || len(parts) > 5 {
		log.Printf("Invalid Sparkplug topic format: %s", topic)
		return
	}

	msg := inbound{group: parts[1], msgType: MessageType(parts[2]), node: parts[3]}
	if len(parts) == 5 {
		msg.device = parts[4]
	}
	switch msg.msgType {
	case NCMD, DCMD:
		return // commands are for Edge Nodes
	case NBIRTH, NDEATH, NDATA, DBIRTH, DDEATH, DDATA:
	default:
		log.Printf("Unknown Sparkplug message type %s on %s", msg.msgType, topic)
		return
	}

	protoPayload := &protobuf.Payload{}
	if err := proto.Unmarshal(publish.Payload, protoPayload); err == nil {
		msg.seq = protoPayload.Seq
		msg.timestamp = int64(protoPayload.GetTimestamp())
		msg.metrics = protobuf.DecodeMetrics(protoPayload)
	} else {
		// JSON fallback (non-standard publishers).
		var payloadMessage PayloadMessage
		if err := json.Unmarshal(publish.Payload, &payloadMessage); err != nil {
			log.Printf("Error parsing payload on %s (neither protobuf nor JSON): %v", topic, err)
			return
		}
		msg.timestamp = payloadMessage.Timestamp
		for _, m := range payloadMessage.Metrics {
			msg.metrics = append(msg.metrics, protobuf.DecodedMetric{
				Name:         m.Name,
				Alias:        m.Alias,
				DataType:     domain.ParseMetricDataType(m.DataType),
				Value:        m.Value,
				Timestamp:    m.Timestamp,
				IsHistorical: m.IsHistorical,
				IsNull:       m.Value == nil,
			})
		}
	}

	c.handleInbound(msg)
}

// HandleNodeBirth marks a node online (without session data; used by
// callers outside the MQTT path).
func (c *SparkplugClient) HandleNodeBirth(groupID, nodeID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	node, err := c.nodeRepository.FindByGroupAndNodeID(groupID, nodeID)
	if err != nil {
		if !c.autoDiscoverable {
			return nil
		}
		node = domain.NewNode(groupID, nodeID)
	}
	node.UpdateStatus(domain.NodeStatusOnline)
	if err := c.nodeRepository.Save(node); err != nil {
		return err
	}
	return c.metricsPublisher.PublishNodeUpdate(node)
}

// HandleNodeDeath marks a node, its devices and metrics offline/stale.
func (c *SparkplugClient) HandleNodeDeath(groupID, nodeID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sessions, nodeKey{groupID, nodeID})
	return c.markNodeOffline(groupID, nodeID)
}

// HandleDeviceBirth marks a device online.
func (c *SparkplugClient) HandleDeviceBirth(groupID, nodeID, deviceID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	node, err := c.nodeRepository.FindByGroupAndNodeID(groupID, nodeID)
	if err != nil {
		node = domain.NewNode(groupID, nodeID)
		node.UpdateStatus(domain.NodeStatusOnline)
	}
	device, err := c.deviceRepository.FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID)
	if err != nil {
		device = domain.NewDevice(groupID, nodeID, deviceID)
	}
	device.UpdateStatus(domain.DeviceStatusOnline)
	if err := c.deviceRepository.Save(device); err != nil {
		return err
	}
	node.AddDevice(device.ID)
	if err := c.nodeRepository.Save(node); err != nil {
		return err
	}
	return c.metricsPublisher.PublishDeviceUpdate(device)
}

// HandleDeviceDeath marks a device offline and its metrics stale.
func (c *SparkplugClient) HandleDeviceDeath(groupID, nodeID, deviceID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.markDeviceOffline(groupID, nodeID, deviceID)
}

// HandleMetricUpdate stores a current value for a device metric.
func (c *SparkplugClient) HandleMetricUpdate(groupID, nodeID, deviceID, name string, dataType domain.MetricDataType, value any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	device, err := c.deviceRepository.FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID)
	if err != nil {
		return err
	}
	k := metricKey{groupID, nodeID, deviceID, name}
	metric := c.lookupMetric(k)
	if metric == nil {
		metric = domain.NewMetric(groupID, nodeID, deviceID, name, dataType, value)
		c.metricIndex[k] = metric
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
	return c.metricsPublisher.PublishMetricUpdate(metric.Clone())
}

// SendNodeCommand sends a command to a node using the connection manager
func (c *SparkplugClient) SendNodeCommand(groupID, nodeID string, metrics []ports.MetricPayload) error {
	cm := c.connMgr()
	if cm == nil {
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
	pr, err := cm.Publish(pubCtx, &paho.Publish{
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
	cm := c.connMgr()
	if cm == nil {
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
	pr, err := cm.Publish(pubCtx, &paho.Publish{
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
	cm := c.connMgr()
	if cm == nil {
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
	pr, err := cm.Publish(pubCtx, &paho.Publish{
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
	cm := c.connMgr()
	if cm == nil {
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
	pr, err := cm.Publish(pubCtx, &paho.Publish{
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

// connMgr returns the connection manager. It is set by Connect or by the
// first onConnectionUp, whichever runs first, and cleared by Disconnect.
func (c *SparkplugClient) connMgr() *autopaho.ConnectionManager {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cm
}
