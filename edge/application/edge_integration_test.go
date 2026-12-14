package application_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/mqtt"
	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/storage"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/core/shared/mqtt/protobuf"
	"github.com/fabianmerino/sparkplug-go/core/testutil/mqtttest"
	"github.com/fabianmerino/sparkplug-go/edge/application/session"
	"github.com/fabianmerino/sparkplug-go/edge/application/storeforward"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

const timeout = 20 * time.Second

type edgeStack struct {
	client  *mqtt.EdgeNodeClient
	session *session.Session
	sf      *storeforward.Service
	buffer  *storage.BBoltMetricBuffer
}

func inventory() []session.Device {
	return []session.Device{
		{ID: "plc1", Source: "test", Metrics: []ports.MetricInfo{{Name: "temp", DataType: "Float"}, {Name: "count", DataType: "UInt32"}}},
		{ID: "plc2", Source: "test", Metrics: []ports.MetricInfo{{Name: "run", DataType: "Boolean"}}},
	}
}

func startEdge(t *testing.T, broker *mqtttest.Broker, clientID, bufferPath string) *edgeStack {
	t.Helper()
	client, err := mqtt.NewEdgeNodeClient(broker.URL(), clientID, "", "", "G", "E")
	require.NoError(t, err)
	buffer, err := storage.NewBBoltMetricBuffer(bufferPath, 0)
	require.NoError(t, err)

	sess := session.New(client, session.Options{RetryMin: 50 * time.Millisecond})
	require.NoError(t, sess.SetInventory(inventory()))
	sf := storeforward.New(sess, buffer, time.Hour, session.IsPermanent)
	sess.OnReady(sf.TriggerFlush)
	sess.Start()

	st := &edgeStack{client: client, session: sess, sf: sf, buffer: buffer}
	t.Cleanup(func() { st.close() })
	return st
}

func (s *edgeStack) close() {
	s.sf.Stop()
	s.session.Stop()
	_ = s.client.Disconnect()
	_ = s.buffer.Close()
}

// assertBirthsBeforeData checks, for every NBIRTH in msgs, that all DBIRTHs
// follow it before any DDATA, and that seq is continuous from 0.
func assertSessionOrdering(t *testing.T, msgs []mqtttest.Message, devices int) {
	t.Helper()
	var expectSeq uint64
	inBirth := false
	dbirths := 0
	for _, m := range mqtttest.Filter(msgs, "NBIRTH", "DBIRTH", "DDATA", "DDEATH", "NDATA") {
		switch m.MessageType() {
		case "NBIRTH":
			expectSeq = 0
			inBirth, dbirths = true, 0
		case "DBIRTH":
			dbirths++
			if dbirths == devices {
				inBirth = false
			}
		case "DDATA":
			assert.False(t, inBirth, "DDATA published before every DBIRTH (seq %d)", m.Sparkplug.GetSeq())
		}
		assert.Equal(t, expectSeq, m.Sparkplug.GetSeq(), "seq of %s %s", m.MessageType(), m.DeviceID())
		expectSeq = (expectSeq + 1) % 256
	}
}

func TestStartupBuffersDataUntilAnnounced(t *testing.T) {
	broker := mqtttest.StartBroker(t)
	edge := startEdge(t, broker, "edge-startup", filepath.Join(t.TempDir(), "buf.db"))

	// The driver produces data before the MQTT connection exists.
	require.NoError(t, edge.sf.PublishDeviceData("plc1", []ports.MetricPayload{{Name: "temp", DataType: "Float", Value: 20.0, Timestamp: 1000}}))
	assert.Equal(t, 1, edge.sf.Pending())

	require.NoError(t, edge.client.Connect())
	msgs := broker.WaitFor(timeout, "replayed DDATA", func(m []mqtttest.Message) bool {
		return mqtttest.Count(m, "DDATA") == 1
	})
	assertSessionOrdering(t, msgs, 2)
	assert.Equal(t, []string{"NBIRTH", "DBIRTH", "DBIRTH", "DDATA"}, types(mqtttest.Filter(msgs, "NBIRTH", "DBIRTH", "DDATA")))

	ddata := protobuf.DecodeMetrics(mqtttest.Filter(msgs, "DDATA")[0].Sparkplug)
	assert.True(t, ddata[0].IsHistorical)
	assert.Equal(t, int64(1000), ddata[0].Timestamp)
	require.Eventually(t, func() bool { return edge.sf.Pending() == 0 }, timeout, 10*time.Millisecond)

	// The DBIRTH declares every metric; the unread ones are typed nulls.
	dbirth := protobuf.DecodeMetrics(mqtttest.Filter(msgs, "DBIRTH")[0].Sparkplug)
	byName := map[string]protobuf.DecodedMetric{}
	for _, m := range dbirth {
		byName[m.Name] = m
	}
	assert.Equal(t, float32(20.0), byName["temp"].Value)
	assert.True(t, byName["count"].IsNull)
	assert.Equal(t, "UInt32", string(byName["count"].DataType))
}

