package mqtt

import (
	"sync"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/core/shared/mqtt/protobuf"
	"github.com/fabianmerino/sparkplug-go/core/testutil/mqtttest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const waitTimeout = 10 * time.Second

func metricValue(t *testing.T, p *protobuf.Payload, name string) any {
	t.Helper()
	for _, m := range protobuf.DecodeMetrics(p) {
		if m.Name == name {
			return m.Value
		}
	}
	t.Fatalf("metric %q not found", name)
	return nil
}

func newTestEdgeClient(t *testing.T, broker *mqtttest.Broker, clientID string) *EdgeNodeClient {
	t.Helper()
	c, err := NewEdgeNodeClient(broker.URL(), clientID, "", "", "G1", "E1")
	require.NoError(t, err)
	return c
}

func TestEdgeClientBirthSeqAndBdSeqLifecycle(t *testing.T) {
	broker := mqtttest.StartBroker(t)
	c := newTestEdgeClient(t, broker, "edge-lifecycle")

	births := make(chan BirthReason, 10)
	c.SetBirthHandler(func(reason BirthReason) {
		require.NoError(t, c.PublishNodeBirthWithMetrics(nil))
		require.NoError(t, c.PublishDeviceBirth("dev1", []ports.MetricPayload{{Name: "temp", DataType: "Float", Value: nil}}))
		births <- reason
	})
	require.NoError(t, c.Connect())
	assert.Equal(t, BirthOnConnect, <-births)

	require.NoError(t, c.PublishDeviceData("dev1", []ports.MetricPayload{{Name: "temp", DataType: "Float", Value: 21.5}}))

	msgs := broker.WaitFor(waitTimeout, "NBIRTH, DBIRTH, DDATA", func(m []mqtttest.Message) bool {
		return mqtttest.Count(m, "DDATA") == 1
	})
	seqMsgs := mqtttest.Filter(msgs, "NBIRTH", "DBIRTH", "DDATA")
	require.Len(t, seqMsgs, 3)
	for i, m := range seqMsgs {
		assert.Equal(t, uint64(i), m.Sparkplug.GetSeq(), "seq of %s", m.MessageType())
	}
	nbirth := seqMsgs[0].Sparkplug
	assert.Equal(t, int64(0), metricValue(t, nbirth, MetricBdSeq))
	assert.Equal(t, false, metricValue(t, nbirth, MetricNodeRebirth))
	assert.True(t, seqMsgs[1].Sparkplug.Metrics[0].GetIsNull(), "DBIRTH may declare a metric without a value")

	// Ungraceful disconnect: the broker publishes the will with bdSeq 0.
	broker.Reset()
	require.True(t, broker.DisconnectClient("edge-lifecycle"))
	msgs = broker.WaitFor(waitTimeout, "will NDEATH and new NBIRTH", func(m []mqtttest.Message) bool {
		return mqtttest.Count(m, "NDEATH") == 1 && mqtttest.Count(m, "NBIRTH") == 1
	})
	ndeath := mqtttest.Filter(msgs, "NDEATH")[0].Sparkplug
	assert.Nil(t, ndeath.Seq, "NDEATH carries no seq")
	assert.Equal(t, int64(0), metricValue(t, ndeath, MetricBdSeq))
	nbirth = mqtttest.Filter(msgs, "NBIRTH")[0].Sparkplug
	assert.Equal(t, int64(1), metricValue(t, nbirth, MetricBdSeq), "bdSeq increments per connection")
	assert.Equal(t, uint64(0), nbirth.GetSeq(), "seq restarts with NBIRTH")
	assert.Equal(t, BirthOnConnect, <-births)

	// Graceful disconnect uses the bdSeq of the current connection.
	broker.Reset()
	require.NoError(t, c.Disconnect())
	msgs = broker.WaitFor(waitTimeout, "graceful NDEATH", func(m []mqtttest.Message) bool {
		return mqtttest.Count(m, "NDEATH") >= 1
	})
	assert.Equal(t, int64(1), metricValue(t, mqtttest.Filter(msgs, "NDEATH")[0].Sparkplug, MetricBdSeq))
}

func TestEdgeClientRebirthAndCommands(t *testing.T) {
	broker := mqtttest.StartBroker(t)
	c := newTestEdgeClient(t, broker, "edge-commands")

	births := make(chan BirthReason, 10)
	c.SetBirthHandler(func(reason BirthReason) {
		require.NoError(t, c.PublishNodeBirthWithMetrics(nil))
		births <- reason
	})

	var mu sync.Mutex
	var dcmd []string
	var ncmd []string
	c.SetDeviceCommandHandler(func(deviceID string, metrics []*domain.Metric) error {
		mu.Lock()
		defer mu.Unlock()
		for _, m := range metrics {
			dcmd = append(dcmd, deviceID+"/"+m.Name)
		}
		return nil
	})
	c.RegisterMetricHandler(func(_, _, name string, _ domain.MetricDataType, _ any) error {
		mu.Lock()
		defer mu.Unlock()
		ncmd = append(ncmd, name)
		return nil
	})

	require.NoError(t, c.Connect())
	defer c.Disconnect()
	assert.Equal(t, BirthOnConnect, <-births)

	publishCmd := func(topic string, metrics []ports.MetricPayload) {
		p, err := protobuf.CreateSparkplugPayload(metrics)
		require.NoError(t, err)
		data, err := proto.Marshal(p)
		require.NoError(t, err)
		require.NoError(t, broker.Publish(topic, data, false))
	}

	publishCmd("spBv1.0/G1/NCMD/E1", []ports.MetricPayload{{Name: MetricNodeRebirth, DataType: "Boolean", Value: true}})
	select {
	case r := <-births:
		assert.Equal(t, BirthOnRebirth, r)
	case <-time.After(waitTimeout):
		t.Fatal("rebirth not triggered")
	}

	publishCmd("spBv1.0/G1/NCMD/E1", []ports.MetricPayload{{Name: "Custom/Reset", DataType: "Boolean", Value: true}})
	publishCmd("spBv1.0/G1/DCMD/E1/plc7", []ports.MetricPayload{{Name: "setpoint", DataType: "Float", Value: 4.5}})

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(dcmd) == 1 && len(ncmd) == 1
	}, waitTimeout, 20*time.Millisecond)
	assert.Equal(t, []string{"plc7/setpoint"}, dcmd)
	assert.Equal(t, []string{"Custom/Reset"}, ncmd)
}

func TestEdgeClientPublishWhileDisconnectedFailsFast(t *testing.T) {
	broker := mqtttest.StartBroker(t)
	c := newTestEdgeClient(t, broker, "edge-offline")
	start := time.Now()
	err := c.PublishDeviceData("d", []ports.MetricPayload{{Name: "x", DataType: "Int32", Value: 1}})
	assert.ErrorIs(t, err, ErrNotConnected)
	assert.Less(t, time.Since(start), time.Second)
}

func TestEdgeClientDefaultBirthAnnouncesKnownDevices(t *testing.T) {
	broker := mqtttest.StartBroker(t)
	c := newTestEdgeClient(t, broker, "edge-default")
	require.NoError(t, c.AddDevice("dev1"))
	require.NoError(t, c.Connect())
	defer c.Disconnect()

	broker.WaitFor(waitTimeout, "default NBIRTH + DBIRTH", func(m []mqtttest.Message) bool {
		return mqtttest.Count(m, "NBIRTH") == 1 && mqtttest.Count(m, "DBIRTH") == 1
	})
}
