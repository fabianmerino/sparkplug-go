package modbus

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/drivers"
)

// ModbusDriver implements ports.IndustrialDriver for Modbus TCP/RTU.
//
// Lifecycle operations (Init, Start, Stop, ReloadConfig) are serialized.
// Each polling generation has its own context, so a reload or stop
// terminates every poller of the previous configuration before the next
// one starts.
type ModbusDriver struct {
	ports.Sealed
	name       string
	configPath string
	dial       dialFunc

	lifecycle sync.Mutex // serializes Init/Start/Stop/ReloadConfig

	mu             sync.RWMutex // guards the fields below
	config         *ModbusFileConfig
	conn           conn
	running        bool
	degraded       error
	unreachable    map[string]error // devices whose last poll failed entirely
	dataHandlers   []ports.DataHandler
	commandHandler ports.CommandHandler

	pollCancel context.CancelFunc
	pollWG     sync.WaitGroup
}

// NewModbusDriver creates a new Modbus driver instance.
func NewModbusDriver(configPath string) (ports.IndustrialDriver, error) {
	return newModbusDriver(configPath, dialGridx)
}

func newModbusDriver(configPath string, dial dialFunc) (*ModbusDriver, error) {
	config, err := loadValidConfig(configPath)
	if err != nil {
		return nil, err
	}
	return &ModbusDriver{
		name:       fmt.Sprintf("modbus-%s", config.Connection.Address),
		configPath: configPath,
		config:     config,
		dial:       dial,
	}, nil
}

func loadValidConfig(path string) (*ModbusFileConfig, error) {
	config, err := LoadModbusConfig(path)
	if err != nil {
		return nil, fmt.Errorf("failed to load modbus config: %w", err)
	}
	if err := config.Validate(); err != nil {
		return nil, fmt.Errorf("invalid modbus config: %w", err)
	}
	return config, nil
}

// Name returns the driver name.
func (d *ModbusDriver) Name() string { return d.name }

// Type returns the driver type.
func (d *ModbusDriver) Type() string { return "modbus" }

// Init opens the connection.
func (d *ModbusDriver) Init(ctx context.Context) error {
	d.lifecycle.Lock()
	defer d.lifecycle.Unlock()

	d.mu.RLock()
	cfg := d.config
	d.mu.RUnlock()

	c, err := d.dial(cfg.Connection)
	if err != nil {
		return err
	}
	d.mu.Lock()
	prev := d.conn
	d.conn, d.degraded = c, nil
	d.mu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}
	log.Printf("ModbusDriver: connected to %s (%s)", cfg.Connection.Address+cfg.Connection.SerialPort, cfg.Connection.Type)
	return nil
}

// Start begins polling every configured device.
func (d *ModbusDriver) Start() error {
	d.lifecycle.Lock()
	defer d.lifecycle.Unlock()

	d.mu.Lock()
	if d.running {
		d.mu.Unlock()
		return fmt.Errorf("driver already running")
	}
	d.running = true
	d.mu.Unlock()

	d.startPolling()
	return nil
}

// Stop halts polling and closes the connection.
func (d *ModbusDriver) Stop() error {
	d.lifecycle.Lock()
	defer d.lifecycle.Unlock()

	d.stopPolling()
	d.mu.Lock()
	d.running = false
	c := d.conn
	d.conn, d.unreachable = nil, nil
	d.mu.Unlock()
	if c != nil {
		if err := c.Close(); err != nil {
			log.Printf("ModbusDriver: error disconnecting: %v", err)
		}
	}
	log.Printf("ModbusDriver: stopped")
	return nil
}

// IsConnected reports whether a connection is open and the driver is not
// degraded.
func (d *ModbusDriver) IsConnected() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.conn != nil && d.degraded == nil && len(d.unreachable) == 0
}

// Degraded returns the error that left the driver degraded, or nil.
func (d *ModbusDriver) Degraded() error {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.degraded
}

// GetDevices returns information about all configured devices.
func (d *ModbusDriver) GetDevices() []ports.DeviceInfo {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.config.ToDeviceInfoList()
}

