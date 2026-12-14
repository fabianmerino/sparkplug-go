package s7

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/drivers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakePLC is an in-memory PLC: one byte slice per area and per DB.
type fakePLC struct {
	mu     sync.Mutex
	ep     plcEndpoint
	areas  map[int][]byte
	dbs    map[int][]byte
	closed bool
	reads  atomic.Int64
}

func newFakePLC(ep plcEndpoint) *fakePLC {
	return &fakePLC{ep: ep, areas: map[int][]byte{
		areaInputs: make([]byte, 64), areaOutputs: make([]byte, 64), areaMarkers: make([]byte, 64),
	}, dbs: map[int][]byte{}}
}

func (f *fakePLC) db(n int) []byte {
	if f.dbs[n] == nil {
		f.dbs[n] = make([]byte, 128)
	}
	return f.dbs[n]
}

func (f *fakePLC) rd(mem []byte, start int, buf []byte) error {
	f.reads.Add(1)
	if f.closed {
		return errors.New("connection closed")
	}
	if start+len(buf) > len(mem) {
		return fmt.Errorf("address out of range")
	}
	copy(buf, mem[start:])
	return nil
}

func (f *fakePLC) wr(mem []byte, start int, buf []byte) error {
	if f.closed {
		return errors.New("connection closed")
	}
	if start+len(buf) > len(mem) {
		return fmt.Errorf("address out of range")
	}
	copy(mem[start:], buf)
	return nil
}

func (f *fakePLC) AGReadDB(n, start, size int, b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rd(f.db(n), start, b[:size])
}
func (f *fakePLC) AGWriteDB(n, start, size int, b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.wr(f.db(n), start, b[:size])
}
func (f *fakePLC) area(a int) []byte { return f.areas[a] }
func (f *fakePLC) AGReadMB(s, n int, b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rd(f.area(areaMarkers), s, b[:n])
}
func (f *fakePLC) AGWriteMB(s, n int, b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.wr(f.area(areaMarkers), s, b[:n])
}
func (f *fakePLC) AGReadEB(s, n int, b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rd(f.area(areaInputs), s, b[:n])
}
func (f *fakePLC) AGWriteEB(s, n int, b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.wr(f.area(areaInputs), s, b[:n])
}
func (f *fakePLC) AGReadAB(s, n int, b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rd(f.area(areaOutputs), s, b[:n])
}
func (f *fakePLC) AGWriteAB(s, n int, b []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.wr(f.area(areaOutputs), s, b[:n])
}
func (f *fakePLC) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakePLC) set(area, db, start int, data ...byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if area == areaDB {
		copy(f.db(db)[start:], data)
		return
	}
	copy(f.areas[area][start:], data)
}

func (f *fakePLC) get(area, db, start, n int) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	mem := f.areas[area]
	if area == areaDB {
		mem = f.db(db)
	}
	return append([]byte(nil), mem[start:start+n]...)
}

// fakeDialer hands out fake PLCs and can be told which endpoints fail.
type fakeDialer struct {
	mu    sync.Mutex
	fail  map[string]bool
	dials []plcEndpoint
	plcs  []*fakePLC
	setup func(*fakePLC)
}

func (fd *fakeDialer) dial(cfg S7PLC) (plcConn, error) {
	fd.mu.Lock()
	defer fd.mu.Unlock()
	ep := endpoint(cfg)
	fd.dials = append(fd.dials, ep)
	if fd.fail[cfg.IP] {
		return nil, fmt.Errorf("connect %s: connection refused", cfg.IP)
	}
	p := newFakePLC(ep)
	if fd.setup != nil {
		fd.setup(p)
	}
	fd.plcs = append(fd.plcs, p)
	return p, nil
}

func (fd *fakeDialer) setFail(ip string, fail bool) {
	fd.mu.Lock()
	defer fd.mu.Unlock()
	if fd.fail == nil {
		fd.fail = map[string]bool{}
	}
	fd.fail[ip] = fail
}

