package mqtt

import (
	"fmt"
	"log"
	"time"

	"github.com/fabianmerino/sparkplug-host-app/internal/core/domain"
	"github.com/fabianmerino/sparkplug-host-app/internal/core/ports"
)

// RebirthManager handles sending Node Control/Rebirth commands to Edge Nodes
type RebirthManager struct {
	sparkplugClient *SparkplugClient
}

// NewRebirthManager creates a new RebirthManager
func NewRebirthManager(sparkplugClient *SparkplugClient) *RebirthManager {
	return &RebirthManager{
		sparkplugClient: sparkplugClient,
	}
}

// RequestRebirthForAllNodes sends Rebirth commands to all known nodes
func (m *RebirthManager) RequestRebirthForAllNodes() error {
	// Get all nodes from the repository
	nodes, err := m.sparkplugClient.nodeRepository.FindAll()
	if err != nil {
		return fmt.Errorf("failed to get nodes for rebirth: %w", err)
	}

	for _, node := range nodes {
		// Skip nodes that are already online and up-to-date
		if node.Status == domain.NodeStatusOnline &&
			time.Since(node.LastSeen) < 5*time.Minute {
			continue
		}

		// Send Node Control/Rebirth command
		err := m.RequestRebirthForNode(node.GroupID, node.NodeID)
		if err != nil {
			log.Printf("Error sending rebirth request to node %s/%s: %v", node.GroupID, node.NodeID, err)
			// Continue with other nodes even if this one failed
		}
	}

	return nil
}

// RequestRebirthForNode sends a Rebirth command to a specific node
func (m *RebirthManager) RequestRebirthForNode(groupID, nodeID string) error {
	// According to Sparkplug spec, to trigger a rebirth, send a Node Control message
	// Topic: spBv1.0/[Group ID]/NCMD/[Edge Node ID]
	// Payload: {"metrics":[{"name":"Node Control/Rebirth","dataType":"Boolean","value":true}]}
	metrics := []ports.MetricPayload{
		{
			Name:     "Node Control/Rebirth",
			DataType: "Boolean",
			Value:    true,
		},
	}

	// Send command using the Sparkplug client
	return m.sparkplugClient.SendNodeCommand(groupID, nodeID, metrics)
}

// StartRebirthScheduler starts a scheduler that periodically requests rebirth for stale nodes
func (m *RebirthManager) StartRebirthScheduler(interval time.Duration) {
	ticker := time.NewTicker(interval)
	go func() {
		for range ticker.C {
			err := m.RequestRebirthForStaleNodes()
			if err != nil {
				log.Printf("Error in rebirth scheduler: %v", err)
			}
		}
	}()
	log.Printf("Started rebirth scheduler with interval %v", interval)
}

// RequestRebirthForStaleNodes sends Rebirth commands to all nodes marked as STALE
func (m *RebirthManager) RequestRebirthForStaleNodes() error {
	// Get all nodes from the repository
	nodes, err := m.sparkplugClient.nodeRepository.FindAll()
	if err != nil {
		return fmt.Errorf("failed to get nodes for rebirth: %w", err)
	}

	for _, node := range nodes {
		// Only send rebirth requests to STALE nodes
		if node.Status == domain.NodeStatusStale {
			log.Printf("Requesting rebirth for stale node %s/%s", node.GroupID, node.NodeID)
			err := m.RequestRebirthForNode(node.GroupID, node.NodeID)
			if err != nil {
				log.Printf("Error sending rebirth request to stale node %s/%s: %v", node.GroupID, node.NodeID, err)
				// Continue with other nodes even if this one failed
			}
		}
	}

	return nil
}
