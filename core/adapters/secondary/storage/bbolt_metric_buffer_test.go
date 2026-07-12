package storage

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestBuffer(t *testing.T, maxMessages int) *BBoltMetricBuffer {
	t.Helper()
	buffer, err := NewBBoltMetricBuffer(filepath.Join(t.TempDir(), "buffer.db"), maxMessages)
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

	buffer, err := NewBBoltMetricBuffer(path, 0)
	require.NoError(t, err)
	require.NoError(t, buffer.Enqueue("dev1", testMetrics("m", 1)))
	require.NoError(t, buffer.Close())

	reopened, err := NewBBoltMetricBuffer(path, 0)
	require.NoError(t, err)
	defer reopened.Close()

	assert.Equal(t, 1, reopened.Len())
	entries, err := reopened.Peek(10)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	assert.Equal(t, "dev1", entries[0].DeviceID)
}
