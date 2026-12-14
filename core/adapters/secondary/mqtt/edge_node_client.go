package mqtt

import (
	"context"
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

// ErrNotConnected is returned by publish operations while the MQTT
// connection is down.
var ErrNotConnected = errors.New("MQTT client is not connected")

// Well-known Sparkplug metric names.
const (
	MetricBdSeq             = "bdSeq"
	MetricNodeRebirth       = "Node Control/Rebirth"
	MetricDeviceRebirth     = "Device Control/Rebirth"
	publishTimeout          = 5 * time.Second
	reasonCodeNoSubscribers = 16
)

// BirthReason tells a birth handler why a birth sequence is needed.
type BirthReason string

const (
	// BirthOnConnect is used after every (re)connection to the broker.
	BirthOnConnect BirthReason = "connect"
	// BirthOnRebirth is used when a host sent Node Control/Rebirth.
	BirthOnRebirth BirthReason = "rebirth"
)

type seqMode int

const (
	seqNone seqMode = iota
	seqReset
	seqNext
)

// EdgeNodeClient is the MQTT transport of a Sparkplug B Edge Node.
//
// It owns the per-session protocol counters: bdSeq increases with every
// CONNECT and is shared by the NDEATH will, the NBIRTH and a graceful NDEATH;
// seq restarts at 0 with every NBIRTH and increases by one (mod 256) with
// every DBIRTH, DDATA, DDEATH and NDATA. Publications are serialized so the
// seq order on the wire is the publication order.
//
// By default the client publishes NBIRTH and the DBIRTH of every device it
// has seen when a connection comes up or a Rebirth is requested. Callers
// that need to control the birth sequence (e.g. to block data until every
// device is announced) register a birth handler with SetBirthHandler.
type EdgeNodeClient struct {
	ports.Sealed
	cm        *autopaho.ConnectionManager
	router    *paho.StandardRouter
	brokerURL *url.URL
	clientID  string
	username  string
	password  string
	groupID   string
	nodeID    string
	qos       byte
	ctx       context.Context
	cancel    context.CancelFunc
	connected chan struct{}

	pubMu sync.Mutex // serializes publications; guards seq
	seq   uint64

	mu             sync.Mutex
	online         bool
	connectCount   uint64 // number of CONNECT packets built
	bdSeq          uint64 // bdSeq of the current connection
	nodeMetrics    map[string]ports.MetricPayload
	devices        map[string]map[string]ports.MetricPayload // deviceID -> metric name -> metric
	metricHandlers []func(groupID, nodeID, name string, dataType domain.MetricDataType, value any) error
	deviceHandlers map[string]func(metrics []*domain.Metric) error
	deviceCommand  func(deviceID string, metrics []*domain.Metric) error
	birthHandler   func(reason BirthReason)
	onDown         func()
}

// NewEdgeNodeClient creates a new Sparkplug Edge Node client.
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
		brokerURL:      parsedURL,
		clientID:       clientID,
		username:       username,
		password:       password,
		groupID:        groupID,
		nodeID:         nodeID,
		qos:            1,
		router:         paho.NewStandardRouter(),
		ctx:            ctx,
		cancel:         cancel,
		connected:      make(chan struct{}),
		nodeMetrics:    make(map[string]ports.MetricPayload),
		devices:        make(map[string]map[string]ports.MetricPayload),
		deviceHandlers: make(map[string]func(metrics []*domain.Metric) error),
	}

	c.router.RegisterHandler(c.ncmdTopic(), c.handleNodeCommand)
	c.router.RegisterHandler(c.dcmdTopic("+"), c.handleDeviceCommandPublish)

	return c, nil
}

// GroupID returns the Sparkplug group of this Edge Node.
func (c *EdgeNodeClient) GroupID() string { return c.groupID }

// NodeID returns the Sparkplug Edge Node ID.
func (c *EdgeNodeClient) NodeID() string { return c.nodeID }

// Connected returns a channel that is closed when the first MQTT connection
// is established.
func (c *EdgeNodeClient) Connected() <-chan struct{} {
	return c.connected
}

// IsOnline reports whether the MQTT connection is currently up.
func (c *EdgeNodeClient) IsOnline() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.online
}

// BdSeq returns the bdSeq of the current (or last) MQTT connection.
func (c *EdgeNodeClient) BdSeq() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bdSeq
}

