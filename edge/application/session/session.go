// Package session coordinates the Sparkplug session of the Edge Node: the
// device inventory, the NBIRTH/DBIRTH announcement sequence and the gate
// that keeps DDATA (live or replayed) from being published before every
// device has been announced in the current MQTT session.
package session

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/mqtt"
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
)

var (
	// ErrNotReady is returned while the birth sequence of the current MQTT
	// session has not completed. It is transient: callers should keep the
	// data (store & forward) and retry.
	ErrNotReady = errors.New("sparkplug session not ready: births pending")
	// ErrUnknownDevice is returned for data of a device that is not in the
	// inventory. It is permanent for that data.
	ErrUnknownDevice = errors.New("device is not in the Edge Node inventory")
	// ErrNoKnownMetrics is returned when none of the metrics of a
	// publication are declared for the device. It is permanent for that data.
	ErrNoKnownMetrics = errors.New("no metric of the publication is declared for the device")
	// ErrDuplicateDevice is returned when two devices share an ID.
	ErrDuplicateDevice = errors.New("duplicate device ID")
)

// IsPermanent reports whether a publication error means the data can never
// be published with the current inventory (so it must not block a queue).
func IsPermanent(err error) bool {
	return errors.Is(err, ErrUnknownDevice) || errors.Is(err, ErrNoKnownMetrics)
}

// Transport is the MQTT side of the session; *mqtt.EdgeNodeClient
// implements it.
type Transport interface {
	SetBirthHandler(handler func(reason mqtt.BirthReason))
	SetConnectionLostHandler(handler func())
	SetDeviceCommandHandler(handler func(deviceID string, metrics []*domain.Metric) error)
	IsOnline() bool
	PublishNodeBirthWithMetrics(metrics []ports.MetricPayload) error
	PublishNodeData(metrics []ports.MetricPayload) error
	PublishDeviceBirth(deviceID string, metrics []ports.MetricPayload) error
	PublishDeviceData(deviceID string, metrics []ports.MetricPayload) error
	PublishDeviceDeath(deviceID string) error
}

// CommandExecutor writes a value to a device; industrial drivers implement
// it through ExecuteCommand.
type CommandExecutor interface {
	ExecuteCommand(deviceID, command string, value any) error
}

// Device is one entry of the Edge Node inventory.
type Device struct {
	ID       string
	Source   string // driver name, for diagnostics
	Metrics  []ports.MetricInfo
	Executor CommandExecutor
}

// Options tunes the session.
type Options struct {
	// RetryMin and RetryMax bound the backoff between failed birth
	// sequences. Defaults: 1s and 30s.
	RetryMin time.Duration
	RetryMax time.Duration
}

type deviceState struct {
	spec     Device
	declared map[string]ports.MetricInfo
	last     map[string]ports.MetricPayload
	warned   map[string]bool
}

// Session is safe for concurrent use.
type Session struct {
	transport Transport
	opts      Options

	mu        sync.Mutex // serializes births, data and inventory changes
	ready     bool
	devices   map[string]*deviceState
	order     []string
	nodeState map[string]ports.MetricPayload // node metrics announced in NBIRTH

	hooksMu    sync.Mutex
	readyHooks []func()

	birthReq chan struct{}
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	started  bool
}

// New creates a session on top of transport. Call SetInventory and Start
// before connecting the transport.
func New(transport Transport, opts Options) *Session {
	if opts.RetryMin <= 0 {
		opts.RetryMin = time.Second
	}
	if opts.RetryMax < opts.RetryMin {
		opts.RetryMax = 30 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Session{
		transport: transport,
		opts:      opts,
		devices:   make(map[string]*deviceState),
		nodeState: make(map[string]ports.MetricPayload),
		birthReq:  make(chan struct{}, 1),
		ctx:       ctx,
		cancel:    cancel,
	}
}

// Start wires the session to the transport and starts the birth loop.
func (s *Session) Start() {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.mu.Unlock()

	s.transport.SetBirthHandler(func(reason mqtt.BirthReason) {
		log.Printf("Session: birth requested (%s)", reason)
		s.RequestBirth()
	})
	s.transport.SetConnectionLostHandler(s.markNotReady)
	s.transport.SetDeviceCommandHandler(s.handleDeviceCommand)

	s.wg.Add(1)
	go s.birthLoop()
}

// Stop ends the birth loop. Pending retries are cancelled.
func (s *Session) Stop() {
	s.cancel()
	s.wg.Wait()
}

// OnReady registers a callback run (in its own goroutine) every time a
// birth sequence completes, e.g. to flush store & forward immediately.
func (s *Session) OnReady(hook func()) {
	s.hooksMu.Lock()
	defer s.hooksMu.Unlock()
	s.readyHooks = append(s.readyHooks, hook)
}

// Ready reports whether DDATA can currently be published.
func (s *Session) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ready
}

