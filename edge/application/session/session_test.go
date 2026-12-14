package session

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/mqtt"
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeTransport records publications and can inject failures.
type fakeTransport struct {
	mu          sync.Mutex
	online      bool
	log         []string
	births      []map[string]ports.MetricPayload
	failDBIRTH  int // number of DBIRTH calls to fail
	birth       func(mqtt.BirthReason)
	lost        func()
	command     func(string, []*domain.Metric) error
	dataPerDev  map[string][]ports.MetricPayload
	nodeDataLog [][]ports.MetricPayload
}

func newFake() *fakeTransport {
	return &fakeTransport{dataPerDev: map[string][]ports.MetricPayload{}}
}

func (f *fakeTransport) SetBirthHandler(h func(mqtt.BirthReason)) { f.birth = h }
func (f *fakeTransport) SetConnectionLostHandler(h func())        { f.lost = h }
func (f *fakeTransport) SetDeviceCommandHandler(h func(string, []*domain.Metric) error) {
	f.command = h
}
func (f *fakeTransport) IsOnline() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.online
}
func (f *fakeTransport) setOnline(v bool) {
	f.mu.Lock()
	f.online = v
	f.mu.Unlock()
}
func (f *fakeTransport) record(entry string) {
	f.mu.Lock()
	f.log = append(f.log, entry)
	f.mu.Unlock()
}
func (f *fakeTransport) entries() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.log...)
}
func (f *fakeTransport) PublishNodeBirthWithMetrics(m []ports.MetricPayload) error {
	if !f.IsOnline() {
		return mqtt.ErrNotConnected
	}
	f.record("NBIRTH")
	return nil
}
func (f *fakeTransport) PublishNodeData(m []ports.MetricPayload) error {
	f.mu.Lock()
	f.nodeDataLog = append(f.nodeDataLog, m)
	f.mu.Unlock()
	f.record("NDATA")
	return nil
}
func (f *fakeTransport) PublishDeviceBirth(id string, m []ports.MetricPayload) error {
	f.mu.Lock()
	if f.failDBIRTH > 0 {
		f.failDBIRTH--
		f.mu.Unlock()
		return errors.New("injected DBIRTH failure")
	}
	byName := map[string]ports.MetricPayload{}
	for _, x := range m {
		byName[x.Name] = x
	}
	f.births = append(f.births, byName)
	f.mu.Unlock()
	f.record("DBIRTH:" + id)
	return nil
}
func (f *fakeTransport) PublishDeviceData(id string, m []ports.MetricPayload) error {
	if !f.IsOnline() {
		return mqtt.ErrNotConnected
	}
	f.mu.Lock()
	f.dataPerDev[id] = append(f.dataPerDev[id], m...)
	f.mu.Unlock()
	f.record("DDATA:" + id)
	return nil
}
func (f *fakeTransport) PublishDeviceDeath(id string) error {
	f.record("DDEATH:" + id)
	return nil
}

func twoDevices(exec CommandExecutor) []Device {
	return []Device{
		{ID: "plc1", Source: "modbus", Executor: exec, Metrics: []ports.MetricInfo{
			{Name: "temp", DataType: "FLOAT32"},
			{Name: "setpoint", DataType: "INT16", Writable: true},
		}},
		{ID: "plc2", Source: "s7", Metrics: []ports.MetricInfo{{Name: "run", DataType: "bool"}}},
	}
}

func waitReady(t *testing.T, s *Session) {
	t.Helper()
	require.Eventually(t, s.Ready, 5*time.Second, 5*time.Millisecond)
}

