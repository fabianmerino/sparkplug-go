package dnp3

import (
	"encoding/binary"
	"net"
	"testing"
	"time"

	godnp3 "github.com/nblair2/go-dnp3/dnp3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNewDNP3Client tests the creation of a new DNP3 client
func TestNewDNP3Client(t *testing.T) {
	config := &DNP3Connection{
		Type:    "tcp",
		Address: "127.0.0.1:20000",
		Timeout: 5 * time.Second,
	}

	client := NewDNP3Client(config, 1)

	assert.NotNil(t, client)
	assert.Equal(t, config, client.config)
	assert.Equal(t, uint16(1), client.masterAddr)
	assert.False(t, client.isConnected)
	assert.Equal(t, 5*time.Second, client.timeout)
	assert.NotNil(t, client.outstations)
	assert.NotNil(t, client.ctx)
}

// TestDNP3Client_ConnectTCP tests TCP connection
func TestDNP3Client_ConnectTCP(t *testing.T) {
	// Start a mock TCP server
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()

	// Accept connections in a goroutine
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			defer conn.Close()
			// Keep connection alive briefly
			time.Sleep(100 * time.Millisecond)
		}
	}()

	// Create client
	config := &DNP3Connection{
		Type:    "tcp",
		Address: listener.Addr().String(),
		Timeout: 2 * time.Second,
	}

	client := NewDNP3Client(config, 1)

	// Test connection
	err = client.Connect()
	assert.NoError(t, err)
	assert.True(t, client.IsConnected())
	assert.NotNil(t, client.tcpConn)

	// Test disconnect
	err = client.Disconnect()
	assert.NoError(t, err)
	assert.False(t, client.IsConnected())
	assert.Nil(t, client.tcpConn)
}

// TestDNP3Client_ConnectTCP_Failure tests TCP connection failure
func TestDNP3Client_ConnectTCP_Failure(t *testing.T) {
	config := &DNP3Connection{
		Type:    "tcp",
		Address: "127.0.0.1:19999", // Non-existent server
		Timeout: 100 * time.Millisecond,
	}

	client := NewDNP3Client(config, 1)

	// Test connection failure
	err := client.Connect()
	assert.Error(t, err)
	assert.False(t, client.IsConnected())
	assert.Contains(t, err.Error(), "failed to connect to TCP address")
}

// TestDNP3Client_ConnectUnsupportedType tests unsupported connection type
func TestDNP3Client_ConnectUnsupportedType(t *testing.T) {
	config := &DNP3Connection{
		Type:    "invalid",
		Address: "127.0.0.1:20000",
		Timeout: 2 * time.Second,
	}

	client := NewDNP3Client(config, 1)

	// Test connection with invalid type
	err := client.Connect()
	assert.Error(t, err)
	assert.False(t, client.IsConnected())
	assert.Contains(t, err.Error(), "unsupported connection type")
}

// TestDNP3Client_DisconnectNotConnected tests disconnect when not connected
func TestDNP3Client_DisconnectNotConnected(t *testing.T) {
	config := &DNP3Connection{
		Type:    "tcp",
		Address: "127.0.0.1:20000",
		Timeout: 2 * time.Second,
	}

	client := NewDNP3Client(config, 1)

	// Test disconnect when not connected
	err := client.Disconnect()
	assert.NoError(t, err)
	assert.False(t, client.IsConnected())
}

// TestDNP3Client_RegisterOutstation tests outstation registration
func TestDNP3Client_RegisterOutstation(t *testing.T) {
	config := &DNP3Connection{
		Type:    "tcp",
		Address: "127.0.0.1:20000",
		Timeout: 2 * time.Second,
	}

	client := NewDNP3Client(config, 1)

	// Register outstation
	client.RegisterOutstation(10)

	// Verify registration
	state, exists := client.GetOutstationState(10)
	assert.True(t, exists)
	assert.NotNil(t, state)
	assert.Equal(t, uint16(10), state.Address)
	assert.False(t, state.IsOnline)
}

// TestDNP3Client_GetOutstationStateNotFound tests getting non-existent outstation
func TestDNP3Client_GetOutstationStateNotFound(t *testing.T) {
	config := &DNP3Connection{
		Type:    "tcp",
		Address: "127.0.0.1:20000",
		Timeout: 2 * time.Second,
	}

	client := NewDNP3Client(config, 1)

	// Try to get non-existent outstation
	_, exists := client.GetOutstationState(10)
	assert.False(t, exists)
}

// TestDNP3Client_ReadNotConnected tests read operations when not connected
func TestDNP3Client_ReadNotConnected(t *testing.T) {
	config := &DNP3Connection{
		Type:    "tcp",
		Address: "127.0.0.1:20000",
		Timeout: 2 * time.Second,
	}

	client := NewDNP3Client(config, 1)

	// Test read operations when not connected
	_, err := client.ReadBinaryInputs(10, 0, 1)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not connected")

	_, err = client.ReadAnalogInputs(10, 0, 1)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not connected")

	_, err = client.ReadCounters(10, 0, 1)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not connected")
}

