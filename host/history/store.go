package history

import (
	"sort"
	"sync"
	"time"
)

// Sample is a point of one metric.
type Sample struct {
	MetricID string
	Point
}

// Store persists samples.
type Store interface {
	Append(batch []Sample) error
	// Range returns the points of a metric with From <= t < To, in order.
	Range(metricID string, from, to time.Time) ([]Point, error)
	// Prune deletes points older than before and returns how many.
	Prune(before time.Time) (int, error)
	// Delete removes every point of a metric.
	Delete(metricID string) error
	Close() error
}

// MemoryStore keeps samples in memory (tests, storage.type=memory).
type MemoryStore struct {
	mu     sync.Mutex
	series map[string][]Point
}

// NewMemoryStore creates an empty MemoryStore.
func NewMemoryStore() *MemoryStore { return &MemoryStore{series: map[string][]Point{}} }

func (m *MemoryStore) Append(batch []Sample) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range batch {
		pts := m.series[s.MetricID]
		i := sort.Search(len(pts), func(i int) bool { return !pts[i].T.Before(s.T) })
		if i < len(pts) && pts[i].T.Equal(s.T) {
			pts[i] = s.Point
			continue
		}
		pts = append(pts, Point{})
		copy(pts[i+1:], pts[i:])
		pts[i] = s.Point
		m.series[s.MetricID] = pts
	}
	return nil
}

func (m *MemoryStore) Range(metricID string, from, to time.Time) ([]Point, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Point
	for _, p := range m.series[metricID] {
		if !p.T.Before(from) && p.T.Before(to) {
			out = append(out, p)
		}
	}
	return out, nil
}

func (m *MemoryStore) Prune(before time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for id, pts := range m.series {
		i := sort.Search(len(pts), func(i int) bool { return !pts[i].T.Before(before) })
		n += i
		if i == len(pts) {
			delete(m.series, id)
		} else {
			m.series[id] = append([]Point(nil), pts[i:]...)
		}
	}
	return n, nil
}

func (m *MemoryStore) Delete(metricID string) error {
	m.mu.Lock()
	delete(m.series, metricID)
	m.mu.Unlock()
	return nil
}

func (m *MemoryStore) Close() error { return nil }
