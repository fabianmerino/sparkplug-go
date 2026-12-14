// Package websocket pushes live updates of nodes, devices and metrics to
// browser clients and accepts commands from them.
//
// Protocol (JSON text frames {"type": ..., "payload": ...}):
//
//   - server → client: NODE, DEVICE, METRIC (one update each), METRIC_BATCH
//     (an array of metrics, after SUBSCRIBE with batch_ms), COMMAND_RESULT.
//   - client → server: SUBSCRIBE {"batch_ms": 250, "group": "", "node": "",
//     "device": ""} narrows the metric updates and batches them (the latest
//     value of each metric per interval); COMMAND_REQUEST {"command_type":
//     "node"|"device", "group_id", "node_id", "device_id", "metrics": [...]}
//     needs the operator role.
package websocket

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/host/application"
	"github.com/fabianmerino/sparkplug-go/host/auth"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// UpdateType represents the type of update sent over WebSocket
type UpdateType string

const (
	NodeUpdate     UpdateType = "NODE"
	DeviceUpdate   UpdateType = "DEVICE"
	MetricUpdate   UpdateType = "METRIC"
	MetricBatch    UpdateType = "METRIC_BATCH"
	CommandResult  UpdateType = "COMMAND_RESULT"
	CommandRequest UpdateType = "COMMAND_REQUEST"
	Subscribe      UpdateType = "SUBSCRIBE"
	ErrorMessage   UpdateType = "ERROR"
)

// Update represents a WebSocket update message
type Update struct {
	Type    UpdateType `json:"type"`
	Payload any        `json:"payload"`
}

// Principal is who opened a connection.
type Principal struct {
	Username string
	Role     auth.Role
}

// Authenticator identifies the caller of an upgrade request. It is also
// re-run periodically, so a logout or a disabled account closes the socket.
type Authenticator func(r *http.Request) (Principal, error)

// Options configures a WebSocketHandler.
type Options struct {
	// Authenticate is required for every connection; nil allows everyone
	// as an anonymous admin.
	Authenticate Authenticator
	// Commands sends commands; nil rejects COMMAND_REQUEST.
	Commands *application.CommandService
	// AllowedOrigins are accepted in addition to the request's own host.
	AllowedOrigins []string
	// ReauthInterval re-checks the session (default 30s).
	ReauthInterval time.Duration
	// SendQueue is the per-client buffer; a client that falls this far
	// behind is disconnected (default 1024).
	SendQueue int
}

// WebSocketHandler handles WebSocket connections
type WebSocketHandler struct {
	upgrader websocket.Upgrader
	opts     Options
	mu       sync.Mutex
	clients  map[*client]struct{}
}

// NewWebSocketHandler creates a new WebSocketHandler
func NewWebSocketHandler(opts ...Options) *WebSocketHandler {
	h := &WebSocketHandler{clients: map[*client]struct{}{}}
	if len(opts) > 0 {
		h.opts = opts[0]
	}
	if h.opts.ReauthInterval <= 0 {
		h.opts.ReauthInterval = 30 * time.Second
	}
	if h.opts.SendQueue <= 0 {
		h.opts.SendQueue = 1024
	}
	h.upgrader = websocket.Upgrader{CheckOrigin: h.checkOrigin}
	return h
}

// checkOrigin accepts requests without an Origin (non-browser clients),
// same-origin requests and the configured extra origins.
func (h *WebSocketHandler) checkOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, allowed := range h.opts.AllowedOrigins {
		if strings.EqualFold(strings.TrimRight(allowed, "/"), origin) {
			return true
		}
	}
	return false
}

// WSCommandRequest represents a command request from a WebSocket client
type WSCommandRequest struct {
	CommandType string                `json:"command_type"` // "node" or "device"
	GroupID     string                `json:"group_id"`
	NodeID      string                `json:"node_id"`
	DeviceID    string                `json:"device_id,omitempty"`
	Metrics     []ports.MetricPayload `json:"metrics"`
	// RequestID is echoed in the COMMAND_RESULT.
	RequestID string `json:"request_id,omitempty"`
}

// CommandResponse represents a response to a command
type CommandResponse struct {
	Success   bool   `json:"success"`
	Message   string `json:"message"`
	RequestID string `json:"request_id,omitempty"`
}

// SubscribeRequest narrows and batches metric updates.
type SubscribeRequest struct {
	BatchMS int     `json:"batch_ms"`
	Group   string  `json:"group"`
	Node    string  `json:"node"`
	Device  *string `json:"device"`
}

type client struct {
	conn      *websocket.Conn
	principal Principal
	remote    string
	send      chan []byte
	closed    chan struct{}
	wake      chan struct{}
	closeOnce sync.Once

	mu      sync.Mutex
	sub     *SubscribeRequest
	pending map[string]*domain.Metric
	order   []string
}

func (c *client) close() {
	c.closeOnce.Do(func() {
		close(c.closed)
		_ = c.conn.Close()
	})
}