// Devices returns the IDs of the inventory, in announcement order.
func (s *Session) Devices() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.order...)
}

// ValidateInventory checks that device IDs are unique and non-empty.
func ValidateInventory(devices []Device) error {
	seen := make(map[string]string, len(devices))
	for _, d := range devices {
		if d.ID == "" {
			return fmt.Errorf("device of %s has an empty ID", d.Source)
		}
		if prev, ok := seen[d.ID]; ok {
			return fmt.Errorf("%w %q (declared by %s and %s)", ErrDuplicateDevice, d.ID, prev, d.Source)
		}
		seen[d.ID] = d.Source
	}
	return nil
}

// SetInventory replaces the device inventory. Devices that disappear are
// announced with DDEATH and the whole node is re-announced (NBIRTH + every
// DBIRTH) before more data is accepted. Last known values are kept for
// devices and metrics that survive the change.
func (s *Session) SetInventory(devices []Device) error {
	if err := ValidateInventory(devices); err != nil {
		return err
	}

	s.mu.Lock()
	wasReady := s.ready
	next := make(map[string]*deviceState, len(devices))
	order := make([]string, 0, len(devices))
	for _, d := range devices {
		st := &deviceState{
			spec:     d,
			declared: make(map[string]ports.MetricInfo, len(d.Metrics)),
			last:     make(map[string]ports.MetricPayload),
			warned:   make(map[string]bool),
		}
		for _, m := range d.Metrics {
			st.declared[m.Name] = m
		}
		if old, ok := s.devices[d.ID]; ok {
			for name, v := range old.last {
				if _, still := st.declared[name]; still {
					st.last[name] = v
				}
			}
		}
		next[d.ID] = st
		order = append(order, d.ID)
	}

	var removed []string
	for id := range s.devices {
		if _, ok := next[id]; !ok {
			removed = append(removed, id)
		}
	}
	sort.Strings(removed)

	changed := len(removed) > 0 || len(s.order) != len(order) || inventoryChanged(s.devices, next)
	s.devices = next
	s.order = order
	if changed {
		s.ready = false
	}

	if wasReady && s.transport.IsOnline() {
		for _, id := range removed {
			if err := s.transport.PublishDeviceDeath(id); err != nil {
				log.Printf("Session: DDEATH for removed device %s failed: %v", id, err)
			}
		}
	}
	s.mu.Unlock()

	if changed && s.started {
		s.RequestBirth()
	}
	return nil
}

func inventoryChanged(prev, next map[string]*deviceState) bool {
	for id, n := range next {
		p, ok := prev[id]
		if !ok || len(p.declared) != len(n.declared) {
			return true
		}
		for name, m := range n.declared {
			if pm, ok := p.declared[name]; !ok || domain.ParseMetricDataType(string(pm.DataType)) != domain.ParseMetricDataType(string(m.DataType)) {
				return true
			}
		}
	}
	return false
}

// SetNodeMetrics records node-level metrics (e.g. driver health). They are
// part of every NBIRTH; changes of already announced metrics are published
// as NDATA when the session is ready, new metric names trigger a rebirth.
func (s *Session) SetNodeMetrics(metrics []ports.MetricPayload) error {
	s.mu.Lock()
	newName := false
	for _, m := range metrics {
		if _, ok := s.nodeState[m.Name]; !ok {
			newName = true
		}
		s.nodeState[m.Name] = m
	}
	ready := s.ready
	if newName {
		s.ready = false
	}
	var err error
	if ready && !newName {
		err = s.transport.PublishNodeData(metrics)
	}
	s.mu.Unlock()

	if newName && s.started {
		s.RequestBirth()
	}
	return err
}

// RequestBirth asks the birth loop to (re)announce the node and every
// device. Data is blocked until the sequence completes.
func (s *Session) RequestBirth() {
	s.mu.Lock()
	s.ready = false
	s.mu.Unlock()
	select {
	case s.birthReq <- struct{}{}:
	default:
	}
}

func (s *Session) markNotReady() {
	s.mu.Lock()
	s.ready = false
	s.mu.Unlock()
}

func (s *Session) birthLoop() {
	defer s.wg.Done()
	backoff := s.opts.RetryMin
	var retry <-chan time.Time

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.birthReq:
		case <-retry:
		}
		retry = nil

		if !s.transport.IsOnline() {
			// The next connection triggers a new birth request.
			continue
		}

		if err := s.announce(); err != nil {
			log.Printf("Session: birth sequence failed: %v (retrying in %s)", err, backoff)
			retry = time.After(backoff)
			backoff *= 2
			if backoff > s.opts.RetryMax {
				backoff = s.opts.RetryMax
			}
			continue
		}
		backoff = s.opts.RetryMin
		s.runReadyHooks()
	}
}

