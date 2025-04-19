package rest

import (
	"net/http"

	"github.com/fabianmerino/sparkplug-host-app/internal/core/domain"
	"github.com/fabianmerino/sparkplug-host-app/internal/core/ports"
	"github.com/gin-gonic/gin"
)

// Handler handles the REST API requests
type Handler struct {
	appService ports.ApplicationService
}

// NewHandler creates a new REST API handler
func NewHandler(appService ports.ApplicationService) *Handler {
	return &Handler{appService: appService}
}

// --- DTO <-> Domain/Port Mapping ---
func mapMetricDTOsToPort(dtos []MetricDTO) []ports.MetricPayload {
	payloads := make([]ports.MetricPayload, len(dtos))
	for i, dto := range dtos {
		payloads[i] = ports.MetricPayload{
			Name:     dto.Name,
			DataType: dto.DataType,
			Value:    dto.Value,
		}
	}
	return payloads
}

func mapNodeToDTO(node *domain.Node) *NodeDTO {
	if node == nil {
		return nil
	}
	return &NodeDTO{
		ID:        node.ID,
		GroupID:   node.GroupID,
		NodeID:    node.NodeID,
		Status:    string(node.Status),
		DeviceIDs: node.Devices,
		LastSeen:  node.LastSeen,
	}
}

func mapNodesToDTO(nodes []*domain.Node) []*NodeDTO {
	dtos := make([]*NodeDTO, len(nodes))
	for i, node := range nodes {
		dtos[i] = mapNodeToDTO(node)
	}
	return dtos
}

func mapDeviceToDTO(device *domain.Device) *DeviceDTO {
	if device == nil {
		return nil
	}
	return &DeviceDTO{
		ID:        device.ID,
		GroupID:   device.GroupID,
		NodeID:    device.NodeID,
		DeviceID:  device.DeviceID,
		Status:    string(device.Status),
		MetricIDs: device.Metrics,
		LastSeen:  device.LastSeen,
	}
}

func mapDevicesToDTO(devices []*domain.Device) []*DeviceDTO {
	dtos := make([]*DeviceDTO, len(devices))
	for i, device := range devices {
		dtos[i] = mapDeviceToDTO(device)
	}
	return dtos
}

func mapMetricToResponseDTO(metric *domain.Metric) *MetricResponseDTO {
	if metric == nil {
		return nil
	}
	return &MetricResponseDTO{
		ID:        metric.ID,
		GroupID:   metric.GroupID,
		NodeID:    metric.NodeID,
		DeviceID:  metric.DeviceID,
		Name:      metric.Name,
		DataType:  string(metric.DataType),
		Value:     metric.Value,
		Timestamp: metric.Timestamp,
	}
}

func mapMetricsToResponseDTO(metrics []*domain.Metric) []*MetricResponseDTO {
	dtos := make([]*MetricResponseDTO, len(metrics))
	for i, metric := range metrics {
		dtos[i] = mapMetricToResponseDTO(metric)
	}
	return dtos
}

// DTOs for create operations
type NodeCreateRequest struct {
	GroupID string `json:"group_id" binding:"required"`
	NodeID  string `json:"node_id"  binding:"required"`
}

type DeviceCreateRequest struct {
	GroupID  string `json:"group_id"  binding:"required"`
	NodeID   string `json:"node_id"   binding:"required"`
	DeviceID string `json:"device_id" binding:"required"`
}

// --- Route Setup ---
func (h *Handler) SetupRoutes(router *gin.Engine) {
	router.GET("/health", h.healthCheck)
	api := router.Group("/api")
	{
		nodes := api.Group("/nodes")
		{
			nodes.POST("", h.createNode)
			nodes.GET("", h.getNodes)
			nodes.GET("/:nodeID", h.getNodeByID)
			nodes.POST("/command", h.sendNodeCommand)
		}
		devices := api.Group("/devices")
		{
			devices.POST("", h.createDevice)
			devices.GET("", h.getDevices)
			devices.GET("/:deviceID", h.getDeviceByID)
			devices.GET("/node/:nodeID", h.getDevicesByNodeID)
			devices.POST("/command", h.sendDeviceCommand)
		}
		metrics := api.Group("/metrics")
		{
			metrics.GET("", h.getMetrics)
			metrics.GET("/:metricID", h.getMetricByID)
			metrics.GET("/device/:deviceID", h.getMetricsByDeviceID)
		}
	}
}

