package gin

import "time"

// MetricDTO representa una métrica para requests/responses REST.
// DataType is optional for metrics declared in a birth: the host fills it in.
type MetricDTO struct {
	Name     string `json:"name" binding:"required"`
	DataType string `json:"dataType"`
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
	BirthTime time.Time `json:"birth_time"`
	LastSeen  time.Time `json:"last_seen"`
}

type DeviceDTO struct {
	ID        string    `json:"id"`
	GroupID   string    `json:"group_id"`
	NodeID    string    `json:"node_id"`
	DeviceID  string    `json:"device_id"`
	Status    string    `json:"status"`
	MetricIDs []string  `json:"metric_ids"`
	BirthTime time.Time `json:"birth_time"`
	LastSeen  time.Time `json:"last_seen"`
}

type MetricResponseDTO struct {
	ID          string    `json:"id"`
	GroupID     string    `json:"group_id"`
	NodeID      string    `json:"node_id"`
	DeviceID    string    `json:"device_id"`
	Name        string    `json:"name"`
	DataType    string    `json:"data_type"`
	Value       any       `json:"value"`
	Timestamp   time.Time `json:"timestamp"`
	Quality     string    `json:"quality"`
	Writable    bool      `json:"writable"`
	Unit        string    `json:"unit,omitempty"`
	Description string    `json:"description,omitempty"`
}

// RebirthRequest asks a node to republish its births.
type RebirthRequest struct {
	GroupID string `json:"group_id" binding:"required"`
	NodeID  string `json:"node_id" binding:"required"`
}

// LoginRequest carries credentials.
type LoginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// SessionDTO describes the caller's session.
type SessionDTO struct {
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	CSRFToken string    `json:"csrf_token,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
}

// InfoDTO is the public information the login page needs.
type InfoDTO struct {
	Title       string `json:"title"`
	Version     string `json:"version"`
	AuthEnabled bool   `json:"auth_enabled"`
	// ConfigServer is true when config_server.url is set.
	ConfigServer bool `json:"config_server"`
	// Alarms is true when the alarm engine is enabled.
	Alarms bool `json:"alarms"`
}

// HostDTO describes the Primary Host instance.
type HostDTO struct {
	Title          string    `json:"title"`
	Version        string    `json:"version"`
	HostAppID      string    `json:"host_app_id"`
	BrokerURL      string    `json:"broker_url"`
	MQTTConnected  bool      `json:"mqtt_connected"`
	StartedAt      time.Time `json:"started_at"`
	UptimeSeconds  int64     `json:"uptime_seconds"`
	StorageType    string    `json:"storage_type"`
	AuthEnabled    bool      `json:"auth_enabled"`
	HistoryEnabled bool      `json:"history_enabled"`
}

// StatusCountDTO counts entities by status.
type StatusCountDTO struct {
	Total   int `json:"total"`
	Online  int `json:"online"`
	Offline int `json:"offline"`
	Stale   int `json:"stale"`
}

// MetricCountDTO counts metrics by quality.
type MetricCountDTO struct {
	Total    int `json:"total"`
	Good     int `json:"good"`
	Stale    int `json:"stale"`
	Bad      int `json:"bad"`
	Writable int `json:"writable"`
}

// SummaryDTO is the overview of the plant.
type SummaryDTO struct {
	Groups  []string       `json:"groups"`
	Nodes   StatusCountDTO `json:"nodes"`
	Devices StatusCountDTO `json:"devices"`
	Metrics MetricCountDTO `json:"metrics"`
}

// UserDTO is a user without its password hash.
type UserDTO struct {
	Username  string    `json:"username"`
	Role      string    `json:"role"`
	Disabled  bool      `json:"disabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// UserCreateRequest creates a user.
type UserCreateRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
	Role     string `json:"role" binding:"required"`
}

// UserUpdateRequest changes a user; absent fields are kept.
type UserUpdateRequest struct {
	Password *string `json:"password"`
	Role     *string `json:"role"`
	Disabled *bool   `json:"disabled"`
}

// PasswordChangeRequest changes the caller's own password.
type PasswordChangeRequest struct {
	CurrentPassword string `json:"current_password" binding:"required"`
	NewPassword     string `json:"new_password" binding:"required"`
}

// ErrorDTO is the error body of every endpoint.
type ErrorDTO struct {
	Error string `json:"error"`
}