// SetBirthHandler delegates the birth sequence to handler. It is called in
// its own goroutine after every connection (once NCMD/DCMD subscriptions are
// in place) and on every Node Control/Rebirth request. The handler must
// publish NBIRTH (PublishNodeBirth) and then the DBIRTHs.
func (c *EdgeNodeClient) SetBirthHandler(handler func(reason BirthReason)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.birthHandler = handler
}

// SetConnectionLostHandler registers a callback invoked when the MQTT
// connection drops. It must not block.
func (c *EdgeNodeClient) SetConnectionLostHandler(handler func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onDown = handler
}

// SetDeviceCommandHandler registers a handler for DCMD messages addressed to
// devices that have no specific handler (see RegisterDeviceCommandHandler).
func (c *EdgeNodeClient) SetDeviceCommandHandler(handler func(deviceID string, metrics []*domain.Metric) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deviceCommand = handler
}

// Connect starts the connection manager. The connection is established in
// the background and re-established automatically.
func (c *EdgeNodeClient) Connect() error {
	cliCfg := autopaho.ClientConfig{
		ServerUrls:                    []*url.URL{c.brokerURL},
		KeepAlive:                     20,
		ConnectRetryDelay:             5 * time.Second,
		ConnectTimeout:                5 * time.Second,
		OnConnectionUp:                c.onConnectionUp,
		OnConnectionDown:              c.onConnectionDown,
		OnConnectError:                func(err error) { log.Printf("Edge Node: error connecting to MQTT broker: %s", err) },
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

	log.Printf("MQTT Edge Node connection manager initiated for %s, connecting...", c.clientID)
	return nil
}

// buildConnectPacket assigns a new bdSeq to every CONNECT attempt and embeds
// it in the NDEATH will. Sparkplug requires a clean session on every connect.
func (c *EdgeNodeClient) buildConnectPacket(cp *paho.Connect, _ *url.URL) (*paho.Connect, error) {
	c.mu.Lock()
	bdSeq := c.connectCount % 256
	c.connectCount++
	c.bdSeq = bdSeq
	c.mu.Unlock()

	willPayload, err := c.nodeDeathPayload(bdSeq)
	if err != nil {
		return nil, err
	}
	cp.CleanStart = true
	cp.WillMessage = &paho.WillMessage{
		Topic:   c.topic(NDEATH, ""),
		Payload: willPayload,
		QoS:     c.qos,
		Retain:  false,
	}
	return cp, nil
}

// Disconnect publishes a graceful NDEATH and closes the connection.
func (c *EdgeNodeClient) Disconnect() error {
	cm := c.connMgr()
	if cm == nil {
		return nil
	}

	if c.IsOnline() {
		if err := c.PublishNodeDeath(); err != nil {
			log.Printf("Error publishing node death before disconnection: %v", err)
		}
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()
	if err := cm.Disconnect(shutdownCtx); err != nil {
		log.Printf("Error disconnecting connection manager: %v", err)
	}
	c.cancel()

	c.mu.Lock()
	c.online = false
	c.mu.Unlock()

	log.Printf("Disconnected MQTT Edge Node client for %s", c.clientID)
	return nil
}

func (c *EdgeNodeClient) onConnectionUp(cm *autopaho.ConnectionManager, _ *paho.Connack) {
	c.mu.Lock()
	c.cm = cm // Connect may not have stored it yet
	c.online = true
	bdSeq := c.bdSeq
	c.mu.Unlock()
	log.Printf("Edge Node: connected to MQTT broker (bdSeq=%d)", bdSeq)

	// OnConnectionUp must not block: subscribe and publish births in the
	// background. Sparkplug requires the NCMD/DCMD subscriptions to be in
	// place before NBIRTH is published.
	go func() {
		ctx, cancel := context.WithTimeout(c.ctx, publishTimeout)
		defer cancel()
		if _, err := cm.Subscribe(ctx, &paho.Subscribe{
			Subscriptions: []paho.SubscribeOptions{
				{Topic: c.ncmdTopic(), QoS: 1},
				{Topic: c.dcmdTopic("+"), QoS: 1},
			},
		}); err != nil {
			log.Printf("Edge Node: error subscribing to command topics: %v", err)
		}

		select {
		case <-c.connected:
		default:
			close(c.connected)
		}

		c.triggerBirth(BirthOnConnect)
	}()
}

func (c *EdgeNodeClient) onConnectionDown() bool {
	c.mu.Lock()
	c.online = false
	handler := c.onDown
	c.mu.Unlock()
	log.Printf("Edge Node: connection to MQTT broker lost")
	if handler != nil {
		handler()
	}
	return true
}

func (c *EdgeNodeClient) triggerBirth(reason BirthReason) {
	c.mu.Lock()
	handler := c.birthHandler
	c.mu.Unlock()

	if handler != nil {
		go handler(reason)
		return
	}

	// Default behaviour: NBIRTH followed by the DBIRTH of every known device.
	if err := c.PublishNodeBirth(); err != nil {
		log.Printf("Error publishing node birth: %v", err)
		return
	}
	for deviceID, metrics := range c.snapshotDevices() {
		if err := c.PublishDeviceBirth(deviceID, metrics); err != nil {
			log.Printf("Error publishing birth for device %s: %v", deviceID, err)
		}
	}
}

// PublishNodeBirth publishes NBIRTH with the node metrics recorded so far.
func (c *EdgeNodeClient) PublishNodeBirth() error {
	c.mu.Lock()
	metrics := make([]ports.MetricPayload, 0, len(c.nodeMetrics))
	for _, m := range c.nodeMetrics {
		metrics = append(metrics, m)
	}
	c.mu.Unlock()
	return c.PublishNodeBirthWithMetrics(metrics)
}

// PublishNodeBirthWithMetrics publishes NBIRTH (seq 0) with the given node
// metrics plus the mandatory bdSeq and Node Control/Rebirth metrics.
func (c *EdgeNodeClient) PublishNodeBirthWithMetrics(nodeMetrics []ports.MetricPayload) error {
	now := time.Now().UnixMilli()
	metrics := []ports.MetricPayload{
		{Name: MetricBdSeq, DataType: string(domain.MetricDataTypeInt64), Value: int64(c.BdSeq()), Timestamp: now},
		{Name: MetricNodeRebirth, DataType: string(domain.MetricDataTypeBoolean), Value: false, Timestamp: now},
	}
	for _, m := range nodeMetrics {
		if m.Name == MetricBdSeq || m.Name == MetricNodeRebirth {
			continue
		}
		metrics = append(metrics, m)
	}

	if err := c.publish(c.topic(NBIRTH, ""), metrics, seqReset); err != nil {
		return fmt.Errorf("error publishing NBIRTH: %w", err)
	}
	c.mu.Lock()
	for _, m := range nodeMetrics {
		c.nodeMetrics[m.Name] = m
	}
	c.mu.Unlock()
	log.Printf("Published NBIRTH for node %s/%s with %d metrics (bdSeq=%d)", c.groupID, c.nodeID, len(metrics), c.BdSeq())
	return nil
}

// PublishNodeData publishes NDATA with node-level metrics.
func (c *EdgeNodeClient) PublishNodeData(metrics []ports.MetricPayload) error {
	if err := c.publish(c.topic(NDATA, ""), metrics, seqNext); err != nil {
		return fmt.Errorf("error publishing NDATA: %w", err)
	}
	c.mu.Lock()
	for _, m := range metrics {
		c.nodeMetrics[m.Name] = m
	}
	c.mu.Unlock()
	return nil
}

// PublishNodeDeath publishes a graceful NDEATH carrying the bdSeq of the
// current connection.
func (c *EdgeNodeClient) PublishNodeDeath() error {
	payload, err := c.nodeDeathPayload(c.BdSeq())
	if err != nil {
		return err
	}
	if err := c.publishRaw(c.topic(NDEATH, ""), payload); err != nil {
		return fmt.Errorf("error publishing NDEATH: %w", err)
	}
	log.Printf("Published NDEATH for node %s/%s", c.groupID, c.nodeID)
	return nil
}

// PublishDeviceBirth publishes DBIRTH for a device.
func (c *EdgeNodeClient) PublishDeviceBirth(deviceID string, metrics []ports.MetricPayload) error {
	if err := c.publish(c.topic(DBIRTH, deviceID), metrics, seqNext); err != nil {
		return fmt.Errorf("error publishing DBIRTH: %w", err)
	}
	c.rememberDeviceMetrics(deviceID, metrics, true)
	log.Printf("Published DBIRTH for device %s/%s/%s with %d metrics", c.groupID, c.nodeID, deviceID, len(metrics))
	return nil
}

// PublishDeviceDeath publishes DDEATH for a device.
func (c *EdgeNodeClient) PublishDeviceDeath(deviceID string) error {
	if err := c.publish(c.topic(DDEATH, deviceID), nil, seqNext); err != nil {
		return fmt.Errorf("error publishing DDEATH: %w", err)
	}
	log.Printf("Published DDEATH for device %s/%s/%s", c.groupID, c.nodeID, deviceID)
	return nil
}

// PublishDeviceData publishes DDATA for a device.
func (c *EdgeNodeClient) PublishDeviceData(deviceID string, metrics []ports.MetricPayload) error {
	if err := c.publish(c.topic(DDATA, deviceID), metrics, seqNext); err != nil {
		return fmt.Errorf("error publishing DDATA: %w", err)
	}
	c.rememberDeviceMetrics(deviceID, metrics, false)
	return nil
}

// RegisterMetricHandler registers a handler for NCMD metrics (other than
// Node Control/Rebirth, which the client handles).
func (c *EdgeNodeClient) RegisterMetricHandler(handler func(groupID, nodeID, name string, dataType domain.MetricDataType, value any) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.metricHandlers = append(c.metricHandlers, handler)
}

// RegisterDeviceCommandHandler registers a DCMD handler for one device.
func (c *EdgeNodeClient) RegisterDeviceCommandHandler(deviceID string, handler func(metrics []*domain.Metric) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deviceHandlers[deviceID] = handler
}

// AddDevice records a device so the default birth sequence announces it.
func (c *EdgeNodeClient) AddDevice(deviceID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.devices[deviceID]; !exists {
		c.devices[deviceID] = make(map[string]ports.MetricPayload)
	}
	return nil
}

// RemoveDevice publishes DDEATH for a known device and forgets it.
func (c *EdgeNodeClient) RemoveDevice(deviceID string) error {
	c.mu.Lock()
	_, exists := c.devices[deviceID]
	c.mu.Unlock()
	if !exists {
		return nil
	}
	if err := c.PublishDeviceDeath(deviceID); err != nil {
		return fmt.Errorf("error publishing device death: %w", err)
	}
	c.mu.Lock()
	delete(c.devices, deviceID)
	delete(c.deviceHandlers, deviceID)
	c.mu.Unlock()
	return nil
}

func (c *EdgeNodeClient) handleNodeCommand(publish *paho.Publish) {
	protoPayload := &protobuf.Payload{}
	if err := proto.Unmarshal(publish.Payload, protoPayload); err != nil {
		log.Printf("Error unmarshalling node command: %v", err)
		return
	}

	nodeMetrics, err := protobuf.ExtractDomainMetrics(protoPayload, c.groupID, c.nodeID, "")
	if err != nil {
		log.Printf("Error extracting metrics from node command: %v", err)
		return
	}

	c.mu.Lock()
	handlers := append([]func(string, string, string, domain.MetricDataType, any) error(nil), c.metricHandlers...)
	c.mu.Unlock()

	for _, m := range nodeMetrics {
		if m.Name == MetricNodeRebirth {
			if v, ok := m.Value.(bool); ok && v {
				log.Printf("Received rebirth request for node %s/%s", c.groupID, c.nodeID)
				c.triggerBirth(BirthOnRebirth)
			}
			continue
		}
		for _, handler := range handlers {
			if err := handler(c.groupID, c.nodeID, m.Name, m.DataType, m.Value); err != nil {
				log.Printf("Error handling metric %s: %v", m.Name, err)
			}
		}
	}
}

func (c *EdgeNodeClient) handleDeviceCommandPublish(publish *paho.Publish) {
	parts := strings.Split(publish.Topic, "/")
	if len(parts) != 5 {
		log.Printf("Ignoring DCMD on unexpected topic %s", publish.Topic)
		return
	}
	c.handleDeviceCommand(publish, parts[4])
}

func (c *EdgeNodeClient) handleDeviceCommand(publish *paho.Publish, deviceID string) {
	protoPayload := &protobuf.Payload{}
	if err := proto.Unmarshal(publish.Payload, protoPayload); err != nil {
		log.Printf("Error unmarshalling device command: %v", err)
		return
	}

	deviceMetrics, err := protobuf.ExtractDomainMetrics(protoPayload, c.groupID, c.nodeID, deviceID)
	if err != nil {
		log.Printf("Error extracting metrics from device command: %v", err)
		return
	}

	c.mu.Lock()
	handler, exists := c.deviceHandlers[deviceID]
	fallback := c.deviceCommand
	legacyRebirth := c.birthHandler == nil
	c.mu.Unlock()

	if legacyRebirth {
		for _, m := range deviceMetrics {
			if m.Name == MetricDeviceRebirth {
				if v, ok := m.Value.(bool); ok && v {
					if err := c.PublishDeviceBirth(deviceID, c.snapshotDevices()[deviceID]); err != nil {
						log.Printf("Error publishing device rebirth: %v", err)
					}
				}
			}
		}
	}

	switch {
	case exists:
		if err := handler(deviceMetrics); err != nil {
			log.Printf("Error handling device command for %s: %v", deviceID, err)
		}
	case fallback != nil:
		if err := fallback(deviceID, deviceMetrics); err != nil {
			log.Printf("Error handling device command for %s: %v", deviceID, err)
		}
	default:
		log.Printf("No handler registered for device %s", deviceID)
	}
}

func (c *EdgeNodeClient) rememberDeviceMetrics(deviceID string, metrics []ports.MetricPayload, replace bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	known, exists := c.devices[deviceID]
	if !exists || replace {
		known = make(map[string]ports.MetricPayload, len(metrics))
		c.devices[deviceID] = known
	}
	for _, m := range metrics {
		if m.IsHistorical {
			continue
		}
		known[m.Name] = m
	}
}

func (c *EdgeNodeClient) snapshotDevices() map[string][]ports.MetricPayload {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string][]ports.MetricPayload, len(c.devices))
	for id, metrics := range c.devices {
		list := make([]ports.MetricPayload, 0, len(metrics))
		for _, m := range metrics {
			list = append(list, m)
		}
		out[id] = list
	}
	return out
}