// RegisterDataHandler registers a callback for new data.
func (d *ModbusDriver) RegisterDataHandler(handler ports.DataHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dataHandlers = append(d.dataHandlers, handler)
}

// RegisterCommandHandler registers a callback for executing commands.
func (d *ModbusDriver) RegisterCommandHandler(handler ports.CommandHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.commandHandler = handler
}

// ExecuteCommand writes value to the writable coil or holding register named
// command of device deviceID.
func (d *ModbusDriver) ExecuteCommand(deviceID, command string, value any) error {
	d.mu.RLock()
	cfg, c := d.config, d.conn
	d.mu.RUnlock()
	if c == nil {
		return fmt.Errorf("modbus connection not available")
	}

	dev, ok := cfg.device(deviceID)
	if !ok {
		return fmt.Errorf("device %s not found", deviceID)
	}

	for _, reg := range dev.Registers.Coils {
		if reg.Name != command {
			continue
		}
		if !reg.Writable {
			return fmt.Errorf("coil %s of device %s is not writable", command, deviceID)
		}
		b, err := toBool(value)
		if err != nil {
			return err
		}
		return c.WriteSingleCoil(dev.SlaveID, reg.Address[0], b)
	}
	for _, reg := range dev.Registers.HoldingRegisters {
		if reg.Name != command {
			continue
		}
		if !reg.Writable {
			return fmt.Errorf("holding register %s of device %s is not writable", command, deviceID)
		}
		data, err := encodeRegister(value, reg)
		if err != nil {
			return err
		}
		return c.WriteRegisters(dev.SlaveID, reg.Address[0], data)
	}
	return fmt.Errorf("writable register %s not found in device %s", command, deviceID)
}

// ReloadConfig validates and applies a new configuration. On failure the
// previous configuration stays (or is restored); see drivers.ErrReloadRejected
// and drivers.ErrRollbackFailed.
func (d *ModbusDriver) ReloadConfig(configPath string) error {
	d.lifecycle.Lock()
	defer d.lifecycle.Unlock()

	newCfg, err := loadValidConfig(configPath)
	if err != nil {
		return fmt.Errorf("%w: %v", drivers.ErrReloadRejected, err)
	}

	d.mu.RLock()
	oldCfg, oldConn, running := d.config, d.conn, d.running
	wasDegraded := d.degraded != nil
	d.mu.RUnlock()

	d.stopPolling()

	connectionChanged := oldCfg.Connection != newCfg.Connection || oldConn == nil || wasDegraded
	newConn := oldConn
	if connectionChanged {
		// Serial ports are exclusive: close the old connection first.
		if oldConn != nil {
			_ = oldConn.Close()
		}
		newConn, err = d.dial(newCfg.Connection)
		if err != nil {
			restored, rbErr := d.dial(oldCfg.Connection)
			if rbErr != nil {
				d.mu.Lock()
				d.conn = nil
				d.degraded = fmt.Errorf("%w: new config: %v; restore: %v", drivers.ErrRollbackFailed, err, rbErr)
				degraded := d.degraded
				d.mu.Unlock()
				log.Printf("ModbusDriver: %v", degraded)
				return degraded
			}
			d.mu.Lock()
			d.conn = restored
			d.degraded = nil
			d.mu.Unlock()
			if running {
				d.startPolling()
			}
			return fmt.Errorf("%w: %v", drivers.ErrReloadRejected, err)
		}
	}

	d.mu.Lock()
	d.config = newCfg
	d.configPath = configPath
	d.conn = newConn
	d.degraded = nil
	d.mu.Unlock()
	if running {
		d.startPolling()
	}
	log.Printf("ModbusDriver: configuration reloaded from %s (%d devices, reconnected: %v)", configPath, len(newCfg.Devices), connectionChanged)
	return nil
}

func (d *ModbusDriver) startPolling() {
	d.mu.Lock()
	cfg, c := d.config, d.conn
	ctx, cancel := context.WithCancel(context.Background())
	d.pollCancel = cancel
	d.unreachable = nil // a new generation starts without failures
	d.mu.Unlock()

	if c == nil {
		return
	}
	for _, dev := range cfg.Devices {
		d.pollWG.Add(1)
		go d.pollDevice(ctx, c, dev)
	}
	log.Printf("ModbusDriver: polling %d device(s)", len(cfg.Devices))
}

