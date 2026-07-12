package ports

import "time"

// BufferedMetrics is a DDATA publication persisted while the MQTT broker is
// unreachable (store & forward).
type BufferedMetrics struct {
	Key      uint64 // assigned by the buffer, ordered FIFO
	DeviceID string
	Metrics  []MetricPayload
	QueuedAt time.Time
}

// MetricBuffer is a durable FIFO queue of device metric publications used to
// implement store & forward on the Edge Node.
type MetricBuffer interface {
	// Enqueue appends a publication to the queue. When the queue is full the
	// oldest entries are dropped to make room.
	Enqueue(deviceID string, metrics []MetricPayload) error

	// Peek returns up to limit entries from the head of the queue without
	// removing them.
	Peek(limit int) ([]BufferedMetrics, error)

	// Remove deletes entries by key after they have been published.
	Remove(keys []uint64) error

	// Len returns the number of buffered publications.
	Len() int

	// Close releases the underlying storage.
	Close() error

	private()
}