// TestDNP3Client_WriteNotConnected tests write operations when not connected
func TestDNP3Client_WriteNotConnected(t *testing.T) {
	config := &DNP3Connection{
		Type:    "tcp",
		Address: "127.0.0.1:20000",
		Timeout: 2 * time.Second,
	}

	client := NewDNP3Client(config, 1)

	// Test write operations when not connected
	err := client.WriteBinaryOutput(10, 0, true)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not connected")

	err = client.WriteAnalogOutput(10, 0, 123.45)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not connected")
}

// TestDNP3Client_IntegrityPollRoundTrip verifies a full request/response
// transaction against a mock outstation, including frame encoding, CRC
// validation and point decoding.
func TestDNP3Client_IntegrityPollRoundTrip(t *testing.T) {
	const (
		masterAddr     uint16 = 1
		outstationAddr uint16 = 10
	)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()

	// Build the mock outstation response: one analog input (30v1), one
	// binary input (1v2) and one counter (20v1).
	analogValue := make([]byte, 4)
	binary.LittleEndian.PutUint32(analogValue, uint32(int32(1234)))

	counterValue := make([]byte, 4)
	binary.LittleEndian.PutUint32(counterValue, 42)

	onlineFlags := godnp3.PointFlags{Online: true}

	resp := &godnp3.ApplicationResponse{}
	resp.SetFunctionCode(byte(godnp3.Response))
	resp.SetControl(godnp3.ApplicationControl{First: true, Final: true, Sequence: 0})
	resp.Data.Objects = []godnp3.DataObject{
		{
			Header: godnp3.ObjectHeader{
				Group: 30, Variation: 1,
				PointPrefixCode: godnp3.NoPrefix,
				RangeSpecCode:   godnp3.StartStop2,
				RangeField:      &godnp3.RangeField1{Start: 3, Stop: 3},
			},
			Points: []godnp3.Point{
				&godnp3.PointNBytesFlags{Value: analogValue, Flags: onlineFlags},
			},
		},
		{
			Header: godnp3.ObjectHeader{
				Group: 1, Variation: 2,
				PointPrefixCode: godnp3.NoPrefix,
				RangeSpecCode:   godnp3.StartStop2,
				RangeField:      &godnp3.RangeField1{Start: 0, Stop: 0},
			},
			Points: []godnp3.Point{
				&godnp3.Point1BitFlags{Value: true, Flags: onlineFlags},
			},
		},
		{
			Header: godnp3.ObjectHeader{
				Group: 20, Variation: 1,
				PointPrefixCode: godnp3.NoPrefix,
				RangeSpecCode:   godnp3.StartStop2,
				RangeField:      &godnp3.RangeField1{Start: 7, Stop: 7},
			},
			Points: []godnp3.Point{
				&godnp3.PointNBytesFlags{Value: counterValue, Flags: onlineFlags},
			},
		},
	}

	respFrame := &godnp3.Frame{
		DataLink: godnp3.DataLink{
			Control: godnp3.DataLinkControl{
				Direction:    false, // outstation -> master
				Primary:      true,
				FunctionCode: godnp3.UnconfirmedUserData,
			},
			Destination: masterAddr,
			Source:      outstationAddr,
		},
		Transport:   godnp3.Transport{First: true, Final: true, Sequence: 0},
		Application: resp,
	}
	respBytes, err := respFrame.ToBytes()
	require.NoError(t, err)

	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()

		// Consume the request, then answer.
		buf := make([]byte, 512)
		if _, err := conn.Read(buf); err != nil {
			return
		}
		_, _ = conn.Write(respBytes)
	}()

	client := NewDNP3Client(&DNP3Connection{
		Type:    "tcp",
		Address: listener.Addr().String(),
		Timeout: 2 * time.Second,
	}, masterAddr)
	client.SetResponseTimeout(2 * time.Second)

	require.NoError(t, client.Connect())
	defer client.Disconnect()

	points, err := client.IntegrityPoll(outstationAddr)
	require.NoError(t, err)
	require.Len(t, points, 3)

	byGroup := make(map[uint8]PointValue)
	for _, p := range points {
		byGroup[p.Group] = p
	}

	analog := byGroup[30]
	assert.Equal(t, uint16(3), analog.Index)
	assert.Equal(t, int32(1234), analog.Value)
	assert.True(t, analog.Online())

	bin := byGroup[1]
	assert.Equal(t, uint16(0), bin.Index)
	assert.Equal(t, true, bin.Value)

	counter := byGroup[20]
	assert.Equal(t, uint16(7), counter.Index)
	assert.Equal(t, uint32(42), counter.Value)

	// Outstation should be marked online after a successful transaction.
	state, exists := client.GetOutstationState(outstationAddr)
	require.True(t, exists)
	assert.True(t, state.IsOnline)
}

// TestDNP3Client_DefaultTimeout tests default timeout configuration
func TestDNP3Client_DefaultTimeout(t *testing.T) {
	config := &DNP3Connection{
		Type:    "tcp",
		Address: "127.0.0.1:20000",
		Timeout: 0, // Should use default
	}

	client := NewDNP3Client(config, 1)

	assert.Equal(t, 10*time.Second, client.timeout)
}
