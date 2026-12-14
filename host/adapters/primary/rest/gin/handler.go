package gin

import (
	"errors"
	"net/http"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/host/application"
	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/fabianmerino/sparkplug-go/host/auth"
	"github.com/gin-gonic/gin"
)

// Handler handles the REST API requests
type Handler struct {
	appService ports.ApplicationService
	commands   *application.CommandService
	auth       *auth.Service
	audit      audit.Store
	opts       Options
}

// Options configures the optional parts of the API.
type Options struct {
	// Commands validates, sends and audits commands. Default: a service
	// without writable checks or audit (tests, legacy callers).
	Commands *application.CommandService
	// Auth enables authentication; nil means every caller is an anonymous
	// admin (auth.enabled=false).
	Auth *auth.Service
	// Audit exposes GET /api/audit and records logins and user changes.
	Audit audit.Store
	// SecureCookie marks the session cookie Secure.
	SecureCookie bool
	// Info is returned by GET /api/info.
	Info InfoDTO
	// Host returns the data of GET /api/host.
	Host func() HostDTO
	// ConfigServerURL enables /api/config-server/* (admin), a proxy to the
	// configuration server's /api/config/*.
	ConfigServerURL string
	// History serves GET /api/metrics/{id}/history; nil disables it.
	History HistoryReader
	// Alarms serves /api/alarms and /api/alarm-rules; nil answers 404.
	Alarms AlarmService
}

// NewHandler creates a new REST API handler
func NewHandler(appService ports.ApplicationService, opts ...Options) *Handler {
	h := &Handler{appService: appService}
	if len(opts) > 0 {
		h.opts = opts[0]
	}
	h.commands = h.opts.Commands
	if h.commands == nil {
		h.commands = application.NewCommandService(appService, nil, nil, false)
	}
	h.auth = h.opts.Auth
	h.audit = h.opts.Audit
	if h.opts.Info.Title == "" {
		h.opts.Info.Title = "Sparkplug Console"
	}
	h.opts.Info.AuthEnabled = h.auth != nil
	h.opts.Info.ConfigServer = h.opts.ConfigServerURL != ""
	h.opts.Info.Alarms = h.opts.Alarms != nil
	return h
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
		BirthTime: node.BirthTime,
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
		BirthTime: device.BirthTime,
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
		ID:          metric.ID,
		GroupID:     metric.GroupID,
		NodeID:      metric.NodeID,
		DeviceID:    metric.DeviceID,
		Name:        metric.Name,
		DataType:    string(metric.DataType),
		Value:       metric.Value,
		Timestamp:   metric.Timestamp,
		Quality:     string(metric.Quality),
		Writable:    metric.Writable,
		Unit:        metric.Unit,
		Description: metric.Description,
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

// SetupRoutes registers the API. Reads need the viewer role, commands the
// operator role, user management and the audit log the admin role.
func (h *Handler) SetupRoutes(router *gin.Engine) {
	router.GET("/health", h.healthCheck)
	api := router.Group("/api")
	api.Use(noStore)
	api.GET("/info", h.getInfo)
	api.GET("/openapi.yaml", h.getOpenAPI)
	api.POST("/auth/login", h.login)
	api.POST("/auth/logout", h.logout)

	authed := api.Group("", h.Authenticate)
	authed.GET("/auth/me", h.me)
	authed.POST("/auth/password", h.changePassword)

	viewer := authed.Group("", RequireRole(auth.RoleViewer))
	viewer.GET("/host", h.getHost)
	viewer.GET("/summary", h.getSummary)
	viewer.GET("/nodes", h.getNodes)
	viewer.GET("/nodes/:nodeID", h.getNodeByID)
	viewer.GET("/devices", h.getDevices)
	viewer.GET("/devices/:deviceID", h.getDeviceByID)
	viewer.GET("/devices/node/:nodeID", h.getDevicesByNodeID)
	viewer.GET("/metrics", h.getMetrics)
	viewer.GET("/metrics/:metricID", h.getMetricByID)
	viewer.GET("/metrics/:metricID/history", h.getMetricHistory)
	viewer.GET("/metrics/device/:deviceID", h.getMetricsByDeviceID)

	viewer.GET("/alarms", h.listAlarms)
	viewer.GET("/alarms/summary", h.alarmSummary)
	viewer.GET("/alarm-rules", h.listAlarmRules)

	operator := authed.Group("", RequireRole(auth.RoleOperator))
	operator.POST("/alarms/:alarmID/ack", h.ackAlarm)
	operator.POST("/nodes", h.createNode)
	operator.POST("/nodes/command", h.sendNodeCommand)
	operator.POST("/nodes/rebirth", h.rebirthNode)
	operator.POST("/devices", h.createDevice)
	operator.POST("/devices/command", h.sendDeviceCommand)

	admin := authed.Group("", RequireRole(auth.RoleAdmin))
	h.setupConfigProxy(admin)
	admin.POST("/alarm-rules", h.saveAlarmRule)
	admin.PUT("/alarm-rules/:ruleID", h.saveAlarmRule)
	admin.DELETE("/alarm-rules/:ruleID", h.deleteAlarmRule)
	admin.GET("/audit", h.getAudit)
	admin.GET("/users", h.listUsers)
	admin.POST("/users", h.createUser)
	admin.PATCH("/users/:username", h.updateUser)
	admin.DELETE("/users/:username", h.deleteUser)
}

// noStore keeps API responses out of browser and proxy caches.
func noStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Next()
}