// publish encodes metrics with the requested seq handling and publishes
// them. The seq counter only advances when the broker accepted the message.
func (c *EdgeNodeClient) publish(topic string, metrics []ports.MetricPayload, mode seqMode) error {
	c.pubMu.Lock()
	defer c.pubMu.Unlock()

	if c.connMgr() == nil || !c.IsOnline() {
		return ErrNotConnected
	}

	var seq *uint64
	switch mode {
	case seqReset:
		zero := uint64(0)
		seq = &zero
	case seqNext:
		next := (c.seq + 1) % 256
		seq = &next
	}

	payload, err := protobuf.EncodePayload(metrics, protobuf.EncodeOptions{Seq: seq})
	if err != nil {
		return err
	}
	data, err := proto.Marshal(payload)
	if err != nil {
		return fmt.Errorf("error serializing payload: %w", err)
	}
	if err := c.publishRaw(topic, data); err != nil {
		return err
	}
	if seq != nil {
		c.seq = *seq
	}
	return nil
}

func (c *EdgeNodeClient) publishRaw(topic string, payload []byte) error {
	cm := c.connMgr()
	if cm == nil {
		return ErrNotConnected
	}
	ctx, cancel := context.WithTimeout(c.ctx, publishTimeout)
	defer cancel()
	pr, err := cm.Publish(ctx, &paho.Publish{
		Topic:   topic,
		Payload: payload,
		QoS:     c.qos,
		Retain:  false,
	})
	if err != nil {
		if errors.Is(err, autopaho.ConnectionDownError) {
			return ErrNotConnected
		}
		return err
	}
	if pr != nil && pr.ReasonCode != 0 && pr.ReasonCode != reasonCodeNoSubscribers {
		return fmt.Errorf("publish to %s rejected, reason code: %d", topic, pr.ReasonCode)
	}
	return nil
}