// announce publishes NBIRTH and every DBIRTH atomically with respect to
// data publications.
func (s *Session) announce() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ready = false

	nodeMetrics := make([]ports.MetricPayload, 0, len(s.nodeState))
	names := make([]string, 0, len(s.nodeState))
	for name := range s.nodeState {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		nodeMetrics = append(nodeMetrics, s.nodeState[name])
	}

	if err := s.transport.PublishNodeBirthWithMetrics(nodeMetrics); err != nil {
		return err
	}
	for _, id := range s.order {
		if err := s.transport.PublishDeviceBirth(id, s.devices[id].birthMetrics()); err != nil {
			return fmt.Errorf("DBIRTH %s: %w", id, err)
		}
	}
	s.ready = true
	log.Printf("Session: announced node and %d device(s); data enabled", len(s.order))
	return nil
}

func (s *Session) runReadyHooks() {
	s.hooksMu.Lock()
	hooks := append([]func(){}, s.readyHooks...)
	s.hooksMu.Unlock()
	for _, h := range hooks {
		go h()
	}
}

// birthMetrics lists every declared metric with its last known value, or a
// typed null when no reading exists yet.
func (d *deviceState) birthMetrics() []ports.MetricPayload {
	out := make([]ports.MetricPayload, 0, len(d.spec.Metrics))
	for _, info := range d.spec.Metrics {
		dt := string(domain.ParseMetricDataType(string(info.DataType)))
		props := &ports.MetricProperties{Writable: info.Writable, Unit: info.Unit, Description: info.Description}
		if last, ok := d.last[info.Name]; ok {
			last.DataType = dt
			last.IsHistorical = false
			last.Properties = props
			out = append(out, last)
			continue
		}
		out = append(out, ports.MetricPayload{
			Name:       info.Name,
			DataType:   dt,
			Value:      nil,
			Timestamp:  time.Now().UnixMilli(),
			Properties: props,
		})
	}
	return out
}

// PublishDeviceData publishes DDATA once the session is ready. Metrics not
// declared for the device are dropped (with a log), values always update
// the last known state used by the next DBIRTH.
func (s *Session) PublishDeviceData(deviceID string, metrics []ports.MetricPayload) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	dev, ok := s.devices[deviceID]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownDevice, deviceID)
	}

	known := make([]ports.MetricPayload, 0, len(metrics))
	for _, m := range metrics {
		info, declared := dev.declared[m.Name]
		if !declared {
			if !dev.warned[m.Name] {
				log.Printf("Session: dropping metric %q of device %s: not declared in its DBIRTH", m.Name, deviceID)
				dev.warned[m.Name] = true
			}
			continue
		}
		m.DataType = string(domain.ParseMetricDataType(string(info.DataType)))
		known = append(known, m)
		if prev, seen := dev.last[m.Name]; !seen || m.Timestamp >= prev.Timestamp {
			cur := m
			cur.IsHistorical = false
			dev.last[m.Name] = cur
		}
	}
	if len(known) == 0 {
		return fmt.Errorf("%w: %s", ErrNoKnownMetrics, deviceID)
	}

	if !s.ready {
		return ErrNotReady
	}
	if err := s.transport.PublishDeviceData(deviceID, known); err != nil {
		if errors.Is(err, mqtt.ErrNotConnected) {
			s.ready = false
		}
		return err
	}
	return nil
}

// handleDeviceCommand routes DCMD metrics to the driver that owns the device.
func (s *Session) handleDeviceCommand(deviceID string, metrics []*domain.Metric) error {
	s.mu.Lock()
	dev, ok := s.devices[deviceID]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownDevice, deviceID)
	}

	var errs []error
	for _, m := range metrics {
		if m.Name == mqtt.MetricDeviceRebirth {
			if v, isBool := m.Value.(bool); isBool && v {
				if err := s.rebirthDevice(deviceID); err != nil {
					errs = append(errs, err)
				}
			}
			continue
		}
		info, declared := dev.declared[m.Name]
		if !declared || !info.Writable {
			errs = append(errs, fmt.Errorf("metric %q of device %s is not writable", m.Name, deviceID))
			continue
		}
		if dev.spec.Executor == nil {
			errs = append(errs, fmt.Errorf("device %s has no command executor", deviceID))
			continue
		}
		log.Printf("Session: writing %s/%s = %v", deviceID, m.Name, m.Value)
		if err := dev.spec.Executor.ExecuteCommand(deviceID, m.Name, m.Value); err != nil {
			errs = append(errs, fmt.Errorf("write %s/%s: %w", deviceID, m.Name, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Session) rebirthDevice(deviceID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	dev, ok := s.devices[deviceID]
	if !ok || !s.ready {
		return nil
	}
	return s.transport.PublishDeviceBirth(deviceID, dev.birthMetrics())
}