func (fd *fakeDialer) last() *fakePLC {
	fd.mu.Lock()
	defer fd.mu.Unlock()
	return fd.plcs[len(fd.plcs)-1]
}

func (fd *fakeDialer) dialCount() int {
	fd.mu.Lock()
	defer fd.mu.Unlock()
	return len(fd.dials)
}

const testConfig = `s7:
  plc:
    name: "Line 1 PLC"
    ip: "%s"
    rack: 0
    slot: 1
    type: "S7-1200"
    poll_interval: %d
  data_blocks:
    - {name: Temperature, db_number: 1, offset: 0, data_type: float32}
    - {name: MotorSpeed, db_number: 1, offset: 4, data_type: int16, writable: true}
    - {name: Counter, db_number: 1, offset: 6, data_type: uint32}
    - {name: Enabled, db_number: 1, offset: 10, bit: 3, data_type: bool, writable: true}
    - {name: Batch, db_number: 2, offset: 0, data_type: string, length: 10, writable: true}
  inputs:
    - {name: StartButton, address: "I0.1", data_type: bool}
  outputs:
    - {name: MotorRun, address: "Q0.2", data_type: bool, writable: true}
    - {name: Setpoint, address: "QW2", data_type: int16, writable: true}
  markers:
    - {name: ErrorFlags, address: "MB10", data_type: byte}
`

func writeConfig(t *testing.T, dir, name, ip string, pollMs int) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, []byte(fmt.Sprintf(testConfig, ip, pollMs)), 0o600))
	return path
}

type collector struct {
	mu      sync.Mutex
	batches []map[string]any
	devices []string
}

func (c *collector) handle(deviceID string, metrics []ports.MetricPayload) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	batch := map[string]any{}
	for _, m := range metrics {
		batch[m.Name] = m.Value
	}
	c.batches = append(c.batches, batch)
	c.devices = append(c.devices, deviceID)
	return nil
}

func (c *collector) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.batches)
}

func (c *collector) latest(name string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := len(c.batches) - 1; i >= 0; i-- {
		if v, ok := c.batches[i][name]; ok {
			return v, true
		}
	}
	return nil, false
}

func newTestDriver(t *testing.T, ip string, pollMs int) (*S7Driver, *fakeDialer, *collector, string) {
	t.Helper()
	dir := t.TempDir()
	path := writeConfig(t, dir, "s7.yaml", ip, pollMs)
	fd := &fakeDialer{setup: func(p *fakePLC) {
		p.set(areaDB, 1, 0, 0x41, 0xC8, 0x00, 0x00) // 25.0
		p.set(areaDB, 1, 4, 0xFF, 0x38)             // -200
		p.set(areaDB, 1, 6, 0xEE, 0x6B, 0x28, 0x00) // 4000000000
		p.set(areaDB, 1, 10, 0x08)                  // bit 3
		p.set(areaDB, 2, 0, 10, 3, 'B', '4', '2')
		p.set(areaInputs, 0, 0, 0x02)
		p.set(areaOutputs, 0, 2, 0x00, 0x07)
		p.set(areaMarkers, 0, 10, 0xA5)
	}}
	d, err := newS7Driver(path, fd.dial)
	require.NoError(t, err)
	col := &collector{}
	d.RegisterDataHandler(col.handle)
	t.Cleanup(func() { _ = d.Stop() })
	return d, fd, col, dir
}

