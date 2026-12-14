package s7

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

// S7Driver implements ports.IndustrialDriver for Siemens S7 PLCs. The PLC is
// published as one Sparkplug device whose metrics are the configured tags.
//
// Lifecycle operations (Init, Start, Stop, ReloadConfig) are serialized.
// Each polling generation has its own context, so a reload or stop ends the
// poller of the previous configuration before the next one starts. Data is
// delivered to the handlers from the poller itself (no buffered channel), so
// a slow consumer delays polling instead of blocking it forever.
type S7Driver struct {
	ports.Sealed
	name       string
	configPath string
	dial       dialFunc

	lifecycle sync.Mutex // serializes Init/Start/Stop/ReloadConfig

	mu             sync.RWMutex // guards the fields below
	config         S7Config
	conn           plcConn
	client         *S7Client
	running        bool
	degraded       error
	lost           error // connection lost; the poller is reconnecting
	dataHandlers   []ports.DataHandler
	commandHandler ports.CommandHandler

	pollCancel context.CancelFunc
	pollWG     sync.WaitGroup
}

// NewS7Driver creates a new S7 driver instance. The configuration is loaded
// and validated immediately.
func NewS7Driver(configFile string) (ports.IndustrialDriver, error) {
	return newS7Driver(configFile, dialGos7)
}

func newS7Driver(configFile string, dial dialFunc) (*S7Driver, error) {
	config, _, err := LoadS7Config(configFile)
	if err != nil {
		return nil, err
	}
	return &S7Driver{
		name:       "s7-" + config.deviceID(),
		configPath: configFile,
		config:     config,
		dial:       dial,
	}, nil
}

// Name returns the driver name.
func (d *S7Driver) Name() string { return d.name }

// Type returns the driver type.
func (d *S7Driver) Type() string { return "s7" }

// Init connects to the PLC.
func (d *S7Driver) Init(ctx context.Context) error {
	d.lifecycle.Lock()
	defer d.lifecycle.Unlock()

	d.mu.RLock()
	cfg := d.config
	d.mu.RUnlock()

	c, err := d.dial(cfg.PLC)
	if err != nil {
		return err
	}
	d.mu.Lock()
	prev := d.conn
	d.conn, d.client, d.degraded, d.lost = c, newS7Client(c), nil, nil
	d.mu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}
	log.Printf("S7Driver: connected to %s PLC %q at %s (rack %d, slot %d)",
		cfg.PLC.Type, cfg.PLC.Name, cfg.PLC.IP, cfg.PLC.Rack, cfg.PLC.Slot)
	return nil
}

// Start begins polling. A stopped driver can be started again after Init.
func (d *S7Driver) Start() error {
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

// Stop halts polling and closes the connection. It is idempotent.
func (d *S7Driver) Stop() error {
	d.lifecycle.Lock()
	defer d.lifecycle.Unlock()

	d.stopPolling()
	d.mu.Lock()
	d.running = false
	c := d.conn
	d.conn, d.client, d.lost = nil, nil, nil
	d.mu.Unlock()
	if c != nil {
		if err := c.Close(); err != nil {
			log.Printf("S7Driver: error disconnecting: %v", err)
		}
	}
	log.Printf("S7Driver: stopped")
	return nil
}

// IsConnected reports whether a connection is open and the driver is not
// degraded. While the poller is reconnecting after losing the PLC it is false.
func (d *S7Driver) IsConnected() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.conn != nil && d.degraded == nil && d.lost == nil
}

// Degraded returns the error that left the driver degraded, or nil.
func (d *S7Driver) Degraded() error {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.degraded
}

// GetDevices returns the PLC as a device with its tags as metrics.
func (d *S7Driver) GetDevices() []ports.DeviceInfo {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return buildDeviceInfoList(d.config)
}

// RegisterDataHandler registers a callback for new data.
func (d *S7Driver) RegisterDataHandler(handler ports.DataHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dataHandlers = append(d.dataHandlers, handler)
}

