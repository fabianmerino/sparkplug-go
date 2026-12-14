// Package lifecycle coordinates the industrial drivers of an Edge Node with
// its Sparkplug session: it builds the device inventory from the drivers,
// applies configuration reloads one at a time, keeps the inventory in step
// with each reload and publishes per-driver health as node metrics.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"sort"
	"sync"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/drivers"
	"github.com/fabianmerino/sparkplug-go/edge/application/session"
)

// Driver status values published in the "Drivers/<name>/Status" node
// metric.
const (
	StatusRunning      = "RUNNING"
	StatusDisconnected = "DISCONNECTED"
	StatusDegraded     = "DEGRADED"
	StatusConflict     = "INVENTORY_CONFLICT"
)

// Inventory is the part of the Sparkplug session the manager drives;
// *session.Session implements it.
type Inventory interface {
	SetInventory(devices []session.Device) error
	SetNodeMetrics(metrics []ports.MetricPayload) error
}

// Entry is a driver and the configuration file it was created from.
type Entry struct {
	ConfigPath string
	Driver     ports.IndustrialDriver
}

type driverState struct {
	path       string
	driver     ports.IndustrialDriver
	lastError  string
	conflict   bool
	lastStatus string
	lastConn   bool
	lastErr    string
	published  bool
	started    bool

	// Configuration file as last applied (see remote.go).
	content  string
	hash     string
	lastHash string // hash last published
	lastRev  int64
	result   string // outcome of the last configuration change
	revision int64  // configuration changes attempted
}

// Manager is safe for concurrent use; reloads are serialized.
type Manager struct {
	inv Inventory

	mu      sync.Mutex
	drivers []*driverState
	closed  bool
	remote  RemoteMode
}

// New creates a manager for the given drivers.
func New(inv Inventory, entries []Entry) *Manager {
	m := &Manager{inv: inv}
	for _, e := range entries {
		path := e.ConfigPath
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
		m.drivers = append(m.drivers, &driverState{path: path, driver: e.Driver})
	}
	return m
}

// Inventory builds the session inventory from every driver's devices.
func (m *Manager) Inventory() []session.Device {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.inventoryLocked()
}

func (m *Manager) inventoryLocked() []session.Device {
	var devices []session.Device
	for _, st := range m.drivers {
		devices = append(devices, devicesOf(st.driver)...)
	}
	return devices
}

func devicesOf(d ports.IndustrialDriver) []session.Device {
	var out []session.Device
	for _, info := range d.GetDevices() {
		out = append(out, session.Device{
			ID:       info.ID,
			Source:   d.Name(),
			Metrics:  info.Metrics,
			Executor: d,
		})
	}
	return out
}

// Apply pushes the current inventory and driver health to the session. Call
// it once at startup, before the session is started.
func (m *Manager) Apply() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, st := range m.drivers {
		st.content, st.hash = readConfig(st.path)
	}
	if err := m.inv.SetInventory(m.inventoryLocked()); err != nil {
		return err
	}
	return m.publishStatusLocked(true)
}

// Reload applies a changed configuration file to the driver created from
// it. It is meant as the drivers.ConfigWatcher callback. Errors are logged
// and reflected in the driver's node metrics.
func (m *Manager) Reload(configPath string) {
	if err := m.reload(configPath); err != nil {
		log.Printf("Lifecycle: %v", err)
	}
}

func (m *Manager) reload(configPath string) error {
	abs, err := filepath.Abs(configPath)
	if err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}

	var targets []*driverState
	for _, st := range m.drivers {
		if st.path == abs {
			targets = append(targets, st)
		}
	}
	if len(targets) == 0 {
		return fmt.Errorf("no driver uses %s", abs)
	}

	content, hash := readConfig(abs)
	if hash != "" && unchanged(targets, hash) {
		// Our own write (remote configuration) or a touch: nothing to apply.
		log.Printf("Lifecycle: %s unchanged, reload skipped", abs)
		return nil
	}
	return m.reloadTargetsLocked(targets, abs, content, hash)
}

// unchanged reports whether every driver of a file already runs the
// content with that hash, healthy. After a failed reload or a failed
// rollback the same content is applied again.
func unchanged(targets []*driverState, hash string) bool {
	for _, st := range targets {
		if st.hash != hash || st.lastError != "" {
			return false
		}
	}
	return true
}

func (m *Manager) reloadTargetsLocked(targets []*driverState, abs, content, hash string) error {
	errs := m.applyLocked(targets, abs, content, hash)
	return m.finishReloadLocked(errs)
}

// applyLocked reloads every target from abs and records the outcome.
func (m *Manager) applyLocked(targets []*driverState, abs, content, hash string) []error {
	var errs []error
	for _, st := range targets {
		name := st.driver.Name()
		st.revision++
		log.Printf("Lifecycle: reloading driver %s from %s", name, abs)
		if err := st.driver.ReloadConfig(abs); err != nil {
			st.lastError = err.Error()
			st.result = "rejected: " + err.Error()
			switch {
			case errors.Is(err, drivers.ErrRollbackFailed):
				errs = append(errs, fmt.Errorf("driver %s degraded: %w", name, err))
			default:
				// Rejected (or a driver without rollback support): the
				// previous configuration is still active.
				errs = append(errs, fmt.Errorf("driver %s kept its previous configuration: %w", name, err))
			}
			continue
		}
		st.lastError = ""
		st.result = "applied"
		st.content, st.hash = content, hash
		log.Printf("Lifecycle: driver %s reloaded", name)
	}
	return errs
}