func errorJSON(c *gin.Context, status int, msg string) {
	c.AbortWithStatusJSON(status, ErrorDTO{Error: msg})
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

func commandStatus(err error) int {
	if errors.Is(err, application.ErrInvalidCommand) {
		return http.StatusUnprocessableEntity
	}
	if errors.Is(err, application.ErrForbiddenCommand) {
		return http.StatusForbidden
	}
	return http.StatusBadGateway
}

func (h *Handler) sendNodeCommand(c *gin.Context) {
	var req NodeCommandRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CommandResponseDTO{Success: false, Message: "Invalid request: " + err.Error()})
		return
	}
	err := h.commands.WriteNodeMetrics(actorOf(c), req.GroupID, req.NodeID, mapMetricDTOsToPort(req.Metrics))
	if err != nil {
		c.JSON(commandStatus(err), CommandResponseDTO{Success: false, Message: err.Error()})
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
		c.JSON(http.StatusBadRequest, CommandResponseDTO{Success: false, Message: "Invalid request: " + err.Error()})
		return
	}
	err := h.commands.WriteDeviceMetrics(actorOf(c), req.GroupID, req.NodeID, req.DeviceID, mapMetricDTOsToPort(req.Metrics))
	if err != nil {
		c.JSON(commandStatus(err), CommandResponseDTO{Success: false, Message: err.Error()})
		return
	}
	c.JSON(http.StatusOK, CommandResponseDTO{
		Success: true,
		Message: "Command sent successfully to device " + req.GroupID + "/" + req.NodeID + "/" + req.DeviceID,
	})
}

func (h *Handler) rebirthNode(c *gin.Context) {
	var req RebirthRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, CommandResponseDTO{Success: false, Message: "Invalid request: " + err.Error()})
		return
	}
	if err := h.commands.RebirthNode(actorOf(c), req.GroupID, req.NodeID); err != nil {
		c.JSON(commandStatus(err), CommandResponseDTO{Success: false, Message: err.Error()})
		return
	}
	c.JSON(http.StatusOK, CommandResponseDTO{Success: true, Message: "Rebirth requested from node " + req.GroupID + "/" + req.NodeID})
}

func (h *Handler) createNode(c *gin.Context) {
	var req NodeCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	node, err := h.commands.AddNode(actorOf(c), req.GroupID, req.NodeID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": "node added and rebirth requested", "node": mapNodeToDTO(node)})
}

func (h *Handler) createDevice(c *gin.Context) {
	var req DeviceCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	device, err := h.commands.AddDevice(actorOf(c), req.GroupID, req.NodeID, req.DeviceID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, gin.H{"message": "device added and rebirth requested", "device": mapDeviceToDTO(device)})
}
