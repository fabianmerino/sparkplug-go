// Package historystore keeps the metric history in a BBolt file: one nested
// bucket per metric, keyed by the big-endian sample time in nanoseconds, so
// a range is a cursor seek and pruning deletes from the front.
package historystore

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/history"
	bolt "go.etcd.io/bbolt"
)

var rootBucket = []byte("metrics")

// Store implements history.Store.
type Store struct{ db *bolt.DB }

var _ history.Store = (*Store)(nil)

// Open opens or creates the history database.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, err
		}
	}
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 5 * time.Second, NoFreelistSync: true})
	if err != nil {
		return nil, fmt.Errorf("open history db %s: %w", path, err)
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists(rootBucket)
		return err
	}); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

type record struct {
	V *float64 `json:"v,omitempty"`
	S string   `json:"s,omitempty"`
	G bool     `json:"g,omitempty"`
}

func key(t time.Time) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, uint64(t.UnixNano()))
	return b
}

func timeOf(k []byte) time.Time { return time.Unix(0, int64(binary.BigEndian.Uint64(k))) }

func (s *Store) Append(batch []history.Sample) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		root := tx.Bucket(rootBucket)
		buckets := map[string]*bolt.Bucket{}
		for _, smp := range batch {
			if smp.T.UnixNano() < 0 {
				continue
			}
			b := buckets[smp.MetricID]
			if b == nil {
				var err error
				if b, err = root.CreateBucketIfNotExists([]byte(smp.MetricID)); err != nil {
					return err
				}
				b.FillPercent = 0.95 // appends are mostly in time order
				buckets[smp.MetricID] = b
			}
			data, err := json.Marshal(record{V: smp.V, S: smp.S, G: smp.Gap})
			if err != nil {
				return err
			}
			if err := b.Put(key(smp.T), data); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) Range(metricID string, from, to time.Time) ([]history.Point, error) {
	var out []history.Point
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(rootBucket).Bucket([]byte(metricID))
		if b == nil {
			return nil
		}
		c := b.Cursor()
		start := from
		if start.UnixNano() < 0 {
			start = time.Unix(0, 0)
		}
		end := to.UnixNano()
		for k, v := c.Seek(key(start)); k != nil && int64(binary.BigEndian.Uint64(k)) < end; k, v = c.Next() {
			var r record
			if err := json.Unmarshal(v, &r); err != nil {
				return err
			}
			out = append(out, history.Point{T: timeOf(k), V: r.V, S: r.S, Gap: r.G})
		}
		return nil
	})
	return out, err
}

func (s *Store) Prune(before time.Time) (int, error) {
	n := 0
	limit := key(before)
	err := s.db.Update(func(tx *bolt.Tx) error {
		root := tx.Bucket(rootBucket)
		var empty [][]byte
		err := root.ForEachBucket(func(name []byte) error {
			b := root.Bucket(name)
			c := b.Cursor()
			for k, _ := c.First(); k != nil && string(k) < string(limit); k, _ = c.First() {
				if err := b.Delete(k); err != nil {
					return err
				}
				n++
			}
			if k, _ := b.Cursor().First(); k == nil {
				empty = append(empty, append([]byte(nil), name...))
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, name := range empty {
			if err := root.DeleteBucket(name); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

func (s *Store) Delete(metricID string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		err := tx.Bucket(rootBucket).DeleteBucket([]byte(metricID))
		if err == bolt.ErrBucketNotFound {
			return nil
		}
		return err
	})
}
