package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-host-app/internal/core/domain"
	"go.etcd.io/bbolt"
)

const (
	// Node bucket name
	nodeBucket = "nodes"
	// Device bucket name
	deviceBucket = "devices"
	// Metric bucket name
	metricBucket = "metrics"
)

// BoltRepository implements persistent storage using BBolt database
type BoltRepository struct {
	db              *bbolt.DB
	staleThreshold  time.Duration
	nodeMutex       sync.RWMutex
	deviceMutex     sync.RWMutex
	metricMutex     sync.RWMutex
	cacheExpiration time.Duration
	nodeCache       map[string]*domain.Node
	deviceCache     map[string]*domain.Device
	metricCache     map[string]*domain.Metric
}

// NewBoltRepository creates a new BoltRepository
func NewBoltRepository(dbPath string, staleThreshold time.Duration) (*BoltRepository, error) {
	// Create the directory if it doesn't exist
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create directory for database: %w", err)
	}

	// Open the database
	db, err := bbolt.Open(dbPath, 0600, &bbolt.Options{Timeout: 1 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("failed to open bolt database: %w", err)
	}

	// Create buckets if they don't exist
	err = db.Update(func(tx *bbolt.Tx) error {
		for _, bucket := range []string{nodeBucket, deviceBucket, metricBucket} {
			_, err := tx.CreateBucketIfNotExists([]byte(bucket))
			if err != nil {
				return fmt.Errorf("failed to create '%s' bucket: %w", bucket, err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return &BoltRepository{
		db:              db,
		staleThreshold:  staleThreshold,
		cacheExpiration: 30 * time.Second, // Cache data for 30 seconds
		nodeCache:       make(map[string]*domain.Node),
		deviceCache:     make(map[string]*domain.Device),
		metricCache:     make(map[string]*domain.Metric),
	}, nil
}

// Close closes the database
func (r *BoltRepository) Close() error {
	return r.db.Close()
}

// MarkStaleEntities marks entities as stale if they haven't been updated within the threshold
func (r *BoltRepository) MarkStaleEntities() error {
	staleTime := time.Now().Add(-r.staleThreshold)

	// Mark nodes as stale
	err := r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(nodeBucket))
		return b.ForEach(func(k, v []byte) error {
			var node domain.Node
			if err := json.Unmarshal(v, &node); err != nil {
				return err
			}

			// If the node was last seen before the stale threshold and is online, mark it as stale
			if node.LastSeen.Before(staleTime) && node.Status == domain.NodeStatusOnline {
				node.Status = "STALE"
				nodeData, err := json.Marshal(node)
				if err != nil {
					return err
				}
				return b.Put(k, nodeData)
			}
			return nil
		})
	})
	if err != nil {
		return err
	}

	// Mark devices as stale
	err = r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(deviceBucket))
		return b.ForEach(func(k, v []byte) error {
			var device domain.Device
			if err := json.Unmarshal(v, &device); err != nil {
				return err
			}

			// If the device was last seen before the stale threshold and is online, mark it as stale
			if device.LastSeen.Before(staleTime) && device.Status == domain.DeviceStatusOnline {
				device.Status = "STALE"
				deviceData, err := json.Marshal(device)
				if err != nil {
					return err
				}
				return b.Put(k, deviceData)
			}
			return nil
		})
	})

	return err
}

//
// Node Repository Implementation
//

// SaveNode stores a node in the repository
func (r *BoltRepository) SaveNode(node *domain.Node) error {
	// Update cache
	r.nodeMutex.Lock()
	r.nodeCache[node.ID] = node
	r.nodeMutex.Unlock()

	// Persist to database
	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(nodeBucket))
		nodeData, err := json.Marshal(node)
		if err != nil {
			return err
		}
		return b.Put([]byte(node.ID), nodeData)
	})
}

// FindNodeByID retrieves a node by its ID
func (r *BoltRepository) FindNodeByID(id string) (*domain.Node, error) {
	// Check cache first
	r.nodeMutex.RLock()
	if node, exists := r.nodeCache[id]; exists {
		r.nodeMutex.RUnlock()
		return node, nil
	}
	r.nodeMutex.RUnlock()

	// Not in cache, retrieve from database
	var node domain.Node
	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(nodeBucket))
		data := b.Get([]byte(id))
		if data == nil {
			return errors.New("node not found")
		}
		return json.Unmarshal(data, &node)
	})
	if err != nil {
		return nil, err
	}

	// Update cache
	r.nodeMutex.Lock()
	r.nodeCache[id] = &node
	r.nodeMutex.Unlock()

	return &node, nil
}