// nodeDeathPayload builds the NDEATH payload: only the bdSeq metric and no
// seq, as required by the specification.
func (c *EdgeNodeClient) nodeDeathPayload(bdSeq uint64) ([]byte, error) {
	payload, err := protobuf.EncodePayload([]ports.MetricPayload{{
		Name:      MetricBdSeq,
		DataType:  string(domain.MetricDataTypeInt64),
		Value:     int64(bdSeq),
		Timestamp: time.Now().UnixMilli(),
	}}, protobuf.EncodeOptions{})
	if err != nil {
		return nil, fmt.Errorf("error creating NDEATH payload: %w", err)
	}
	return proto.Marshal(payload)
}

func (c *EdgeNodeClient) topic(msgType MessageType, deviceID string) string {
	if deviceID == "" {
		return fmt.Sprintf("%s/%s/%s/%s", TopicPrefix, c.groupID, msgType, c.nodeID)
	}
	return fmt.Sprintf("%s/%s/%s/%s/%s", TopicPrefix, c.groupID, msgType, c.nodeID, deviceID)
}

func (c *EdgeNodeClient) ncmdTopic() string { return c.topic(NCMD, "") }

func (c *EdgeNodeClient) dcmdTopic(deviceID string) string { return c.topic(DCMD, deviceID) }

// connMgr returns the connection manager. It is set by Connect or by the
// first onConnectionUp, whichever runs first, and cleared by Disconnect.
func (c *EdgeNodeClient) connMgr() *autopaho.ConnectionManager {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cm
}
