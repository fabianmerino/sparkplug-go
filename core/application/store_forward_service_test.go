package application

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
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

func (f *fakeEdgeNode) Connect() error                                         { return nil }
func (f *fakeEdgeNode) Disconnect() error                                      { return nil }
func (f *fakeEdgeNode) PublishNodeBirth() error                                { return nil }
func (f *fakeEdgeNode) PublishNodeDeath() error                                { return nil }
func (f *fakeEdgeNode) PublishDeviceDeath(string) error                        { return nil }
func (f *fakeEdgeNode) PublishDeviceBirth(string, []ports.MetricPayload) error { return nil }
func (f *fakeEdgeNode) RegisterMetricHandler(func(string, string, string, domain.MetricDataType, any) error) {
}
func (f *fakeEdgeNode) RegisterDeviceCommandHandler(string, func([]*domain.Metric) error) {}
func (f *fakeEdgeNode) AddDevice(string) error                                            { return nil }
func (f *fakeEdgeNode) RemoveDevice(string) error                                         { return nil }
func (f *fakeEdgeNode) Connected() <-chan struct{}                                        { return nil }

// fakeMetricBuffer is an in-memory ports.MetricBuffer used to exercise
// StoreForwardService's ordering/offline behavior without depending on a
// concrete storage adapter.
type fakeMetricBuffer struct {
	ports.Sealed
	mu      sync.Mutex
	entries []ports.BufferedMetrics
	nextKey uint64
}

func (b *fakeMetricBuffer) Enqueue(deviceID string, metrics []ports.MetricPayload) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextKey++
	b.entries = append(b.entries, ports.BufferedMetrics{
		Key:      b.nextKey,
		DeviceID: deviceID,
		Metrics:  metrics,
		QueuedAt: time.Now(),
	})
	return nil
}

func (b *fakeMetricBuffer) Peek(limit int) ([]ports.BufferedMetrics, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if limit > len(b.entries) {
		limit = len(b.entries)
	}
	out := make([]ports.BufferedMetrics, limit)
	copy(out, b.entries[:limit])
	return out, nil
}

func (b *fakeMetricBuffer) Remove(keys []uint64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	remove := make(map[uint64]bool, len(keys))
	for _, k := range keys {
		remove[k] = true
	}
	kept := b.entries[:0]
	for _, entry := range b.entries {
		if !remove[entry.Key] {
			kept = append(kept, entry)
		}
	}
	b.entries = kept
	return nil
}

func (b *fakeMetricBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.entries)
}

func (b *fakeMetricBuffer) Close() error { return nil }

func testMetrics(name string, value float64) []ports.MetricPayload {
	return []ports.MetricPayload{{
		Name:      name,
		DataType:  "Float",
		Value:     value,
		Timestamp: time.Now().UnixMilli(),
	}}
}

func TestStoreForward_DirectPublishWhenOnline(t *testing.T) {
	inner := &fakeEdgeNode{}
	buffer := &fakeMetricBuffer{}

	service := NewStoreForwardService(inner, buffer, time.Hour) // flusher effectively idle
	defer service.Disconnect()

	require.NoError(t, service.PublishDeviceData("dev1", testMetrics("m", 1)))

	assert.Len(t, inner.publications(), 1)
	assert.Equal(t, 0, buffer.Len())
}

func TestStoreForward_BuffersWhileOfflineAndFlushesInOrder(t *testing.T) {
	inner := &fakeEdgeNode{}
	buffer := &fakeMetricBuffer{}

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
	buffer := &fakeMetricBuffer{}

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
