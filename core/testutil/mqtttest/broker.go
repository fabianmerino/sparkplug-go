// Package mqtttest provides an in-process MQTT broker and a Sparkplug
// message recorder for integration tests. It lets tests exercise the real
// MQTT clients (connect, will messages, reconnection, ordering) without an
// external broker.
package mqtttest

import (
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/shared/mqtt/protobuf"
	mqtt "github.com/mochi-mqtt/server/v2"
	"github.com/mochi-mqtt/server/v2/hooks/auth"
	"github.com/mochi-mqtt/server/v2/listeners"
	"github.com/mochi-mqtt/server/v2/packets"
	"google.golang.org/protobuf/proto"
)

// Message is a publication observed by the broker.
type Message struct {
	Topic   string
	Payload []byte
	// Sparkplug is the decoded protobuf payload, or nil when the payload is
	// not a Sparkplug B protobuf (e.g. STATE JSON).
	Sparkplug *protobuf.Payload
	Retain    bool
}

// MessageType returns the Sparkplug message type of the topic (NBIRTH,
// DDATA, STATE...).
func (m Message) MessageType() string {
	parts := strings.Split(m.Topic, "/")
	if len(parts) >= 3 {
		if parts[1] == "STATE" {
			return "STATE"
		}
		return parts[2]
	}
	return ""
}

// DeviceID returns the device segment of the topic, if any.
func (m Message) DeviceID() string {
	parts := strings.Split(m.Topic, "/")
	if len(parts) >= 5 {
		return parts[4]
	}
	return ""
}

// Broker is an in-process MQTT broker that records every publication.
type Broker struct {
	t        testing.TB
	addr     string
	mu       sync.Mutex
	server   *mqtt.Server
	messages []Message
	notify   chan struct{}
}

// StartBroker starts a broker on a free localhost port. It is stopped when
// the test ends.
func StartBroker(t testing.TB) *Broker {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("mqtttest: cannot reserve a port: %v", err)
	}
	addr := ln.Addr().String()
	ln.Close()

	b := &Broker{t: t, addr: addr, notify: make(chan struct{}, 1)}
	b.Start()
	t.Cleanup(b.Stop)
	return b
}

// URL returns the broker URL for MQTT clients (tcp://host:port).
func (b *Broker) URL() string { return "tcp://" + b.addr }

// Start (re)starts the broker on the same address, e.g. to simulate a
// broker restart after Stop.
func (b *Broker) Start() {
	b.t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.server != nil {
		return
	}

	server := mqtt.New(&mqtt.Options{
		InlineClient: true,
		Logger:       slog.New(slog.NewTextHandler(discard{}, nil)),
	})
	if err := server.AddHook(new(auth.AllowHook), nil); err != nil {
		b.t.Fatalf("mqtttest: add hook: %v", err)
	}
	tcp := listeners.NewTCP(listeners.Config{ID: "tcp", Address: b.addr})

	var lastErr error
	for i := 0; i < 50; i++ { // the port may still be in TIME_WAIT after a restart
		if lastErr = server.AddListener(tcp); lastErr == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if lastErr != nil {
		b.t.Fatalf("mqtttest: listen on %s: %v", b.addr, lastErr)
	}

	if err := server.Subscribe("#", 1, b.record); err != nil {
		b.t.Fatalf("mqtttest: inline subscribe: %v", err)
	}
	go func() { _ = server.Serve() }()
	b.server = server
}

// Stop closes the broker and drops every client connection. Will messages
// are not delivered on a broker shutdown, as with a real broker restart.
// Stop gives up after a few seconds so that a client stuck in the broker can
// not turn a failing test into a hung test binary.
func (b *Broker) Stop() {
	b.mu.Lock()
	server := b.server
	b.server = nil
	b.mu.Unlock()
	if server == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		_ = server.Close()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		b.t.Logf("mqtttest: broker %s did not stop within 5s; continuing", b.addr)
	}
}

// DisconnectClient drops one client's network connection without a
// DISCONNECT, as a network failure would, so the broker publishes its will
// message (an ungraceful disconnect). Closing the socket, rather than asking
// the broker to disconnect the client, guarantees the will is sent.
func (b *Broker) DisconnectClient(clientID string) bool {
	b.mu.Lock()
	server := b.server
	b.mu.Unlock()
	if server == nil {
		return false
	}
	cl, ok := server.Clients.Get(clientID)
	if !ok || cl.Net.Conn == nil {
		return false
	}
	_ = cl.Net.Conn.Close()
	return true
}

// Publish injects a publication from the broker's inline client.
func (b *Broker) Publish(topic string, payload []byte, retain bool) error {
	b.mu.Lock()
	server := b.server
	b.mu.Unlock()
	if server == nil {
		return fmt.Errorf("broker stopped")
	}
	return server.Publish(topic, payload, retain, 1)
}

func (b *Broker) record(_ *mqtt.Client, _ packets.Subscription, pk packets.Packet) {
	msg := Message{
		Topic:   pk.TopicName,
		Payload: append([]byte(nil), pk.Payload...),
		Retain:  pk.FixedHeader.Retain,
	}
	if strings.HasPrefix(pk.TopicName, "spBv1.0/") && !strings.HasPrefix(pk.TopicName, "spBv1.0/STATE/") {
		var p protobuf.Payload
		if err := proto.Unmarshal(pk.Payload, &p); err == nil {
			msg.Sparkplug = &p
		}
	}
	b.mu.Lock()
	b.messages = append(b.messages, msg)
	b.mu.Unlock()
	select {
	case b.notify <- struct{}{}:
	default:
	}
}

// Messages returns a copy of every recorded publication, in arrival order.
func (b *Broker) Messages() []Message {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Message(nil), b.messages...)
}

// Reset forgets the recorded publications.
func (b *Broker) Reset() {
	b.mu.Lock()
	b.messages = nil
	b.mu.Unlock()
}

// WaitFor waits until cond holds for the recorded messages or the timeout
// expires, and returns the messages seen. It fails the test on timeout.
func (b *Broker) WaitFor(timeout time.Duration, what string, cond func([]Message) bool) []Message {
	b.t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		msgs := b.Messages()
		if cond(msgs) {
			return msgs
		}
		if time.Now().After(deadline) {
			var types []string
			for _, m := range msgs {
				types = append(types, m.MessageType()+":"+m.DeviceID())
			}
			b.t.Fatalf("mqtttest: timed out waiting for %s; got %v", what, types)
			return msgs
		}
		select {
		case <-b.notify:
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Count returns how many recorded messages have the given Sparkplug type.
func Count(msgs []Message, msgType string) int {
	n := 0
	for _, m := range msgs {
		if m.MessageType() == msgType {
			n++
		}
	}
	return n
}

// Filter returns the messages of the given Sparkplug types, in order.
func Filter(msgs []Message, msgTypes ...string) []Message {
	var out []Message
	for _, m := range msgs {
		for _, t := range msgTypes {
			if m.MessageType() == t {
				out = append(out, m)
				break
			}
		}
	}
	return out
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