func TestS7Driver_ReadsTypedValuesAsDeclared(t *testing.T) {
	d, _, col, _ := newTestDriver(t, "10.0.0.1", 10)
	require.NoError(t, d.Init(t.Context()))
	require.NoError(t, d.Start())

	require.Eventually(t, func() bool { return col.count() > 0 }, 2*time.Second, 5*time.Millisecond)
	col.mu.Lock()
	first, deviceID := col.batches[0], col.devices[0]
	col.mu.Unlock()

	assert.Equal(t, map[string]any{
		"Temperature": float32(25),
		"MotorSpeed":  int16(-200),
		"Counter":     uint32(4000000000),
		"Enabled":     true,
		"Batch":       "B42",
		"StartButton": true,
		"MotorRun":    false,
		"Setpoint":    int16(7),
		"ErrorFlags":  uint8(0xA5),
	}, first)

	// The device the data is published for is the device declared in
	// GetDevices, and every metric's declared type matches the value.
	devices := d.GetDevices()
	require.Len(t, devices, 1)
	assert.Equal(t, "Line_1_PLC", devices[0].ID)
	assert.Equal(t, devices[0].ID, deviceID)
	declared := map[string]domain.MetricDataType{}
	for _, m := range devices[0].Metrics {
		declared[m.Name] = m.DataType
	}
	assert.Equal(t, domain.MetricDataTypeFloat, declared["Temperature"])
	assert.Equal(t, domain.MetricDataTypeInt16, declared["MotorSpeed"])
	assert.Equal(t, domain.MetricDataTypeUInt32, declared["Counter"])
	assert.Equal(t, domain.MetricDataTypeBoolean, declared["Enabled"])
	assert.Equal(t, domain.MetricDataTypeString, declared["Batch"])
	assert.Equal(t, domain.MetricDataTypeUInt8, declared["ErrorFlags"])
	assert.Len(t, declared, len(first))
}