func TestReconnectReannouncesBeforeReplayingQueue(t *testing.T) {
	broker := mqtttest.StartBroker(t)
	edge := startEdge(t, broker, "edge-reconnect", filepath.Join(t.TempDir(), "buf.db"))
	require.NoError(t, edge.client.Connect())
	require.Eventually(t, edge.session.Ready, timeout, 10*time.Millisecond)

	require.NoError(t, edge.sf.PublishDeviceData("plc2", []ports.MetricPayload{{Name: "run", DataType: "Boolean", Value: true}}))
	broker.WaitFor(timeout, "live DDATA", func(m []mqtttest.Message) bool { return mqtttest.Count(m, "DDATA") == 1 })

	// Broker outage; data keeps flowing from the driver meanwhile.
	broker.Stop()
	broker.Reset()
	require.Eventually(t, func() bool { return !edge.session.Ready() }, timeout, 10*time.Millisecond)
	for i := 1; i <= 3; i++ {
		require.NoError(t, edge.sf.PublishDeviceData("plc1", []ports.MetricPayload{
			{Name: "count", DataType: "UInt32", Value: i, Timestamp: int64(5000 + i)},
		}))
	}
	assert.Equal(t, 3, edge.sf.Pending())
	broker.Start()

	msgs := broker.WaitFor(timeout, "reconnect and replay", func(m []mqtttest.Message) bool {
		return mqtttest.Count(m, "DDATA") == 3
	})
	assertSessionOrdering(t, msgs, 2)

	var counts []any
	for _, m := range mqtttest.Filter(msgs, "DDATA") {
		d := protobuf.DecodeMetrics(m.Sparkplug)[0]
		assert.True(t, d.IsHistorical)
		counts = append(counts, d.Value)
		assert.Equal(t, int64(5000)+int64(d.Value.(uint)), d.Timestamp, "capture time preserved")
	}
	assert.Equal(t, []any{uint(1), uint(2), uint(3)}, counts, "FIFO order")
	assert.GreaterOrEqual(t, bdSeqOf(t, mqtttest.Filter(msgs, "NBIRTH")[0].Sparkplug), int64(1), "new connection, new bdSeq")
}

func TestRebirthRequestReannouncesBeforeNextData(t *testing.T) {
	broker := mqtttest.StartBroker(t)
	edge := startEdge(t, broker, "edge-rebirth", filepath.Join(t.TempDir(), "buf.db"))
	require.NoError(t, edge.client.Connect())
	require.Eventually(t, edge.session.Ready, timeout, 10*time.Millisecond)

	p, err := protobuf.CreateSparkplugPayload([]ports.MetricPayload{{Name: mqtt.MetricNodeRebirth, DataType: "Boolean", Value: true}})
	require.NoError(t, err)
	data, _ := proto.Marshal(p)
	broker.Reset()
	require.NoError(t, broker.Publish("spBv1.0/G/NCMD/E", data, false))

	broker.WaitFor(timeout, "rebirth", func(m []mqtttest.Message) bool { return mqtttest.Count(m, "DBIRTH") == 2 })
	require.NoError(t, edge.sf.PublishDeviceData("plc2", []ports.MetricPayload{{Name: "run", DataType: "Boolean", Value: false}}))
	msgs := broker.WaitFor(timeout, "DDATA after rebirth", func(m []mqtttest.Message) bool { return mqtttest.Count(m, "DDATA") == 1 })
	assert.Equal(t, []string{"NBIRTH", "DBIRTH", "DBIRTH", "DDATA"}, types(mqtttest.Filter(msgs, "NBIRTH", "DBIRTH", "DDATA")))
	assertSessionOrdering(t, msgs, 2)
}

