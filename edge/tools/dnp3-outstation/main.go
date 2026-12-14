// Command dnp3-outstation is a minimal DNP3 outstation (TCP) for testing the
// Edge Node's DNP3 master end to end. It answers integrity polls (class 0
// READ) with the points of config/dnp3_devices.yaml and accepts Direct
// Operate on binary outputs (CROB, group 12) and analog outputs (group 41),
// reflecting the new values in the binary/analog output status it reports.
//
//	go run ./tools/dnp3-outstation -listen 127.0.0.1:20000 -address 10
//
// It is a test tool: single fragment responses, no events, no unsolicited
// responses, no link-layer confirmations.
package main

import (
	"bufio"
	"encoding/binary"
	"flag"
	"fmt"
	"io"
	"log"
	"math"
	"math/rand"
	"net"
	"sync"
	"time"

	godnp3 "github.com/nblair2/go-dnp3/dnp3"
)

const (
	crobLatchOn  = 0x03
	crobLatchOff = 0x04
)

type outstation struct {
	mu       sync.Mutex
	address  uint16
	binary   [11]bool   // group 1, indices 0..10
	outputs  [2]bool    // group 10, indices 0..1
	analogs  [4]float32 // group 30 var 5, indices 0..3
	setpoint [2]float32 // group 40 var 3, indices 0..1
	counters [2]uint32  // group 20 var 1, indices 0..1
	started  time.Time
}

func main() {
	listen := flag.String("listen", "127.0.0.1:20000", "TCP address to listen on")
	address := flag.Uint("address", 10, "DNP3 outstation address")
	flag.Parse()

	o := &outstation{address: uint16(*address), started: time.Now()}
	o.binary[1] = true
	o.setpoint[1] = 230

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	log.Printf("DNP3 outstation %d listening on %s", o.address, *listen)

	go o.simulate()
	for {
		conn, err := ln.Accept()
		if err != nil {
			log.Printf("accept: %v", err)
			continue
		}
		go o.serve(conn)
	}
}

// simulate moves the measurements so that report by exception has
// something to publish.
func (o *outstation) simulate() {
	for range time.Tick(time.Second) {
		o.mu.Lock()
		o.analogs[1] = 230 + rand.Float32()*4 - 2
		o.analogs[2] = 100 + rand.Float32()*10
		o.analogs[3] = 59.95 + rand.Float32()*0.1
		o.counters[1] += uint32(rand.Intn(50))
		o.binary[10] = rand.Intn(20) == 0
		o.mu.Unlock()
	}
}

func (o *outstation) serve(conn net.Conn) {
	defer conn.Close()
	log.Printf("master connected from %s", conn.RemoteAddr())
	r := bufio.NewReader(conn)
	var transportSeq uint8
	for {
		raw, err := readFrame(r)
		if err != nil {
			if err != io.EOF {
				log.Printf("read: %v", err)
			}
			log.Printf("master %s disconnected", conn.RemoteAddr())
			return
		}
		var frame godnp3.Frame
		if err := frame.FromBytes(raw); err != nil {
			log.Printf("bad frame: %v", err)
			continue
		}
		if frame.DataLink.Destination != o.address {
			continue
		}
		req, ok := frame.Application.(*godnp3.ApplicationRequest)
		if !ok || req == nil {
			continue // link-layer only
		}
		resp := o.handle(req)
		if resp == nil {
			continue
		}
		out := &godnp3.Frame{
			DataLink: godnp3.DataLink{
				Control: godnp3.DataLinkControl{
					Direction:    false,
					Primary:      true,
					FunctionCode: godnp3.UnconfirmedUserData,
				},
				Destination: frame.DataLink.Source,
				Source:      o.address,
			},
			Transport:   godnp3.Transport{First: true, Final: true, Sequence: transportSeq},
			Application: resp,
		}
		transportSeq = (transportSeq + 1) % 64
		data, err := out.ToBytes()
		if err != nil {
			log.Printf("encode response: %v", err)
			continue
		}
		if _, err := conn.Write(data); err != nil {
			log.Printf("write: %v", err)
			return
		}
	}
}

func (o *outstation) handle(req *godnp3.ApplicationRequest) *godnp3.ApplicationResponse {
	resp := &godnp3.ApplicationResponse{}
	resp.SetFunctionCode(byte(godnp3.Response))
	resp.SetControl(godnp3.ApplicationControl{First: true, Final: true, Sequence: req.Control.Sequence})

	switch godnp3.RequestFunctionCode(req.GetFunctionCode()) {
	case godnp3.Confirm:
		return nil
	case godnp3.Read:
		resp.Data.Objects = o.staticData()
	case godnp3.DirOperate, godnp3.DirOperateNoAck:
		resp.Data.Objects = o.operate(req.Data.Objects)
		if godnp3.RequestFunctionCode(req.GetFunctionCode()) == godnp3.DirOperateNoAck {
			return nil
		}
	case godnp3.EnableUnsolicited, godnp3.DisableUnsolicited:
		// accepted, nothing to do
	default:
		resp.InternalIndications.BadFunction = true
	}
	return resp
}