func TestS7Driver_ReportsByException(t *testing.T) {
	d, fd, col, _ := newTestDriver(t, "10.0.0.1", 5)
	require.NoError(t, d.Init(t.Context()))
	require.NoError(t, d.Start())
	require.Eventually(t, func() bool { return col.count() == 1 }, 2*time.Second, 5*time.Millisecond)

	plc := fd.last()
	reads := plc.reads.Load()
	require.Eventually(t, func() bool { return plc.reads.Load() > reads+20 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, 1, col.count(), "unchanged values are not reported again")

	plc.set(areaMarkers, 0, 10, 0x01)
	require.Eventually(t, func() bool { return col.count() == 2 }, 2*time.Second, 5*time.Millisecond)
	col.mu.Lock()
	assert.Equal(t, map[string]any{"ErrorFlags": uint8(1)}, col.batches[1])
	col.mu.Unlock()
}

func TestS7Driver_ExecuteCommand(t *testing.T) {
	d, fd, _, _ := newTestDriver(t, "10.0.0.1", 1000)
	require.NoError(t, d.Init(t.Context()))
	plc := fd.last()
	const dev = "Line_1_PLC"

	require.NoError(t, d.ExecuteCommand(dev, "MotorSpeed", float64(1500)))
	assert.Equal(t, []byte{0x05, 0xDC}, plc.get(areaDB, 1, 4, 2))

	// Bit writes keep the other bits of the byte.
	plc.set(areaDB, 1, 10, 0xF0)
	require.NoError(t, d.ExecuteCommand(dev, "Enabled", true))
	assert.Equal(t, []byte{0xF8}, plc.get(areaDB, 1, 10, 1))
	require.NoError(t, d.ExecuteCommand(dev, "Enabled", "false"))
	assert.Equal(t, []byte{0xF0}, plc.get(areaDB, 1, 10, 1))

	plc.set(areaOutputs, 0, 0, 0x01)
	require.NoError(t, d.ExecuteCommand(dev, "MotorRun", true))
	assert.Equal(t, []byte{0x05}, plc.get(areaOutputs, 0, 0, 1))

	require.NoError(t, d.ExecuteCommand(dev, "Setpoint", int64(-1)))
	assert.Equal(t, []byte{0xFF, 0xFF}, plc.get(areaOutputs, 0, 2, 2))

	require.NoError(t, d.ExecuteCommand(dev, "Batch", "LOT-7"))
	assert.Equal(t, []byte{10, 5, 'L', 'O', 'T', '-', '7'}, plc.get(areaDB, 2, 0, 7))
	v, err := d.client.ReadTag(mustTag(t, d, "Batch"))
	require.NoError(t, err)
	assert.Equal(t, "LOT-7", v)

	assert.ErrorContains(t, d.ExecuteCommand(dev, "Batch", "much too long value"), "exceeds capacity")
	assert.ErrorContains(t, d.ExecuteCommand(dev, "MotorSpeed", 70000), "out of range")
	assert.ErrorContains(t, d.ExecuteCommand(dev, "Temperature", 1.0), "not writable")
	assert.ErrorContains(t, d.ExecuteCommand(dev, "Nope", 1), "not found")
	assert.ErrorContains(t, d.ExecuteCommand("Other", "MotorSpeed", 1), "not found")
}

func mustTag(t *testing.T, d *S7Driver, name string) tag {
	t.Helper()
	tags, err := d.config.tags()
	require.NoError(t, err)
	for _, tg := range tags {
		if tg.Name == name {
			return tg
		}
	}
	t.Fatalf("tag %s not found", name)
	return tag{}
}

func TestS7Driver_StopIsIdempotentAndRestartable(t *testing.T) {
	d, fd, col, _ := newTestDriver(t, "10.0.0.1", 5)
	require.NoError(t, d.Init(t.Context()))
	require.NoError(t, d.Start())
	require.Eventually(t, func() bool { return col.count() >= 1 }, 2*time.Second, 5*time.Millisecond)

	require.NoError(t, d.Stop())
	require.NoError(t, d.Stop(), "a second Stop must not panic")
	assert.False(t, d.IsConnected())
	assert.Error(t, d.ExecuteCommand("Line_1_PLC", "MotorSpeed", 1))

	// Restart: a new generation reports every value again.
	before := col.count()
	require.NoError(t, d.Init(t.Context()))
	require.NoError(t, d.Start())
	require.Eventually(t, func() bool { return col.count() > before }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, 2, fd.dialCount())
	assert.Error(t, d.Start(), "already running")
}

func TestS7Driver_ReloadWithoutEndpointChangeKeepsConnection(t *testing.T) {
	d, fd, col, dir := newTestDriver(t, "10.0.0.1", 1000)
	require.NoError(t, d.Init(t.Context()))
	require.NoError(t, d.Start())

	path := writeConfig(t, dir, "s7-fast.yaml", "10.0.0.1", 5)
	require.NoError(t, d.ReloadConfig(path))
	assert.Equal(t, 1, fd.dialCount(), "same endpoint: no reconnect")
	require.Eventually(t, func() bool { return col.count() >= 1 }, time.Second, 5*time.Millisecond,
		"the new poll interval is in effect")
}

func TestS7Driver_ReloadToNewEndpointStopsOldPoller(t *testing.T) {
	d, fd, col, dir := newTestDriver(t, "10.0.0.1", 5)
	require.NoError(t, d.Init(t.Context()))
	require.NoError(t, d.Start())
	require.Eventually(t, func() bool { return col.count() >= 1 }, 2*time.Second, 5*time.Millisecond)
	old := fd.last()

	path := writeConfig(t, dir, "s7-b.yaml", "10.0.0.2", 5)
	require.NoError(t, d.ReloadConfig(path))
	assert.Equal(t, plcEndpoint{"10.0.0.2", 0, 1}, fd.last().ep)

	old.mu.Lock()
	assert.True(t, old.closed, "the old connection is closed")
	old.mu.Unlock()
	reads := old.reads.Load()
	newPLC := fd.last()
	require.Eventually(t, func() bool { return newPLC.reads.Load() > 20 }, 2*time.Second, 5*time.Millisecond)
	assert.Equal(t, reads, old.reads.Load(), "no poller of the old generation is left")
	assert.True(t, d.IsConnected())
}

func TestS7Driver_ReloadRejectsInvalidConfig(t *testing.T) {
	d, fd, _, dir := newTestDriver(t, "10.0.0.1", 1000)
	require.NoError(t, d.Init(t.Context()))
	require.NoError(t, d.Start())

	bad := filepath.Join(dir, "bad.yaml")
	require.NoError(t, os.WriteFile(bad, []byte("s7:\n  plc:\n    name: x\n    ip: 1.2.3.4\n    type: S7-1200\n  markers:\n    - {name: A, address: \"Q0.0\", data_type: bool}\n"), 0o600))
	err := d.ReloadConfig(bad)
	require.ErrorIs(t, err, drivers.ErrReloadRejected)
	assert.ErrorContains(t, err, "not in the marker area")
	assert.Equal(t, 1, fd.dialCount())
	assert.Equal(t, "Line_1_PLC", d.GetDevices()[0].ID)
}

func TestS7Driver_ReloadRollbackAndDegraded(t *testing.T) {
	d, fd, col, dir := newTestDriver(t, "10.0.0.1", 5)
	require.NoError(t, d.Init(t.Context()))
	require.NoError(t, d.Start())

	// New endpoint unreachable: the previous one is restored.
	fd.setFail("10.0.0.9", true)
	unreachable := writeConfig(t, dir, "s7-c.yaml", "10.0.0.9", 5)
	err := d.ReloadConfig(unreachable)
	require.ErrorIs(t, err, drivers.ErrReloadRejected)
	assert.Equal(t, plcEndpoint{"10.0.0.1", 0, 1}, fd.last().ep)
	assert.True(t, d.IsConnected())
	assert.NoError(t, d.Degraded())
	before := col.count()
	require.Eventually(t, func() bool { return col.count() > before }, 2*time.Second, 5*time.Millisecond,
		"polling resumes with the restored configuration")

	// Both unreachable: degraded, nothing polls.
	fd.setFail("10.0.0.1", true)
	err = d.ReloadConfig(unreachable)
	require.ErrorIs(t, err, drivers.ErrRollbackFailed)
	assert.False(t, d.IsConnected())
	assert.ErrorIs(t, d.Degraded(), drivers.ErrRollbackFailed)

	// A later reload recovers, even to the same endpoint.
	fd.setFail("10.0.0.1", false)
	require.NoError(t, d.ReloadConfig(writeConfig(t, dir, "s7-d.yaml", "10.0.0.1", 5)))
	assert.True(t, d.IsConnected())
	assert.NoError(t, d.Degraded())
	before = col.count()
	require.Eventually(t, func() bool { return col.count() > before }, 2*time.Second, 5*time.Millisecond)
}

func TestS7Driver_StopConcurrentWithReload(t *testing.T) {
	d, _, _, dir := newTestDriver(t, "10.0.0.1", 1)
	require.NoError(t, d.Init(t.Context()))
	require.NoError(t, d.Start())
	path := writeConfig(t, dir, "s7-b.yaml", "10.0.0.2", 1)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); _ = d.ReloadConfig(path) }()
	go func() { defer wg.Done(); _ = d.Stop() }()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("deadlock between Stop and ReloadConfig")
	}
}

