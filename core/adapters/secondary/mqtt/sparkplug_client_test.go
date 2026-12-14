package mqtt

import (
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/repository"
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/core/shared/mqtt/protobuf"
	"github.com/fabianmerino/sparkplug-go/core/testutil/mqtttest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

type recordingPublisher struct {
	ports.Sealed
	mu      sync.Mutex
	metrics int
}

func (p *recordingPublisher) PublishNodeUpdate(*domain.Node) error     { return nil }
func (p *recordingPublisher) PublishDeviceUpdate(*domain.Device) error { return nil }
func (p *recordingPublisher) PublishMetricUpdate(*domain.Metric) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.metrics++
	return nil
}
func (p *recordingPublisher) PublishCommandResult(bool, string) error { return nil }

type hostFixture struct {
	broker  *mqtttest.Broker
	host    *SparkplugClient
	nodes   *repository.MemoryNodeRepository
	devices *repository.MemoryDeviceRepository
	metrics *repository.MemoryMetricRepository
}

func startHost(t *testing.T) *hostFixture {
	t.Helper()
	f := &hostFixture{
		broker:  mqtttest.StartBroker(t),
		nodes:   repository.NewMemoryNodeRepository(),
		devices: repository.NewMemoryDeviceRepository(),
		metrics: repository.NewMemoryMetricRepository(),
	}
	host, err := NewSparkplugClient(f.broker.URL(), "host-test", "", "", "", "", "HostApp",
		f.nodes, f.devices, f.metrics, &recordingPublisher{}, true)
	require.NoError(t, err)
	host.SetRebirthInterval(0)
	require.NoError(t, host.Connect())
	t.Cleanup(func() { _ = host.Disconnect() })
	select {
	case <-host.Connected():
	case <-time.After(waitTimeout):
		t.Fatal("host did not connect")
	}
	f.host = host
	f.broker.WaitFor(waitTimeout, "STATE birth", func(m []mqtttest.Message) bool { return len(stateMessages(m, true)) > 0 })
	return f
}

func stateMessages(msgs []mqtttest.Message, online bool) []StatePayload {
	var out []StatePayload
	for _, m := range msgs {
		if m.Topic != "spBv1.0/STATE/HostApp" {
			continue
		}
		var s StatePayload
		if json.Unmarshal(m.Payload, &s) == nil && s.Online == online {
			out = append(out, s)
		}
	}
	return out
}

// publish sends a crafted Sparkplug message as an Edge Node would.
func (f *hostFixture) publish(t *testing.T, topic string, seq *uint64, metrics ...ports.MetricPayload) {
	t.Helper()
	p, err := protobuf.EncodePayload(metrics, protobuf.EncodeOptions{Seq: seq})
	require.NoError(t, err)
	b, err := proto.Marshal(p)
	require.NoError(t, err)
	require.NoError(t, f.broker.Publish(topic, b, false))
}

func u64(v uint64) *uint64 { return &v }

func (f *hostFixture) birth(t *testing.T, group, node string, bdSeq int64) {
	f.publish(t, fmt.Sprintf("spBv1.0/%s/NBIRTH/%s", group, node), u64(0),
		ports.MetricPayload{Name: MetricBdSeq, DataType: "Int64", Value: bdSeq},
		ports.MetricPayload{Name: MetricNodeRebirth, DataType: "Boolean", Value: false},
	)
}

func (f *hostFixture) waitMetric(t *testing.T, group, node, device, name string, cond func(*domain.Metric) bool) *domain.Metric {
	t.Helper()
	var found *domain.Metric
	require.Eventually(t, func() bool {
		all, _ := f.metrics.FindAll()
		for _, m := range all {
			if m.GroupID == group && m.NodeID == node && m.DeviceID == device && m.Name == name && cond(m) {
				found = m
				return true
			}
		}
		return false
	}, waitTimeout, 10*time.Millisecond, "metric %s/%s/%s/%s", group, node, device, name)
	return found
}