// FindNodeByGroupAndNodeID retrieves a node by its group ID and node ID
func (r *BoltRepository) FindNodeByGroupAndNodeID(groupID, nodeID string) (*domain.Node, error) {
	// This requires a full scan since we're not using a composite key
	var foundNode *domain.Node

	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(nodeBucket))
		return b.ForEach(func(k, v []byte) error {
			var node domain.Node
			if err := json.Unmarshal(v, &node); err != nil {
				return err
			}
			if node.GroupID == groupID && node.NodeID == nodeID {
				foundNode = &node
				return nil
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	if foundNode == nil {
		return nil, errors.New("node not found")
	}

	// Update cache
	r.nodeMutex.Lock()
	r.nodeCache[foundNode.ID] = foundNode
	r.nodeMutex.Unlock()

	return foundNode, nil
}

// FindAllNodes retrieves all nodes from the repository
func (r *BoltRepository) FindAllNodes() ([]*domain.Node, error) {
	var nodes []*domain.Node

	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(nodeBucket))
		return b.ForEach(func(k, v []byte) error {
			var node domain.Node
			if err := json.Unmarshal(v, &node); err != nil {
				return err
			}
			nodes = append(nodes, &node)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	return nodes, nil
}

// DeleteNode removes a node from the repository
func (r *BoltRepository) DeleteNode(id string) error {
	// Remove from cache
	r.nodeMutex.Lock()
	delete(r.nodeCache, id)
	r.nodeMutex.Unlock()

	// Remove from database
	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(nodeBucket))
		return b.Delete([]byte(id))
	})
}

//
// Device Repository Implementation
//

// SaveDevice stores a device in the repository
func (r *BoltRepository) SaveDevice(device *domain.Device) error {
	// Update cache
	r.deviceMutex.Lock()
	r.deviceCache[device.ID] = device
	r.deviceMutex.Unlock()

	// Persist to database
	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(deviceBucket))
		deviceData, err := json.Marshal(device)
		if err != nil {
			return err
		}
		return b.Put([]byte(device.ID), deviceData)
	})
}

// FindDeviceByID retrieves a device by its ID
func (r *BoltRepository) FindDeviceByID(id string) (*domain.Device, error) {
	// Check cache first
	r.deviceMutex.RLock()
	if device, exists := r.deviceCache[id]; exists {
		r.deviceMutex.RUnlock()
		return device, nil
	}
	r.deviceMutex.RUnlock()

	// Not in cache, retrieve from database
	var device domain.Device
	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(deviceBucket))
		data := b.Get([]byte(id))
		if data == nil {
			return errors.New("device not found")
		}
		return json.Unmarshal(data, &device)
	})
	if err != nil {
		return nil, err
	}

	// Update cache
	r.deviceMutex.Lock()
	r.deviceCache[id] = &device
	r.deviceMutex.Unlock()

	return &device, nil
}

// FindDeviceByGroupNodeAndDeviceID retrieves a device by its group ID, node ID, and device ID
func (r *BoltRepository) FindDeviceByGroupNodeAndDeviceID(groupID, nodeID, deviceID string) (*domain.Device, error) {
	// This requires a full scan since we're not using a composite key
	var foundDevice *domain.Device

	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(deviceBucket))
		return b.ForEach(func(k, v []byte) error {
			var device domain.Device
			if err := json.Unmarshal(v, &device); err != nil {
				return err
			}
			if device.GroupID == groupID && device.NodeID == nodeID && device.DeviceID == deviceID {
				foundDevice = &device
				return nil
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	if foundDevice == nil {
		return nil, errors.New("device not found")
	}

	// Update cache
	r.deviceMutex.Lock()
	r.deviceCache[foundDevice.ID] = foundDevice
	r.deviceMutex.Unlock()

	return foundDevice, nil
}

// FindDevicesByNodeID retrieves all devices for a node
func (r *BoltRepository) FindDevicesByNodeID(nodeID string) ([]*domain.Device, error) {
	var devices []*domain.Device

	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(deviceBucket))
		return b.ForEach(func(k, v []byte) error {
			var device domain.Device
			if err := json.Unmarshal(v, &device); err != nil {
				return err
			}
			if device.NodeID == nodeID {
				devices = append(devices, &device)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	return devices, nil
}

// FindAllDevices retrieves all devices from the repository
func (r *BoltRepository) FindAllDevices() ([]*domain.Device, error) {
	var devices []*domain.Device

	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(deviceBucket))
		return b.ForEach(func(k, v []byte) error {
			var device domain.Device
			if err := json.Unmarshal(v, &device); err != nil {
				return err
			}
			devices = append(devices, &device)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	return devices, nil
}

// DeleteDevice removes a device from the repository
func (r *BoltRepository) DeleteDevice(id string) error {
	// Remove from cache
	r.deviceMutex.Lock()
	delete(r.deviceCache, id)
	r.deviceMutex.Unlock()

	// Remove from database
	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(deviceBucket))
		return b.Delete([]byte(id))
	})
}

//
// Metric Repository Implementation
//

// SaveMetric stores a metric in the repository
func (r *BoltRepository) SaveMetric(metric *domain.Metric) error {
	// Update cache
	r.metricMutex.Lock()
	r.metricCache[metric.ID] = metric
	r.metricMutex.Unlock()

	// Persist to database
	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(metricBucket))
		metricData, err := json.Marshal(metric)
		if err != nil {
			return err
		}
		return b.Put([]byte(metric.ID), metricData)
	})
}