func TestS7Config_SampleFileIsValid(t *testing.T) {
	cfg, devices, err := LoadS7Config("../../../../config/s7_config.yaml")
	require.NoError(t, err)
	require.Len(t, devices, 1)
	tags, err := cfg.tags()
	require.NoError(t, err)
	assert.Len(t, devices[0].Metrics, len(tags))
	assert.Equal(t, 1000, cfg.PLC.PollInterval)
}

func TestS7Config_DefaultsAndValidation(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		p := filepath.Join(dir, fmt.Sprintf("c%d.yaml", time.Now().UnixNano()))
		require.NoError(t, os.WriteFile(p, []byte(body), 0o600))
		return p
	}
	head := "s7:\n  plc: {name: P, ip: 1.2.3.4, type: S7-1500}\n"

	cfg, _, err := LoadS7Config(write(head))
	require.NoError(t, err)
	assert.Equal(t, 1000, cfg.PLC.PollInterval, "poll interval defaults to 1s")

	cases := map[string]string{
		"duplicate tag name":      "  markers:\n    - {name: A, address: MB0, data_type: byte}\n    - {name: A, address: MB1, data_type: byte}\n",
		"requires data type bool": "  markers:\n    - {name: A, address: M0.0, data_type: int16}\n",
		"invalid data type":       "  markers:\n    - {name: A, address: MW0, data_type: real}\n",
		"length (1-254)":          "  data_blocks:\n    - {name: S, db_number: 1, offset: 0, data_type: string}\n",
		"only supported in data":  "  markers:\n    - {name: S, address: MW0, data_type: string}\n",
		"bit must be 0-7":         "  data_blocks:\n    - {name: B, db_number: 1, offset: 0, bit: 8, data_type: bool}\n",
	}
	for want, body := range cases {
		_, _, err := LoadS7Config(write(head + body))
		assert.ErrorContains(t, err, want)
	}

	// German mnemonics are accepted for inputs (E) and outputs (A).
	_, _, err = LoadS7Config(write(head + "  inputs:\n    - {name: E1, address: E0.0, data_type: bool}\n  outputs:\n    - {name: A1, address: AW2, data_type: int16}\n"))
	assert.NoError(t, err)
}

