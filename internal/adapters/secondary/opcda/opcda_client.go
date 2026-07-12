//go:build windows
// +build windows

package opcda

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/huskar-t/opcda"
	"github.com/huskar-t/opcda/com"
)

// OPCDAClient manages the connection to an OPC-DA server
type OPCDAClient struct {
	server      *opcda.OPCServer
	groups      map[string]*OPCDAGroupWrapper // group ID -> group wrapper
	config      *OPCDAFileConfig
	dataChan    chan *DataChangeEvent
	ctx         context.Context
	cancel      context.CancelFunc
	mu          sync.RWMutex
	initialized bool
}

// OPCDAGroupWrapper wraps an OPC-DA group with its items
type OPCDAGroupWrapper struct {
	group    *opcda.OPCGroup
	items    []*opcda.OPCItem
	config   *OPCDAGroup
	dataChan chan *opcda.DataChangeCallBackData
}

// DataChangeEvent represents a data change event from OPC-DA
type DataChangeEvent struct {
	GroupID      string
	Tag          string
	Value        any
	Quality      uint16
	Timestamp    time.Time
	ClientHandle int32
}

// NewOPCDAClient creates a new OPC-DA client
func NewOPCDAClient(config *OPCDAFileConfig) *OPCDAClient {
	ctx, cancel := context.WithCancel(context.Background())
	return &OPCDAClient{
		config:   config,
		groups:   make(map[string]*OPCDAGroupWrapper),
		dataChan: make(chan *DataChangeEvent, 1000),
		ctx:      ctx,
		cancel:   cancel,
	}
}

// Connect establishes connection to the OPC-DA server
func (c *OPCDAClient) Connect() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Initialize COM
	if err := com.Initialize(); err != nil {
		return fmt.Errorf("failed to initialize COM: %w", err)
	}

	// Connect to OPC server
	server, err := opcda.Connect(c.config.Server.ProgID, c.config.Server.Host)
	if err != nil {
		com.Uninitialize()
		return fmt.Errorf("failed to connect to OPC server %s at %s: %w",
			c.config.Server.ProgID, c.config.Server.Host, err)
	}
	c.server = server

	// Create groups and add items
	for _, groupConfig := range c.config.Groups {
		if err := c.addGroup(&groupConfig); err != nil {
			c.Disconnect()
			return fmt.Errorf("failed to add group %s: %w", groupConfig.Name, err)
		}
	}

	c.initialized = true
	log.Printf("OPCDAClient: Connected to %s at %s, created %d groups",
		c.config.Server.ProgID, c.config.Server.Host, len(c.groups))

	return nil
}

// addGroup creates an OPC-DA group and adds its items
func (c *OPCDAClient) addGroup(groupConfig *OPCDAGroup) error {
	groups := c.server.GetOPCGroups()
	group, err := groups.Add(groupConfig.Name)
	if err != nil {
		return fmt.Errorf("failed to add group: %w", err)
	}

	// Set group properties
	if err := group.SetUpdateRate(uint32(groupConfig.UpdateRate)); err != nil {
		log.Printf("OPCDAClient: Warning - failed to set update rate for group %s: %v",
			groupConfig.Name, err)
	}

	if groupConfig.DeadBand > 0 {
		if err := group.SetDeadband(groupConfig.DeadBand); err != nil {
			log.Printf("OPCDAClient: Warning - failed to set dead band for group %s: %v",
				groupConfig.Name, err)
		}
	}

	// Add items to group
	tagAddresses := make([]string, len(groupConfig.Tags))
	for i, tag := range groupConfig.Tags {
		tagAddresses[i] = tag.Address
	}

	items := group.OPCItems()
	itemList, errs, err := items.AddItems(tagAddresses)
	if err != nil {
		return fmt.Errorf("failed to add items: %w", err)
	}

	// Check for individual item errors
	for i, err := range errs {
		if err != nil {
			log.Printf("OPCDAClient: Warning - failed to add item %s: %v",
				groupConfig.Tags[i].Address, err)
		}
	}

	// Create wrapper
	wrapper := &OPCDAGroupWrapper{
		group:    group,
		items:    itemList,
		config:   groupConfig,
		dataChan: make(chan *opcda.DataChangeCallBackData, 100),
	}

	// Register data change callback
	if err := group.RegisterDataChange(wrapper.dataChan); err != nil {
		return fmt.Errorf("failed to register data change callback: %w", err)
	}

	c.groups[groupConfig.ID] = wrapper

	// Start goroutine to process data changes for this group
	go c.processGroupDataChanges(groupConfig.ID, wrapper)

	log.Printf("OPCDAClient: Group %s created with %d items", groupConfig.Name, len(itemList))
	return nil
}