func (f *hostFixture) metricCount(group, node, device, name string) int {
	all, _ := f.metrics.FindAll()
	n := 0
	for _, m := range all {
		if m.GroupID == group && m.NodeID == node && m.DeviceID == device && m.Name == name {
			n++
		}
	}
	return n
}

func (f *hostFixture) waitRebirthRequest(t *testing.T, group, node string) {
	t.Helper()
	f.broker.WaitFor(waitTimeout, "rebirth NCMD to "+node, func(msgs []mqtttest.Message) bool {
		for _, m := range msgs {
			if m.Topic == fmt.Sprintf("spBv1.0/%s/NCMD/%s", group, node) && m.Sparkplug != nil {
				for _, dm := range protobuf.DecodeMetrics(m.Sparkplug) {
					if dm.Name == MetricNodeRebirth && dm.Value == true {
						return true
					}
				}
			}
		}
		return false
	})
}

func TestHost_EdgeLifecycleUpdatesOneMetricPerName(t *testing.T) {
	f := startHost(t)
	edge := newTestEdgeClient(t, f.broker, "edge-for-host")
	edge.SetBirthHandler(func(BirthReason) {
		_ = edge.PublishNodeBirthWithMetrics([]ports.MetricPayload{{Name: "Uptime", DataType: "Int64", Value: int64(1)}})
		_ = edge.PublishDeviceBirth("dev1", []ports.MetricPayload{{Name: "temp", DataType: "Float", Value: float32(20)}})
	})
	require.NoError(t, edge.Connect())
	t.Cleanup(func() { _ = edge.Disconnect() })
	select {
	case <-edge.Connected():
	case <-time.After(waitTimeout):
		t.Fatal("edge did not connect")
	}

	f.waitMetric(t, "G1", "E1", "dev1", "temp", func(m *domain.Metric) bool { return m.Value == float32(20) })
	for i := 1; i <= 3; i++ {
		require.NoError(t, edge.PublishDeviceData("dev1", []ports.MetricPayload{{Name: "temp", DataType: "Float", Value: float32(20 + i)}}))
	}
	require.NoError(t, edge.PublishNodeData([]ports.MetricPayload{{Name: "Uptime", DataType: "Int64", Value: int64(99)}}))

	m := f.waitMetric(t, "G1", "E1", "dev1", "temp", func(m *domain.Metric) bool { return m.Value == float32(23) })
	assert.Equal(t, domain.MetricDataTypeFloat, m.DataType)
	assert.Equal(t, 1, f.metricCount("G1", "E1", "dev1", "temp"), "DDATA updates the metric instead of creating new ones")
	f.waitMetric(t, "G1", "E1", "", "Uptime", func(m *domain.Metric) bool { return m.Value == int64(99) })

	node, err := f.nodes.FindByGroupAndNodeID("G1", "E1")
	require.NoError(t, err)
	assert.Equal(t, domain.NodeStatusOnline, node.Status)
	dev, err := f.devices.FindByGroupNodeAndDeviceID("G1", "E1", "dev1")
	require.NoError(t, err)
	assert.Equal(t, domain.DeviceStatusOnline, dev.Status)
	assert.Contains(t, node.Devices, dev.ID)

	// Graceful shutdown of the edge: NDEATH with the matching bdSeq.
	require.NoError(t, edge.Disconnect())
	f.waitMetric(t, "G1", "E1", "dev1", "temp", func(m *domain.Metric) bool { return m.Quality == domain.MetricQualityStale })
	require.Eventually(t, func() bool {
		d, _ := f.devices.FindByGroupNodeAndDeviceID("G1", "E1", "dev1")
		n, _ := f.nodes.FindByGroupAndNodeID("G1", "E1")
		return d.Status == domain.DeviceStatusOffline && n.Status == domain.NodeStatusOffline
	}, waitTimeout, 10*time.Millisecond)
}