// --- Handlers ---
func (h *Handler) healthCheck(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

func (h *Handler) getNodes(c *gin.Context) {
	nodes, err := h.appService.GetAllNodes()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, mapNodesToDTO(nodes))
}

func (h *Handler) getNodeByID(c *gin.Context) {
	nodeID := c.Param("nodeID")
	node, err := h.appService.GetNodeByID(nodeID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "node not found"})
		return
	}
	c.JSON(http.StatusOK, mapNodeToDTO(node))
}

func (h *Handler) getDevices(c *gin.Context) {
	devices, err := h.appService.GetAllDevices()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, mapDevicesToDTO(devices))
}

func (h *Handler) getDeviceByID(c *gin.Context) {
	deviceID := c.Param("deviceID")
	device, err := h.appService.GetDeviceByID(deviceID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "device not found"})
		return
	}
	c.JSON(http.StatusOK, mapDeviceToDTO(device))
}

func (h *Handler) getDevicesByNodeID(c *gin.Context) {
	nodeID := c.Param("nodeID")
	devices, err := h.appService.GetDevicesByNodeID(nodeID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, mapDevicesToDTO(devices))
}

func (h *Handler) getMetrics(c *gin.Context) {
	metrics, err := h.appService.GetAllMetrics()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, mapMetricsToResponseDTO(metrics))
}

func (h *Handler) getMetricByID(c *gin.Context) {
	metricID := c.Param("metricID")
	metric, err := h.appService.GetMetricByID(metricID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "metric not found"})
		return
	}
	c.JSON(http.StatusOK, mapMetricToResponseDTO(metric))
}

func (h *Handler) getMetricsByDeviceID(c *gin.Context) {
	deviceID := c.Param("deviceID")
	metrics, err := h.appService.GetMetricsByDeviceID(deviceID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, mapMetricsToResponseDTO(metrics))
}

func (h *Handler) sendNodeCommand(c *gin.Context) {
	var req NodeCommandRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CommandResponseDTO{
			Success: false,
			Message: "Invalid request: " + err.Error(),
		})
		return
	}
	metricsPayload := mapMetricDTOsToPort(req.Metrics)
	err := h.appService.SendNodeCommand(req.GroupID, req.NodeID, metricsPayload)
	if err != nil {
		c.JSON(http.StatusBadRequest, CommandResponseDTO{
			Success: false,
			Message: err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, CommandResponseDTO{
		Success: true,
		Message: "Command sent successfully to node " + req.GroupID + "/" + req.NodeID,
	})
}

func (h *Handler) sendDeviceCommand(c *gin.Context) {
	var req DeviceCommandRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CommandResponseDTO{
			Success: false,
			Message: "Invalid request: " + err.Error(),
		})
		return
	}
	metricsPayload := mapMetricDTOsToPort(req.Metrics)
	err := h.appService.SendDeviceCommand(req.GroupID, req.NodeID, req.DeviceID, metricsPayload)
	if err != nil {
		c.JSON(http.StatusBadRequest, CommandResponseDTO{
			Success: false,
			Message: err.Error(),
		})
		return
	}
	c.JSON(http.StatusOK, CommandResponseDTO{
		Success: true,
		Message: "Command sent successfully to device " + req.GroupID + "/" + req.NodeID + "/" + req.DeviceID,
	})
}

func (h *Handler) createNode(c *gin.Context) {
	var req NodeCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	node, err := h.appService.AddNode(req.GroupID, req.NodeID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": "node added and rebirth requested", "node": node})
}

func (h *Handler) createDevice(c *gin.Context) {
	var req DeviceCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	device, err := h.appService.AddDevice(req.GroupID, req.NodeID, req.DeviceID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": "device added and rebirth requested", "device": device})
}
