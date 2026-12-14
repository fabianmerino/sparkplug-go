// Package storeforward keeps Edge Node data that cannot be published (broker
// unreachable, Sparkplug session not announced yet) in a durable FIFO and
// replays it, in order and flagged as historical, once publishing works.
package storeforward

import (
	"log"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/ports"
)

const flushBatchSize = 100

// Publisher publishes device data; the Edge Node session implements it.
type Publisher interface {
	PublishDeviceData(deviceID string, metrics []ports.MetricPayload) error
}

// Service decorates a Publisher with a durable buffer. New data queues
// behind any pending backlog so the capture order is never violated.
type Service struct {
	next          Publisher
	buffer        ports.MetricBuffer
	flushInterval time.Duration
	isPermanent   func(error) bool

	publishMu sync.Mutex // keeps buffered and live publications ordered
	trigger   chan struct{}
	stopCh    chan struct{}
	stopOnce  sync.Once
	wg        sync.WaitGroup
}

// New wraps next and starts the background flusher. isPermanent classifies
// errors that mean an entry can never be published (e.g. its device left
// the inventory); such entries are discarded with a log instead of
// blocking the queue.
func New(next Publisher, buffer ports.MetricBuffer, flushInterval time.Duration, isPermanent func(error) bool) *Service {
	if flushInterval <= 0 {
		flushInterval = 5 * time.Second
	}
	if isPermanent == nil {
		isPermanent = func(error) bool { return false }
	}
	s := &Service{
		next:          next,
		buffer:        buffer,
		flushInterval: flushInterval,
		isPermanent:   isPermanent,
		trigger:       make(chan struct{}, 1),
		stopCh:        make(chan struct{}),
	}
	s.wg.Add(1)
	go s.flushLoop()
	return s
}

// PublishDeviceData publishes directly when the queue is empty; otherwise it
// enqueues behind the backlog. Data that cannot be published now is buffered
// instead of lost.
func (s *Service) PublishDeviceData(deviceID string, metrics []ports.MetricPayload) error {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()

	if s.buffer.Len() > 0 {
		return s.enqueue(deviceID, metrics)
	}

	err := s.next.PublishDeviceData(deviceID, metrics)
	switch {
	case err == nil:
		return nil
	case s.isPermanent(err):
		return err
	default:
		return s.enqueue(deviceID, metrics)
	}
}

func (s *Service) enqueue(deviceID string, metrics []ports.MetricPayload) error {
	stamped := make([]ports.MetricPayload, len(metrics))
	now := time.Now().UnixMilli()
	for i, m := range metrics {
		if m.Timestamp == 0 {
			m.Timestamp = now // capture time is at the latest now
		}
		stamped[i] = m
	}
	if err := s.buffer.Enqueue(deviceID, stamped); err != nil {
		log.Printf("StoreForward: failed to buffer metrics for device %s: %v", deviceID, err)
		return err
	}
	return nil
}

// TriggerFlush asks the flusher to drain the queue now (e.g. right after a
// birth sequence) instead of waiting for the next tick.
func (s *Service) TriggerFlush() {
	select {
	case s.trigger <- struct{}{}:
	default:
	}
}

// Stop ends the flusher; buffered data stays on disk for the next run.
func (s *Service) Stop() {
	s.stopOnce.Do(func() { close(s.stopCh) })
	s.wg.Wait()
}

// Pending returns the number of buffered publications.
func (s *Service) Pending() int {
	return s.buffer.Len()
}

func (s *Service) flushLoop() {
	defer s.wg.Done()
	ticker := time.NewTicker(s.flushInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
		case <-s.trigger:
		}
		s.Flush()
	}
}

// Flush drains the queue in FIFO order until it is empty or a publication
// fails transiently. Replayed metrics are flagged as historical.
func (s *Service) Flush() {
	if s.buffer.Len() == 0 {
		return
	}
	s.publishMu.Lock()
	defer s.publishMu.Unlock()

	flushed, discarded := 0, 0
	defer func() {
		if flushed > 0 || discarded > 0 {
			log.Printf("StoreForward: flushed %d, discarded %d, %d pending", flushed, discarded, s.buffer.Len())
		}
	}()

	for {
		select {
		case <-s.stopCh:
			return
		default:
		}

		entries, err := s.buffer.Peek(flushBatchSize)
		if err != nil {
			log.Printf("StoreForward: failed to read buffer: %v", err)
			return
		}
		if len(entries) == 0 {
			return
		}

		done := make([]uint64, 0, len(entries))
		for _, entry := range entries {
			err := s.next.PublishDeviceData(entry.DeviceID, historical(entry.Metrics))
			switch {
			case err == nil:
				flushed++
			case s.isPermanent(err):
				log.Printf("StoreForward: discarding entry %d for device %s: %v", entry.Key, entry.DeviceID, err)
				discarded++
			default:
				if rmErr := s.buffer.Remove(done); rmErr != nil {
					log.Printf("StoreForward: failed to remove published entries: %v", rmErr)
				}
				return
			}
			done = append(done, entry.Key)
		}
		if err := s.buffer.Remove(done); err != nil {
			log.Printf("StoreForward: failed to remove published entries: %v", err)
			return
		}
	}
}

func historical(metrics []ports.MetricPayload) []ports.MetricPayload {
	out := make([]ports.MetricPayload, len(metrics))
	for i, m := range metrics {
		m.IsHistorical = true
		out[i] = m
	}
	return out
}
