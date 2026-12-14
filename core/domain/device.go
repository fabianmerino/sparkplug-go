package domain

import (
	"slices"
	"time"

	"github.com/google/uuid"
)

// DeviceStatus represents the status of a Sparkplug device
type DeviceStatus string

const (
	// DeviceStatusOnline indicates the device is online and operational
	DeviceStatusOnline DeviceStatus = "ONLINE"

	// DeviceStatusOffline indicates the device is offline
	DeviceStatusOffline DeviceStatus = "OFFLINE"

	// DeviceStatusStale indicates the device hasn't been updated recently
	DeviceStatusStale DeviceStatus = "STALE"
)

// Device represents a Sparkplug Device
type Device struct {
	ID        string       `json:"id"`
	GroupID   string       `json:"group_id"`
	NodeID    string       `json:"node_id"`
	DeviceID  string       `json:"device_id"`
	Status    DeviceStatus `json:"status"`
	Metrics   []string     `json:"metrics"`
	BirthTime time.Time    `json:"birth_time"`
	LastSeen  time.Time    `json:"last_seen"`
}

// NewDevice creates a new Device
func NewDevice(groupID, nodeID, deviceID string) *Device {
	return &Device{
		ID:        uuid.New().String(),
		GroupID:   groupID,
		NodeID:    nodeID,
		DeviceID:  deviceID,
		Status:    DeviceStatusOffline,
		Metrics:   make([]string, 0),
		BirthTime: time.Time{},
		LastSeen:  time.Time{},
	}
}

// UpdateStatus updates the status of the device
func (d *Device) UpdateStatus(status DeviceStatus) {
	d.Status = status
	d.LastSeen = time.Now()

	if status == DeviceStatusOnline && d.BirthTime.IsZero() {
		d.BirthTime = time.Now()
	}
}

// AddMetric adds a metric to the device
func (d *Device) AddMetric(metricID string) {
	if slices.Contains(d.Metrics, metricID) {
		return
	}
	d.Metrics = append(d.Metrics, metricID)
}

// RemoveMetric removes a metric from the device
func (d *Device) RemoveMetric(metricID string) {
	metrics := make([]string, 0)
	for _, id := range d.Metrics {
		if id != metricID {
			metrics = append(metrics, id)
		}
	}
	d.Metrics = metrics
}

// Clone returns a deep copy of the device.
func (d *Device) Clone() *Device {
	c := *d
	c.Metrics = append([]string(nil), d.Metrics...)
	return &c
}