func TestHost_DataWithoutBirthRequestsRebirth(t *testing.T) {
	f := startHost(t)
	f.publish(t, "spBv1.0/G1/DDATA/E9/dev1", u64(5),
		ports.MetricPayload{Name: "temp", DataType: "Float", Value: float32(1)})
	f.waitRebirthRequest(t, "G1", "E9")
	assert.Equal(t, 0, f.metricCount("G1", "E9", "dev1", "temp"), "data of an unknown session is not stored")
}

func TestHost_SeqGapRequestsRebirth(t *testing.T) {
	f := startHost(t)
	f.birth(t, "G1", "E1", 0)
	f.publish(t, "spBv1.0/G1/DBIRTH/E1/dev1", u64(1), ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(1)})
	f.publish(t, "spBv1.0/G1/DDATA/E1/dev1", u64(2), ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(2)})
	f.waitMetric(t, "G1", "E1", "dev1", "v", func(m *domain.Metric) bool { return m.Value == 2 })
	f.broker.Reset()

	f.publish(t, "spBv1.0/G1/DDATA/E1/dev1", u64(5), ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(5)})
	f.waitRebirthRequest(t, "G1", "E1")
	f.waitMetric(t, "G1", "E1", "dev1", "v", func(m *domain.Metric) bool { return m.Value == 5 })
}

func TestHost_SeqWrapsAt256(t *testing.T) {
	f := startHost(t)
	f.birth(t, "G1", "E1", 0)
	f.publish(t, "spBv1.0/G1/DBIRTH/E1/dev1", u64(1), ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(0)})
	for i := 2; i <= 300; i++ {
		f.publish(t, "spBv1.0/G1/DDATA/E1/dev1", u64(uint64(i%256)), ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(i)})
	}
	f.waitMetric(t, "G1", "E1", "dev1", "v", func(m *domain.Metric) bool { return m.Value == 300 })
	for _, m := range f.broker.Messages() {
		assert.NotEqual(t, "NCMD", m.MessageType(), "no rebirth for a regular wrap")
	}
}

func TestHost_StaleNDEATHIsIgnored(t *testing.T) {
	f := startHost(t)
	f.birth(t, "G1", "E1", 4)
	f.birth(t, "G2", "E1", 0) // same node ID in another group
	f.publish(t, "spBv1.0/G1/DBIRTH/E1/dev1", u64(1), ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(1)})
	f.publish(t, "spBv1.0/G2/DBIRTH/E1/dev1", u64(1), ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(1)})
	f.waitMetric(t, "G2", "E1", "dev1", "v", func(*domain.Metric) bool { return true })
	f.waitMetric(t, "G1", "E1", "dev1", "v", func(*domain.Metric) bool { return true })

	// Will of an older connection (bdSeq 3) arriving late.
	f.publish(t, "spBv1.0/G1/NDEATH/E1", nil, ports.MetricPayload{Name: MetricBdSeq, DataType: "Int64", Value: int64(3)})
	f.publish(t, "spBv1.0/G1/DDATA/E1/dev1", u64(2), ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(2)})
	f.waitMetric(t, "G1", "E1", "dev1", "v", func(m *domain.Metric) bool { return m.Value == 2 })
	n, _ := f.nodes.FindByGroupAndNodeID("G1", "E1")
	assert.Equal(t, domain.NodeStatusOnline, n.Status, "stale NDEATH ignored")

	f.publish(t, "spBv1.0/G1/NDEATH/E1", nil, ports.MetricPayload{Name: MetricBdSeq, DataType: "Int64", Value: int64(4)})
	f.waitMetric(t, "G1", "E1", "dev1", "v", func(m *domain.Metric) bool { return m.Quality == domain.MetricQualityStale })
	n, _ = f.nodes.FindByGroupAndNodeID("G1", "E1")
	assert.Equal(t, domain.NodeStatusOffline, n.Status)
	d, _ := f.devices.FindByGroupNodeAndDeviceID("G1", "E1", "dev1")
	assert.Equal(t, domain.DeviceStatusOffline, d.Status)

	// The node with the same ID in the other group is untouched.
	n2, _ := f.nodes.FindByGroupAndNodeID("G2", "E1")
	assert.Equal(t, domain.NodeStatusOnline, n2.Status)
	d2, _ := f.devices.FindByGroupNodeAndDeviceID("G2", "E1", "dev1")
	assert.Equal(t, domain.DeviceStatusOnline, d2.Status)
	m2 := f.waitMetric(t, "G2", "E1", "dev1", "v", func(*domain.Metric) bool { return true })
	assert.Equal(t, domain.MetricQualityGood, m2.Quality)
}