// enqueue queues a frame; a client that cannot keep up is disconnected.
func (c *client) enqueue(msg []byte) {
	select {
	case c.send <- msg:
	case <-c.closed:
	default:
		log.Printf("WebSocket: client %s too slow, disconnecting", c.remote)
		c.close()
	}
}

func (c *client) matches(m *domain.Metric) bool {
	s := c.sub
	return s == nil || ((s.Group == "" || s.Group == m.GroupID) &&
		(s.Node == "" || s.Node == m.NodeID) &&
		(s.Device == nil || *s.Device == m.DeviceID))
}

// offerMetric sends or batches a metric update.
func (c *client) offerMetric(m *domain.Metric, single []byte) {
	c.mu.Lock()
	if !c.matches(m) {
		c.mu.Unlock()
		return
	}
	if c.sub == nil || c.sub.BatchMS <= 0 {
		c.mu.Unlock()
		c.enqueue(single)
		return
	}
	if _, ok := c.pending[m.ID]; !ok {
		c.order = append(c.order, m.ID)
	}
	c.pending[m.ID] = m
	c.mu.Unlock()
}

func (c *client) takeBatch() []*domain.Metric {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.order) == 0 {
		return nil
	}
	out := make([]*domain.Metric, 0, len(c.order))
	for _, id := range c.order {
		out = append(out, c.pending[id])
	}
	c.pending = map[string]*domain.Metric{}
	c.order = c.order[:0]
	return out
}

func (c *client) batchInterval() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sub == nil || c.sub.BatchMS <= 0 {
		return 0
	}
	return time.Duration(c.sub.BatchMS) * time.Millisecond
}

const (
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = 25 * time.Second
	maxMessage = 1 << 20
)

// HandleConnection authenticates and upgrades a request, then serves it.
func (h *WebSocketHandler) HandleConnection(c *gin.Context) {
	principal := Principal{Username: "anonymous", Role: auth.RoleAdmin}
	if h.opts.Authenticate != nil {
		p, err := h.opts.Authenticate(c.Request)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
			return
		}
		principal = p
	}
	if !principal.Role.Allows(auth.RoleViewer) {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "requires role viewer"})
		return
	}
	conn, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("Failed to upgrade to WebSocket: %v", err)
		return
	}
	cl := &client{
		conn: conn, principal: principal, remote: c.ClientIP(),
		send: make(chan []byte, h.opts.SendQueue), closed: make(chan struct{}), wake: make(chan struct{}, 1),
		pending: map[string]*domain.Metric{},
	}
	h.mu.Lock()
	h.clients[cl] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.clients, cl)
		h.mu.Unlock()
		cl.close()
	}()

	// Keep a copy of the request to re-check the session later.
	req := c.Request.Clone(c.Request.Context())
	go h.writeLoop(cl, req)
	h.readLoop(cl)
}

func (h *WebSocketHandler) writeLoop(cl *client, req *http.Request) {
	ping := time.NewTicker(pingPeriod)
	defer ping.Stop()
	reauth := time.NewTicker(h.opts.ReauthInterval)
	defer reauth.Stop()
	var batchC <-chan time.Time // nil until a batching subscription exists
	write := func(msg []byte) bool {
		_ = cl.conn.SetWriteDeadline(time.Now().Add(writeWait))
		return cl.conn.WriteMessage(websocket.TextMessage, msg) == nil
	}
	for {
		if batchC == nil {
			if d := cl.batchInterval(); d > 0 {
				batchC = time.After(d)
			}
		}
		select {
		case <-cl.closed:
			return
		case <-cl.wake:
			// subscription changed: re-arm the batch timer
		case msg := <-cl.send:
			if !write(msg) {
				cl.close()
				return
			}
		case <-batchC:
			batchC = nil
			if metrics := cl.takeBatch(); len(metrics) > 0 {
				msg, _ := json.Marshal(Update{Type: MetricBatch, Payload: metrics})
				if !write(msg) {
					cl.close()
					return
				}
			}
		case <-ping.C:
			_ = cl.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := cl.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				cl.close()
				return
			}
		case <-reauth.C:
			if h.opts.Authenticate == nil {
				continue
			}
			p, err := h.opts.Authenticate(req)
			if err != nil {
				_ = cl.conn.WriteControl(websocket.CloseMessage,
					websocket.FormatCloseMessage(4401, "session ended"), time.Now().Add(writeWait))
				cl.close()
				return
			}
			cl.mu.Lock()
			cl.principal = p
			cl.mu.Unlock()
		}
	}
}

func (h *WebSocketHandler) reply(cl *client, t UpdateType, payload any) {
	msg, err := json.Marshal(Update{Type: t, Payload: payload})
	if err == nil {
		cl.enqueue(msg)
	}
}

