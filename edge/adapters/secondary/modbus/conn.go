package modbus

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/grid-x/modbus"
)

// conn is the minimal Modbus master used by the driver. Every request names
// the slave it addresses, so one connection can be shared by the pollers of
// several devices.
type conn interface {
	ReadCoils(slave uint8, address, quantity uint16) ([]byte, error)
	ReadDiscreteInputs(slave uint8, address, quantity uint16) ([]byte, error)
	ReadInputRegisters(slave uint8, address, quantity uint16) ([]byte, error)
	ReadHoldingRegisters(slave uint8, address, quantity uint16) ([]byte, error)
	WriteSingleCoil(slave uint8, address uint16, value bool) error
	WriteRegisters(slave uint8, address uint16, data []byte) error
	Close() error
}

// dialFunc opens a connection for a configuration; replaced in tests.
type dialFunc func(cfg ModbusConnection) (conn, error)

// gridxConn implements conn on top of grid-x/modbus. Requests are
// serialized: selecting the slave and sending the request must not
// interleave between pollers.
type gridxConn struct {
	mu      sync.Mutex
	handler modbus.ClientHandler
	client  modbus.Client
	timeout time.Duration
}

func dialGridx(cfg ModbusConnection) (conn, error) {
	var mc *ModbusClient
	switch cfg.Type {
	case "tcp":
		c, err := NewModbusTCPClient("tcp://" + cfg.Address)
		if err != nil {
			return nil, err
		}
		mc = c
	case "rtu":
		mc = NewModbusClient()
		mc.Controller = "file://" + cfg.SerialPort
		mc.BaudRate = cfg.BaudRate
		mc.DataBits = cfg.DataBits
		mc.Parity = cfg.Parity
		mc.StopBits = cfg.StopBits
	default:
		return nil, fmt.Errorf("unsupported connection type: %s", cfg.Type)
	}
	mc.Timeout = cfg.Timeout
	mc.TransmissionMode = cfg.TransmissionMode
	if err := mc.InitClient(); err != nil {
		return nil, fmt.Errorf("failed to initialize modbus client: %w", err)
	}
	if err := mc.handler.Connect(context.Background()); err != nil {
		return nil, fmt.Errorf("failed to connect to modbus %s: %w", mc.Controller, err)
	}
	return &gridxConn{handler: mc.handler, client: mc.client, timeout: cfg.Timeout}, nil
}

func (g *gridxConn) do(slave uint8, fn func(ctx context.Context) error) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.handler.SetSlave(slave)
	timeout := g.timeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return fn(ctx)
}

func (g *gridxConn) ReadCoils(slave uint8, address, quantity uint16) (out []byte, err error) {
	err = g.do(slave, func(ctx context.Context) error {
		out, err = g.client.ReadCoils(ctx, address, quantity)
		return err
	})
	return out, err
}

func (g *gridxConn) ReadDiscreteInputs(slave uint8, address, quantity uint16) (out []byte, err error) {
	err = g.do(slave, func(ctx context.Context) error {
		out, err = g.client.ReadDiscreteInputs(ctx, address, quantity)
		return err
	})
	return out, err
}

func (g *gridxConn) ReadInputRegisters(slave uint8, address, quantity uint16) (out []byte, err error) {
	err = g.do(slave, func(ctx context.Context) error {
		out, err = g.client.ReadInputRegisters(ctx, address, quantity)
		return err
	})
	return out, err
}

func (g *gridxConn) ReadHoldingRegisters(slave uint8, address, quantity uint16) (out []byte, err error) {
	err = g.do(slave, func(ctx context.Context) error {
		out, err = g.client.ReadHoldingRegisters(ctx, address, quantity)
		return err
	})
	return out, err
}

func (g *gridxConn) WriteSingleCoil(slave uint8, address uint16, value bool) error {
	v := uint16(0)
	if value {
		v = 0xFF00
	}
	return g.do(slave, func(ctx context.Context) error {
		_, err := g.client.WriteSingleCoil(ctx, address, v)
		return err
	})
}

func (g *gridxConn) WriteRegisters(slave uint8, address uint16, data []byte) error {
	return g.do(slave, func(ctx context.Context) error {
		if len(data) == 2 {
			_, err := g.client.WriteSingleRegister(ctx, address, uint16(data[0])<<8|uint16(data[1]))
			return err
		}
		_, err := g.client.WriteMultipleRegisters(ctx, address, uint16(len(data)/2), data)
		return err
	})
}

func (g *gridxConn) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.handler.Close()
}