// RegisterCommandHandler registers a callback for command execution.
func (d *S7Driver) RegisterCommandHandler(handler ports.CommandHandler) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.commandHandler = handler
}

// ExecuteCommand writes value to the writable tag named command.
func (d *S7Driver) ExecuteCommand(deviceID, command string, value any) error {
	d.mu.RLock()
	cfg, client := d.config, d.client
	d.mu.RUnlock()
	if client == nil {
		return fmt.Errorf("S7 connection not available")
	}
	if deviceID != cfg.deviceID() {
		return fmt.Errorf("device %s not found", deviceID)
	}
	tags, err := cfg.tags()
	if err != nil {
		return err
	}
	for _, t := range tags {
		if t.Name != command {
			continue
		}
		if !t.Writable {
			return fmt.Errorf("tag %s of device %s is not writable", command, deviceID)
		}
		log.Printf("S7Driver: writing %s.%s = %v", deviceID, command, value)
		return client.WriteTag(t, value)
	}
	return fmt.Errorf("tag %s not found in device %s", command, deviceID)
}

// ReloadConfig validates and applies a new configuration. On failure the
// previous configuration stays (or is restored); see drivers.ErrReloadRejected
// and drivers.ErrRollbackFailed.
func (d *S7Driver) ReloadConfig(configPath string) error {
	d.lifecycle.Lock()
	defer d.lifecycle.Unlock()

	newCfg, _, err := LoadS7Config(configPath)
	if err != nil {
		return fmt.Errorf("%w: %v", drivers.ErrReloadRejected, err)
	}

	// Stop the poller first: it may replace the connection while reconnecting.
	d.stopPolling()

	d.mu.RLock()
	oldCfg, oldConn, running := d.config, d.conn, d.running
	wasDegraded := d.degraded != nil
	d.mu.RUnlock()

	connectionChanged := endpoint(oldCfg.PLC) != endpoint(newCfg.PLC) || oldConn == nil || wasDegraded
	newConn := oldConn
	if connectionChanged {
		if oldConn != nil {
			_ = oldConn.Close()
		}
		newConn, err = d.dial(newCfg.PLC)
		if err != nil {
			restored, rbErr := d.dial(oldCfg.PLC)
			if rbErr != nil {
				d.mu.Lock()
				d.conn, d.client = nil, nil
				d.degraded = fmt.Errorf("%w: new config: %v; restore: %v", drivers.ErrRollbackFailed, err, rbErr)
				degraded := d.degraded
				d.mu.Unlock()
				log.Printf("S7Driver: %v", degraded)
				return degraded
			}
			d.mu.Lock()
			d.conn, d.client = restored, newS7Client(restored)
			d.degraded, d.lost = nil, nil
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
	if connectionChanged {
		d.conn, d.client, d.lost = newConn, newS7Client(newConn), nil
	}
	d.degraded = nil
	d.mu.Unlock()
	if running {
		d.startPolling()
	}
	log.Printf("S7Driver: configuration reloaded from %s (reconnected: %v)", configPath, connectionChanged)
	return nil
}

type plcEndpoint struct {
	IP         string
	Rack, Slot int
}

func endpoint(p S7PLC) plcEndpoint { return plcEndpoint{p.IP, p.Rack, p.Slot} }

func (d *S7Driver) startPolling() {
	d.mu.Lock()
	cfg, client, degraded := d.config, d.client, d.degraded
	ctx, cancel := context.WithCancel(context.Background())
	d.pollCancel = cancel
	if client == nil && degraded == nil && d.lost == nil {
		d.lost = errors.New("not connected")
	}
	d.mu.Unlock()

	if degraded != nil {
		return // a failed rollback left no usable connection; a reload retries
	}
	tags, err := cfg.tags()
	if err != nil { // unreachable: configurations are validated on load
		log.Printf("S7Driver: %v", err)
		return
	}
	d.pollWG.Add(1)
	go d.poll(ctx, client, cfg, tags)
	log.Printf("S7Driver: polling %d tag(s) every %dms", len(tags), cfg.PLC.PollInterval)
}

// stopPolling cancels the current poller and waits until it exits, so no
// data of the previous generation is produced afterwards.
func (d *S7Driver) stopPolling() {
	d.mu.Lock()
	cancel := d.pollCancel
	d.pollCancel = nil
	d.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	d.pollWG.Wait()
}

// poll reads every tag each interval and reports the ones that changed
// (report by exception). The first cycle of a generation, and the first one
// after a reconnection, report all. When every tag fails the connection is
// considered lost: it is closed and dialed again on the following ticks.
func (d *S7Driver) poll(ctx context.Context, client *S7Client, cfg S7Config, tags []tag) {
	defer d.pollWG.Done()
	ticker := time.NewTicker(time.Duration(cfg.PLC.PollInterval) * time.Millisecond)
	defer ticker.Stop()

	deviceID := cfg.deviceID()
	last := make(map[string]any, len(tags))
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}

		if client == nil {
			if client = d.reconnect(ctx, cfg); client == nil {
				continue
			}
			clear(last)
		}

		metrics, failed, err := readTags(client, tags, last)
		if err != nil {
			log.Printf("S7Driver: device %s: %v", deviceID, err)
		}
		if failed > 0 && failed == len(tags) {
			d.connectionLost(ctx, client, err)
			client = nil
			continue
		}
		if ctx.Err() != nil || len(metrics) == 0 {
			continue
		}
		d.mu.RLock()
		handlers := append([]ports.DataHandler(nil), d.dataHandlers...)
		d.mu.RUnlock()
		for _, h := range handlers {
			if err := h(deviceID, metrics); err != nil {
				log.Printf("S7Driver: data handler for device %s: %v", deviceID, err)
			}
		}
	}
}