func (h *WebSocketHandler) readLoop(cl *client) {
	cl.conn.SetReadLimit(maxMessage)
	_ = cl.conn.SetReadDeadline(time.Now().Add(pongWait))
	cl.conn.SetPongHandler(func(string) error {
		return cl.conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	for {
		messageType, message, err := cl.conn.ReadMessage()
		if err != nil {
			return
		}
		_ = cl.conn.SetReadDeadline(time.Now().Add(pongWait))
		if messageType != websocket.TextMessage {
			continue
		}
		var in struct {
			Type    UpdateType      `json:"type"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := json.Unmarshal(message, &in); err != nil {
			h.reply(cl, ErrorMessage, gin.H{"error": "invalid message"})
			continue
		}
		switch in.Type {
		case Subscribe:
			var sub SubscribeRequest
			if err := json.Unmarshal(in.Payload, &sub); err != nil {
				h.reply(cl, ErrorMessage, gin.H{"error": "invalid SUBSCRIBE payload"})
				continue
			}
			if sub.BatchMS < 0 || sub.BatchMS > 10000 {
				h.reply(cl, ErrorMessage, gin.H{"error": "batch_ms must be between 0 and 10000"})
				continue
			}
			cl.mu.Lock()
			cl.sub = &sub
			cl.mu.Unlock()
			select {
			case cl.wake <- struct{}{}:
			default:
			}
		case CommandRequest:
			var req WSCommandRequest
			if err := json.Unmarshal(in.Payload, &req); err != nil {
				h.reply(cl, CommandResult, CommandResponse{Message: "invalid command request"})
				continue
			}
			h.reply(cl, CommandResult, h.execute(cl, req))
		default:
			h.reply(cl, ErrorMessage, gin.H{"error": "unknown message type " + string(in.Type)})
		}
	}
}

func (h *WebSocketHandler) execute(cl *client, req WSCommandRequest) CommandResponse {
	cl.mu.Lock()
	p := cl.principal
	cl.mu.Unlock()
	resp := CommandResponse{RequestID: req.RequestID}
	if !p.Role.Allows(auth.RoleOperator) {
		resp.Message = "requires role operator"
		return resp
	}
	commands := h.commands()
	if commands == nil {
		resp.Message = "commands are not available"
		return resp
	}
	actor := application.Actor{Username: p.Username, Role: string(p.Role), Source: "ws", RemoteAddr: cl.remote}
	var err error
	switch req.CommandType {
	case "node":
		err = commands.WriteNodeMetrics(actor, req.GroupID, req.NodeID, req.Metrics)
	case "device":
		err = commands.WriteDeviceMetrics(actor, req.GroupID, req.NodeID, req.DeviceID, req.Metrics)
	default:
		err = errors.New("invalid command type: " + req.CommandType)
	}
	if err != nil {
		resp.Message = err.Error()
		return resp
	}
	resp.Success, resp.Message = true, "Command executed successfully"
	return resp
}

// SetCommands sets the command service after construction (it depends on
// the Sparkplug client, which depends on this handler's publisher).
func (h *WebSocketHandler) SetCommands(c *application.CommandService) {
	h.mu.Lock()
	h.opts.Commands = c
	h.mu.Unlock()
}

func (h *WebSocketHandler) commands() *application.CommandService {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.opts.Commands
}

// ClientCount returns the number of open connections.
func (h *WebSocketHandler) ClientCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func (h *WebSocketHandler) snapshot() []*client {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		out = append(out, c)
	}
	return out
}

// MetricsPublisher implements the ports.MetricsPublisher interface
type MetricsPublisher struct {
	ports.Sealed
	handler *WebSocketHandler
}

// NewMetricsPublisher creates a new MetricsPublisher
func NewMetricsPublisher(handler *WebSocketHandler) *MetricsPublisher {
	return &MetricsPublisher{handler: handler}
}

func (p *MetricsPublisher) broadcast(u Update) error {
	msg, err := json.Marshal(u)
	if err != nil {
		return err
	}
	for _, c := range p.handler.snapshot() {
		c.enqueue(msg)
	}
	return nil
}

// PublishNodeUpdate publishes a node update to all WebSocket clients
func (p *MetricsPublisher) PublishNodeUpdate(node *domain.Node) error {
	return p.broadcast(Update{Type: NodeUpdate, Payload: node})
}

// PublishDeviceUpdate publishes a device update to all WebSocket clients
func (p *MetricsPublisher) PublishDeviceUpdate(device *domain.Device) error {
	return p.broadcast(Update{Type: DeviceUpdate, Payload: device})
}

// PublishMetricUpdate publishes a metric update, batched for clients that
// subscribed with batch_ms.
func (p *MetricsPublisher) PublishMetricUpdate(metric *domain.Metric) error {
	clients := p.handler.snapshot()
	if len(clients) == 0 {
		return nil
	}
	msg, err := json.Marshal(Update{Type: MetricUpdate, Payload: metric})
	if err != nil {
		return err
	}
	for _, c := range clients {
		c.offerMetric(metric, msg)
	}
	return nil
}

// PublishCommandResult publishes a command result to all WebSocket clients
func (p *MetricsPublisher) PublishCommandResult(success bool, message string) error {
	return p.broadcast(Update{Type: CommandResult, Payload: CommandResponse{Success: success, Message: message}})
}

// SetupRoutes registers GET /ws.
func (h *WebSocketHandler) SetupRoutes(router *gin.Engine) {
	router.GET("/ws", h.HandleConnection)
}
