package application

import (
	"log"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/ports"
)

const flushBatchSize = 100

// StoreForwardService decorates an EdgeNodeService with a durable buffer:
// DDATA publications that cannot reach the broker are queued on disk and
// replayed in FIFO order once the connection is back. Metric timestamps are
// preserved, so historical values arrive with their original time.
type StoreForwardService struct {
	ports.EdgeNodeService
	buffer        ports.MetricBuffer
	flushInterval time.Duration
	publishMu     sync.Mutex // keeps buffered and live publications ordered
	stopCh        chan struct{}
	stopOnce      sync.Once
	wg            sync.WaitGroup
}

// NewStoreForwardService wraps inner with store & forward buffering and
// starts the background flusher.
//
// Deprecated: the Edge Node uses
// github.com/fabianmerino/sparkplug-go/edge/application/storeforward. This
// service is kept for compatibility and will be removed in a future core
// release.
func NewStoreForwardService(
	inner ports.EdgeNodeService,
	buffer ports.MetricBuffer,
	flushInterval time.Duration,
) *StoreForwardService {
	if flushInterval <= 0 {
		flushInterval = 5 * time.Second
	}

	s := &StoreForwardService{
		EdgeNodeService: inner,
		buffer:          buffer,
		flushInterval:   flushInterval,
		stopCh:          make(chan struct{}),
	}

	s.wg.Add(1)
	go s.flushLoop()

	return s
}

// PublishDeviceData publishes directly when the queue is empty; otherwise it
// enqueues behind the pending backlog so ordering is preserved. A failed
// direct publish is buffered instead of lost.
func (s *StoreForwardService) PublishDeviceData(deviceID string, metrics []ports.MetricPayload) error {
	s.publishMu.Lock()
	defer s.publishMu.Unlock()

	if s.buffer.Len() > 0 {
		// Backlog pending: don't overtake older data.
		return s.enqueue(deviceID, metrics)
	}

	if err := s.EdgeNodeService.PublishDeviceData(deviceID, metrics); err != nil {
		log.Printf("StoreForward: publish for device %s failed (%v), buffering %d metric(s)",
			deviceID, err, len(metrics))
		return s.enqueue(deviceID, metrics)
	}

	return nil
}

func (s *StoreForwardService) enqueue(deviceID string, metrics []ports.MetricPayload) error {
	if err := s.buffer.Enqueue(deviceID, metrics); err != nil {
		log.Printf("StoreForward: failed to buffer metrics for device %s: %v", deviceID, err)
		return err
	}
	return nil
}

// Disconnect stops the flusher before disconnecting the underlying service.
func (s *StoreForwardService) Disconnect() error {
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})
	s.wg.Wait()
	return s.EdgeNodeService.Disconnect()
}

// Pending returns the number of buffered publications (for logging/health).
func (s *StoreForwardService) Pending() int {
	return s.buffer.Len()
}

func (s *StoreForwardService) flushLoop() {
	defer s.wg.Done()

	ticker := time.NewTicker(s.flushInterval)
	defer ticker.Stop()

	for {
		select {
		case <-s.stopCh:
			return
		case <-ticker.C:
			s.flush()
		}
	}
}

// flush drains the queue in FIFO order until it is empty or a publish fails
// (broker still unreachable).
func (s *StoreForwardService) flush() {
	if s.buffer.Len() == 0 {
		return
	}

	s.publishMu.Lock()
	defer s.publishMu.Unlock()

	flushed := 0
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
			break
		}

		published := make([]uint64, 0, len(entries))
		for _, entry := range entries {
			if err := s.EdgeNodeService.PublishDeviceData(entry.DeviceID, entry.Metrics); err != nil {
				// Broker still unreachable: remove what we managed to send
				// and retry the rest on the next tick.
				if err := s.buffer.Remove(published); err != nil {
					log.Printf("StoreForward: failed to remove published entries: %v", err)
				}
				flushed += len(published)
				if flushed > 0 {
					log.Printf("StoreForward: flushed %d publication(s), %d still pending",
						flushed, s.buffer.Len())
				}
				return
			}
			published = append(published, entry.Key)
		}

		if err := s.buffer.Remove(published); err != nil {
			log.Printf("StoreForward: failed to remove published entries: %v", err)
			return
		}
		flushed += len(published)
	}

	if flushed > 0 {
		log.Printf("StoreForward: flushed %d buffered publication(s)", flushed)
	}
}
