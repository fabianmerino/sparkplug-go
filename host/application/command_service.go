package application

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/host/audit"
)

// Actor identifies who issues a command, for authorization and the audit log.
type Actor struct {
	Username   string
	Role       string
	Source     string // "rest", "ws", ...
	RemoteAddr string
}

// ErrInvalidCommand wraps every validation failure (unknown or read-only
// metric, empty command...). Transport failures are returned unwrapped.
var ErrInvalidCommand = errors.New("invalid command")

// ErrForbiddenCommand means the actor's role does not allow the command
// (driver configuration writes need an admin).
var ErrForbiddenCommand = errors.New("forbidden command")

// Driver configuration metrics published by Edge Nodes with
// edge_node.remote_config (Drivers/<name>/Config).
const (
	driverConfigPrefix = "Drivers/"
	driverConfigSuffix = "/Config"
	// auditConfigContentMax bounds the file content kept in the audit log.
	auditConfigContentMax = 64 << 10
)

// DriverOfConfigMetric returns the driver name of a driver configuration
// metric ("Drivers/<name>/Config").
func DriverOfConfigMetric(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, driverConfigPrefix)
	if !ok {
		return "", false
	}
	driver, ok := strings.CutSuffix(rest, driverConfigSuffix)
	return driver, ok && driver != ""
}

// NodeControlPrefix names the Sparkplug node control metrics, which are
// always writable (Node Control/Rebirth, Node Control/Next Server...).
const NodeControlPrefix = "Node Control/"

// CommandService validates, sends and audits commands to Edge Nodes and
// devices. Both the REST API and the WebSocket use it.
type CommandService struct {
	app             ports.ApplicationService
	sparkplug       ports.SparkplugService
	audit           audit.Store
	requireWritable bool
	now             func() time.Time
}

// NewCommandService creates a CommandService. auditStore may be nil (no
// audit). With requireWritable, metrics must be known and declared writable
// by their birth.
func NewCommandService(app ports.ApplicationService, sparkplug ports.SparkplugService, auditStore audit.Store, requireWritable bool) *CommandService {
	return &CommandService{app: app, sparkplug: sparkplug, audit: auditStore, requireWritable: requireWritable, now: time.Now}
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidCommand, fmt.Sprintf(format, args...))
}

// known returns the metrics of a node (device "") or device.
func (s *CommandService) known(groupID, nodeID, deviceID string) (map[string]*domain.Metric, error) {
	metrics, err := s.app.GetMetricsByNodeID(nodeID)
	if err != nil {
		return nil, err
	}
	out := map[string]*domain.Metric{}
	for _, m := range metrics {
		if m.GroupID == groupID && m.NodeID == nodeID && m.DeviceID == deviceID {
			out[m.Name] = m
		}
	}
	return out, nil
}

// prepare validates metrics and fills missing data types from the birth.
func (s *CommandService) prepare(groupID, nodeID, deviceID string, metrics []ports.MetricPayload) ([]ports.MetricPayload, error) {
	if groupID == "" || nodeID == "" {
		return nil, invalid("group_id and node_id are required")
	}
	if len(metrics) == 0 {
		return nil, invalid("no metrics to write")
	}
	known, err := s.known(groupID, nodeID, deviceID)
	if err != nil {
		return nil, err
	}
	out := make([]ports.MetricPayload, len(metrics))
	for i, m := range metrics {
		if m.Name == "" {
			return nil, invalid("metric name is required")
		}
		control := deviceID == "" && strings.HasPrefix(m.Name, NodeControlPrefix)
		k, ok := known[m.Name]
		if s.requireWritable && !control {
			if !ok {
				return nil, invalid("metric %q is unknown (no birth declared it)", m.Name)
			}
			if !k.Writable {
				return nil, invalid("metric %q is not writable", m.Name)
			}
		}
		if m.DataType == "" {
			switch {
			case ok:
				m.DataType = string(k.DataType)
			case control:
				m.DataType = string(domain.MetricDataTypeBoolean)
			default:
				return nil, invalid("dataType of metric %q is required", m.Name)
			}
		}
		if domain.ParseMetricDataType(m.DataType) == domain.MetricDataTypeUnknown {
			return nil, invalid("unsupported dataType %q for metric %q", m.DataType, m.Name)
		}
		m.Timestamp = 0
		m.Properties = nil
		m.IsHistorical = false
		out[i] = m
	}
	return out, nil
}

