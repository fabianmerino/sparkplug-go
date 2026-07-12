package websocket

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sync"

	"github.com/fabianmerino/sparkplug-go/internal/core/domain"
	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// UpdateType represents the type of update sent over WebSocket
type UpdateType string

const (
	// NodeUpdate is the type for node updates
	NodeUpdate UpdateType = "NODE"
	// DeviceUpdate is the type for device updates
	DeviceUpdate UpdateType = "DEVICE"
	// MetricUpdate is the type for metric updates
	MetricUpdate UpdateType = "METRIC"
	// CommandResult is the type for command result updates
	CommandResult UpdateType = "COMMAND_RESULT"
	// CommandRequest is the type for command requests from clients
	CommandRequest UpdateType = "COMMAND_REQUEST"
)

// Update represents a WebSocket update message
type Update struct {
	Type    UpdateType `json:"type"`
	Payload any        `json:"payload"`
}

// WebSocketHandler handles WebSocket connections
type WebSocketHandler struct {
	upgrader   websocket.Upgrader
	clients    map[*websocket.Conn]bool
	clientsMux sync.Mutex
}

// NewWebSocketHandler creates a new WebSocketHandler
func NewWebSocketHandler() *WebSocketHandler {
	return &WebSocketHandler{
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				return true // Allow all origins, consider restricting in production
			},
		},
		clients:    make(map[*websocket.Conn]bool),
		clientsMux: sync.Mutex{},
	}
}

// WSCommandRequest represents a command request from a WebSocket client
type WSCommandRequest struct {
	CommandType string                `json:"command_type"` // "node" or "device"
	GroupID     string                `json:"group_id"`
	NodeID      string                `json:"node_id"`
	DeviceID    string                `json:"device_id,omitempty"` // Only for device commands
	Metrics     []ports.MetricPayload `json:"metrics"`
}

// CommandResponse represents a response to a command
type CommandResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// HandleConnection handles WebSocket connections
func (h *WebSocketHandler) HandleConnection(c *gin.Context, sparkplugService ports.SparkplugService) {
	// Upgrade to a WebSocket connection
	conn, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		log.Printf("Failed to upgrade to WebSocket: %v", err)
		return
	}

	// Register client
	h.clientsMux.Lock()
	h.clients[conn] = true
	h.clientsMux.Unlock()

	// Handle disconnections
	defer func() {
		h.clientsMux.Lock()
		delete(h.clients, conn)
		h.clientsMux.Unlock()
		conn.Close()
	}()

	// Handle incoming messages (command requests)
	for {
		messageType, message, err := conn.ReadMessage()
		if err != nil {
			log.Printf("WebSocket read error: %v", err)
			break
		}

		// Only process text messages
		if messageType == websocket.TextMessage {
			// Parse the message as a command request
			var update Update
			if err := json.Unmarshal(message, &update); err != nil {
				log.Printf("Invalid message format: %v", err)
				continue
			}

			// Process command requests
			if update.Type == CommandRequest {
				var commandReq WSCommandRequest
				payloadBytes, err := json.Marshal(update.Payload)
				if err != nil {
					log.Printf("Error marshaling payload: %v", err)
					continue
				}

				if err := json.Unmarshal(payloadBytes, &commandReq); err != nil {
					log.Printf("Invalid command request format: %v", err)
					continue
				}

				// Execute the command
				var cmdErr error
				if commandReq.CommandType == "node" {
					cmdErr = sparkplugService.SendNodeCommand(
						commandReq.GroupID,
						commandReq.NodeID,
						commandReq.Metrics,
					)
				} else if commandReq.CommandType == "device" {
					cmdErr = sparkplugService.SendDeviceCommand(
						commandReq.GroupID,
						commandReq.NodeID,
						commandReq.DeviceID,
						commandReq.Metrics,
					)
				} else {
					cmdErr = fmt.Errorf("invalid command type: %s", commandReq.CommandType)
				}

				// Send response to the client
				response := CommandResponse{
					Success: cmdErr == nil,
					Message: "Command executed successfully",
				}

				if cmdErr != nil {
					response.Message = cmdErr.Error()
				}

				responseUpdate := Update{
					Type:    CommandResult,
					Payload: response,
				}

				respBytes, err := json.Marshal(responseUpdate)
				if err != nil {
					log.Printf("Error marshaling response: %v", err)
					continue
				}

				if err := conn.WriteMessage(websocket.TextMessage, respBytes); err != nil {
					log.Printf("Error writing response: %v", err)
					break
				}
			}
		}
	}
}

// MetricsPublisher implements the ports.MetricsPublisher interface
type MetricsPublisher struct {
	ports.Sealed
	handler *WebSocketHandler
}

// NewMetricsPublisher creates a new MetricsPublisher
func NewMetricsPublisher(handler *WebSocketHandler) *MetricsPublisher {
	return &MetricsPublisher{
		handler: handler,
	}
}

// PublishNodeUpdate publishes a node update to all WebSocket clients
func (p *MetricsPublisher) PublishNodeUpdate(node *domain.Node) error {
	return p.publish(Update{
		Type:    NodeUpdate,
		Payload: node,
	})
}

// PublishDeviceUpdate publishes a device update to all WebSocket clients
func (p *MetricsPublisher) PublishDeviceUpdate(device *domain.Device) error {
	return p.publish(Update{
		Type:    DeviceUpdate,
		Payload: device,
	})
}

// PublishMetricUpdate publishes a metric update to all WebSocket clients
func (p *MetricsPublisher) PublishMetricUpdate(metric *domain.Metric) error {
	return p.publish(Update{
		Type:    MetricUpdate,
		Payload: metric,
	})
}

// PublishCommandResult publishes a command result to all WebSocket clients
func (p *MetricsPublisher) PublishCommandResult(success bool, message string) error {
	return p.publish(Update{
		Type: CommandResult,
		Payload: CommandResponse{
			Success: success,
			Message: message,
		},
	})
}

// publish sends an update to all WebSocket clients
func (p *MetricsPublisher) publish(update Update) error {
	message, err := json.Marshal(update)
	if err != nil {
		return err
	}

	p.handler.clientsMux.Lock()
	defer p.handler.clientsMux.Unlock()

	for client := range p.handler.clients {
		err := client.WriteMessage(websocket.TextMessage, message)
		if err != nil {
			log.Printf("Error writing WebSocket message: %v", err)
			client.Close()
			delete(p.handler.clients, client)
		}
	}

	return nil
}

// SetupRoutes sets up the WebSocket routes
func (h *WebSocketHandler) SetupRoutes(router *gin.Engine, sparkplugService ports.SparkplugService) {
	router.GET("/ws", func(c *gin.Context) {
		h.HandleConnection(c, sparkplugService)
	})
}
