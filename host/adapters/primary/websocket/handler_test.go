package websocket

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/host/auth"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func serve(t *testing.T, opts Options) (*WebSocketHandler, *MetricsPublisher, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	h := NewWebSocketHandler(opts)
	r := gin.New()
	h.SetupRoutes(r)
	srv := httptest.NewServer(r)
	t.Cleanup(srv.Close)
	return h, NewMetricsPublisher(h), "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
}

func dial(t *testing.T, url string, hdr http.Header) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	conn, resp, err := websocket.DefaultDialer.Dial(url, hdr)
	if conn != nil {
		t.Cleanup(func() { conn.Close() })
	}
	return conn, resp, err
}

func read(t *testing.T, c *websocket.Conn) Update {
	t.Helper()
	require.NoError(t, c.SetReadDeadline(time.Now().Add(3*time.Second)))
	var u Update
	require.NoError(t, c.ReadJSON(&u))
	return u
}

func tokenAuth(r *http.Request) (Principal, error) {
	switch r.Header.Get("X-Test-User") {
	case "viewer":
		return Principal{Username: "v", Role: auth.RoleViewer}, nil
	case "operator":
		return Principal{Username: "o", Role: auth.RoleOperator}, nil
	}
	return Principal{}, errors.New("no")
}

func waitClients(t *testing.T, h *WebSocketHandler, n int) {
	t.Helper()
	require.Eventually(t, func() bool { return h.ClientCount() == n }, 3*time.Second, 5*time.Millisecond)
}

func TestOriginAndAuthentication(t *testing.T) {
	_, _, url := serve(t, Options{Authenticate: tokenAuth, AllowedOrigins: []string{"http://localhost:5173"}})

	_, resp, err := dial(t, url, nil)
	require.Error(t, err)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	hdr := http.Header{"X-Test-User": {"viewer"}, "Origin": {"http://evil.example"}}
	_, resp, err = dial(t, url, hdr)
	require.Error(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode, "cross-origin upgrade rejected")

	hdr.Set("Origin", "http://localhost:5173")
	_, _, err = dial(t, url, hdr)
	assert.NoError(t, err, "configured dev origin allowed")

	hdr.Set("Origin", "http://"+strings.TrimPrefix(strings.TrimSuffix(url, "/ws"), "ws://"))
	_, _, err = dial(t, url, hdr)
	assert.NoError(t, err, "same origin allowed")
}

func TestLegacyClientsGetEveryUpdate(t *testing.T) {
	h, pub, url := serve(t, Options{})
	c, _, err := dial(t, url, nil)
	require.NoError(t, err)
	waitClients(t, h, 1)
	require.NoError(t, pub.PublishMetricUpdate(&domain.Metric{ID: "1", Name: "a", Value: 1.0}))
	require.NoError(t, pub.PublishNodeUpdate(&domain.Node{ID: "n"}))
	assert.Equal(t, MetricUpdate, read(t, c).Type)
	assert.Equal(t, NodeUpdate, read(t, c).Type)
}

func TestSubscribeFiltersAndBatches(t *testing.T) {
	h, pub, url := serve(t, Options{})
	c, _, err := dial(t, url, nil)
	require.NoError(t, err)
	waitClients(t, h, 1)
	require.NoError(t, c.WriteJSON(Update{Type: Subscribe, Payload: map[string]any{"batch_ms": 50, "node": "E1"}}))
	time.Sleep(50 * time.Millisecond)

	for i := 0; i < 5; i++ {
		require.NoError(t, pub.PublishMetricUpdate(&domain.Metric{ID: "m1", NodeID: "E1", Value: float64(i)}))
	}
	require.NoError(t, pub.PublishMetricUpdate(&domain.Metric{ID: "m2", NodeID: "E1", Value: 7.0}))
	require.NoError(t, pub.PublishMetricUpdate(&domain.Metric{ID: "x", NodeID: "OTHER", Value: 1.0}))

	u := read(t, c)
	require.Equal(t, MetricBatch, u.Type)
	var batch []domain.Metric
	raw, _ := json.Marshal(u.Payload)
	require.NoError(t, json.Unmarshal(raw, &batch))
	require.Len(t, batch, 2, "one entry per metric, other nodes filtered out")
	assert.Equal(t, "m1", batch[0].ID)
	assert.Equal(t, 4.0, batch[0].Value, "latest value wins")
	assert.Equal(t, "m2", batch[1].ID)
}

func TestCommandsNeedOperator(t *testing.T) {
	h, _, url := serve(t, Options{Authenticate: tokenAuth})
	c, _, err := dial(t, url, http.Header{"X-Test-User": {"viewer"}})
	require.NoError(t, err)
	waitClients(t, h, 1)
	require.NoError(t, c.WriteJSON(Update{Type: CommandRequest, Payload: WSCommandRequest{CommandType: "device", RequestID: "r1"}}))
	u := read(t, c)
	assert.Equal(t, CommandResult, u.Type)
	p := u.Payload.(map[string]any)
	assert.Equal(t, false, p["success"])
	assert.Equal(t, "requires role operator", p["message"])
	assert.Equal(t, "r1", p["request_id"])

	c2, _, err := dial(t, url, http.Header{"X-Test-User": {"operator"}})
	require.NoError(t, err)
	require.NoError(t, c2.WriteJSON(Update{Type: CommandRequest, Payload: WSCommandRequest{CommandType: "device"}}))
	p = read(t, c2).Payload.(map[string]any)
	assert.Equal(t, "commands are not available", p["message"])
}

func TestSessionEndClosesSocket(t *testing.T) {
	valid := make(chan struct{})
	authn := func(r *http.Request) (Principal, error) {
		select {
		case <-valid:
			return Principal{}, errors.New("logged out")
		default:
			return Principal{Username: "v", Role: auth.RoleViewer}, nil
		}
	}
	h, _, url := serve(t, Options{Authenticate: authn, ReauthInterval: 20 * time.Millisecond})
	c, _, err := dial(t, url, nil)
	require.NoError(t, err)
	waitClients(t, h, 1)
	close(valid)
	require.NoError(t, c.SetReadDeadline(time.Now().Add(3*time.Second)))
	_, _, err = c.ReadMessage()
	var ce *websocket.CloseError
	require.ErrorAs(t, err, &ce)
	assert.Equal(t, 4401, ce.Code)
	waitClients(t, h, 0)
}