func (m *Manager) finishReloadLocked(errs []error) error {
	if err := m.syncInventoryLocked(); err != nil {
		errs = append(errs, err)
	}
	if err := m.publishStatusLocked(false); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// syncInventoryLocked pushes the inventory after a reload. When device IDs
// of different drivers collide, the offending drivers are flagged and the
// session keeps the devices of the others.
func (m *Manager) syncInventoryLocked() error {
	for _, st := range m.drivers {
		st.conflict = false
	}
	err := m.inv.SetInventory(m.inventoryLocked())
	if !errors.Is(err, session.ErrDuplicateDevice) {
		return err
	}

	owners := map[string][]*driverState{}
	for _, st := range m.drivers {
		for _, d := range st.driver.GetDevices() {
			owners[d.ID] = append(owners[d.ID], st)
		}
	}
	for _, sts := range owners {
		if len(sts) > 1 {
			for _, st := range sts {
				st.conflict = true
			}
		}
	}
	var devices []session.Device
	for _, st := range m.drivers {
		if !st.conflict {
			devices = append(devices, devicesOf(st.driver)...)
		}
	}
	if err2 := m.inv.SetInventory(devices); err2 != nil {
		return err2
	}
	return fmt.Errorf("inventory conflict, devices of conflicting drivers withdrawn: %w", err)
}

// RefreshStatus retries drivers that failed to start and republishes
// driver health when it changed. Call it periodically: connection state
// changes without a reload.
func (m *Manager) RefreshStatus(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.startPendingLocked(ctx)
	return m.publishStatusLocked(false)
}

func (m *Manager) publishStatusLocked(force bool) error {
	var metrics []ports.MetricPayload
	for _, st := range m.drivers {
		status, connected := statusOf(st)
		configChanged := m.remote != RemoteOff && (st.hash != st.lastHash || st.revision != st.lastRev)
		if !force && st.published && status == st.lastStatus && connected == st.lastConn &&
			st.lastError == st.lastErr && !configChanged {
			continue
		}
		prefix := "Drivers/" + st.driver.Name() + "/"
		metrics = append(metrics,
			ports.MetricPayload{Name: prefix + "Type", DataType: string(domain.MetricDataTypeString), Value: st.driver.Type()},
			ports.MetricPayload{Name: prefix + "Status", DataType: string(domain.MetricDataTypeString), Value: status},
			ports.MetricPayload{Name: prefix + "Connected", DataType: string(domain.MetricDataTypeBoolean), Value: connected},
			ports.MetricPayload{Name: prefix + "LastError", DataType: string(domain.MetricDataTypeString), Value: st.lastError},
		)
		if m.remote != RemoteOff {
			metrics = append(metrics, m.configMetrics(st)...)
			st.lastHash, st.lastRev = st.hash, st.revision
		}
		st.lastStatus, st.lastConn, st.lastErr, st.published = status, connected, st.lastError, true
	}
	if len(metrics) == 0 {
		return nil
	}
	return m.inv.SetNodeMetrics(metrics)
}

type degradable interface{ Degraded() error }

func statusOf(st *driverState) (string, bool) {
	connected := st.driver.IsConnected()
	if dg, ok := st.driver.(degradable); ok && dg.Degraded() != nil {
		return StatusDegraded, connected
	}
	if st.conflict {
		return StatusConflict, connected
	}
	if !connected {
		return StatusDisconnected, connected
	}
	return StatusRunning, connected
}

// DriverStatus is a snapshot of one driver's health.
type DriverStatus struct {
	Name, Type, ConfigPath, Status, LastError string
	Connected                                 bool
}

// Status returns the health of every driver, sorted by name.
func (m *Manager) Status() []DriverStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]DriverStatus, 0, len(m.drivers))
	for _, st := range m.drivers {
		status, connected := statusOf(st)
		out = append(out, DriverStatus{
			Name: st.driver.Name(), Type: st.driver.Type(), ConfigPath: st.path,
			Status: status, LastError: st.lastError, Connected: connected,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Start initializes and starts every driver. A driver that fails is
// reported (status DISCONNECTED, LastError) and retried by RefreshStatus,
// so one unreachable device does not keep the others from running.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.startPendingLocked(ctx)
}

func (m *Manager) startPendingLocked(ctx context.Context) {
	for _, st := range m.drivers {
		if st.started || m.closed {
			continue
		}
		if err := startDriver(ctx, st.driver); err != nil {
			st.lastError = fmt.Sprintf("start: %v", err)
			log.Printf("Lifecycle: driver %s not started: %v", st.driver.Name(), err)
			continue
		}
		st.started = true
		st.lastError = ""
		log.Printf("Lifecycle: driver %s (%s) started", st.driver.Name(), st.driver.Type())
	}
}

func startDriver(ctx context.Context, d ports.IndustrialDriver) error {
	// A reload may already have connected a driver that failed to start.
	if !d.IsConnected() {
		if err := d.Init(ctx); err != nil {
			return err
		}
	}
	return d.Start()
}

// Stop ignores later reloads and stops every driver.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	for _, st := range m.drivers {
		if err := st.driver.Stop(); err != nil {
			log.Printf("Lifecycle: stopping driver %s: %v", st.driver.Name(), err)
		}
		st.started = false
	}
}

// Close waits for a reload in progress and ignores later ones. Call it
// before stopping the drivers.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
}
