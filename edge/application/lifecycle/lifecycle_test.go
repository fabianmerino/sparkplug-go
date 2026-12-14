package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/drivers"
	"github.com/fabianmerino/sparkplug-go/edge/application/session"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeDriver struct {
	ports.Sealed
	name      string
	mu        sync.Mutex
	devices   []string
	next      []string // devices after a successful reload
	reloadErr error
	degraded  error
	connected bool
	reloads   int
	initErr   error
	check     func(path string) error // validates the file on reload
	inits     int
	starts    int
	stops     int
}

func (f *fakeDriver) Name() string { return f.name }
func (f *fakeDriver) Type() string { return "fake" }
func (f *fakeDriver) Init(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inits++
	if f.initErr != nil {
		return f.initErr
	}
	f.connected = true
	return nil
}
func (f *fakeDriver) Start() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.starts++
	return nil
}
func (f *fakeDriver) Stop() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stops++
	f.connected = false
	return nil
}
func (f *fakeDriver) RegisterDataHandler(ports.DataHandler)       {}
func (f *fakeDriver) RegisterCommandHandler(ports.CommandHandler) {}
func (f *fakeDriver) ExecuteCommand(string, string, any) error    { return nil }
func (f *fakeDriver) IsConnected() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.connected
}
func (f *fakeDriver) Degraded() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.degraded
}
func (f *fakeDriver) GetDevices() []ports.DeviceInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []ports.DeviceInfo
	for _, id := range f.devices {
		out = append(out, ports.DeviceInfo{ID: id, Metrics: []ports.MetricInfo{{Name: "v", DataType: domain.MetricDataTypeInt32}}})
	}
	return out
}
func (f *fakeDriver) ReloadConfig(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reloads++
	if f.check != nil {
		if err := f.check(path); err != nil {
			return err
		}
	}
	if f.reloadErr != nil {
		if f.degraded == nil && isRollbackFailed(f.reloadErr) {
			f.degraded = f.reloadErr
		}
		return f.reloadErr
	}
	f.degraded = nil
	if f.next != nil {
		f.devices = f.next
	}
	return nil
}

func isRollbackFailed(err error) bool { return errors.Is(err, drivers.ErrRollbackFailed) }

type fakeInventory struct {
	mu          sync.Mutex
	inventories [][]string
	node        map[string]any
	nodeCalls   int
}

func (f *fakeInventory) SetInventory(devices []session.Device) error {
	if err := session.ValidateInventory(devices); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for _, d := range devices {
		ids = append(ids, d.ID)
	}
	f.inventories = append(f.inventories, ids)
	return nil
}

func (f *fakeInventory) SetNodeMetrics(metrics []ports.MetricPayload) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.node == nil {
		f.node = map[string]any{}
	}
	for _, m := range metrics {
		f.node[m.Name] = m.Value
	}
	f.nodeCalls++
	return nil
}

func (f *fakeInventory) lastInventory() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inventories[len(f.inventories)-1]
}

func setup(t *testing.T) (*Manager, *fakeInventory, *fakeDriver, *fakeDriver, string, string) {
	dir := t.TempDir()
	pa, pb := filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")
	a := &fakeDriver{name: "drvA", devices: []string{"A1", "A2"}, connected: true}
	b := &fakeDriver{name: "drvB", devices: []string{"B1"}, connected: true}
	inv := &fakeInventory{}
	m := New(inv, []Entry{{ConfigPath: pa, Driver: a}, {ConfigPath: pb, Driver: b}})
	require.NoError(t, m.Apply())
	return m, inv, a, b, pa, pb
}

func TestManager_ApplyPublishesInventoryAndHealth(t *testing.T) {
	_, inv, _, _, _, _ := setup(t)
	assert.Equal(t, []string{"A1", "A2", "B1"}, inv.lastInventory())
	assert.Equal(t, "RUNNING", inv.node["Drivers/drvA/Status"])
	assert.Equal(t, true, inv.node["Drivers/drvB/Connected"])
	assert.Equal(t, "", inv.node["Drivers/drvA/LastError"])
	assert.Equal(t, "fake", inv.node["Drivers/drvA/Type"])
}

func TestManager_ReloadUpdatesInventoryOfThatDriverOnly(t *testing.T) {
	m, inv, a, b, pa, _ := setup(t)
	a.next = []string{"A1", "A3"}
	m.Reload(pa)
	assert.Equal(t, 1, a.reloads)
	assert.Equal(t, 0, b.reloads)
	assert.Equal(t, []string{"A1", "A3", "B1"}, inv.lastInventory())
}

