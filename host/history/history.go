// Package history records metric samples received by the Primary Host and
// serves them back as time series, downsampled for long ranges.
package history

import (
	"time"
)

// Point is one sample. V is nil for values that cannot be plotted (strings,
// bytes, null) and for gaps (the metric went stale or offline).
type Point struct {
	T time.Time `json:"t"`
	V *float64  `json:"v"`
	// S is the textual value of non-numeric samples.
	S string `json:"s,omitempty"`
	// Gap marks the moment the metric lost its source (stale/offline).
	Gap bool `json:"gap,omitempty"`
}

// Bucket aggregates the numeric samples of a time slot.
type Bucket struct {
	T     time.Time `json:"t"` // start of the slot
	Min   float64   `json:"min"`
	Max   float64   `json:"max"`
	Avg   float64   `json:"avg"`
	Count int       `json:"count"`
}

// Query selects a time range.
type Query struct {
	From, To time.Time
	// MaxPoints above which the range is downsampled (default 1000, max
	// 10000). Zero uses the default.
	MaxPoints int
}

// Normalize applies defaults and bounds.
func (q Query) Normalize() Query {
	if q.MaxPoints <= 0 {
		q.MaxPoints = 1000
	}
	if q.MaxPoints > 10000 {
		q.MaxPoints = 10000
	}
	return q
}

// Series is the answer to a Query: raw points, or buckets when the range
// held more than MaxPoints samples.
type Series struct {
	MetricID    string    `json:"metric_id"`
	From        time.Time `json:"from"`
	To          time.Time `json:"to"`
	Downsampled bool      `json:"downsampled"`
	Points      []Point   `json:"points"`
	Buckets     []Bucket  `json:"buckets,omitempty"`
	// Total is the number of raw samples in the range.
	Total int `json:"total"`
}

// Downsample groups points into n equal time slots between from and to.
// Gaps and non-numeric points are dropped; empty slots are omitted.
func Downsample(points []Point, from, to time.Time, n int) []Bucket {
	if n <= 0 || !from.Before(to) {
		return nil
	}
	width := to.Sub(from) / time.Duration(n)
	if width <= 0 {
		width = 1
	}
	var out []Bucket
	var cur *Bucket
	var sum float64
	flush := func() {
		if cur != nil && cur.Count > 0 {
			cur.Avg = sum / float64(cur.Count)
			out = append(out, *cur)
		}
	}
	for _, p := range points {
		if p.V == nil {
			continue
		}
		slot := from.Add(p.T.Sub(from) / width * width)
		if cur == nil || !slot.Equal(cur.T) {
			flush()
			cur = &Bucket{T: slot, Min: *p.V, Max: *p.V}
			sum = 0
		}
		v := *p.V
		cur.Count++
		sum += v
		if v < cur.Min {
			cur.Min = v
		}
		if v > cur.Max {
			cur.Max = v
		}
	}
	flush()
	return out
}
