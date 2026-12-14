package storeforward

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/storage"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errOffline = errors.New("offline")
var errGone = errors.New("gone")

type fakePublisher struct {
	mu        sync.Mutex
	offline   bool
	published []ports.MetricPayload
	devices   []string
}

func (f *fakePublisher) setOffline(v bool) {
	f.mu.Lock()
	f.offline = v
	f.mu.Unlock()
}

func (f *fakePublisher) PublishDeviceData(deviceID string, metrics []ports.MetricPayload) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if deviceID == "gone" {
		return errGone
	}
	if f.offline {
		return errOffline
	}
	f.devices = append(f.devices, deviceID)
	f.published = append(f.published, metrics...)
	return nil
}

func (f *fakePublisher) values() []any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []any
	for _, m := range f.published {
		out = append(out, m.Value)
	}
	return out
}

func newService(t *testing.T, pub Publisher) *Service {
	t.Helper()
	buf, err := storage.NewBBoltMetricBuffer(filepath.Join(t.TempDir(), "q.db"), 0)
	require.NoError(t, err)
	s := New(pub, buf, time.Hour, func(err error) bool { return errors.Is(err, errGone) })
	t.Cleanup(func() { s.Stop(); buf.Close() })
	return s
}

func m(v int) []ports.MetricPayload {
	return []ports.MetricPayload{{Name: "v", DataType: "Int32", Value: v, Timestamp: int64(1000 + v)}}
}

func TestLiveDataPublishesDirectlyWhenQueueEmpty(t *testing.T) {
	pub := &fakePublisher{}
	s := newService(t, pub)
	require.NoError(t, s.PublishDeviceData("d", m(1)))
	assert.Equal(t, []any{1}, pub.values())
	assert.False(t, pub.published[0].IsHistorical)
	assert.Equal(t, 0, s.Pending())
}

func TestOfflineDataIsBufferedAndReplayedInOrderAsHistorical(t *testing.T) {
	pub := &fakePublisher{offline: true}
	s := newService(t, pub)
	for i := 1; i <= 3; i++ {
		require.NoError(t, s.PublishDeviceData("d", m(i)))
	}
	assert.Equal(t, 3, s.Pending())

	pub.setOffline(false)
	// New live data must queue behind the backlog.
	require.NoError(t, s.PublishDeviceData("d", m(4)))
	assert.Empty(t, pub.values())

	s.Flush()
	vals := pub.values()
	require.Len(t, vals, 4)
	for i, v := range vals {
		assert.EqualValues(t, i+1, toInt(v))
		assert.True(t, pub.published[i].IsHistorical)
		assert.Equal(t, int64(1000+i+1), pub.published[i].Timestamp)
	}
	assert.Equal(t, 0, s.Pending())
}

func TestFlushStopsAtFirstTransientFailure(t *testing.T) {
	pub := &fakePublisher{offline: true}
	s := newService(t, pub)
	require.NoError(t, s.PublishDeviceData("d", m(1)))
	s.Flush()
	assert.Equal(t, 1, s.Pending())
}

func TestPermanentErrorsAreNotBufferedAndDoNotBlockTheQueue(t *testing.T) {
	pub := &fakePublisher{offline: true}
	s := newService(t, pub)
	assert.ErrorIs(t, s.PublishDeviceData("gone", m(0)), errGone, "permanent error with empty queue is returned, not buffered")
	assert.Equal(t, 0, s.Pending())
	require.NoError(t, s.PublishDeviceData("d", m(1)))
	require.NoError(t, s.PublishDeviceData("gone", m(1)), "queued behind backlog")
	require.NoError(t, s.PublishDeviceData("d", m(2)))
	pub.setOffline(false)

	s.Flush()
	assert.Equal(t, []string{"d", "d"}, pub.devices)
	assert.Equal(t, 0, s.Pending())

	assert.ErrorIs(t, s.PublishDeviceData("gone", m(4)), errGone, "with an empty queue the permanent error is returned")
}

func TestTriggerFlushDrainsWithoutWaitingForTick(t *testing.T) {
	pub := &fakePublisher{offline: true}
	s := newService(t, pub)
	require.NoError(t, s.PublishDeviceData("d", m(1)))
	pub.setOffline(false)
	s.TriggerFlush()
	require.Eventually(t, func() bool { return s.Pending() == 0 }, 2*time.Second, 10*time.Millisecond)
}

func TestMissingCaptureTimeIsStampedAtEnqueue(t *testing.T) {
	pub := &fakePublisher{offline: true}
	s := newService(t, pub)
	before := time.Now().UnixMilli()
	require.NoError(t, s.PublishDeviceData("d", []ports.MetricPayload{{Name: "v", DataType: "Int32", Value: 1}}))
	pub.setOffline(false)
	s.Flush()
	assert.GreaterOrEqual(t, pub.published[0].Timestamp, before)
}

func toInt(v any) int64 {
	switch x := v.(type) {
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case interface{ Int64() (int64, error) }:
		i, _ := x.Int64()
		return i
	}
	return -1
}