func TestDataIsBlockedUntilEveryDeviceIsAnnounced(t *testing.T) {
	f := newFake()
	s := New(f, Options{RetryMin: 10 * time.Millisecond})
	require.NoError(t, s.SetInventory(twoDevices(nil)))
	s.Start()
	defer s.Stop()

	// Data before the first connection is rejected (and remembered).
	err := s.PublishDeviceData("plc1", []ports.MetricPayload{{Name: "temp", DataType: "Float", Value: 20.5, Timestamp: 100}})
	assert.ErrorIs(t, err, ErrNotReady)

	f.setOnline(true)
	f.birth(mqtt.BirthOnConnect)
	waitReady(t, s)

	require.NoError(t, s.PublishDeviceData("plc1", []ports.MetricPayload{{Name: "temp", DataType: "Float", Value: 21.0}}))
	assert.Equal(t, []string{"NBIRTH", "DBIRTH:plc1", "DBIRTH:plc2", "DDATA:plc1"}, f.entries())

	// DBIRTH carries the last known value and typed nulls for unread metrics.
	plc1 := f.births[0]
	assert.Equal(t, 20.5, plc1["temp"].Value)
	assert.Equal(t, "Float", plc1["temp"].DataType)
	assert.Nil(t, plc1["setpoint"].Value)
	assert.Equal(t, "Int16", plc1["setpoint"].DataType)
	assert.Equal(t, "Boolean", f.births[1]["run"].DataType)
}

func TestReconnectReannouncesBeforeData(t *testing.T) {
	f := newFake()
	s := New(f, Options{RetryMin: 10 * time.Millisecond})
	require.NoError(t, s.SetInventory(twoDevices(nil)))
	s.Start()
	defer s.Stop()
	f.setOnline(true)
	f.birth(mqtt.BirthOnConnect)
	waitReady(t, s)

	f.setOnline(false)
	f.lost()
	assert.False(t, s.Ready())
	assert.ErrorIs(t, s.PublishDeviceData("plc2", []ports.MetricPayload{{Name: "run", Value: true}}), ErrNotReady)

	f.setOnline(true)
	f.birth(mqtt.BirthOnConnect)
	waitReady(t, s)
	got := f.entries()
	assert.Equal(t, []string{"NBIRTH", "DBIRTH:plc1", "DBIRTH:plc2", "NBIRTH", "DBIRTH:plc1", "DBIRTH:plc2"}, got)
	assert.Equal(t, true, f.births[3]["run"].Value, "value captured while offline is in the new DBIRTH")
}

func TestFailedDBIRTHKeepsDataBlockedAndRetries(t *testing.T) {
	f := newFake()
	f.failDBIRTH = 2
	s := New(f, Options{RetryMin: 10 * time.Millisecond, RetryMax: 20 * time.Millisecond})
	require.NoError(t, s.SetInventory(twoDevices(nil)))
	s.Start()
	defer s.Stop()

	f.setOnline(true)
	f.birth(mqtt.BirthOnConnect)
	require.Eventually(t, func() bool { return len(f.entries()) > 0 }, time.Second, time.Millisecond)
	assert.ErrorIs(t, s.PublishDeviceData("plc1", []ports.MetricPayload{{Name: "temp", Value: 1.0}}), ErrNotReady)

	waitReady(t, s)
	entries := f.entries()
	assert.Equal(t, []string{"DBIRTH:plc1", "DBIRTH:plc2"}, entries[len(entries)-2:])
	assert.GreaterOrEqual(t, countOf(entries, "NBIRTH"), 3, "whole sequence is retried")
}

func TestDuplicateDeviceIDsAreRejected(t *testing.T) {
	s := New(newFake(), Options{})
	err := s.SetInventory([]Device{{ID: "a", Source: "modbus"}, {ID: "a", Source: "opcua"}})
	assert.ErrorIs(t, err, ErrDuplicateDevice)
	assert.Contains(t, err.Error(), "modbus")
	assert.Contains(t, err.Error(), "opcua")
}

func TestUnknownDevicesAndMetricsArePermanentErrors(t *testing.T) {
	f := newFake()
	s := New(f, Options{})
	require.NoError(t, s.SetInventory(twoDevices(nil)))
	err := s.PublishDeviceData("ghost", []ports.MetricPayload{{Name: "x", Value: 1}})
	assert.True(t, IsPermanent(err))
	err = s.PublishDeviceData("plc1", []ports.MetricPayload{{Name: "undeclared", Value: 1}})
	assert.True(t, IsPermanent(err))
	assert.False(t, IsPermanent(ErrNotReady))
}

