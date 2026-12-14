package history_test

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/host/history"
	"github.com/fabianmerino/sparkplug-go/host/history/historytest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMemoryStoreContract(t *testing.T) { historytest.RunStoreContract(t, history.NewMemoryStore()) }

func TestNewPoint(t *testing.T) {
	p := history.NewPoint(time.Unix(1, 0), true)
	assert.Equal(t, 1.0, *p.V)
	p = history.NewPoint(time.Unix(1, 0), int16(-3))
	assert.Equal(t, -3.0, *p.V)
	p = history.NewPoint(time.Unix(1, 0), "RUN")
	assert.Nil(t, p.V)
	assert.Equal(t, "RUN", p.S)
	p = history.NewPoint(time.Unix(1, 0), nil)
	assert.Nil(t, p.V)
	p = history.NewPoint(time.Unix(1, 0), strings.Repeat("x", 5000))
	assert.Equal(t, "5000 bytes", p.S)
}

func TestDownsample(t *testing.T) {
	t0 := time.Unix(0, 0)
	var pts []history.Point
	for i := 0; i < 100; i++ {
		v := float64(i)
		pts = append(pts, history.Point{T: t0.Add(time.Duration(i) * time.Second), V: &v})
	}
	pts = append(pts, history.Point{T: t0.Add(50 * time.Second), Gap: true})
	b := history.Downsample(pts, t0, t0.Add(100*time.Second), 10)
	require.Len(t, b, 10)
	assert.Equal(t, 0.0, b[0].Min)
	assert.Equal(t, 9.0, b[0].Max)
	assert.Equal(t, 4.5, b[0].Avg)
	assert.Equal(t, 10, b[0].Count)
	assert.True(t, t0.Add(90*time.Second).Equal(b[9].T))
}

type nopPublisher struct {
	ports.Sealed
	mu      sync.Mutex
	metrics int
}

func (n *nopPublisher) PublishNodeUpdate(*domain.Node) error     { return nil }
func (n *nopPublisher) PublishDeviceUpdate(*domain.Device) error { return nil }
func (n *nopPublisher) PublishMetricUpdate(*domain.Metric) error {
	n.mu.Lock()
	n.metrics++
	n.mu.Unlock()
	return nil
}
func (n *nopPublisher) PublishCommandResult(bool, string) error { return nil }

func TestRecorderThroughPublisher(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	store := history.NewMemoryStore()
	rec := history.NewRecorder(store, history.RecorderOptions{
		Retention: time.Hour, FlushInterval: time.Hour, Now: func() time.Time { return now },
	})
	next := &nopPublisher{}
	pub := history.NewPublisher(next, rec)

	// An old sample is pruned at start.
	old := 1.0
	require.NoError(t, store.Append([]history.Sample{{MetricID: "m", Point: history.Point{T: now.Add(-2 * time.Hour), V: &old}}}))
	rec.Start()
	defer rec.Stop()

	for i := 0; i < 5; i++ {
		m := &domain.Metric{ID: "m", Value: float32(i), Quality: domain.MetricQualityGood, Timestamp: now.Add(time.Duration(i-10) * time.Second)}
		require.NoError(t, pub.PublishMetricUpdate(m))
	}
	require.NoError(t, pub.PublishMetricUpdate(&domain.Metric{ID: "m", Quality: domain.MetricQualityStale}))
	assert.Equal(t, 6, next.metrics, "updates are forwarded")

	s, err := rec.Query("m", history.Query{From: now.Add(-3 * time.Hour), To: now.Add(time.Second)})
	require.NoError(t, err)
	assert.Equal(t, 6, s.Total)
	assert.False(t, s.Downsampled)
	assert.True(t, s.Points[5].Gap)
	assert.Equal(t, 4.0, *s.Points[4].V)

	s, err = rec.Query("m", history.Query{From: now.Add(-time.Minute), To: now.Add(time.Second), MaxPoints: 2})
	require.NoError(t, err)
	assert.True(t, s.Downsampled)
	assert.Empty(t, s.Points)
	assert.NotEmpty(t, s.Buckets)
}