// FindMetricByID retrieves a metric by its ID
func (r *BoltRepository) FindMetricByID(id string) (*domain.Metric, error) {
	// Check cache first
	r.metricMutex.RLock()
	if metric, exists := r.metricCache[id]; exists {
		r.metricMutex.RUnlock()
		return metric, nil
	}
	r.metricMutex.RUnlock()

	// Not in cache, retrieve from database
	var metric domain.Metric
	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(metricBucket))
		data := b.Get([]byte(id))
		if data == nil {
			return errors.New("metric not found")
		}
		return json.Unmarshal(data, &metric)
	})
	if err != nil {
		return nil, err
	}

	// Update cache
	r.metricMutex.Lock()
	r.metricCache[id] = &metric
	r.metricMutex.Unlock()

	return &metric, nil
}

// FindMetricsByNodeID retrieves all metrics associated with devices belonging to a specific node.
func (r *BoltRepository) FindMetricsByNodeID(nodeID string) ([]*domain.Metric, error) {
	var metrics []*domain.Metric

	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(metricBucket))
		return b.ForEach(func(k, v []byte) error {
			var metric domain.Metric
			if err := json.Unmarshal(v, &metric); err != nil {
				return err
			}
			if metric.NodeID == nodeID {
				metrics = append(metrics, &metric)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	return metrics, nil
}

// FindMetricsByDeviceID retrieves all metrics for a device
func (r *BoltRepository) FindMetricsByDeviceID(deviceID string) ([]*domain.Metric, error) {
	var metrics []*domain.Metric

	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(metricBucket))
		return b.ForEach(func(k, v []byte) error {
			var metric domain.Metric
			if err := json.Unmarshal(v, &metric); err != nil {
				return err
			}
			if metric.DeviceID == deviceID {
				metrics = append(metrics, &metric)
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	return metrics, nil
}

// FindMetricByName retrieves a metric by device ID and name
func (r *BoltRepository) FindMetricByName(deviceID, name string) (*domain.Metric, error) {
	// This requires a full scan since we're not using a composite key
	var foundMetric *domain.Metric

	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(metricBucket))
		return b.ForEach(func(k, v []byte) error {
			var metric domain.Metric
			if err := json.Unmarshal(v, &metric); err != nil {
				return err
			}
			if metric.DeviceID == deviceID && metric.Name == name {
				foundMetric = &metric
				return nil
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	if foundMetric == nil {
		return nil, errors.New("metric not found")
	}

	// Update cache
	r.metricMutex.Lock()
	r.metricCache[foundMetric.ID] = foundMetric
	r.metricMutex.Unlock()

	return foundMetric, nil
}

// FindAllMetrics retrieves all metrics from the repository
func (r *BoltRepository) FindAllMetrics() ([]*domain.Metric, error) {
	var metrics []*domain.Metric

	err := r.db.View(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(metricBucket))
		return b.ForEach(func(k, v []byte) error {
			var metric domain.Metric
			if err := json.Unmarshal(v, &metric); err != nil {
				return err
			}
			metrics = append(metrics, &metric)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}

	return metrics, nil
}

// DeleteMetric removes a metric from the repository
func (r *BoltRepository) DeleteMetric(id string) error {
	// Remove from cache
	r.metricMutex.Lock()
	delete(r.metricCache, id)
	r.metricMutex.Unlock()

	// Remove from database
	return r.db.Update(func(tx *bbolt.Tx) error {
		b := tx.Bucket([]byte(metricBucket))
		return b.Delete([]byte(id))
	})
}
