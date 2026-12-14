// Package timescalestore keeps the metric history in PostgreSQL, using
// TimescaleDB (hypertable, compression, chunk-based retention) when the
// extension is available and plain PostgreSQL otherwise.
package timescalestore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/history"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Options tunes the store.
type Options struct {
	// ChunkInterval is the hypertable chunk size (default 1 day).
	ChunkInterval time.Duration
	// CompressAfter compresses chunks older than this (default 2 days;
	// negative disables compression). Only with TimescaleDB.
	CompressAfter time.Duration
	// Timeout bounds each statement (default 15 s).
	Timeout time.Duration
}

// Store implements history.Store on PostgreSQL.
type Store struct {
	pool        *pgxpool.Pool
	timeout     time.Duration
	hypertable  bool
	compressing bool
}

var _ history.Store = (*Store)(nil)

const schema = `
CREATE TABLE IF NOT EXISTS metric_history (
    metric_id text             NOT NULL,
    t         timestamptz      NOT NULL,
    v         double precision,
    s         text             NOT NULL DEFAULT '',
    gap       boolean          NOT NULL DEFAULT false,
    PRIMARY KEY (metric_id, t)
)`

// Open connects to PostgreSQL (a URL like postgres://user:pass@host/db) and
// prepares the schema.
func Open(ctx context.Context, url string, opts Options) (*Store, error) {
	if opts.ChunkInterval <= 0 {
		opts.ChunkInterval = 24 * time.Hour
	}
	if opts.CompressAfter == 0 {
		opts.CompressAfter = 48 * time.Hour
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 15 * time.Second
	}
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, fmt.Errorf("history database: %w", err)
	}
	pingCtx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("history database unreachable: %w", err)
	}
	s := &Store{pool: pool, timeout: opts.Timeout}
	if err := s.init(ctx, opts); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) init(ctx context.Context, opts Options) error {
	c, cancel := context.WithTimeout(ctx, 2*s.timeout)
	defer cancel()
	if _, err := s.pool.Exec(c, schema); err != nil {
		return fmt.Errorf("create history schema: %w", err)
	}
	// TimescaleDB is optional: without the extension the table is plain.
	if _, err := s.pool.Exec(c, `CREATE EXTENSION IF NOT EXISTS timescaledb`); err != nil {
		log.Printf("History: TimescaleDB not available (%v); using plain PostgreSQL", err)
		return nil
	}
	_, err := s.pool.Exec(c,
		`SELECT create_hypertable('metric_history', 't', chunk_time_interval => $1::interval, if_not_exists => true)`,
		interval(opts.ChunkInterval))
	if err != nil {
		return fmt.Errorf("create hypertable: %w", err)
	}
	s.hypertable = true
	if opts.CompressAfter > 0 {
		if _, err := s.pool.Exec(c, `ALTER TABLE metric_history SET (timescaledb.compress, timescaledb.compress_segmentby = 'metric_id', timescaledb.compress_orderby = 't')`); err != nil {
			return fmt.Errorf("enable compression: %w", err)
		}
		if _, err := s.pool.Exec(c, `SELECT add_compression_policy('metric_history', $1::interval, if_not_exists => true)`, interval(opts.CompressAfter)); err != nil {
			return fmt.Errorf("compression policy: %w", err)
		}
		s.compressing = true
	}
	return nil
}

// Hypertable reports whether the history runs on a TimescaleDB hypertable.
func (s *Store) Hypertable() bool { return s.hypertable }

func interval(d time.Duration) string { return fmt.Sprintf("%d seconds", int64(d.Seconds())) }

func (s *Store) ctx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), s.timeout)
}

const upsert = `INSERT INTO metric_history (metric_id, t, v, s, gap) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (metric_id, t) DO UPDATE SET v = EXCLUDED.v, s = EXCLUDED.s, gap = EXCLUDED.gap`

// Append stores samples; a sample with the same metric and time replaces
// the previous one.
func (s *Store) Append(batch []history.Sample) error {
	if len(batch) == 0 {
		return nil
	}
	ctx, cancel := s.ctx()
	defer cancel()
	b := &pgx.Batch{}
	for _, sm := range batch {
		b.Queue(upsert, sm.MetricID, sm.T.UTC(), sm.V, sm.S, sm.Gap)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	res := tx.SendBatch(ctx, b)
	for range batch {
		if _, err := res.Exec(); err != nil {
			_ = res.Close()
			return err
		}
	}
	if err := res.Close(); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Range returns the points of a metric with from <= t < to, in order.
func (s *Store) Range(metricID string, from, to time.Time) ([]history.Point, error) {
	ctx, cancel := s.ctx()
	defer cancel()
	rows, err := s.pool.Query(ctx,
		`SELECT t, v, s, gap FROM metric_history WHERE metric_id = $1 AND t >= $2 AND t < $3 ORDER BY t`,
		metricID, from.UTC(), to.UTC())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []history.Point
	for rows.Next() {
		var p history.Point
		if err := rows.Scan(&p.T, &p.V, &p.S, &p.Gap); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Prune deletes points older than before and returns how many rows were
// deleted individually. On a hypertable whole expired chunks are dropped
// first, which is cheap and not counted.
func (s *Store) Prune(before time.Time) (int, error) {
	ctx, cancel := s.ctx()
	defer cancel()
	if s.hypertable {
		if _, err := s.pool.Exec(ctx, `SELECT drop_chunks('metric_history', older_than => $1::timestamptz)`, before.UTC()); err != nil {
			return 0, fmt.Errorf("drop chunks: %w", err)
		}
	}
	tag, err := s.pool.Exec(ctx, `DELETE FROM metric_history WHERE t < $1`, before.UTC())
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// Delete removes every point of a metric.
func (s *Store) Delete(metricID string) error {
	ctx, cancel := s.ctx()
	defer cancel()
	_, err := s.pool.Exec(ctx, `DELETE FROM metric_history WHERE metric_id = $1`, metricID)
	return err
}

// Close closes the connection pool.
func (s *Store) Close() error {
	s.pool.Close()
	return nil
}

// Ping checks the connection.
func (s *Store) Ping(ctx context.Context) error {
	if s.pool == nil {
		return errors.New("closed")
	}
	return s.pool.Ping(ctx)
}
