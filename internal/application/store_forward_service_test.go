package application

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/internal/adapters/secondary/storage"
	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeEdgeNode is a controllable EdgeNodeService stub.
type fakeEdgeNode struct {
	ports.Sealed
	mu        sync.Mutex
	offline   bool
	published []publication
}

type publication struct {
	DeviceID string
	Metrics  []ports.MetricPayload
}

func (f *fakeEdgeNode) setOffline(offline bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.offline = offline
}

func (f *fakeEdgeNode) publications() []publication {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]publication, len(f.published))
	copy(out, f.published)
	return out
}

func (f *fakeEdgeNode) PublishDeviceData(deviceID string, metrics []ports.MetricPayload) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.offline {
		return errors.New("broker unreachable")
	}
	f.published = append(f.published, publication{DeviceID: deviceID, Metrics: metrics})
	return nil
}

func (f *fakeEdgeNode) Connect() error                { return nil }
func (f *fakeEdgeNode) Disconnect() error             { return nil }
func (f *fakeEdgeNode) PublishNodeBirth() error       { return nil }
func (f *fakeEdgeNode) PublishNodeDeath() error       { return nil }
func (f *fakeEdgeNode) PublishDeviceDeath(string) error { return nil }
func (f *fakeEdgeNode) PublishDeviceBirth(string, []ports.MetricPayload) error { return nil }
func (f *fakeEdgeNode) RegisterMetricHandler(func(string, string, string, domain.MetricDataType, any) error) {
}
func (f *fakeEdgeNode) RegisterDeviceCommandHandler(string, func([]*domain.Metric) error) {}
func (f *fakeEdgeNode) AddDevice(string) error                                            { return nil }
func (f *fakeEdgeNode) RemoveDevice(string) error                                         { return nil }
func (f *fakeEdgeNode) Connected() <-chan struct{}                                        { return nil }

func newTestBuffer(t *testing.T, maxMessages int) *storage.BBoltMetricBuffer {
	t.Helper()
	buffer, err := storage.NewBBoltMetricBuffer(filepath.Join(t.TempDir(), "buffer.db"), maxMessages)
	require.NoError(t, err)
	t.Cleanup(func() { buffer.Close() })
	return buffer
}

func testMetrics(name string, value float64) []ports.MetricPayload {
	return []ports.MetricPayload{{
		Name:      name,
		DataType:  "Float",
		Value:     value,
		Timestamp: time.Now().UnixMilli(),
	}}
}

func TestBBoltMetricBuffer_FIFO(t *testing.T) {
	buffer := newTestBuffer(t, 0)

	require.NoError(t, buffer.Enqueue("dev1", testMetrics("m", 1)))
	require.NoError(t, buffer.Enqueue("dev2", testMetrics("m", 2)))
	require.NoError(t, buffer.Enqueue("dev3", testMetrics("m", 3)))
	assert.Equal(t, 3, buffer.Len())

	entries, err := buffer.Peek(10)
	require.NoError(t, err)
	require.Len(t, entries, 3)
	assert.Equal(t, "dev1", entries[0].DeviceID)
	assert.Equal(t, "dev2", entries[1].DeviceID)
	assert.Equal(t, "dev3", entries[2].DeviceID)

	require.NoError(t, buffer.Remove([]uint64{entries[0].Key, entries[1].Key}))
	assert.Equal(t, 1, buffer.Len())

	entries, err = buffer.Peek(10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "dev3", entries[0].DeviceID)
}

func TestBBoltMetricBuffer_DropsOldestWhenFull(t *testing.T) {
	buffer := newTestBuffer(t, 2)

	require.NoError(t, buffer.Enqueue("dev1", testMetrics("m", 1)))
	require.NoError(t, buffer.Enqueue("dev2", testMetrics("m", 2)))
	require.NoError(t, buffer.Enqueue("dev3", testMetrics("m", 3)))

	assert.Equal(t, 2, buffer.Len())

	entries, err := buffer.Peek(10)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, "dev2", entries[0].DeviceID)
	assert.Equal(t, "dev3", entries[1].DeviceID)
}

func TestBBoltMetricBuffer_SurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "buffer.db")

	buffer, err := storage.NewBBoltMetricBuffer(path, 0)
	require.NoError(t, err)
	require.NoError(t, buffer.Enqueue("dev1", testMetrics("m", 1)))
	require.NoError(t, buffer.Close())

	reopened, err := storage.NewBBoltMetricBuffer(path, 0)
	require.NoError(t, err)
	defer reopened.Close()

	assert.Equal(t, 1, reopened.Len())
	entries, err := reopened.Peek(10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "dev1", entries[0].DeviceID)
}

func TestStoreForward_DirectPublishWhenOnline(t *testing.T) {
	inner := &fakeEdgeNode{}
	buffer := newTestBuffer(t, 0)

	service := NewStoreForwardService(inner, buffer, time.Hour) // flusher effectively idle
	defer service.Disconnect()

	require.NoError(t, service.PublishDeviceData("dev1", testMetrics("m", 1)))

	assert.Len(t, inner.publications(), 1)
	assert.Equal(t, 0, buffer.Len())
}

func TestStoreForward_BuffersWhileOfflineAndFlushesInOrder(t *testing.T) {
	inner := &fakeEdgeNode{}
	buffer := newTestBuffer(t, 0)

	service := NewStoreForwardService(inner, buffer, 50*time.Millisecond)
	defer service.Disconnect()

	inner.setOffline(true)

	require.NoError(t, service.PublishDeviceData("dev1", testMetrics("m", 1)))
	require.NoError(t, service.PublishDeviceData("dev1", testMetrics("m", 2)))
	require.NoError(t, service.PublishDeviceData("dev2", testMetrics("m", 3)))

	assert.Equal(t, 3, buffer.Len())
	assert.Empty(t, inner.publications())

	inner.setOffline(false)

	require.Eventually(t, func() bool {
		return buffer.Len() == 0
	}, 3*time.Second, 20*time.Millisecond, "buffer should drain after reconnection")

	published := inner.publications()
	require.Len(t, published, 3)
	assert.Equal(t, float64(1), published[0].Metrics[0].Value)
	assert.Equal(t, float64(2), published[1].Metrics[0].Value)
	assert.Equal(t, float64(3), published[2].Metrics[0].Value)
}

func TestStoreForward_NewDataQueuesBehindBacklog(t *testing.T) {
	inner := &fakeEdgeNode{}
	buffer := newTestBuffer(t, 0)

	service := NewStoreForwardService(inner, buffer, time.Hour) // manual control
	defer service.Disconnect()

	inner.setOffline(true)
	require.NoError(t, service.PublishDeviceData("dev1", testMetrics("m", 1)))

	// Back online, but backlog exists: new data must not overtake it.
	inner.setOffline(false)
	require.NoError(t, service.PublishDeviceData("dev1", testMetrics("m", 2)))

	assert.Empty(t, inner.publications(), "nothing published directly while backlog pending")
	assert.Equal(t, 2, buffer.Len())

	entries, err := buffer.Peek(10)
	require.NoError(t, err)
	require.Len(t, entries, 2)
	assert.Equal(t, float64(1), entries[0].Metrics[0].Value.(float64))
	assert.Equal(t, float64(2), entries[1].Metrics[0].Value.(float64))
}
