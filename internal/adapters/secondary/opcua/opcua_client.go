package opcua

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/gopcua/opcua"
	"github.com/gopcua/opcua/ua"
)

// OPCUAClient wraps the gopcua client with connection management
type OPCUAClient struct {
	endpoint string
	config   *OPCUAConnection
	client   *opcua.Client
	ctx      context.Context
	cancel   context.CancelFunc
}

// NewOPCUAClient creates a new OPC-UA client
func NewOPCUAClient(config *OPCUAConnection) *OPCUAClient {
	ctx, cancel := context.WithCancel(context.Background())
	return &OPCUAClient{
		endpoint: config.Endpoint,
		config:   config,
		ctx:      ctx,
		cancel:   cancel,
	}
}

// Connect establishes a connection to the OPC-UA server
func (c *OPCUAClient) Connect() error {
	// Build client options
	opts := []opcua.Option{
		opcua.SecurityMode(ua.MessageSecurityModeFromString(c.config.SecurityMode)),
		opcua.SecurityPolicy(c.config.SecurityPolicy),
		opcua.RequestTimeout(c.config.RequestTimeout),
	}

	// Add authentication
	switch c.config.AuthMode {
	case "Username":
		opts = append(opts, opcua.AuthUsername(c.config.Username, c.config.Password))
	case "Certificate":
		cert, err := c.loadCertificate()
		if err != nil {
			return fmt.Errorf("failed to load certificate: %w", err)
		}
		opts = append(opts, opcua.AuthCertificate(cert))
	case "Anonymous":
		opts = append(opts, opcua.AuthAnonymous())
	}

	// Create client
	client, err := opcua.NewClient(c.endpoint, opts...)
	if err != nil {
		return fmt.Errorf("failed to create OPC-UA client: %w", err)
	}

	// Connect
	if err := client.Connect(c.ctx); err != nil {
		return fmt.Errorf("failed to connect to OPC-UA server: %w", err)
	}

	c.client = client
	log.Printf("OPCUAClient: Connected to %s", c.endpoint)
	return nil
}

// Disconnect closes the connection to the OPC-UA server
func (c *OPCUAClient) Disconnect() error {
	if c.client != nil {
		if err := c.client.Close(c.ctx); err != nil {
			return fmt.Errorf("failed to disconnect from OPC-UA server: %w", err)
		}
		log.Printf("OPCUAClient: Disconnected from %s", c.endpoint)
	}
	c.cancel()
	return nil
}

// IsConnected returns true if the client is connected
func (c *OPCUAClient) IsConnected() bool {
	if c.client == nil {
		return false
	}
	// Try to read the server status to check connection
	ctx, cancel := context.WithTimeout(c.ctx, 2*time.Second)
	defer cancel()

	id := ua.NewNumericNodeID(0, 2256) // Server_ServerStatus
	req := &ua.ReadRequest{
		MaxAge:             2000,
		NodesToRead:        []*ua.ReadValueID{{NodeID: id}},
		TimestampsToReturn: ua.TimestampsToReturnBoth,
	}
	_, err := c.client.Read(ctx, req)
	return err == nil
}

// ReadNode reads a single node value
func (c *OPCUAClient) ReadNode(nodeID *ua.NodeID) (*ua.DataValue, error) {
	if c.client == nil {
		return nil, fmt.Errorf("client not connected")
	}

	ctx, cancel := context.WithTimeout(c.ctx, c.config.RequestTimeout)
	defer cancel()

	req := &ua.ReadRequest{
		MaxAge: 0, // Always read fresh value
		NodesToRead: []*ua.ReadValueID{
			{NodeID: nodeID},
		},
		TimestampsToReturn: ua.TimestampsToReturnBoth,
	}

	resp, err := c.client.Read(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("read failed: %w", err)
	}

	if len(resp.Results) == 0 {
		return nil, fmt.Errorf("no results returned")
	}

	result := resp.Results[0]
	if result.Status != ua.StatusOK {
		return nil, fmt.Errorf("read failed with status: %v", result.Status)
	}

	return result, nil
}

// ReadNodes reads multiple node values in a single request
func (c *OPCUAClient) ReadNodes(nodeIDs []*ua.NodeID) ([]*ua.DataValue, error) {
	if c.client == nil {
		return nil, fmt.Errorf("client not connected")
	}

	ctx, cancel := context.WithTimeout(c.ctx, c.config.RequestTimeout)
	defer cancel()

	nodesToRead := make([]*ua.ReadValueID, len(nodeIDs))
	for i, nodeID := range nodeIDs {
		nodesToRead[i] = &ua.ReadValueID{NodeID: nodeID}
	}

	req := &ua.ReadRequest{
		MaxAge:             0,
		NodesToRead:        nodesToRead,
		TimestampsToReturn: ua.TimestampsToReturnBoth,
	}

	resp, err := c.client.Read(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("read failed: %w", err)
	}

	return resp.Results, nil
}

