package rest

import "time"

// MetricDTO representa una métrica para requests/responses REST.
type MetricDTO struct {
	Name     string `json:"name" binding:"required"`
	DataType string `json:"dataType" binding:"required"`
	Value    any    `json:"value"`
}

type NodeCommandRequest struct {
	GroupID string      `json:"group_id" binding:"required"`
	NodeID  string      `json:"node_id" binding:"required"`
	Metrics []MetricDTO `json:"metrics" binding:"required,dive"`
}

type DeviceCommandRequest struct {
	GroupID  string      `json:"group_id" binding:"required"`
	NodeID   string      `json:"node_id" binding:"required"`
	DeviceID string      `json:"device_id" binding:"required"`
	Metrics  []MetricDTO `json:"metrics" binding:"required,dive"`
}

type CommandResponseDTO struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
}

type NodeDTO struct {
	ID        string    `json:"id"`
	GroupID   string    `json:"group_id"`
	NodeID    string    `json:"node_id"`
	Status    string    `json:"status"`
	DeviceIDs []string  `json:"device_ids"`
	LastSeen  time.Time `json:"last_seen"`
}

type DeviceDTO struct {
	ID        string    `json:"id"`
	GroupID   string    `json:"group_id"`
	NodeID    string    `json:"node_id"`
	DeviceID  string    `json:"device_id"`
	Status    string    `json:"status"`
	MetricIDs []string  `json:"metric_ids"`
	LastSeen  time.Time `json:"last_seen"`
}

type MetricResponseDTO struct {
	ID        string    `json:"id"`
	GroupID   string    `json:"group_id"`
	NodeID    string    `json:"node_id"`
	DeviceID  string    `json:"device_id"`
	Name      string    `json:"name"`
	DataType  string    `json:"data_type"`
	Value     any       `json:"value"`
	Timestamp time.Time `json:"timestamp"`
}
