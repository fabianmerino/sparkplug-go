package repository

import (
	"errors"
	"sync"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
)

// MemoryNodeRepository implements the NodeRepository interface using an in-memory map
type MemoryNodeRepository struct {
	ports.Sealed
	nodes map[string]*domain.Node
	mutex sync.RWMutex
}

// NewMemoryNodeRepository creates a new MemoryNodeRepository
func NewMemoryNodeRepository() *MemoryNodeRepository {
	return &MemoryNodeRepository{
		nodes: make(map[string]*domain.Node),
	}
}

// Save stores a node in the repository
func (r *MemoryNodeRepository) Save(node *domain.Node) error {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	r.nodes[node.ID] = node.Clone()
	return nil
}

// FindByID retrieves a node by its ID
func (r *MemoryNodeRepository) FindByID(id string) (*domain.Node, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	node, exists := r.nodes[id]
	if !exists {
		return nil, errors.New("node not found")
	}
	return node.Clone(), nil
}

// FindByGroupAndNodeID retrieves a node by its group ID and node ID
func (r *MemoryNodeRepository) FindByGroupAndNodeID(groupID, nodeID string) (*domain.Node, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	for _, node := range r.nodes {
		if node.GroupID == groupID && node.NodeID == nodeID {
			return node.Clone(), nil
		}
	}
	return nil, errors.New("node not found")
}

// FindAll retrieves all nodes from the repository
func (r *MemoryNodeRepository) FindAll() ([]*domain.Node, error) {
	r.mutex.RLock()
	defer r.mutex.RUnlock()

	nodes := make([]*domain.Node, 0, len(r.nodes))
	for _, node := range r.nodes {
		nodes = append(nodes, node.Clone())
	}
	return nodes, nil
}

// Delete removes a node from the repository
func (r *MemoryNodeRepository) Delete(id string) error {
	r.mutex.Lock()
	defer r.mutex.Unlock()

	if _, exists := r.nodes[id]; !exists {
		return errors.New("node not found")
	}

	delete(r.nodes, id)
	return nil
}
