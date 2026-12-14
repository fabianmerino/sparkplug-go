package mqtt

import (
	"fmt"
	"log"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/core/shared/mqtt/protobuf"
)

// Host-side Sparkplug 3.0 session tracking.
//
// For every Edge Node the host keeps the session announced by its last
// NBIRTH: the bdSeq (to tell a current NDEATH from a stale will of an older
// connection), the last seq (to detect lost messages) and the alias table
// (aliases are unique per Edge Node across the node and its devices).
// Messages of a node without a known session, and gaps in seq, trigger a
// rebirth request.

// nodeSession is the state announced by an NBIRTH.
type nodeSession struct {
	bdSeq   *uint64
	lastSeq uint64
	aliases map[uint64]aliasEntry
}

type aliasEntry struct {
	deviceID string
	name     string
	dataType domain.MetricDataType
}

type nodeKey struct{ group, node string }

type metricKey struct{ group, node, device, name string }

// inbound is a decoded Sparkplug message.
type inbound struct {
	group, node, device string
	msgType             MessageType
	seq                 *uint64
	timestamp           int64 // payload timestamp (ms), 0 if absent
	metrics             []protobuf.DecodedMetric
}

// handleInbound applies a message to the session state and repositories.
// It is called sequentially by the MQTT router.
func (c *SparkplugClient) handleInbound(msg inbound) {
	c.mu.Lock()
	defer c.mu.Unlock()

	key := nodeKey{msg.group, msg.node}
	switch msg.msgType {
	case NBIRTH:
		c.onNodeBirth(key, msg)
		return
	case NDEATH:
		c.onNodeDeath(key, msg)
		return
	case DBIRTH, DDEATH, DDATA, NDATA:
	default:
		return
	}

	sess := c.sessions[key]
	if sess == nil {
		log.Printf("Host: %s from %s/%s without a known session (no NBIRTH seen); requesting rebirth",
			msg.msgType, msg.group, msg.node)
		c.requestRebirthLocked(key)
		return
	}
	if msg.seq == nil {
		log.Printf("Host: %s from %s/%s without seq", msg.msgType, msg.group, msg.node)
	} else {
		expected := (sess.lastSeq + 1) % 256
		if *msg.seq != expected {
			log.Printf("Host: seq gap from %s/%s: expected %d, got %d (%s); requesting rebirth",
				msg.group, msg.node, expected, *msg.seq, msg.msgType)
			c.requestRebirthLocked(key)
		}
		sess.lastSeq = *msg.seq
	}

	switch msg.msgType {
	case DBIRTH:
		c.onDeviceBirth(key, sess, msg)
	case DDEATH:
		if err := c.markDeviceOffline(msg.group, msg.node, msg.device); err != nil {
			log.Printf("Host: DDEATH %s/%s/%s: %v", msg.group, msg.node, msg.device, err)
		}
	case DDATA:
		device, err := c.deviceRepository.FindByGroupNodeAndDeviceID(msg.group, msg.node, msg.device)
		if err != nil || device.Status != domain.DeviceStatusOnline {
			log.Printf("Host: DDATA for device %s/%s/%s without DBIRTH; requesting rebirth", msg.group, msg.node, msg.device)
			c.requestRebirthLocked(key)
			return
		}
		c.applyMetrics(key, sess, msg, device, false)
	case NDATA:
		c.applyMetrics(key, sess, msg, nil, false)
	}
}

func (c *SparkplugClient) onNodeBirth(key nodeKey, msg inbound) {
	node, err := c.nodeRepository.FindByGroupAndNodeID(key.group, key.node)
	if err != nil {
		if !c.autoDiscoverable {
			return // unknown node and auto-discovery disabled
		}
		node = domain.NewNode(key.group, key.node)
	}

	sess := &nodeSession{aliases: make(map[uint64]aliasEntry)}
	if msg.seq != nil {
		sess.lastSeq = *msg.seq
		if *msg.seq != 0 {
			log.Printf("Host: NBIRTH from %s/%s with seq %d (expected 0)", key.group, key.node, *msg.seq)
		}
	}
	for _, m := range msg.metrics {
		if m.Name == MetricBdSeq {
			if v, ok := asUint64(m.Value); ok {
				sess.bdSeq = &v
			}
		}
	}
	if sess.bdSeq == nil {
		log.Printf("Host: NBIRTH from %s/%s without bdSeq", key.group, key.node)
	}
	c.sessions[key] = sess
	delete(c.lastRebirth, key)

	// A new session: devices must be born again.
	devices, _ := c.devicesOfNode(key.group, key.node)
	for _, d := range devices {
		if d.Status == domain.DeviceStatusOnline {
			d.UpdateStatus(domain.DeviceStatusOffline)
			c.saveAndPublishDevice(d)
		}
	}

	node.UpdateStatus(domain.NodeStatusOnline)
	node.BirthTime = time.Now()
	if err := c.nodeRepository.Save(node); err != nil {
		log.Printf("Host: saving node %s/%s: %v", key.group, key.node, err)
		return
	}
	_ = c.metricsPublisher.PublishNodeUpdate(node)
	c.applyMetrics(key, sess, msg, nil, true)
	log.Printf("Host: node %s/%s online (bdSeq %v)", key.group, key.node, derefOr(sess.bdSeq))
}

