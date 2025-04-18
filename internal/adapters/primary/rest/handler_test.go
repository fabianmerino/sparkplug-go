package rest

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fabian/sparkplug-host-app/internal/core/domain"
	"github.com/fabian/sparkplug-host-app/internal/core/ports"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

// Mock del ApplicationService
// Solo implementa los métodos necesarios para los tests

type mockAppService struct{ mock.Mock }

func (m *mockAppService) GetAllNodes() ([]*domain.Node, error) {
	args := m.Called()
	return args.Get(0).([]*domain.Node), args.Error(1)
}
func (m *mockAppService) GetNodeByID(id string) (*domain.Node, error) {
	args := m.Called(id)
	return args.Get(0).(*domain.Node), args.Error(1)
}
func (m *mockAppService) SendNodeCommand(groupID, nodeID string, metrics []ports.MetricPayload) error {
	args := m.Called(groupID, nodeID, metrics)
	return args.Error(0)
}
func (m *mockAppService) GetAllDevices() ([]*domain.Device, error)                   { return nil, nil }
func (m *mockAppService) GetDeviceByID(id string) (*domain.Device, error)            { return nil, nil }
func (m *mockAppService) GetDevicesByNodeID(nodeID string) ([]*domain.Device, error) { return nil, nil }
func (m *mockAppService) SendDeviceCommand(groupID, nodeID, deviceID string, metrics []ports.MetricPayload) error {
	return nil
}
func (m *mockAppService) GetAllMetrics() ([]*domain.Metric, error)        { return nil, nil }
func (m *mockAppService) GetMetricByID(id string) (*domain.Metric, error) { return nil, nil }
func (m *mockAppService) GetMetricsByDeviceID(deviceID string) ([]*domain.Metric, error) {
	return nil, nil
}

func TestGetNodes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockSvc := new(mockAppService)
	h := NewHandler(mockSvc)
	r := gin.Default()
	h.SetupRoutes(r)

	nodes := []*domain.Node{{ID: "n1", GroupID: "g1", NodeID: "n1", Status: "ONLINE"}}
	mockSvc.On("GetAllNodes").Return(nodes, nil)

	req, _ := http.NewRequest("GET", "/api/nodes", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, 200, w.Code)
	mockSvc.AssertCalled(t, "GetAllNodes")
}

func TestSendNodeCommand_BadRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockSvc := new(mockAppService)
	h := NewHandler(mockSvc)
	r := gin.Default()
	h.SetupRoutes(r)

	req, _ := http.NewRequest("POST", "/api/nodes/command", nil) // No body
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, 400, w.Code)
}

func TestSendNodeCommand_Success(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mockSvc := new(mockAppService)
	h := NewHandler(mockSvc)
	r := gin.Default()
	h.SetupRoutes(r)

	mockSvc.On("SendNodeCommand", "g1", "n1", mock.Anything).Return(nil)
	body := `{"group_id":"g1","node_id":"n1","metrics":[{"name":"foo","dataType":"Int32","value":42}]}`
	req, _ := http.NewRequest("POST", "/api/nodes/command", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, 200, w.Code)
	mockSvc.AssertCalled(t, "SendNodeCommand", "g1", "n1", mock.Anything)
}