// TestS7Driver_ReconnectsAfterConnectionLoss simulates a PLC restart: every
// read fails, the driver reports itself disconnected, keeps dialing while the
// PLC is unreachable, and once it answers again republishes every tag.
func TestS7Driver_ReconnectsAfterConnectionLoss(t *testing.T) {
	d, fd, col, _ := newTestDriver(t, "10.0.0.9", 10)
	require.NoError(t, d.Init(t.Context()))
	require.NoError(t, d.Start())
	require.Eventually(t, func() bool { return col.count() > 0 }, 2*time.Second, 5*time.Millisecond)
	require.True(t, d.IsConnected())

	// The PLC goes away: the open connection breaks and dials are refused.
	fd.setFail("10.0.0.9", true)
	lost := fd.last()
	require.NoError(t, lost.Close())

	require.Eventually(t, func() bool { return !d.IsConnected() }, 2*time.Second, 5*time.Millisecond)
	dials := fd.dialCount()
	require.Eventually(t, func() bool { return fd.dialCount() > dials+2 }, 2*time.Second, 5*time.Millisecond,
		"the poller keeps retrying while the PLC is down")
	assert.Error(t, d.ExecuteCommand("Line_1_PLC", "MotorSpeed", 1), "no writes without a connection")

	// The PLC comes back with a new value.
	batches := col.count()
	fd.mu.Lock()
	fd.setup = func(p *fakePLC) { p.set(areaDB, 1, 4, 0x00, 0x2A) } // MotorSpeed 42
	fd.mu.Unlock()
	fd.setFail("10.0.0.9", false)
	require.Eventually(t, func() bool { return d.IsConnected() && col.count() > batches }, 2*time.Second, 5*time.Millisecond)

	col.mu.Lock()
	republished := col.batches[batches]
	col.mu.Unlock()
	assert.Len(t, republished, 9, "every tag is reported again after reconnecting")
	assert.Equal(t, int16(42), republished["MotorSpeed"])
	assert.NotSame(t, lost, fd.last())
	require.NoError(t, d.ExecuteCommand("Line_1_PLC", "MotorSpeed", 7))
}

// TestS7Driver_StopWhilePLCUnreachable checks that Stop does not wait for, or
// get undone by, a poller that is reconnecting.
func TestS7Driver_StopWhilePLCUnreachable(t *testing.T) {
	d, fd, _, _ := newTestDriver(t, "10.0.0.10", 5)
	require.NoError(t, d.Init(t.Context()))
	require.NoError(t, d.Start())
	fd.setFail("10.0.0.10", true)
	require.NoError(t, fd.last().Close())
	require.Eventually(t, func() bool { return !d.IsConnected() }, 2*time.Second, 5*time.Millisecond)

	fd.setFail("10.0.0.10", false)
	require.NoError(t, d.Stop())
	dials := fd.dialCount()
	time.Sleep(50 * time.Millisecond)
	assert.Equal(t, dials, fd.dialCount(), "no dial after Stop")
	assert.False(t, d.IsConnected())
	d.mu.RLock()
	defer d.mu.RUnlock()
	assert.Nil(t, d.conn)
}
