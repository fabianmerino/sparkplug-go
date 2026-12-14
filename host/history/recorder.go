package history

import (
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
)

// RecorderOptions configures a Recorder.
type RecorderOptions struct {
	// Retention is how long samples are kept (default 7 days).
	Retention time.Duration
	// FlushInterval batches writes (default 1s).
	FlushInterval time.Duration
	// QueueSize bounds the pending samples; beyond it samples are dropped
	// and counted (default 65536).
	QueueSize int
	// PruneInterval is how often old samples are deleted (default 1h).
	PruneInterval time.Duration
	Now           func() time.Time
}

// Recorder buffers samples and writes them to a Store in batches, prunes
// expired samples, and answers queries.
type Recorder struct {
	store   Store
	opts    RecorderOptions
	queue   chan Sample
	dropped atomic.Uint64
	stop    chan struct{}
	done    sync.WaitGroup
	once    sync.Once
	flushMu sync.Mutex
}

// NewRecorder creates a Recorder; call Start to begin writing.
func NewRecorder(store Store, opts RecorderOptions) *Recorder {
	if opts.Retention <= 0 {
		opts.Retention = 7 * 24 * time.Hour
	}
	if opts.FlushInterval <= 0 {
		opts.FlushInterval = time.Second
	}
	if opts.QueueSize <= 0 {
		opts.QueueSize = 65536
	}
	if opts.PruneInterval <= 0 {
		opts.PruneInterval = time.Hour
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Recorder{store: store, opts: opts, queue: make(chan Sample, opts.QueueSize), stop: make(chan struct{})}
}

// Retention returns how long samples are kept.
func (r *Recorder) Retention() time.Duration { return r.opts.Retention }

// Dropped returns how many samples were discarded because the queue was full.
func (r *Recorder) Dropped() uint64 { return r.dropped.Load() }

// Record enqueues a sample without blocking.
func (r *Recorder) Record(metricID string, p Point) {
	select {
	case r.queue <- Sample{MetricID: metricID, Point: p}:
	default:
		if r.dropped.Add(1)%1000 == 1 {
			log.Printf("History: queue full, dropping samples (%d so far)", r.dropped.Load())
		}
	}
}

// RecordMetric records a metric update: its value when the quality is good,
// a gap otherwise.
func (r *Recorder) RecordMetric(m *domain.Metric) {
	if m == nil || m.ID == "" {
		return
	}
	if m.Quality != "" && m.Quality != domain.MetricQualityGood {
		r.Record(m.ID, Point{T: r.opts.Now(), Gap: true})
		return
	}
	ts := m.Timestamp
	if ts.IsZero() {
		ts = r.opts.Now()
	}
	r.Record(m.ID, NewPoint(ts, m.Value))
}

// Start launches the writer and the pruner.
func (r *Recorder) Start() {
	r.done.Add(1)
	go r.loop()
	r.prune()
}

// Stop flushes pending samples and stops the background work.
func (r *Recorder) Stop() {
	r.once.Do(func() {
		close(r.stop)
		r.done.Wait()
	})
}

func (r *Recorder) loop() {
	defer r.done.Done()
	flush := time.NewTicker(r.opts.FlushInterval)
	defer flush.Stop()
	prune := time.NewTicker(r.opts.PruneInterval)
	defer prune.Stop()
	for {
		select {
		case <-flush.C:
			r.Flush()
		case <-prune.C:
			r.prune()
		case <-r.stop:
			r.Flush()
			return
		}
	}
}

// Flush writes every queued sample now.
func (r *Recorder) Flush() {
	r.flushMu.Lock()
	defer r.flushMu.Unlock()
	var batch []Sample
	for {
		select {
		case s := <-r.queue:
			batch = append(batch, s)
			if len(batch) < 5000 {
				continue
			}
		default:
		}
		if len(batch) == 0 {
			return
		}
		if err := r.store.Append(batch); err != nil {
			log.Printf("History: writing %d samples: %v", len(batch), err)
		}
		if len(batch) < 5000 {
			return
		}
		batch = batch[:0]
	}
}

func (r *Recorder) prune() {
	n, err := r.store.Prune(r.opts.Now().Add(-r.opts.Retention))
	if err != nil {
		log.Printf("History: pruning: %v", err)
	} else if n > 0 {
		log.Printf("History: pruned %d samples older than %s", n, r.opts.Retention)
	}
}

// Query returns the samples of a metric in a range, downsampled to
// buckets when there are more than q.MaxPoints. Queued samples are flushed
// first so the answer includes the latest data.
func (r *Recorder) Query(metricID string, q Query) (*Series, error) {
	q = q.Normalize()
	r.Flush()
	points, err := r.store.Range(metricID, q.From, q.To)
	if err != nil {
		return nil, err
	}
	s := &Series{MetricID: metricID, From: q.From, To: q.To, Total: len(points), Points: points}
	if len(points) > q.MaxPoints {
		s.Downsampled = true
		s.Buckets = Downsample(points, q.From, q.To, q.MaxPoints/2)
		s.Points = nil
	}
	if s.Points == nil {
		s.Points = []Point{}
	}
	return s, nil
}

// Publisher decorates a MetricsPublisher, recording every metric update.
type Publisher struct {
	ports.Sealed
	next     ports.MetricsPublisher
	recorder *Recorder
}

// NewPublisher wraps next.
func NewPublisher(next ports.MetricsPublisher, recorder *Recorder) *Publisher {
	return &Publisher{next: next, recorder: recorder}
}

func (p *Publisher) PublishNodeUpdate(n *domain.Node) error { return p.next.PublishNodeUpdate(n) }
func (p *Publisher) PublishDeviceUpdate(d *domain.Device) error {
	return p.next.PublishDeviceUpdate(d)
}
func (p *Publisher) PublishMetricUpdate(m *domain.Metric) error {
	p.recorder.RecordMetric(m)
	return p.next.PublishMetricUpdate(m)
}
func (p *Publisher) PublishCommandResult(ok bool, msg string) error {
	return p.next.PublishCommandResult(ok, msg)
}
