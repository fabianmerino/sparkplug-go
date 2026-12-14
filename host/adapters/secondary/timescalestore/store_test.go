package timescalestore

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/history"
	"github.com/fabianmerino/sparkplug-go/host/history/historytest"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The tests need a PostgreSQL (ideally TimescaleDB) and skip without
// SPARKPLUG_TEST_POSTGRES_URL, e.g.
//
//	docker run -d -p 5432:5432 -e POSTGRES_PASSWORD=sparkplug timescale/timescaledb:latest-pg17
//	SPARKPLUG_TEST_POSTGRES_URL=postgres://postgres:sparkplug@localhost/postgres go test ./adapters/secondary/timescalestore/
func testURL(t *testing.T) string {
	t.Helper()
	url := os.Getenv("SPARKPLUG_TEST_POSTGRES_URL")
	if url == "" {
		t.Skip("SPARKPLUG_TEST_POSTGRES_URL not set")
	}
	return url
}

// fresh drops the table so each test starts empty.
func fresh(t *testing.T, url string) {
	t.Helper()
	pool, err := pgxpool.New(context.Background(), url)
	require.NoError(t, err)
	defer pool.Close()
	_, err = pool.Exec(context.Background(), `DROP TABLE IF EXISTS metric_history`)
	require.NoError(t, err)
}

func open(t *testing.T) *Store {
	t.Helper()
	url := testURL(t)
	fresh(t, url)
	s, err := Open(context.Background(), url, Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestStoreContract(t *testing.T) {
	s := open(t)
	t.Logf("hypertable: %v", s.Hypertable())
	historytest.RunStoreContract(t, s)
}

func TestReopenKeepsDataAndIsIdempotent(t *testing.T) {
	url := testURL(t)
	fresh(t, url)
	ctx := context.Background()
	s, err := Open(ctx, url, Options{})
	require.NoError(t, err)
	v := 1.5
	now := time.Now().UTC().Truncate(time.Millisecond)
	require.NoError(t, s.Append([]history.Sample{{MetricID: "m", Point: history.Point{T: now, V: &v}}}))
	require.NoError(t, s.Close())

	s, err = Open(ctx, url, Options{}) // schema, hypertable and policies already exist
	require.NoError(t, err)
	defer s.Close()
	pts, err := s.Range("m", now.Add(-time.Minute), now.Add(time.Minute))
	require.NoError(t, err)
	require.Len(t, pts, 1)
	assert.Equal(t, 1.5, *pts[0].V)
}

func TestPruneDropsOldData(t *testing.T) {
	s := open(t)
	old := time.Now().Add(-40 * 24 * time.Hour).UTC()
	fresh := time.Now().UTC()
	v := 1.0
	require.NoError(t, s.Append([]history.Sample{
		{MetricID: "m", Point: history.Point{T: old, V: &v}},
		{MetricID: "m", Point: history.Point{T: fresh, V: &v}},
	}))
	_, err := s.Prune(time.Now().Add(-7 * 24 * time.Hour))
	require.NoError(t, err)
	pts, err := s.Range("m", old.Add(-time.Hour), fresh.Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, pts, 1)
	assert.WithinDuration(t, fresh, pts[0].T, time.Second)
}

func TestLargeBatch(t *testing.T) {
	s := open(t)
	t0 := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	var batch []history.Sample
	for i := 0; i < 5000; i++ {
		v := float64(i)
		batch = append(batch, history.Sample{MetricID: fmt.Sprintf("m%d", i%10), Point: history.Point{T: t0.Add(time.Duration(i) * time.Millisecond * 100), V: &v}})
	}
	require.NoError(t, s.Append(batch))
	pts, err := s.Range("m3", t0, t0.Add(time.Hour))
	require.NoError(t, err)
	assert.Len(t, pts, 500)
}