// WriteNode writes a value to a single node
func (c *OPCUAClient) WriteNode(nodeID *ua.NodeID, value *ua.Variant) error {
	if c.client == nil {
		return fmt.Errorf("client not connected")
	}

	ctx, cancel := context.WithTimeout(c.ctx, c.config.RequestTimeout)
	defer cancel()

	req := &ua.WriteRequest{
		NodesToWrite: []*ua.WriteValue{
			{
				NodeID:      nodeID,
				AttributeID: ua.AttributeIDValue,
				Value: &ua.DataValue{
					EncodingMask: ua.DataValueValue,
					Value:        value,
				},
			},
		},
	}

	resp, err := c.client.Write(ctx, req)
	if err != nil {
		return fmt.Errorf("write failed: %w", err)
	}

	if len(resp.Results) == 0 {
		return fmt.Errorf("no results returned")
	}

	if resp.Results[0] != ua.StatusOK {
		return fmt.Errorf("write failed with status: %v", resp.Results[0])
	}

	return nil
}

// CreateSubscription creates a monitoring subscription for nodes
func (c *OPCUAClient) CreateSubscription(nodes []*ua.NodeID) (*opcua.Subscription, error) {
	if c.client == nil {
		return nil, fmt.Errorf("client not connected")
	}

	// Create subscription
	notifyCh := make(chan *opcua.PublishNotificationData)
	sub, err := c.client.Subscribe(c.ctx, &opcua.SubscriptionParameters{
		Interval: 1000, // 1 second publishing interval
	}, notifyCh)
	if err != nil {
		return nil, fmt.Errorf("failed to create subscription: %w", err)
	}

	// Add monitored items
	for i, nodeID := range nodes {
		if _, err := sub.Monitor(c.ctx, ua.TimestampsToReturnBoth, &ua.MonitoredItemCreateRequest{
			ItemToMonitor: &ua.ReadValueID{
				NodeID: nodeID,
			},
			MonitoringMode: ua.MonitoringModeReporting,
			RequestedParameters: &ua.MonitoringParameters{
				ClientHandle:     uint32(i + 1),
				SamplingInterval: 500, // 500ms sampling
				QueueSize:        10,
				DiscardOldest:    true,
			},
		}); err != nil {
			return nil, fmt.Errorf("failed to add monitored item: %w", err)
		}
	}

	return sub, nil
}

// ParseNodeID parses a node ID string into ua.NodeID, applying namespace when missing.
func (c *OPCUAClient) ParseNodeID(nodeIDStr string, namespace uint16) (*ua.NodeID, error) {
	// If it already has an explicit namespace, parse directly.
	if strings.Contains(nodeIDStr, "ns=") {
		return ua.ParseNodeID(nodeIDStr)
	}

	// Try parsing as-is; some servers accept identifiers without ns prefix.
	nodeID, err := ua.ParseNodeID(nodeIDStr)
	if err == nil {
		// If parsed but namespace is 0 and a namespace was provided, reapply with ns.
		if namespace > 0 && nodeID.Namespace() == 0 {
			return ua.ParseNodeID(fmt.Sprintf("ns=%d;%s", namespace, nodeIDStr))
		}
		return nodeID, nil
	}

	// Fallback: prepend namespace if provided.
	if namespace > 0 {
		return ua.ParseNodeID(fmt.Sprintf("ns=%d;%s", namespace, nodeIDStr))
	}

	// Return original error if no namespace to apply.
	return nil, fmt.Errorf("failed to parse node id %q: %w", nodeIDStr, err)
}

// loadCertificate loads client certificate for authentication
func (c *OPCUAClient) loadCertificate() ([]byte, error) {
	// Load certificate
	certPEM, err := os.ReadFile(c.config.CertFile)
	if err != nil {
		return nil, fmt.Errorf("failed to read cert file: %w", err)
	}

	// Load private key
	keyPEM, err := os.ReadFile(c.config.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("failed to read key file: %w", err)
	}

	// Parse certificate
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, fmt.Errorf("failed to parse certificate: %w", err)
	}

	// Encode to DER format
	if len(cert.Certificate) == 0 {
		return nil, fmt.Errorf("no certificate found")
	}

	// Parse to x509
	x509Cert, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("failed to parse x509 certificate: %w", err)
	}

	return x509Cert.Raw, nil
}
