package domain

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestMetricApplySample(t *testing.T) {
	base := time.Now().Add(-time.Hour).Truncate(time.Millisecond)

	t.Run("newer sample replaces the value", func(t *testing.T) {
		m := &Metric{Value: 1, Timestamp: base}
		assert.True(t, m.ApplySample(2, base.Add(time.Second)))
		assert.Equal(t, 2, m.Value)
		assert.Equal(t, base.Add(time.Second), m.Timestamp)
	})

	t.Run("older sample is ignored", func(t *testing.T) {
		m := &Metric{Value: 1, Timestamp: base}
		assert.False(t, m.ApplySample(0, base.Add(-time.Second)))
		assert.Equal(t, 1, m.Value)
		assert.Equal(t, base, m.Timestamp)
	})

	t.Run("older sample replaces a null value", func(t *testing.T) {
		// Declared in a birth before the source was read; the device then
		// reports a source timestamp older than the birth.
		m := &Metric{Value: nil, Timestamp: base}
		assert.True(t, m.ApplySample("Running", base.Add(-time.Minute)))
		assert.Equal(t, "Running", m.Value)
		assert.Equal(t, base.Add(-time.Minute), m.Timestamp)
		assert.Equal(t, MetricQualityGood, m.Quality)
	})

	t.Run("zero timestamp means now", func(t *testing.T) {
		m := &Metric{Value: 1, Timestamp: base}
		assert.True(t, m.ApplySample(3, time.Time{}))
		assert.WithinDuration(t, time.Now(), m.Timestamp, time.Second)
	})
}