func TestSeqWrapsAfter255(t *testing.T) {
	broker := mqtttest.StartBroker(t)
	edge := startEdge(t, broker, "edge-wrap", filepath.Join(t.TempDir(), "buf.db"))
	require.NoError(t, edge.client.Connect())
	require.Eventually(t, edge.session.Ready, timeout, 10*time.Millisecond)

	for i := 0; i < 300; i++ {
		require.NoError(t, edge.sf.PublishDeviceData("plc1", []ports.MetricPayload{{Name: "count", DataType: "UInt32", Value: i}}))
	}
	msgs := broker.WaitFor(timeout, "300 DDATA", func(m []mqtttest.Message) bool { return mqtttest.Count(m, "DDATA") == 300 })
	assertSessionOrdering(t, msgs, 2)
	last := mqtttest.Filter(msgs, "DDATA")[299].Sparkplug.GetSeq()
	assert.Equal(t, uint64((2+300)%256), last)
}

func TestQueueSurvivesRestartAndReplaysWithCaptureTime(t *testing.T) {
	broker := mqtttest.StartBroker(t)
	path := filepath.Join(t.TempDir(), "buf.db")

	// First run: never connects, buffers one sample and shuts down.
	buf, err := storage.NewBBoltMetricBuffer(path, 0)
	require.NoError(t, err)
	require.NoError(t, buf.Enqueue("plc1", []ports.MetricPayload{{Name: "temp", DataType: "Float", Value: 7.5, Timestamp: 123456}}))
	// Legacy entry from an older version: no capture timestamp.
	require.NoError(t, buf.Enqueue("plc1", []ports.MetricPayload{{Name: "temp", DataType: "Float", Value: 8.5}}))
	// Entry for a device removed from the configuration.
	require.NoError(t, buf.Enqueue("removed", []ports.MetricPayload{{Name: "x", DataType: "Float", Value: 1}}))
	require.NoError(t, buf.Enqueue("plc2", []ports.MetricPayload{{Name: "run", DataType: "Boolean", Value: true, Timestamp: 999}}))
	require.NoError(t, buf.Close())

	// Second run: reopens the queue and replays it after the births.
	edge := startEdge(t, broker, "edge-restart", path)
	assert.Equal(t, 4, edge.sf.Pending())
	before := time.Now().UnixMilli()
	require.NoError(t, edge.client.Connect())

	msgs := broker.WaitFor(timeout, "replay of persisted queue", func(m []mqtttest.Message) bool {
		return mqtttest.Count(m, "DDATA") == 3
	})
	assertSessionOrdering(t, msgs, 2)
	ddata := mqtttest.Filter(msgs, "DDATA")

	first := ddata[0].Sparkplug
	m := protobuf.DecodeMetrics(first)[0]
	assert.Equal(t, float32(7.5), m.Value)
	assert.Equal(t, int64(123456), m.Timestamp, "exact capture time")
	assert.True(t, m.IsHistorical)
	assert.GreaterOrEqual(t, int64(first.GetTimestamp()), before, "payload timestamp is the send time")

	legacy := ddata[1].Sparkplug.Metrics[0]
	assert.Nil(t, legacy.Timestamp, "legacy entry without capture time omits the metric timestamp")
	assert.True(t, legacy.GetIsHistorical())

	assert.Equal(t, "plc2", ddata[2].DeviceID(), "valid entry after the obsolete one is still replayed in order")
	require.Eventually(t, func() bool { return edge.sf.Pending() == 0 }, timeout, 10*time.Millisecond,
		"obsolete entry was discarded instead of blocking the queue")
}

func types(msgs []mqtttest.Message) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.MessageType()
	}
	return out
}

func bdSeqOf(t *testing.T, p *protobuf.Payload) int64 {
	for _, m := range protobuf.DecodeMetrics(p) {
		if m.Name == mqtt.MetricBdSeq {
			return m.Value.(int64)
		}
	}
	t.Fatal("bdSeq not found")
	return -1
}
