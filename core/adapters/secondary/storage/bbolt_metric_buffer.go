package storage

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/ports"
	"go.etcd.io/bbolt"
)

var bufferBucket = []byte("buffered_metrics")

// bufferedEntry is the on-disk representation of a queued publication.
type bufferedEntry struct {
	DeviceID string                `json:"device_id"`
	Metrics  []ports.MetricPayload `json:"metrics"`
	QueuedAt time.Time             `json:"queued_at"`
}

// BBoltMetricBuffer is a durable FIFO queue backed by BBolt, used for the
// Edge Node's store & forward. Keys are monotonically increasing sequence
// numbers so iteration order is insertion order.
type BBoltMetricBuffer struct {
	ports.Sealed
	db          *bbolt.DB
	maxMessages int
	mu          sync.Mutex
	count       int
}

// NewBBoltMetricBuffer opens (or creates) the buffer database at path.
// maxMessages bounds the queue; 0 means unbounded.
func NewBBoltMetricBuffer(path string, maxMessages int) (*BBoltMetricBuffer, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("failed to create buffer directory: %w", err)
		}
	}

	db, err := bbolt.Open(path, 0o600, &bbolt.Options{Timeout: 5 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("failed to open buffer database %s: %w", path, err)
	}

	buffer := &BBoltMetricBuffer{db: db, maxMessages: maxMessages}

	err = db.Update(func(tx *bbolt.Tx) error {
		bucket, err := tx.CreateBucketIfNotExists(bufferBucket)
		if err != nil {
			return err
		}
		buffer.count = bucket.Stats().KeyN
		return nil
	})
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to initialize buffer bucket: %w", err)
	}

	if buffer.count > 0 {
		log.Printf("MetricBuffer: %d publication(s) pending from a previous run", buffer.count)
	}

	return buffer, nil
}

// Enqueue appends a publication, dropping the oldest entries when full.
func (b *BBoltMetricBuffer) Enqueue(deviceID string, metrics []ports.MetricPayload) error {
	data, err := json.Marshal(bufferedEntry{
		DeviceID: deviceID,
		Metrics:  metrics,
		QueuedAt: time.Now(),
	})
	if err != nil {
		return fmt.Errorf("failed to encode buffered metrics: %w", err)
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	dropped := 0
	err = b.db.Update(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket(bufferBucket)

		if b.maxMessages > 0 {
			cursor := bucket.Cursor()
			for b.count-dropped >= b.maxMessages {
				key, _ := cursor.First()
				if key == nil {
					break
				}
				if err := bucket.Delete(key); err != nil {
					return err
				}
				dropped++
			}
		}

		seq, err := bucket.NextSequence()
		if err != nil {
			return err
		}

		return bucket.Put(sequenceKey(seq), data)
	})
	if err != nil {
		return fmt.Errorf("failed to enqueue metrics: %w", err)
	}

	b.count = b.count - dropped + 1
	if dropped > 0 {
		log.Printf("MetricBuffer: queue full, dropped %d oldest publication(s)", dropped)
	}
	return nil
}

// Peek returns up to limit entries from the head of the queue.
func (b *BBoltMetricBuffer) Peek(limit int) ([]ports.BufferedMetrics, error) {
	if limit <= 0 {
		return nil, nil
	}

	var entries []ports.BufferedMetrics

	err := b.db.View(func(tx *bbolt.Tx) error {
		cursor := tx.Bucket(bufferBucket).Cursor()

		for key, value := cursor.First(); key != nil && len(entries) < limit; key, value = cursor.Next() {
			var entry bufferedEntry
			// UseNumber keeps integer precision (UInt64/Int64) across the
			// JSON roundtrip; the Sparkplug encoder accepts json.Number.
			dec := json.NewDecoder(bytes.NewReader(value))
			dec.UseNumber()
			if err := dec.Decode(&entry); err != nil {
				log.Printf("MetricBuffer: skipping corrupt entry %d: %v", binary.BigEndian.Uint64(key), err)
				continue
			}

			entries = append(entries, ports.BufferedMetrics{
				Key:      binary.BigEndian.Uint64(key),
				DeviceID: entry.DeviceID,
				Metrics:  entry.Metrics,
				QueuedAt: entry.QueuedAt,
			})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to read buffered metrics: %w", err)
	}

	return entries, nil
}

// Remove deletes published entries by key.
func (b *BBoltMetricBuffer) Remove(keys []uint64) error {
	if len(keys) == 0 {
		return nil
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	removed := 0
	err := b.db.Update(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket(bufferBucket)
		for _, key := range keys {
			k := sequenceKey(key)
			if bucket.Get(k) == nil {
				continue
			}
			if err := bucket.Delete(k); err != nil {
				return err
			}
			removed++
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("failed to remove buffered metrics: %w", err)
	}

	b.count -= removed
	return nil
}

// Len returns the number of buffered publications.
func (b *BBoltMetricBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.count
}

// Close closes the underlying database.
func (b *BBoltMetricBuffer) Close() error {
	return b.db.Close()
}

func sequenceKey(seq uint64) []byte {
	key := make([]byte, 8)
	binary.BigEndian.PutUint64(key, seq)
	return key
}
