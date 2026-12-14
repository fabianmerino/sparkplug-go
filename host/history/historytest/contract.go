// Package historytest holds the behaviour every history.Store must have.
package historytest

import (
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/history"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func f(v float64) *float64 { return &v }

// RunStoreContract exercises an empty store.
func RunStoreContract(t *testing.T, s history.Store) {
	t.Helper()
	t0 := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	at := func(sec int) time.Time { return t0.Add(time.Duration(sec) * time.Second) }

	require.NoError(t, s.Append([]history.Sample{
		{MetricID: "m1", Point: history.Point{T: at(2), V: f(2)}},
		{MetricID: "m1", Point: history.Point{T: at(0), V: f(0)}}, // out of order
		{MetricID: "m1", Point: history.Point{T: at(1), S: "text"}},
		{MetricID: "m1", Point: history.Point{T: at(3), Gap: true}},
		{MetricID: "m2", Point: history.Point{T: at(1), V: f(10)}},
	}))
	require.NoError(t, s.Append([]history.Sample{{MetricID: "m1", Point: history.Point{T: at(2), V: f(22)}}}))

	pts, err := s.Range("m1", at(0), at(10))
	require.NoError(t, err)
	require.Len(t, pts, 4)
	for i, p := range pts {
		assert.True(t, at(i).Equal(p.T), "ordered by time")
	}
	assert.Equal(t, 0.0, *pts[0].V)
	assert.Equal(t, "text", pts[1].S)
	assert.Nil(t, pts[1].V)
	assert.Equal(t, 22.0, *pts[2].V, "same timestamp replaces the sample")
	assert.True(t, pts[3].Gap)

	pts, _ = s.Range("m1", at(1), at(3))
	assert.Len(t, pts, 2, "from inclusive, to exclusive")
	pts, _ = s.Range("unknown", at(0), at(10))
	assert.Empty(t, pts)

	n, err := s.Prune(at(2))
	require.NoError(t, err)
	assert.Equal(t, 3, n)
	pts, _ = s.Range("m1", at(0), at(10))
	assert.Len(t, pts, 2)
	pts, _ = s.Range("m2", at(0), at(10))
	assert.Empty(t, pts)

	require.NoError(t, s.Delete("m1"))
	require.NoError(t, s.Delete("m1"))
	pts, _ = s.Range("m1", at(0), at(10))
	assert.Empty(t, pts)
}