func TestHost_AliasesResolveInData(t *testing.T) {
	f := startHost(t)
	f.birth(t, "G1", "E1", 0)
	f.publish(t, "spBv1.0/G1/DBIRTH/E1/dev1", u64(1),
		ports.MetricPayload{Name: "pressure", Alias: u64(7), DataType: "Double", Value: 1.5})
	f.waitMetric(t, "G1", "E1", "dev1", "pressure", func(m *domain.Metric) bool { return m.Value == 1.5 })

	f.publish(t, "spBv1.0/G1/DDATA/E1/dev1", u64(2), ports.MetricPayload{Alias: u64(7), DataType: "Double", Value: 2.5})
	f.waitMetric(t, "G1", "E1", "dev1", "pressure", func(m *domain.Metric) bool { return m.Value == 2.5 })
	assert.Equal(t, 1, f.metricCount("G1", "E1", "dev1", "pressure"))

	f.broker.Reset()
	f.publish(t, "spBv1.0/G1/DDATA/E1/dev1", u64(3), ports.MetricPayload{Alias: u64(99), DataType: "Double", Value: 9.0})
	f.waitRebirthRequest(t, "G1", "E1")
}

func TestHost_CaptureTimestampsAndHistoricalSamples(t *testing.T) {
	f := startHost(t)
	f.birth(t, "G1", "E1", 0)
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)
	f.publish(t, "spBv1.0/G1/DBIRTH/E1/dev1", u64(1), ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(0), Timestamp: base.UnixMilli()})

	// Replayed (historical) samples keep their capture time.
	f.publish(t, "spBv1.0/G1/DDATA/E1/dev1", u64(2),
		ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(1), Timestamp: base.Add(time.Minute).UnixMilli(), IsHistorical: true})
	m := f.waitMetric(t, "G1", "E1", "dev1", "v", func(m *domain.Metric) bool { return m.Value == 1 })
	assert.True(t, m.Timestamp.Equal(base.Add(time.Minute)), "capture timestamp preserved: %v", m.Timestamp)

	// Live value, then a late sample older than it: ignored.
	now := time.Now().Truncate(time.Millisecond)
	f.publish(t, "spBv1.0/G1/DDATA/E1/dev1", u64(3), ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(10), Timestamp: now.UnixMilli()})
	f.publish(t, "spBv1.0/G1/DDATA/E1/dev1", u64(4),
		ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(2), Timestamp: base.Add(2 * time.Minute).UnixMilli(), IsHistorical: true})
	f.publish(t, "spBv1.0/G1/DDATA/E1/dev1", u64(5), ports.MetricPayload{Name: "marker", DataType: "Boolean", Value: true})
	f.waitMetric(t, "G1", "E1", "dev1", "marker", func(*domain.Metric) bool { return true })
	m = f.waitMetric(t, "G1", "E1", "dev1", "v", func(*domain.Metric) bool { return true })
	assert.Equal(t, 10, m.Value, "an older sample does not overwrite the current value")
	assert.True(t, m.Timestamp.Equal(now))
}

func TestHost_ReconnectRenewsStateAndSubscriptions(t *testing.T) {
	f := startHost(t)
	first := stateMessages(f.broker.Messages(), true)[0].Timestamp

	f.broker.Stop()
	f.broker.Start()
	msgs := f.broker.WaitFor(waitTimeout, "new STATE birth", func(m []mqtttest.Message) bool {
		for _, s := range stateMessages(m, true) {
			if s.Timestamp > first {
				return true
			}
		}
		return false
	})
	_ = msgs

	// Subscriptions were renewed: the host processes data again.
	require.Eventually(t, f.host.IsOnline, waitTimeout, 10*time.Millisecond)
	time.Sleep(200 * time.Millisecond)
	f.birth(t, "G1", "E1", 0)
	f.publish(t, "spBv1.0/G1/DBIRTH/E1/dev1", u64(1), ports.MetricPayload{Name: "v", DataType: "Int32", Value: int32(42)})
	f.waitMetric(t, "G1", "E1", "dev1", "v", func(m *domain.Metric) bool { return m.Value == 42 })
}