func (c *SparkplugClient) onNodeDeath(key nodeKey, msg inbound) {
	var bdSeq *uint64
	for _, m := range msg.metrics {
		if m.Name == MetricBdSeq {
			if v, ok := asUint64(m.Value); ok {
				bdSeq = &v
			}
		}
	}
	if sess := c.sessions[key]; sess != nil && sess.bdSeq != nil && bdSeq != nil && *sess.bdSeq != *bdSeq {
		log.Printf("Host: ignoring NDEATH of %s/%s with bdSeq %d (current session bdSeq %d)",
			key.group, key.node, *bdSeq, *sess.bdSeq)
		return
	}
	delete(c.sessions, key)
	if err := c.markNodeOffline(key.group, key.node); err != nil {
		log.Printf("Host: NDEATH %s/%s: %v", key.group, key.node, err)
	}
}

func (c *SparkplugClient) onDeviceBirth(key nodeKey, sess *nodeSession, msg inbound) {
	node, err := c.nodeRepository.FindByGroupAndNodeID(key.group, key.node)
	if err != nil {
		node = domain.NewNode(key.group, key.node)
		node.UpdateStatus(domain.NodeStatusOnline)
	}
	device, err := c.deviceRepository.FindByGroupNodeAndDeviceID(key.group, key.node, msg.device)
	if err != nil {
		device = domain.NewDevice(key.group, key.node, msg.device)
	}
	device.UpdateStatus(domain.DeviceStatusOnline)
	device.BirthTime = time.Now()
	node.AddDevice(device.ID)
	if err := c.nodeRepository.Save(node); err != nil {
		log.Printf("Host: saving node %s/%s: %v", key.group, key.node, err)
	}
	c.applyMetrics(key, sess, msg, device, true)
	log.Printf("Host: device %s/%s/%s online", key.group, key.node, msg.device)
}

// applyMetrics stores the metrics of a message. Births register aliases and
// set every value; data messages resolve aliases and ignore samples older
// than the stored value. device is nil for node metrics.
func (c *SparkplugClient) applyMetrics(key nodeKey, sess *nodeSession, msg inbound, device *domain.Device, birth bool) {
	deviceID := msg.device
	deviceChanged := birth
	for _, dm := range msg.metrics {
		name, dataType := dm.Name, dm.DataType
		if birth && dm.Alias != nil {
			sess.aliases[*dm.Alias] = aliasEntry{deviceID: deviceID, name: name, dataType: dataType}
		}
		if name == "" && dm.Alias != nil {
			entry, ok := sess.aliases[*dm.Alias]
			if !ok || entry.deviceID != deviceID {
				log.Printf("Host: unknown alias %d from %s/%s/%s; requesting rebirth", *dm.Alias, key.group, key.node, deviceID)
				c.requestRebirthLocked(key)
				continue
			}
			name = entry.name
			if dataType == domain.MetricDataTypeUnknown {
				dataType = entry.dataType
			}
		}
		if name == "" {
			continue
		}

		ts := time.Now()
		switch {
		case dm.Timestamp > 0:
			ts = time.UnixMilli(dm.Timestamp)
		case msg.timestamp > 0:
			ts = time.UnixMilli(msg.timestamp)
		}

		mk := metricKey{key.group, key.node, deviceID, name}
		metric := c.lookupMetric(mk)
		if metric == nil {
			metric = domain.NewMetric(key.group, key.node, deviceID, name, dataType, dm.Value)
			metric.Timestamp = ts
			c.metricIndex[mk] = metric
			if device != nil {
				device.AddMetric(metric.ID)
				deviceChanged = true
			}
		} else {
			if dataType != domain.MetricDataTypeUnknown {
				metric.DataType = dataType
			}
			if birth {
				// A birth carries the current value, whatever its timestamp.
				metric.Timestamp = time.Time{}
			}
			if !metric.ApplySample(dm.Value, ts) {
				continue // older than what we have (late or historical)
			}
		}
		if birth {
			var props ports.MetricProperties
			if dm.Properties != nil {
				props = *dm.Properties
			}
			metric.Writable, metric.Unit, metric.Description = props.Writable, props.Unit, props.Description
		}
		if err := c.metricRepository.Save(metric); err != nil {
			log.Printf("Host: saving metric %s: %v", name, err)
			continue
		}
		_ = c.metricsPublisher.PublishMetricUpdate(metric.Clone())
	}
	if device != nil {
		if !deviceChanged {
			device.LastSeen = time.Now()
		}
		c.saveAndPublishDevice(device)
	} else if !birth {
		if node, err := c.nodeRepository.FindByGroupAndNodeID(key.group, key.node); err == nil {
			node.LastSeen = time.Now()
			_ = c.nodeRepository.Save(node)
		}
	}
}