// processGroupDataChanges processes data change callbacks for a specific group
func (c *OPCDAClient) processGroupDataChanges(groupID string, wrapper *OPCDAGroupWrapper) {
	for {
		select {
		case <-c.ctx.Done():
			return
		case data := <-wrapper.dataChan:
			c.handleDataChange(groupID, wrapper, data)
		}
	}
}

// handleDataChange processes a data change callback
func (c *OPCDAClient) handleDataChange(groupID string, wrapper *OPCDAGroupWrapper, data *opcda.DataChangeCallBackData) {
	if data == nil {
		return
	}

	for i := 0; i < len(data.ItemClientHandles); i++ {
		// Find the tag name from client handle
		var tagName string
		var tagAddress string
		for j, item := range wrapper.items {
			if item.GetClientHandle() == data.ItemClientHandles[i] {
				if j < len(wrapper.config.Tags) {
					tagName = wrapper.config.Tags[j].Name
					tagAddress = wrapper.config.Tags[j].Address
				}
				break
			}
		}

		if tagName == "" {
			tagName = fmt.Sprintf("Unknown_%d", data.ItemClientHandles[i])
		}

		event := &DataChangeEvent{
			GroupID:      groupID,
			Tag:          tagName,
			Value:        data.Values[i],
			Quality:      data.Qualities[i],
			Timestamp:    data.TimeStamps[i],
			ClientHandle: int32(data.ItemClientHandles[i]),
		}

		// Send to main data channel (non-blocking)
		select {
		case c.dataChan <- event:
		default:
			log.Printf("OPCDAClient: Warning - data channel full, dropping event for %s/%s",
				groupID, tagName)
		}

		log.Printf("OPCDAClient: Data change - Group: %s, Tag: %s (%s), Value: %v, Quality: %d, Timestamp: %s",
			groupID, tagName, tagAddress, data.Values[i], data.Qualities[i], data.TimeStamps[i].Format(time.RFC3339))
	}
}

// GetDataChannel returns the channel for receiving data change events
func (c *OPCDAClient) GetDataChannel() <-chan *DataChangeEvent {
	return c.dataChan
}

// ReadTag reads a single tag synchronously
func (c *OPCDAClient) ReadTag(groupID, tagName string) (interface{}, uint16, time.Time, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.initialized {
		return nil, 0, time.Time{}, fmt.Errorf("client not initialized")
	}

	wrapper, ok := c.groups[groupID]
	if !ok {
		return nil, 0, time.Time{}, fmt.Errorf("group %s not found", groupID)
	}

	// Find tag in group config
	var tagIndex int = -1
	for i, tag := range wrapper.config.Tags {
		if tag.Name == tagName {
			tagIndex = i
			break
		}
	}

	if tagIndex < 0 || tagIndex >= len(wrapper.items) {
		return nil, 0, time.Time{}, fmt.Errorf("tag %s not found in group %s", tagName, groupID)
	}

	// Read the item
	item := wrapper.items[tagIndex]
	value, quality, timestamp, err := item.Read(1) // 1 = OPC_DS_CACHE
	if err != nil {
		return nil, 0, time.Time{}, fmt.Errorf("failed to read item: %w", err)
	}

	return value, quality, timestamp, nil
}

// WriteTag writes a value to a tag
func (c *OPCDAClient) WriteTag(groupID, tagName string, value interface{}) error {
	c.mu.RLock()
	defer c.mu.RUnlock()

	if !c.initialized {
		return fmt.Errorf("client not initialized")
	}

	wrapper, ok := c.groups[groupID]
	if !ok {
		return fmt.Errorf("group %s not found", groupID)
	}

	// Find tag in group config
	var tagIndex int = -1
	for i, tag := range wrapper.config.Tags {
		if tag.Name == tagName && tag.Writable {
			tagIndex = i
			break
		}
	}

	if tagIndex < 0 {
		return fmt.Errorf("writable tag %s not found in group %s", tagName, groupID)
	}

	if tagIndex >= len(wrapper.items) {
		return fmt.Errorf("tag %s index out of range", tagName)
	}

	// Write the item
	item := wrapper.items[tagIndex]
	if err := item.Write(value); err != nil {
		return fmt.Errorf("failed to write item: %w", err)
	}

	log.Printf("OPCDAClient: Wrote value %v to tag %s in group %s", value, tagName, groupID)
	return nil
}

// Disconnect closes the connection to the OPC-DA server
func (c *OPCDAClient) Disconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.cancel()

	if c.server != nil {
		c.server.Disconnect()
		c.server = nil
	}

	com.Uninitialize()
	c.initialized = false

	log.Printf("OPCDAClient: Disconnected from OPC-DA server")
}

// IsConnected returns whether the client is connected
func (c *OPCDAClient) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.initialized && c.server != nil
}
