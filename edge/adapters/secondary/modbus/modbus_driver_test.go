package modbus

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/drivers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeConn is an in-memory Modbus slave.
type fakeConn struct {
	addr     string
	mu       sync.Mutex
	holding  map[uint16]uint16
	coils    map[uint16]bool
	closed   bool
	requests int
}

func newFakeConn(addr string) *fakeConn {
	return &fakeConn{addr: addr, holding: map[uint16]uint16{}, coils: map[uint16]bool{}}
}

func (f *fakeConn) words(address, quantity uint16) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil, errors.New("closed")
	}
	f.requests++
	out := make([]byte, quantity*2)
	for i := uint16(0); i < quantity; i++ {
		binary.BigEndian.PutUint16(out[i*2:], f.holding[address+i])
	}
	return out, nil
}
func (f *fakeConn) bits(address uint16) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return nil, errors.New("closed")
	}
	if f.coils[address] {
		return []byte{1}, nil
	}
	return []byte{0}, nil
}
func (f *fakeConn) ReadCoils(_ uint8, a, _ uint16) ([]byte, error)          { return f.bits(a) }
func (f *fakeConn) ReadDiscreteInputs(_ uint8, a, _ uint16) ([]byte, error) { return f.bits(a) }
func (f *fakeConn) ReadInputRegisters(_ uint8, a, q uint16) ([]byte, error) { return f.words(a, q) }
func (f *fakeConn) ReadHoldingRegisters(_ uint8, a, q uint16) ([]byte, error) {
	return f.words(a, q)
}
func (f *fakeConn) WriteSingleCoil(_ uint8, a uint16, v bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.coils[a] = v
	return nil
}
func (f *fakeConn) WriteRegisters(_ uint8, a uint16, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := 0; i+1 < len(data); i += 2 {
		f.holding[a+uint16(i/2)] = binary.BigEndian.Uint16(data[i:])
	}
	return nil
}
func (f *fakeConn) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

// fakeDialer hands out connections and can refuse addresses.
type fakeDialer struct {
	mu     sync.Mutex
	refuse map[string]bool
	conns  []*fakeConn
	slave  *fakeConn // shared register image
}

func (d *fakeDialer) dial(cfg ModbusConnection) (conn, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.refuse[cfg.Address] {
		return nil, fmt.Errorf("connection refused: %s", cfg.Address)
	}
	c := newFakeConn(cfg.Address)
	if d.slave != nil {
		c.holding, c.coils = d.slave.holding, d.slave.coils
	}
	d.conns = append(d.conns, c)
	return c, nil
}

func (d *fakeDialer) setRefused(addr string, v bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refuse[addr] = v
}

func writeConfig(t *testing.T, path, address, deviceID string, interval time.Duration) {
	t.Helper()
	content := fmt.Sprintf(`connection:
  type: tcp
  address: "%s"
devices:
  - id: %s
    name: dev
    slave_id: 1
    poll_interval: %s
    registers:
      coils:
        - name: pump
          address: [5]
          data_type: BOOL8
          writable: true
      holding_registers:
        - name: level
          address: [10]
          data_type: INT16
        - name: setpoint
          address: [20]
          data_type: FLOAT32
          byte_order: CDAB
          writable: true
        - name: scaled
          address: [30]
          data_type: UINT16
          scale: 0.1
          writable: true
`, address, deviceID, interval)
	require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
}

type collector struct {
	mu      sync.Mutex
	devices map[string]int
	last    map[string]ports.MetricPayload
}

func newCollector() *collector {
	return &collector{devices: map[string]int{}, last: map[string]ports.MetricPayload{}}
}

func (c *collector) handler(deviceID string, metrics []ports.MetricPayload) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.devices[deviceID]++
	for _, m := range metrics {
		c.last[deviceID+"/"+m.Name] = m
	}
	return nil
}

func (c *collector) count(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.devices[id]
}

func (c *collector) get(key string) (ports.MetricPayload, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.last[key]
	return m, ok
}

func startDriver(t *testing.T, dialer *fakeDialer, path string) (*ModbusDriver, *collector) {
	t.Helper()
	d, err := newModbusDriver(path, dialer.dial)
	require.NoError(t, err)
	col := newCollector()
	d.RegisterDataHandler(col.handler)
	require.NoError(t, d.Init(context.Background()))
	require.NoError(t, d.Start())
	t.Cleanup(func() { _ = d.Stop() })
	return d, col
}

func TestPollingDecodesTypesAndByteOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.yaml")
	writeConfig(t, path, "plc:502", "dev1", 10*time.Millisecond)
	slave := newFakeConn("")
	slave.holding[10] = uint16(0xFFFE) // -2 as INT16
	bits := math.Float32bits(12.5)     // CDAB: low word first
	slave.holding[20], slave.holding[21] = uint16(bits), uint16(bits>>16)
	slave.holding[30] = 235 // 23.5 with scale 0.1
	slave.coils[5] = true
	dialer := &fakeDialer{refuse: map[string]bool{}, slave: slave}

	_, col := startDriver(t, dialer, path)
	require.Eventually(t, func() bool { return col.count("dev1") > 0 }, 2*time.Second, 5*time.Millisecond)

	level, _ := col.get("dev1/level")
	assert.Equal(t, -2, level.Value)
	assert.Equal(t, "Int16", level.DataType)
	sp, _ := col.get("dev1/setpoint")
	assert.Equal(t, float32(12.5), sp.Value)
	sc, _ := col.get("dev1/scaled")
	assert.InDelta(t, 23.5, sc.Value, 1e-9)
	assert.Equal(t, "Double", sc.DataType)
	pump, _ := col.get("dev1/pump")
	assert.Equal(t, true, pump.Value)
}

func TestDeclaredTypesMatchPublishedTypes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.yaml")
	writeConfig(t, path, "plc:502", "dev1", time.Hour)
	d, err := newModbusDriver(path, (&fakeDialer{refuse: map[string]bool{}}).dial)
	require.NoError(t, err)
	declared := map[string]string{}
	for _, m := range d.GetDevices()[0].Metrics {
		declared[m.Name] = string(m.DataType)
	}
	assert.Equal(t, map[string]string{"pump": "Boolean", "level": "Int16", "setpoint": "Float", "scaled": "Double"}, declared)
}

func TestWritesCoilsAndRegisters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.yaml")
	writeConfig(t, path, "plc:502", "dev1", time.Hour)
	slave := newFakeConn("")
	dialer := &fakeDialer{refuse: map[string]bool{}, slave: slave}
	d, _ := startDriver(t, dialer, path)

	require.NoError(t, d.ExecuteCommand("dev1", "pump", true))
	require.NoError(t, d.ExecuteCommand("dev1", "setpoint", 7.25))
	require.NoError(t, d.ExecuteCommand("dev1", "scaled", 12.3))
	assert.True(t, slave.coils[5])
	raw, _ := slave.words(20, 2)
	v, err := decodeRegister(raw, ModbusRegister{Name: "x", DataType: "FLOAT32", ByteOrder: "CDAB"})
	require.NoError(t, err)
	assert.Equal(t, float32(7.25), v)
	assert.Equal(t, uint16(123), slave.holding[30])

	assert.Error(t, d.ExecuteCommand("dev1", "level", 1), "read-only register")
	assert.Error(t, d.ExecuteCommand("nope", "pump", true))
}

func TestReloadChangesConnectionWithoutDeadlockAndStopsOldPollers(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "m.yaml")
	writeConfig(t, path, "plc-a:502", "dev1", 5*time.Millisecond)
	dialer := &fakeDialer{refuse: map[string]bool{}}
	d, col := startDriver(t, dialer, path)
	require.Eventually(t, func() bool { return col.count("dev1") > 0 }, 2*time.Second, 5*time.Millisecond)

	writeConfig(t, path, "plc-b:502", "dev2", 5*time.Millisecond)
	done := make(chan error, 1)
	go func() { done <- d.ReloadConfig(path) }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("ReloadConfig deadlocked")
	}

	before := col.count("dev1")
	require.Eventually(t, func() bool { return col.count("dev2") > 2 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, before, col.count("dev1"), "no data from the previous configuration after reload")
	assert.True(t, dialer.conns[0].closed, "old connection closed")
	assert.Equal(t, "dev2", d.GetDevices()[0].ID)
	assert.NoError(t, d.Degraded())
}

func TestReloadKeepsTagsAndIntervalChangesWithoutReconnecting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.yaml")
	writeConfig(t, path, "plc:502", "dev1", time.Hour)
	dialer := &fakeDialer{refuse: map[string]bool{}}
	d, col := startDriver(t, dialer, path)

	writeConfig(t, path, "plc:502", "dev1", 5*time.Millisecond)
	require.NoError(t, d.ReloadConfig(path))
	require.Eventually(t, func() bool { return col.count("dev1") > 1 }, 2*time.Second, 5*time.Millisecond, "new interval active")
	assert.Len(t, dialer.conns, 1, "same connection reused")
}

func TestInvalidFileIsRejectedAndPreviousConfigKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.yaml")
	writeConfig(t, path, "plc:502", "dev1", 5*time.Millisecond)
	dialer := &fakeDialer{refuse: map[string]bool{}}
	d, col := startDriver(t, dialer, path)

	require.NoError(t, os.WriteFile(path, []byte("connection: [broken"), 0o644))
	err := d.ReloadConfig(path)
	assert.ErrorIs(t, err, drivers.ErrReloadRejected)
	n := col.count("dev1")
	require.Eventually(t, func() bool { return col.count("dev1") > n }, 2*time.Second, 5*time.Millisecond, "still polling")
}

func TestFailedActivationRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.yaml")
	writeConfig(t, path, "plc-a:502", "dev1", 5*time.Millisecond)
	dialer := &fakeDialer{refuse: map[string]bool{"plc-b:502": true}}
	d, col := startDriver(t, dialer, path)

	writeConfig(t, path, "plc-b:502", "dev2", 5*time.Millisecond)
	err := d.ReloadConfig(path)
	assert.ErrorIs(t, err, drivers.ErrReloadRejected)
	assert.NoError(t, d.Degraded())
	assert.Equal(t, "dev1", d.GetDevices()[0].ID, "previous inventory kept")
	n := col.count("dev1")
	require.Eventually(t, func() bool { return col.count("dev1") > n }, 2*time.Second, 5*time.Millisecond, "polling restored")
}

func TestFailedRollbackLeavesDriverDegradedUntilNextGoodReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.yaml")
	writeConfig(t, path, "plc-a:502", "dev1", 5*time.Millisecond)
	dialer := &fakeDialer{refuse: map[string]bool{}}
	d, col := startDriver(t, dialer, path)

	dialer.setRefused("plc-a:502", true)
	dialer.setRefused("plc-b:502", true)
	writeConfig(t, path, "plc-b:502", "dev2", 5*time.Millisecond)
	err := d.ReloadConfig(path)
	assert.ErrorIs(t, err, drivers.ErrRollbackFailed)
	assert.ErrorIs(t, d.Degraded(), drivers.ErrRollbackFailed)
	assert.False(t, d.IsConnected())

	dialer.setRefused("plc-b:502", false)
	require.NoError(t, d.ReloadConfig(path))
	assert.NoError(t, d.Degraded())
	require.Eventually(t, func() bool { return col.count("dev2") > 0 }, 2*time.Second, 5*time.Millisecond)
}

func TestStopWithConcurrentReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.yaml")
	writeConfig(t, path, "plc-a:502", "dev1", time.Millisecond)
	dialer := &fakeDialer{refuse: map[string]bool{}}
	d, col := startDriver(t, dialer, path)

	writeConfig(t, path, "plc-b:502", "dev2", time.Millisecond)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _ = d.ReloadConfig(path) }()
	go func() { defer wg.Done(); _ = d.Stop() }()
	wg.Wait()
	require.NoError(t, d.Stop())

	a, b := col.count("dev1"), col.count("dev2")
	time.Sleep(30 * time.Millisecond)
	assert.Equal(t, a, col.count("dev1"))
	assert.Equal(t, b, col.count("dev2"), "no polling after Stop")
}

func TestSampleConfigIsValid(t *testing.T) {
	cfg, err := loadValidConfig(filepath.Join("..", "..", "..", "..", "config", "modbus_devices.yaml"))
	require.NoError(t, err)
	assert.NotEmpty(t, cfg.Devices)
}

func TestByteOrders(t *testing.T) {
	// 0x11223344 encoded in each order must decode back.
	for _, order := range []string{"ABCD", "CDAB", "BADC", "DCBA"} {
		reg := ModbusRegister{Name: "x", DataType: "UINT32", ByteOrder: order}
		data, err := encodeRegister(uint32(0x11223344), reg)
		require.NoError(t, err)
		v, err := decodeRegister(data, reg)
		require.NoError(t, err)
		assert.Equal(t, uint(0x11223344), v, order)
	}
	reg := ModbusRegister{Name: "x", DataType: "UINT32", ByteOrder: "CDAB"}
	v, _ := decodeRegister([]byte{0x33, 0x44, 0x11, 0x22}, reg)
	assert.Equal(t, uint(0x11223344), v)
}

// TestUnreachableDeviceReportsDisconnected: while every read of a device
// fails the driver is not connected; it recovers on the first good poll (the
// transport reconnects by itself).
func TestUnreachableDeviceReportsDisconnected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.yaml")
	writeConfig(t, path, "plc:502", "dev1", 5*time.Millisecond)
	dialer := &fakeDialer{refuse: map[string]bool{}}
	d, col := startDriver(t, dialer, path)
	require.Eventually(t, func() bool { return col.count("dev1") > 0 }, 2*time.Second, 5*time.Millisecond)
	require.True(t, d.IsConnected())

	dialer.mu.Lock()
	c := dialer.conns[len(dialer.conns)-1]
	dialer.mu.Unlock()
	setDown := func(down bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.closed = down
	}

	setDown(true)
	require.Eventually(t, func() bool { return !d.IsConnected() }, 2*time.Second, 5*time.Millisecond)
	assert.Nil(t, d.Degraded(), "an unreachable device is not a configuration problem")

	setDown(false)
	require.Eventually(t, d.IsConnected, 2*time.Second, 5*time.Millisecond)
}