// lookupMetric finds a metric through the in-memory index, falling back to
// the repository (metrics persisted by a previous run).
func (c *SparkplugClient) lookupMetric(k metricKey) *domain.Metric {
	if m, ok := c.metricIndex[k]; ok {
		return m
	}
	metrics, err := c.metricRepository.FindByDeviceID(k.device)
	if err != nil {
		return nil
	}
	for _, m := range metrics {
		if m.GroupID == k.group && m.NodeID == k.node {
			c.metricIndex[metricKey{m.GroupID, m.NodeID, m.DeviceID, m.Name}] = m
		}
	}
	return c.metricIndex[k]
}

// devicesOfNode returns the devices of an Edge Node. The repository indexes
// devices by Sparkplug node ID only, so the group is filtered here.
func (c *SparkplugClient) devicesOfNode(groupID, nodeID string) ([]*domain.Device, error) {
	devices, err := c.deviceRepository.FindByNodeID(nodeID)
	if err != nil {
		return nil, err
	}
	out := devices[:0:0]
	for _, d := range devices {
		if d.GroupID == groupID {
			out = append(out, d)
		}
	}
	return out, nil
}

func (c *SparkplugClient) saveAndPublishDevice(d *domain.Device) {
	if err := c.deviceRepository.Save(d); err != nil {
		log.Printf("Host: saving device %s: %v", d.DeviceID, err)
		return
	}
	_ = c.metricsPublisher.PublishDeviceUpdate(d)
}

// markNodeOffline marks a node, its devices and all their metrics offline
// or stale.
func (c *SparkplugClient) markNodeOffline(groupID, nodeID string) error {
	node, err := c.nodeRepository.FindByGroupAndNodeID(groupID, nodeID)
	if err != nil {
		return err
	}
	node.UpdateStatus(domain.NodeStatusOffline)
	if err := c.nodeRepository.Save(node); err != nil {
		return err
	}
	devices, err := c.devicesOfNode(groupID, nodeID)
	if err != nil {
		return err
	}
	for _, d := range devices {
		d.UpdateStatus(domain.DeviceStatusOffline)
		c.saveAndPublishDevice(d)
	}
	metrics, err := c.metricRepository.FindByNodeID(nodeID)
	if err != nil {
		return err
	}
	for _, m := range metrics {
		if m.GroupID != groupID {
			continue
		}
		c.markStale(m)
	}
	log.Printf("Host: node %s/%s offline", groupID, nodeID)
	return c.metricsPublisher.PublishNodeUpdate(node)
}

// markDeviceOffline marks a device offline and its metrics stale.
func (c *SparkplugClient) markDeviceOffline(groupID, nodeID, deviceID string) error {
	device, err := c.deviceRepository.FindByGroupNodeAndDeviceID(groupID, nodeID, deviceID)
	if err != nil {
		return err
	}
	device.UpdateStatus(domain.DeviceStatusOffline)
	c.saveAndPublishDevice(device)
	metrics, err := c.metricRepository.FindByDeviceID(deviceID)
	if err != nil {
		return err
	}
	for _, m := range metrics {
		if m.GroupID == groupID && m.NodeID == nodeID {
			c.markStale(m)
		}
	}
	log.Printf("Host: device %s/%s/%s offline", groupID, nodeID, deviceID)
	return nil
}

func (c *SparkplugClient) markStale(m *domain.Metric) {
	if cached, ok := c.metricIndex[metricKey{m.GroupID, m.NodeID, m.DeviceID, m.Name}]; ok {
		m = cached
	}
	m.UpdateQuality(domain.MetricQualityStale)
	if err := c.metricRepository.Save(m); err == nil {
		_ = c.metricsPublisher.PublishMetricUpdate(m.Clone())
	}
}

// requestRebirthLocked sends Node Control/Rebirth, at most once per
// rebirthInterval per node. The publish runs in the background: a QoS 1
// publish must not wait inside the MQTT receive path.
func (c *SparkplugClient) requestRebirthLocked(key nodeKey) {
	if last, ok := c.lastRebirth[key]; ok && time.Since(last) < c.rebirthInterval {
		return
	}
	c.lastRebirth[key] = time.Now()
	go func() {
		if err := c.SendNodeRebirthCommand(key.group, key.node); err != nil {
			log.Printf("Host: rebirth request to %s/%s failed: %v", key.group, key.node, err)
		}
	}()
}

func asUint64(v any) (uint64, bool) {
	switch n := v.(type) {
	case uint64:
		return n, true
	case int64:
		return uint64(n), n >= 0
	case uint32:
		return uint64(n), true
	case int32:
		return uint64(n), n >= 0
	case uint8:
		return uint64(n), true
	case int:
		return uint64(n), n >= 0
	case float64:
		return uint64(n), n >= 0
	default:
		return 0, false
	}
}

func derefOr(p *uint64) string {
	if p == nil {
		return "none"
	}
	return fmt.Sprint(*p)
}