func TestHost_RepublishesStateWhenDeclaredOffline(t *testing.T) {
	f := startHost(t)
	ts := stateMessages(f.broker.Messages(), true)[0].Timestamp
	f.broker.Reset()

	payload, _ := json.Marshal(StatePayload{Online: false, Timestamp: ts - 1000})
	require.NoError(t, f.broker.Publish("spBv1.0/STATE/HostApp", payload, true))
	f.broker.WaitFor(waitTimeout, "STATE birth republished", func(m []mqtttest.Message) bool {
		s := stateMessages(m, true)
		return len(s) > 0 && s[0].Timestamp == ts
	})
}

// The broker publishing this session's own will (same timestamp) means the
// connection is going down: the STATE birth is renewed by the reconnection,
// not republished with the old timestamp.
func TestHost_OwnWillIsNotAnsweredWithOldBirth(t *testing.T) {
	f := startHost(t)
	ts := stateMessages(f.broker.Messages(), true)[0].Timestamp
	f.broker.Reset()

	payload, _ := json.Marshal(StatePayload{Online: false, Timestamp: ts})
	require.NoError(t, f.broker.Publish("spBv1.0/STATE/HostApp", payload, true))
	time.Sleep(300 * time.Millisecond)
	assert.Empty(t, stateMessages(f.broker.Messages(), true))
}

func TestHost_GracefulDisconnectPublishesMatchingStateDeath(t *testing.T) {
	f := startHost(t)
	ts := stateMessages(f.broker.Messages(), true)[0].Timestamp
	require.NoError(t, f.host.Disconnect())
	f.broker.WaitFor(waitTimeout, "STATE death", func(m []mqtttest.Message) bool {
		s := stateMessages(m, false)
		return len(s) == 1 && s[0].Timestamp == ts
	})
}

func TestHost_BirthPropertiesSetMetricMetadata(t *testing.T) {
	f := startHost(t)
	f.birth(t, "G1", "E5", 0)
	f.publish(t, "spBv1.0/G1/DBIRTH/E5/dev1", u64(1),
		ports.MetricPayload{Name: "setpoint", DataType: "Int16", Value: int16(10),
			Properties: &ports.MetricProperties{Writable: true, Unit: "bar", Description: "Pressure SP"}},
		ports.MetricPayload{Name: "temp", DataType: "Float", Value: float32(1)},
	)
	m := f.waitMetric(t, "G1", "E5", "dev1", "setpoint", func(m *domain.Metric) bool { return m.Writable })
	assert.Equal(t, "bar", m.Unit)
	assert.Equal(t, "Pressure SP", m.Description)
	temp := f.waitMetric(t, "G1", "E5", "dev1", "temp", func(*domain.Metric) bool { return true })
	assert.False(t, temp.Writable)

	// Data keeps the metadata; a new birth without properties clears it.
	f.publish(t, "spBv1.0/G1/DDATA/E5/dev1", u64(2), ports.MetricPayload{Name: "setpoint", DataType: "Int16", Value: int16(11)})
	m = f.waitMetric(t, "G1", "E5", "dev1", "setpoint", func(m *domain.Metric) bool { return m.Value == 11 })
	assert.True(t, m.Writable)
	f.publish(t, "spBv1.0/G1/DBIRTH/E5/dev1", u64(3), ports.MetricPayload{Name: "setpoint", DataType: "Int16", Value: int16(12)})
	f.waitMetric(t, "G1", "E5", "dev1", "setpoint", func(m *domain.Metric) bool { return m.Value == 12 && !m.Writable })
}