func TestInventoryChangeSendsDDEATHAndRebirth(t *testing.T) {
	f := newFake()
	s := New(f, Options{RetryMin: 10 * time.Millisecond})
	require.NoError(t, s.SetInventory(twoDevices(nil)))
	s.Start()
	defer s.Stop()
	f.setOnline(true)
	f.birth(mqtt.BirthOnConnect)
	waitReady(t, s)

	next := twoDevices(nil)[:1]
	next[0].Metrics = append(next[0].Metrics, ports.MetricInfo{Name: "pressure", DataType: "Double"})
	require.NoError(t, s.SetInventory(next))
	waitReady(t, s)

	got := f.entries()
	assert.Equal(t, []string{"DDEATH:plc2", "NBIRTH", "DBIRTH:plc1"}, got[len(got)-3:])
	assert.Contains(t, f.births[len(f.births)-1], "pressure")

	// Unchanged inventory does not trigger a rebirth.
	before := len(f.entries())
	require.NoError(t, s.SetInventory(next))
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, before, len(f.entries()))
}

type recordingExecutor struct {
	mu     sync.Mutex
	writes []string
}

func (r *recordingExecutor) ExecuteCommand(deviceID, command string, value any) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writes = append(r.writes, fmt.Sprintf("%s/%s=%v", deviceID, command, value))
	return nil
}

func TestDeviceCommandsReachTheDriver(t *testing.T) {
	f := newFake()
	exec := &recordingExecutor{}
	s := New(f, Options{RetryMin: 10 * time.Millisecond})
	require.NoError(t, s.SetInventory(twoDevices(exec)))
	s.Start()
	defer s.Stop()
	f.setOnline(true)
	f.birth(mqtt.BirthOnConnect)
	waitReady(t, s)

	err := f.command("plc1", []*domain.Metric{
		{Name: "setpoint", Value: 42},
		{Name: "temp", Value: 1.0}, // not writable
	})
	assert.Error(t, err)
	assert.Equal(t, []string{"plc1/setpoint=42"}, exec.writes)

	require.NoError(t, f.command("plc1", []*domain.Metric{{Name: mqtt.MetricDeviceRebirth, Value: true}}))
	assert.Equal(t, "DBIRTH:plc1", f.entries()[len(f.entries())-1])
}

func TestNodeMetricsAnnouncedThenSentAsNDATA(t *testing.T) {
	f := newFake()
	s := New(f, Options{RetryMin: 10 * time.Millisecond})
	require.NoError(t, s.SetInventory(nil))
	s.Start()
	defer s.Stop()
	f.setOnline(true)
	f.birth(mqtt.BirthOnConnect)
	waitReady(t, s)

	require.NoError(t, s.SetNodeMetrics([]ports.MetricPayload{{Name: "Drivers/modbus/Status", DataType: "String", Value: "RUNNING"}}))
	waitReady(t, s)
	assert.Equal(t, 2, countOf(f.entries(), "NBIRTH"), "a new node metric requires a rebirth")

	require.NoError(t, s.SetNodeMetrics([]ports.MetricPayload{{Name: "Drivers/modbus/Status", DataType: "String", Value: "DEGRADED"}}))
	assert.Equal(t, "NDATA", f.entries()[len(f.entries())-1])
}

func countOf(entries []string, v string) int {
	n := 0
	for _, e := range entries {
		if e == v {
			n++
		}
	}
	return n
}

func TestDBIRTHAnnouncesMetricProperties(t *testing.T) {
	f := newFake()
	f.setOnline(true)
	devs := twoDevices(nil)
	devs[0].Metrics[1].Unit = "rpm"
	s := New(f, Options{RetryMin: 10 * time.Millisecond})
	require.NoError(t, s.SetInventory(devs))
	s.Start()
	t.Cleanup(s.Stop)
	f.birth(mqtt.BirthOnConnect)
	waitReady(t, s)

	f.mu.Lock()
	defer f.mu.Unlock()
	require.NotEmpty(t, f.births)
	sp := f.births[0]["setpoint"]
	require.NotNil(t, sp.Properties)
	assert.True(t, sp.Properties.Writable)
	assert.Equal(t, "rpm", sp.Properties.Unit)
	require.NotNil(t, f.births[0]["temp"].Properties)
	assert.False(t, f.births[0]["temp"].Properties.Writable)
}