func (o *outstation) operate(objects []godnp3.DataObject) []godnp3.DataObject {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, obj := range objects {
		for _, p := range obj.Points {
			pt, ok := p.(*godnp3.PointNBytes)
			if !ok || len(pt.Prefix) < 2 || len(pt.Value) == 0 {
				continue
			}
			index := binary.LittleEndian.Uint16(pt.Prefix)
			status := byte(0)
			switch obj.Header.Group {
			case 12:
				if int(index) >= len(o.outputs) {
					status = 4 // NOT_SUPPORTED
					break
				}
				switch pt.Value[0] & 0x0F {
				case crobLatchOn:
					o.outputs[index] = true
				case crobLatchOff:
					o.outputs[index] = false
				default:
					status = 4
				}
				log.Printf("CROB index %d -> %v (status %d)", index, o.outputs[min(int(index), len(o.outputs)-1)], status)
			case 41:
				if int(index) >= len(o.setpoint) || obj.Header.Variation != 3 || len(pt.Value) < 4 {
					status = 4
					break
				}
				o.setpoint[index] = math.Float32frombits(binary.LittleEndian.Uint32(pt.Value[:4]))
				log.Printf("analog output index %d -> %v", index, o.setpoint[index])
			default:
				status = 4
			}
			pt.Value[len(pt.Value)-1] = status
		}
	}
	return objects // echo with the status byte filled in
}

func (o *outstation) staticData() []godnp3.DataObject {
	o.mu.Lock()
	defer o.mu.Unlock()
	online := godnp3.PointFlags{Online: true}

	bits := func(values []bool) []godnp3.Point {
		points := make([]godnp3.Point, len(values))
		for i, v := range values {
			points[i] = &godnp3.Point1BitFlags{Value: v, Flags: online}
		}
		return points
	}
	float32s := func(values []float32) []godnp3.Point {
		points := make([]godnp3.Point, len(values))
		for i, v := range values {
			b := make([]byte, 4)
			binary.LittleEndian.PutUint32(b, math.Float32bits(v))
			points[i] = &godnp3.PointNBytesFlags{Value: b, Flags: online}
		}
		return points
	}
	uint32s := func(values []uint32) []godnp3.Point {
		points := make([]godnp3.Point, len(values))
		for i, v := range values {
			b := make([]byte, 4)
			binary.LittleEndian.PutUint32(b, v)
			points[i] = &godnp3.PointNBytesFlags{Value: b, Flags: online}
		}
		return points
	}
	header := func(group, variation uint8, count int) godnp3.ObjectHeader {
		return godnp3.ObjectHeader{
			Group: group, Variation: variation,
			PointPrefixCode: godnp3.NoPrefix,
			RangeSpecCode:   godnp3.StartStop1,
			RangeField:      &godnp3.RangeField0{Start: 0, Stop: uint8(count - 1)},
		}
	}

	return []godnp3.DataObject{
		{Header: header(1, 2, len(o.binary)), Points: bits(o.binary[:])},
		{Header: header(10, 2, len(o.outputs)), Points: bits(o.outputs[:])},
		{Header: header(20, 1, len(o.counters)), Points: uint32s(o.counters[:])},
		{Header: header(30, 5, len(o.analogs)), Points: float32s(o.analogs[:])},
		{Header: header(40, 3, len(o.setpoint)), Points: float32s(o.setpoint[:])},
	}
}

// readFrame reads one link-layer frame: a 10-byte header followed by user
// data split in 16-byte blocks, each with a 2-byte CRC.
func readFrame(r *bufio.Reader) ([]byte, error) {
	for {
		b, err := r.ReadByte()
		if err != nil {
			return nil, err
		}
		if b != 0x05 {
			continue
		}
		next, err := r.Peek(1)
		if err != nil {
			return nil, err
		}
		if next[0] == 0x64 {
			break
		}
	}
	header := make([]byte, 10)
	header[0] = 0x05
	if _, err := io.ReadFull(r, header[1:]); err != nil {
		return nil, err
	}
	length := int(header[2])
	if length < 5 {
		return nil, fmt.Errorf("invalid link length %d", length)
	}
	n := length - 5
	bodyLen := n + 2*((n+15)/16)
	body := make([]byte, bodyLen)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return append(header, body...), nil
}