// connectionLost closes the connection of the current generation, if it is
// still the driver's, and marks the driver disconnected.
func (d *S7Driver) connectionLost(ctx context.Context, client *S7Client, cause error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if ctx.Err() != nil || d.client != client {
		return
	}
	if d.conn != nil {
		_ = d.conn.Close()
	}
	d.conn, d.client, d.lost = nil, nil, cause
	log.Printf("S7Driver: connection to PLC lost, reconnecting")
}

// reconnect dials the PLC once. The new connection becomes the driver's
// unless the generation was cancelled meanwhile (Stop or ReloadConfig).
func (d *S7Driver) reconnect(ctx context.Context, cfg S7Config) *S7Client {
	c, err := d.dial(cfg.PLC)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil {
		if ctx.Err() == nil {
			d.lost = err
		}
		return nil
	}
	if ctx.Err() != nil {
		_ = c.Close()
		return nil
	}
	if d.conn != nil {
		_ = d.conn.Close()
	}
	d.conn, d.client, d.lost = c, newS7Client(c), nil
	log.Printf("S7Driver: reconnected to PLC %q at %s", cfg.PLC.Name, cfg.PLC.IP)
	return d.client
}

// readTags reads tags and returns the metrics whose value differs from last
// (which is updated) and how many tags failed. Failed tags are skipped and
// summarized in the error.
func readTags(client *S7Client, tags []tag, last map[string]any) ([]ports.MetricPayload, int, error) {
	now := time.Now().UnixMilli()
	var metrics []ports.MetricPayload
	var errs []error
	for _, t := range tags {
		value, err := client.ReadTag(t)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s (%s): %w", t.Name, t.Address, err))
			continue
		}
		if prev, ok := last[t.Name]; ok && prev == value {
			continue
		}
		last[t.Name] = value
		metrics = append(metrics, ports.MetricPayload{
			Name:      t.Name,
			DataType:  string(sparkplugType(t.DataType)),
			Value:     value,
			Timestamp: now,
		})
	}
	return metrics, len(errs), errors.Join(errs...)
}
