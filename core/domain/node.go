package domain

import (
	"time"

	"github.com/google/uuid"
)

// NodeStatus represents the status of a Sparkplug node
type NodeStatus string

const (
	// NodeStatusOnline indicates the node is online and operational
	NodeStatusOnline NodeStatus = "ONLINE"

	// NodeStatusOffline indicates the node is offline
	NodeStatusOffline NodeStatus = "OFFLINE"

	// NodeStatusStale indicates the node hasn't been updated recently
	NodeStatusStale NodeStatus = "STALE"
)

// Node represents a Sparkplug Edge Node
type Node struct {
	ID        string     `json:"id"`
	GroupID   string     `json:"group_id"`
	NodeID    string     `json:"node_id"`
	Status    NodeStatus `json:"status"`
	Devices   []string   `json:"devices"`
	BirthTime time.Time  `json:"birth_time"`
	LastSeen  time.Time  `json:"last_seen"`
}

// NewNode creates a new Edge Node
func NewNode(groupID, nodeID string) *Node {
	return &Node{
		ID:        uuid.New().String(),
		GroupID:   groupID,
		NodeID:    nodeID,
		Status:    NodeStatusOffline,
		Devices:   make([]string, 0),
		BirthTime: time.Time{},
		LastSeen:  time.Time{},
	}
}

// UpdateStatus updates the status of the node
func (n *Node) UpdateStatus(status NodeStatus) {
	n.Status = status
	n.LastSeen = time.Now()

	if status == NodeStatusOnline && n.BirthTime.IsZero() {
		n.BirthTime = time.Now()
	}
}

// AddDevice adds a device to the node
func (n *Node) AddDevice(deviceID string) {
	for _, id := range n.Devices {
		if id == deviceID {
			return
		}
	}
	n.Devices = append(n.Devices, deviceID)
}

// RemoveDevice removes a device from the node
func (n *Node) RemoveDevice(deviceID string) {
	devices := make([]string, 0)
	for _, id := range n.Devices {
		if id != deviceID {
			devices = append(devices, id)
		}
	}
	n.Devices = devices
}

// Clone returns a deep copy of the node.
func (n *Node) Clone() *Node {
	c := *n
	c.Devices = append([]string(nil), n.Devices...)
	return &c
}