func (s *CommandService) record(actor Actor, action, target string, details any, err error) {
	if s.audit == nil {
		return
	}
	e := &audit.Entry{
		Time: s.now(), Username: actor.Username, Role: actor.Role, Source: actor.Source,
		RemoteAddr: actor.RemoteAddr, Action: action, Target: target, Success: err == nil,
	}
	if details != nil {
		e.Details, _ = json.Marshal(details)
	}
	if err != nil {
		e.Error = err.Error()
	}
	_ = s.audit.Append(e)
}

type writeDetail struct {
	Name     string `json:"name"`
	DataType string `json:"dataType"`
	Value    any    `json:"value"`
}

func details(metrics []ports.MetricPayload) []writeDetail {
	out := make([]writeDetail, len(metrics))
	for i, m := range metrics {
		out[i] = writeDetail{m.Name, m.DataType, m.Value}
	}
	return out
}

type configDetail struct {
	Driver  string `json:"driver"`
	Bytes   int    `json:"bytes"`
	Content string `json:"content,omitempty"` // omitted when too large
}

// WriteNodeMetrics sends an NCMD. Writing a driver configuration file
// (Drivers/<name>/Config) needs an admin and is audited as config.change,
// alone in its command.
func (s *CommandService) WriteNodeMetrics(actor Actor, groupID, nodeID string, metrics []ports.MetricPayload) error {
	for _, m := range metrics {
		driver, isConfig := DriverOfConfigMetric(m.Name)
		if !isConfig {
			continue
		}
		var err error
		switch {
		case len(metrics) != 1:
			err = invalid("a driver configuration must be written alone")
		case actor.Role != "admin":
			err = fmt.Errorf("%w: driver configuration needs the admin role", ErrForbiddenCommand)
		default:
			var prepared []ports.MetricPayload
			if prepared, err = s.prepare(groupID, nodeID, "", metrics); err == nil {
				err = s.app.SendNodeCommand(groupID, nodeID, prepared)
			}
		}
		content, _ := m.Value.(string)
		d := configDetail{Driver: driver, Bytes: len(content)}
		if len(content) <= auditConfigContentMax {
			d.Content = content
		}
		s.record(actor, audit.ActionConfigChange, groupID+"/"+nodeID+"/"+driver, d, err)
		return err
	}

	prepared, err := s.prepare(groupID, nodeID, "", metrics)
	if err == nil {
		err = s.app.SendNodeCommand(groupID, nodeID, prepared)
		metrics = prepared
	}
	s.record(actor, audit.ActionNodeCommand, groupID+"/"+nodeID, details(metrics), err)
	return err
}

// WriteDeviceMetrics sends a DCMD.
func (s *CommandService) WriteDeviceMetrics(actor Actor, groupID, nodeID, deviceID string, metrics []ports.MetricPayload) error {
	var err error
	var prepared []ports.MetricPayload
	if deviceID == "" {
		err = invalid("device_id is required")
	} else if prepared, err = s.prepare(groupID, nodeID, deviceID, metrics); err == nil {
		err = s.app.SendDeviceCommand(groupID, nodeID, deviceID, prepared)
		metrics = prepared
	}
	s.record(actor, audit.ActionDeviceCommand, groupID+"/"+nodeID+"/"+deviceID, details(metrics), err)
	return err
}

// RebirthNode asks an Edge Node to republish NBIRTH and every DBIRTH.
func (s *CommandService) RebirthNode(actor Actor, groupID, nodeID string) error {
	var err error
	if groupID == "" || nodeID == "" {
		err = invalid("group_id and node_id are required")
	} else {
		err = s.sparkplug.SendNodeRebirthCommand(groupID, nodeID)
	}
	s.record(actor, audit.ActionNodeRebirth, groupID+"/"+nodeID, nil, err)
	return err
}

// AddNode registers a node and requests its rebirth.
func (s *CommandService) AddNode(actor Actor, groupID, nodeID string) (*domain.Node, error) {
	n, err := s.app.AddNode(groupID, nodeID)
	s.record(actor, audit.ActionNodeAdd, groupID+"/"+nodeID, nil, err)
	return n, err
}

// AddDevice registers a device and requests its rebirth.
func (s *CommandService) AddDevice(actor Actor, groupID, nodeID, deviceID string) (*domain.Device, error) {
	d, err := s.app.AddDevice(groupID, nodeID, deviceID)
	s.record(actor, audit.ActionDeviceAdd, groupID+"/"+nodeID+"/"+deviceID, nil, err)
	return d, err
}