// stopPolling cancels the current pollers and waits until they exit, so no
// data of the previous generation is produced afterwards.
func (d *ModbusDriver) stopPolling() {
	d.mu.Lock()
	cancel := d.pollCancel
	d.pollCancel = nil
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	d.pollWG.Wait()
}

func (d *ModbusDriver) pollDevice(ctx context.Context, c conn, device ModbusDevice) {
	defer d.pollWG.Done()
	ticker := time.NewTicker(device.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			metrics, err := readDevice(c, device)
			if err != nil {
				log.Printf("ModbusDriver: device %s: %v", device.ID, err)
			}
			d.setReachable(ctx, device.ID, err != nil && len(metrics) == 0, err)
			if ctx.Err() != nil || len(metrics) == 0 {
				continue
			}
			d.mu.RLock()
			handlers := append([]ports.DataHandler(nil), d.dataHandlers...)
			d.mu.RUnlock()
			for _, h := range handlers {
				if err := h(device.ID, metrics); err != nil {
					log.Printf("ModbusDriver: data handler for device %s: %v", device.ID, err)
				}
			}
		}
	}
}

// setReachable records whether the last poll of a device failed entirely
// (the device or the gateway is unreachable). The transport reconnects by
// itself on the next request; this only makes IsConnected report it.
func (d *ModbusDriver) setReachable(ctx context.Context, deviceID string, failed bool, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if ctx.Err() != nil {
		return // a stale generation must not touch the current state
	}
	_, was := d.unreachable[deviceID]
	switch {
	case failed && !was:
		if d.unreachable == nil {
			d.unreachable = map[string]error{}
		}
		d.unreachable[deviceID] = err
		log.Printf("ModbusDriver: device %s unreachable", deviceID)
	case failed:
		d.unreachable[deviceID] = err
	case was:
		delete(d.unreachable, deviceID)
		log.Printf("ModbusDriver: device %s reachable again", deviceID)
	}
}

// readDevice reads every register of a device. Registers that fail are
// skipped; the error summarizes them.
func readDevice(c conn, device ModbusDevice) ([]ports.MetricPayload, error) {
	now := time.Now().UnixMilli()
	var metrics []ports.MetricPayload
	var errs []error

	readBits := func(regs []ModbusRegister, read func(uint8, uint16, uint16) ([]byte, error)) {
		for _, reg := range regs {
			if len(reg.Address) == 0 {
				continue
			}
			res, err := read(device.SlaveID, reg.Address[0], 1)
			if err != nil || len(res) == 0 {
				errs = append(errs, fmt.Errorf("%s: %v", reg.Name, err))
				continue
			}
			metrics = append(metrics, ports.MetricPayload{
				Name:      reg.Name,
				DataType:  string(sparkplugType(reg, true)),
				Value:     res[0]&0x01 == 1,
				Timestamp: now,
			})
		}
	}
	readWords := func(regs []ModbusRegister, read func(uint8, uint16, uint16) ([]byte, error)) {
		for _, reg := range regs {
			if len(reg.Address) == 0 {
				continue
			}
			raw, err := read(device.SlaveID, reg.Address[0], registerWidth(reg))
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %v", reg.Name, err))
				continue
			}
			value, err := decodeRegister(raw, reg)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			metrics = append(metrics, ports.MetricPayload{
				Name:      reg.Name,
				DataType:  string(sparkplugType(reg, false)),
				Value:     value,
				Timestamp: now,
			})
		}
	}

	readBits(device.Registers.DiscreteInputs, c.ReadDiscreteInputs)
	readBits(device.Registers.Coils, c.ReadCoils)
	readWords(device.Registers.InputRegisters, c.ReadInputRegisters)
	readWords(device.Registers.HoldingRegisters, c.ReadHoldingRegisters)

	return metrics, errors.Join(errs...)
}

func (c *ModbusFileConfig) device(id string) (ModbusDevice, bool) {
	for _, dev := range c.Devices {
		if dev.ID == id {
			return dev, true
		}
	}
	return ModbusDevice{}, false
}