func TestManager_RejectedReloadKeepsInventoryAndReportsError(t *testing.T) {
	m, inv, a, _, pa, _ := setup(t)
	a.reloadErr = fmt.Errorf("%w: bad yaml", drivers.ErrReloadRejected)
	a.next = []string{"X"}
	m.Reload(pa)
	assert.Equal(t, []string{"A1", "A2", "B1"}, inv.lastInventory())
	assert.Contains(t, inv.node["Drivers/drvA/LastError"], "bad yaml")
	assert.Equal(t, "RUNNING", inv.node["Drivers/drvA/Status"])

	// A later good reload clears the error.
	a.reloadErr = nil
	m.Reload(pa)
	assert.Equal(t, "", inv.node["Drivers/drvA/LastError"])
	assert.Equal(t, []string{"X", "B1"}, inv.lastInventory())
}

func TestManager_RollbackFailureMarksDegraded(t *testing.T) {
	m, inv, a, _, pa, _ := setup(t)
	a.reloadErr = fmt.Errorf("%w: both unreachable", drivers.ErrRollbackFailed)
	a.connected = false
	m.Reload(pa)
	assert.Equal(t, "DEGRADED", inv.node["Drivers/drvA/Status"])
	assert.Equal(t, false, inv.node["Drivers/drvA/Connected"])
	st := m.Status()
	assert.Equal(t, "DEGRADED", st[0].Status)
	assert.Equal(t, "RUNNING", st[1].Status)
}

func TestManager_DuplicateDeviceAfterReloadWithdrawsConflictingDrivers(t *testing.T) {
	m, inv, a, _, pa, _ := setup(t)
	a.next = []string{"A1", "B1"}
	m.Reload(pa)
	assert.Equal(t, []string(nil), inv.lastInventory(), "both drivers claim B1: both withdrawn")
	assert.Equal(t, "INVENTORY_CONFLICT", inv.node["Drivers/drvA/Status"])
	assert.Equal(t, "INVENTORY_CONFLICT", inv.node["Drivers/drvB/Status"])

	a.next = []string{"A1"}
	m.Reload(pa)
	assert.Equal(t, []string{"A1", "B1"}, inv.lastInventory())
	assert.Equal(t, "RUNNING", inv.node["Drivers/drvB/Status"])
}

func TestManager_RefreshStatusPublishesOnlyChanges(t *testing.T) {
	m, inv, a, _, _, _ := setup(t)
	calls := inv.nodeCalls
	require.NoError(t, m.RefreshStatus(context.Background()))
	assert.Equal(t, calls, inv.nodeCalls, "nothing changed")

	a.mu.Lock()
	a.connected = false
	a.mu.Unlock()
	require.NoError(t, m.RefreshStatus(context.Background()))
	assert.Equal(t, calls+1, inv.nodeCalls)
	assert.Equal(t, "DISCONNECTED", inv.node["Drivers/drvA/Status"])
}

func TestManager_ClosedIgnoresReloadsAndUnknownPaths(t *testing.T) {
	m, _, a, _, pa, _ := setup(t)
	assert.Error(t, m.reload(filepath.Join(t.TempDir(), "unknown.yaml")))
	m.Close()
	m.Reload(pa)
	assert.Equal(t, 0, a.reloads)
}

func TestManager_StartRetriesFailedDriversAndStopStopsAll(t *testing.T) {
	m, inv, a, b, _, _ := setup(t)
	a.connected, b.connected = false, false
	a.initErr = errors.New("connection refused")

	ctx := context.Background()
	m.Start(ctx)
	assert.Equal(t, 1, a.inits)
	assert.Equal(t, 0, a.starts, "a driver that fails Init is not started")
	assert.Equal(t, 1, b.starts)
	require.NoError(t, m.RefreshStatus(ctx))
	assert.Equal(t, "DISCONNECTED", inv.node["Drivers/drvA/Status"])
	assert.Contains(t, inv.node["Drivers/drvA/LastError"], "connection refused")
	assert.Equal(t, "RUNNING", inv.node["Drivers/drvB/Status"])

	a.mu.Lock()
	a.initErr = nil
	a.mu.Unlock()
	require.NoError(t, m.RefreshStatus(ctx))
	assert.Equal(t, 1, a.starts, "retried on refresh")
	assert.Equal(t, 1, b.starts, "running drivers are not restarted")
	assert.Equal(t, "RUNNING", inv.node["Drivers/drvA/Status"])
	assert.Equal(t, "", inv.node["Drivers/drvA/LastError"])

	m.Stop()
	assert.Equal(t, 1, a.stops)
	assert.Equal(t, 1, b.stops)
	require.NoError(t, m.RefreshStatus(ctx))
	assert.Equal(t, 1, a.starts, "nothing restarts after Stop")
}
