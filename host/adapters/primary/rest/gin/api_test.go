package gin

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/repository"
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/host/alarms"
	"github.com/fabianmerino/sparkplug-go/host/application"
	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/fabianmerino/sparkplug-go/host/auth"
	"github.com/fabianmerino/sparkplug-go/host/auth/authtest"
	"github.com/fabianmerino/sparkplug-go/host/history"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeSparkplug struct {
	ports.Sealed
	sent []string
}

func (f *fakeSparkplug) Connect() error                                 { return nil }
func (f *fakeSparkplug) Disconnect() error                              { return nil }
func (f *fakeSparkplug) HandleNodeBirth(string, string) error           { return nil }
func (f *fakeSparkplug) HandleNodeDeath(string, string) error           { return nil }
func (f *fakeSparkplug) HandleDeviceBirth(string, string, string) error { return nil }
func (f *fakeSparkplug) HandleDeviceDeath(string, string, string) error { return nil }
func (f *fakeSparkplug) HandleMetricUpdate(string, string, string, string, domain.MetricDataType, any) error {
	return nil
}
func (f *fakeSparkplug) SendNodeCommand(g, n string, _ []ports.MetricPayload) error {
	f.sent = append(f.sent, "NCMD "+g+"/"+n)
	return nil
}
func (f *fakeSparkplug) SendDeviceCommand(g, n, d string, _ []ports.MetricPayload) error {
	f.sent = append(f.sent, "DCMD "+g+"/"+n+"/"+d)
	return nil
}
func (f *fakeSparkplug) SendDeviceRebirthCommand(string, string, string) error { return nil }
func (f *fakeSparkplug) SendNodeRebirthCommand(g, n string) error {
	f.sent = append(f.sent, "REBIRTH "+g+"/"+n)
	return nil
}

type apiFixture struct {
	t       *testing.T
	router  *gin.Engine
	auth    *auth.Service
	audit   *audit.MemoryStore
	sp      *fakeSparkplug
	metrics *repository.MemoryMetricRepository
	history *history.Recorder
}

func newAPI(t *testing.T, tweak ...func(*Options)) *apiFixture {
	t.Helper()
	gin.SetMode(gin.TestMode)
	f := &apiFixture{t: t, sp: &fakeSparkplug{}, audit: audit.NewMemoryStore(0), metrics: repository.NewMemoryMetricRepository()}
	nodes, devices := repository.NewMemoryNodeRepository(), repository.NewMemoryDeviceRepository()
	for _, n := range []*domain.Node{
		{ID: "n1", GroupID: "G", NodeID: "E1", Status: domain.NodeStatusOnline},
		{ID: "n2", GroupID: "G", NodeID: "E2", Status: domain.NodeStatusOffline},
		{ID: "n3", GroupID: "H", NodeID: "E3", Status: domain.NodeStatusStale},
	} {
		require.NoError(t, nodes.Save(n))
	}
	require.NoError(t, devices.Save(&domain.Device{ID: "d1", GroupID: "G", NodeID: "E1", DeviceID: "D1", Status: domain.DeviceStatusOnline}))
	for i, name := range []string{"temp", "setpoint", "Pressure", "uptime"} {
		m := domain.NewMetric("G", "E1", "D1", name, domain.MetricDataTypeFloat, float32(i))
		m.ID = name
		if name == "setpoint" {
			m.Writable = true
		}
		if name == "uptime" {
			m.DeviceID = ""
			m.Quality = domain.MetricQualityStale
		}
		require.NoError(t, f.metrics.Save(m))
	}
	app := application.NewApplicationService(nodes, devices, f.metrics, f.sp)
	f.auth = auth.NewService(auth.NewMemoryStore(), auth.Options{Argon2: authtest.CheapArgon2})
	for _, u := range []struct {
		name string
		role auth.Role
	}{{"admin", auth.RoleAdmin}, {"op", auth.RoleOperator}, {"viewer", auth.RoleViewer}} {
		_, err := f.auth.CreateUser(u.name, u.name+"-password", u.role)
		require.NoError(t, err)
	}
	f.history = history.NewRecorder(history.NewMemoryStore(), history.RecorderOptions{FlushInterval: time.Hour})
	opts := Options{
		Commands: application.NewCommandService(app, f.sp, f.audit, true),
		Auth:     f.auth,
		Audit:    f.audit,
		Info:     InfoDTO{Title: "Test Console", Version: "1.2.3"},
		Host:     func() HostDTO { return HostDTO{HostAppID: "HostApp", MQTTConnected: true} },
		History:  f.history,
	}
	for _, tw := range tweak {
		tw(&opts)
	}
	h := NewHandler(app, opts)
	f.router = gin.New()
	h.SetupRoutes(f.router)
	return f
}

type session struct {
	cookie *http.Cookie
	csrf   string
}

func (f *apiFixture) do(method, path, body string, s *session, mod ...func(*http.Request)) *httptest.ResponseRecorder {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if s != nil {
		req.AddCookie(s.cookie)
		if s.csrf != "" {
			req.Header.Set(CSRFHeader, s.csrf)
		}
	}
	for _, m := range mod {
		m(req)
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, req)
	return w
}

func (f *apiFixture) login(user string) *session {
	f.t.Helper()
	w := f.do("POST", "/api/auth/login", `{"username":"`+user+`","password":"`+user+`-password"}`, nil)
	require.Equal(f.t, 200, w.Code, w.Body.String())
	var dto SessionDTO
	require.NoError(f.t, json.Unmarshal(w.Body.Bytes(), &dto))
	var ck *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == SessionCookie {
			ck = c
		}
	}
	require.NotNil(f.t, ck)
	assert.True(f.t, ck.HttpOnly)
	assert.Equal(f.t, http.SameSiteStrictMode, ck.SameSite)
	return &session{cookie: ck, csrf: dto.CSRFToken}
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &v), w.Body.String())
	return v
}

func TestPublicEndpoints(t *testing.T) {
	f := newAPI(t)
	assert.Equal(t, 200, f.do("GET", "/health", "", nil).Code)
	info := decode[InfoDTO](t, f.do("GET", "/api/info", "", nil))
	assert.Equal(t, InfoDTO{Title: "Test Console", Version: "1.2.3", AuthEnabled: true}, info)
	w := f.do("GET", "/api/nodes", "", nil)
	assert.Equal(t, 401, w.Code)
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
}

func TestLoginLogoutAndCSRF(t *testing.T) {
	f := newAPI(t)
	w := f.do("POST", "/api/auth/login", `{"username":"op","password":"wrong"}`, nil)
	assert.Equal(t, 401, w.Code)

	s := f.login("op")
	me := decode[SessionDTO](t, f.do("GET", "/api/auth/me", "", s))
	assert.Equal(t, "op", me.Username)
	assert.Equal(t, "operator", me.Role)
	assert.Equal(t, s.csrf, me.CSRFToken)

	cmd := `{"group_id":"G","node_id":"E1","device_id":"D1","metrics":[{"name":"setpoint","value":5}]}`
	noCSRF := &session{cookie: s.cookie}
	assert.Equal(t, 403, f.do("POST", "/api/devices/command", cmd, noCSRF).Code, "cookie writes need the CSRF token")
	bad := &session{cookie: s.cookie, csrf: "forged"}
	assert.Equal(t, 403, f.do("POST", "/api/devices/command", cmd, bad).Code)
	assert.Equal(t, 200, f.do("POST", "/api/devices/command", cmd, s).Code)
	assert.Equal(t, []string{"DCMD G/E1/D1"}, f.sp.sent)

	assert.Equal(t, 204, f.do("POST", "/api/auth/logout", "", s).Code)
	assert.Equal(t, 401, f.do("GET", "/api/auth/me", "", s).Code)

	entries, _ := f.audit.List(audit.Query{})
	var actions []string
	for _, e := range entries {
		actions = append(actions, e.Action)
	}
	assert.Equal(t, []string{"auth.logout", "command.device", "auth.login", "auth.login_failed"}, actions)
}

func TestRolesAndBasicAuth(t *testing.T) {
	f := newAPI(t)
	basic := func(u, p string) func(*http.Request) { return func(r *http.Request) { r.SetBasicAuth(u, p) } }
	cmd := `{"group_id":"G","node_id":"E1","device_id":"D1","metrics":[{"name":"setpoint","value":5}]}`

	assert.Equal(t, 200, f.do("GET", "/api/metrics", "", nil, basic("viewer", "viewer-password")).Code)
	w := f.do("GET", "/api/metrics", "", nil, basic("viewer", "nope"))
	assert.Equal(t, 401, w.Code)
	assert.NotEmpty(t, w.Header().Get("WWW-Authenticate"))

	assert.Equal(t, 403, f.do("POST", "/api/devices/command", cmd, nil, basic("viewer", "viewer-password")).Code)
	assert.Equal(t, 200, f.do("POST", "/api/devices/command", cmd, nil, basic("op", "op-password")).Code, "Basic auth needs no CSRF")
	assert.Equal(t, 403, f.do("GET", "/api/audit", "", nil, basic("op", "op-password")).Code)
	assert.Equal(t, 200, f.do("GET", "/api/audit", "", nil, basic("admin", "admin-password")).Code)

	ro := `{"group_id":"G","node_id":"E1","device_id":"D1","metrics":[{"name":"temp","value":5}]}`
	w = f.do("POST", "/api/devices/command", ro, nil, basic("op", "op-password"))
	assert.Equal(t, 422, w.Code)
	assert.Contains(t, w.Body.String(), "not writable")

	w = f.do("POST", "/api/nodes/rebirth", `{"group_id":"G","node_id":"E1"}`, nil, basic("op", "op-password"))
	assert.Equal(t, 200, w.Code)
	assert.Contains(t, f.sp.sent, "REBIRTH G/E1")
}

func TestMetricFiltersAndPaging(t *testing.T) {
	f := newAPI(t)
	s := f.login("viewer")
	names := func(w *httptest.ResponseRecorder) []string {
		var out []string
		for _, m := range decode[[]MetricResponseDTO](t, w) {
			out = append(out, m.Name)
		}
		return out
	}
	w := f.do("GET", "/api/metrics", "", s)
	assert.Equal(t, []string{"uptime", "Pressure", "setpoint", "temp"}, names(w), "sorted by device then name")
	assert.Equal(t, "4", w.Header().Get(TotalCountHeader))
	assert.Empty(t, w.Header().Get(NextCursorHeader))

	assert.Equal(t, []string{"uptime"}, names(f.do("GET", "/api/metrics?device=", "", s)), "empty device selects node metrics")
	assert.Equal(t, []string{"Pressure", "setpoint", "temp"}, names(f.do("GET", "/api/metrics?group=G&node=E1&device=D1", "", s)))
	assert.Equal(t, []string{"Pressure"}, names(f.do("GET", "/api/metrics?q=pres", "", s)))
	assert.Equal(t, []string{"setpoint"}, names(f.do("GET", "/api/metrics?writable=true", "", s)))
	assert.Equal(t, []string{"uptime"}, names(f.do("GET", "/api/metrics?quality=stale", "", s)))
	assert.Empty(t, names(f.do("GET", "/api/metrics?group=NOPE", "", s)))

	m := decode[[]MetricResponseDTO](t, f.do("GET", "/api/metrics?writable=true", "", s))[0]
	assert.True(t, m.Writable)
	assert.Equal(t, "GOOD", m.Quality)

	var all []string
	cursor := ""
	for pages := 0; pages < 5; pages++ {
		w := f.do("GET", "/api/metrics?limit=3&cursor="+cursor, "", s)
		require.Equal(t, 200, w.Code)
		all = append(all, names(w)...)
		cursor = w.Header().Get(NextCursorHeader)
		if cursor == "" {
			break
		}
	}
	assert.Equal(t, []string{"uptime", "Pressure", "setpoint", "temp"}, all)
	assert.Equal(t, 400, f.do("GET", "/api/metrics?cursor=!!!", "", s).Code)
	assert.Equal(t, 400, f.do("GET", "/api/metrics?limit=0", "", s).Code)
}

func TestSummaryAndHost(t *testing.T) {
	f := newAPI(t)
	s := f.login("viewer")
	sum := decode[SummaryDTO](t, f.do("GET", "/api/summary", "", s))
	assert.Equal(t, []string{"G", "H"}, sum.Groups)
	assert.Equal(t, StatusCountDTO{Total: 3, Online: 1, Offline: 1, Stale: 1}, sum.Nodes)
	assert.Equal(t, StatusCountDTO{Total: 1, Online: 1}, sum.Devices)
	assert.Equal(t, MetricCountDTO{Total: 4, Good: 3, Stale: 1, Writable: 1}, sum.Metrics)

	host := decode[HostDTO](t, f.do("GET", "/api/host", "", s))
	assert.Equal(t, "HostApp", host.HostAppID)
	assert.Equal(t, "Test Console", host.Title)
	assert.True(t, host.AuthEnabled)
	assert.True(t, host.HistoryEnabled)
}

func TestMetricHistoryEndpoint(t *testing.T) {
	f := newAPI(t)
	s := f.login("viewer")
	now := time.Now()
	for i := 0; i < 3; i++ {
		f.history.Record("temp", history.NewPoint(now.Add(time.Duration(i-3)*time.Second), float64(i)))
	}
	series := decode[history.Series](t, f.do("GET", "/api/metrics/temp/history", "", s))
	assert.Equal(t, 3, series.Total)
	require.Len(t, series.Points, 3)
	assert.Equal(t, 2.0, *series.Points[2].V)

	w := f.do("GET", "/api/metrics/temp/history?format=csv", "", s)
	assert.Equal(t, 200, w.Code)
	assert.True(t, strings.HasPrefix(w.Body.String(), "time,value,text,gap\n"))
	assert.Equal(t, 4, strings.Count(w.Body.String(), "\n"))

	assert.Equal(t, 404, f.do("GET", "/api/metrics/ghost/history", "", s).Code)
	assert.Equal(t, 400, f.do("GET", "/api/metrics/temp/history?from=yesterday", "", s).Code)
	from := now.Format(time.RFC3339)
	to := now.Add(-time.Hour).Format(time.RFC3339)
	assert.Equal(t, 400, f.do("GET", "/api/metrics/temp/history?from="+from+"&to="+to, "", s).Code)
}

func TestUserManagement(t *testing.T) {
	f := newAPI(t)
	admin := f.login("admin")
	w := f.do("POST", "/api/users", `{"username":"newbie","password":"newbie-password","role":"operator"}`, admin)
	require.Equal(t, 201, w.Code, w.Body.String())
	assert.NotContains(t, w.Body.String(), "argon2", "hashes never leave the server")
	assert.Equal(t, 409, f.do("POST", "/api/users", `{"username":"newbie","password":"newbie-password","role":"operator"}`, admin).Code)
	assert.Equal(t, 422, f.do("POST", "/api/users", `{"username":"x2","password":"short","role":"operator"}`, admin).Code)
	assert.Equal(t, 422, f.do("POST", "/api/users", `{"username":"x2","password":"long-enough","role":"root"}`, admin).Code)

	users := decode[[]UserDTO](t, f.do("GET", "/api/users", "", admin))
	assert.Len(t, users, 4)

	n := f.login("newbie")
	assert.Equal(t, 200, f.do("PATCH", "/api/users/newbie", `{"role":"viewer"}`, admin).Code)
	assert.Equal(t, "viewer", decode[SessionDTO](t, f.do("GET", "/api/auth/me", "", n)).Role)
	assert.Equal(t, 409, f.do("PATCH", "/api/users/admin", `{"role":"viewer"}`, admin).Code, "last admin")
	assert.Equal(t, 404, f.do("DELETE", "/api/users/ghost", "", admin).Code)
	assert.Equal(t, 204, f.do("DELETE", "/api/users/newbie", "", admin).Code)
	assert.Equal(t, 401, f.do("GET", "/api/auth/me", "", n).Code, "deleted user's sessions end")

	// Own password change keeps the current browser logged in.
	op := f.login("op")
	w = f.do("POST", "/api/auth/password", `{"current_password":"wrong","new_password":"whatever-1"}`, op)
	assert.Equal(t, 403, w.Code)
	w = f.do("POST", "/api/auth/password", `{"current_password":"op-password","new_password":"brand-new-pass"}`, op)
	require.Equal(t, 200, w.Code)
	assert.Equal(t, 401, f.do("GET", "/api/auth/me", "", op).Code, "old session revoked")
	var fresh *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == SessionCookie {
			fresh = c
		}
	}
	require.NotNil(t, fresh)
	assert.Equal(t, 200, f.do("GET", "/api/auth/me", "", &session{cookie: fresh}).Code)

	entries := decode[[]audit.Entry](t, f.do("GET", "/api/audit?action=user.&limit=10", "", admin))
	assert.NotEmpty(t, entries)
	for _, e := range entries {
		assert.True(t, strings.HasPrefix(e.Action, "user."))
	}
}

func TestAuthDisabledActsAsAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := application.NewApplicationService(repository.NewMemoryNodeRepository(), repository.NewMemoryDeviceRepository(), repository.NewMemoryMetricRepository(), &fakeSparkplug{})
	r := gin.New()
	NewHandler(app).SetupRoutes(r)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/audit", nil))
	assert.Equal(t, 200, w.Code)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/info", nil))
	assert.Contains(t, w.Body.String(), `"auth_enabled":false`)
}

func TestConfigServerProxy(t *testing.T) {
	var gotPath, gotAuth, gotCookie, gotBody string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth, gotCookie = r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("Cookie")
		b, _ := io.ReadAll(r.Body)
		gotBody = string(b)
		if r.URL.Path == "/health" {
			_, _ = io.WriteString(w, `{"ok":true}`)
			return
		}
		if strings.Contains(r.URL.Path, "bad") {
			w.WriteHeader(http.StatusBadRequest)
		}
		_, _ = io.WriteString(w, `{"data":"up"}`)
	}))
	defer up.Close()

	f := newAPI(t, func(o *Options) { o.ConfigServerURL = up.URL })
	admin, viewer := f.login("admin"), f.login("viewer")

	assert.Equal(t, 403, f.do("GET", "/api/config-server/settings", "", viewer).Code, "admin only")

	w := f.do("GET", "/api/config-server/settings?x=1", "", admin)
	assert.Equal(t, 200, w.Code)
	assert.JSONEq(t, `{"data":"up"}`, w.Body.String())
	assert.Equal(t, "/api/config/settings?x=1", gotPath)
	assert.Empty(t, gotAuth)
	assert.Empty(t, gotCookie, "console credentials are not forwarded")

	noCSRF := &session{cookie: admin.cookie}
	assert.Equal(t, 403, f.do("PUT", "/api/config-server/settings/mqtt.qos", `{"value":1}`, noCSRF).Code)
	assert.Equal(t, 200, f.do("PUT", "/api/config-server/settings/mqtt.qos", `{"value":1}`, admin).Code)
	assert.Equal(t, `{"value":1}`, gotBody)
	f.do("POST", "/api/config-server/bad", `{}`, admin)

	entries, _ := f.audit.List(audit.Query{ActionPrefix: audit.ActionConfigChange})
	require.Len(t, entries, 2)
	assert.False(t, entries[0].Success)
	assert.Equal(t, "POST bad", entries[0].Target)
	assert.True(t, entries[1].Success)
	assert.Equal(t, "PUT settings/mqtt.qos", entries[1].Target)
	assert.Equal(t, "admin", entries[1].Username)

	assert.JSONEq(t, `{"configured":true,"reachable":true}`, f.do("GET", "/api/config-server/status", "", admin).Body.String())
	info := decode[InfoDTO](t, f.do("GET", "/api/info", "", nil))
	assert.True(t, info.ConfigServer)
}

func TestConfigServerNotConfigured(t *testing.T) {
	f := newAPI(t)
	admin := f.login("admin")
	assert.JSONEq(t, `{"configured":false,"reachable":false}`, f.do("GET", "/api/config-server/status", "", admin).Body.String())
	assert.Equal(t, 404, f.do("GET", "/api/config-server/settings", "", admin).Code)
}

func TestAlarmsAPI(t *testing.T) {
	var engine *alarms.Engine
	f := newAPI(t, func(o *Options) {
		e, err := alarms.NewEngine(alarms.NewMemoryStore(), alarms.Options{Audit: o.Audit})
		require.NoError(t, err)
		engine = e
		o.Alarms = e
	})
	admin, op, viewer := f.login("admin"), f.login("op"), f.login("viewer")

	rule := `{"name":"hot","enabled":true,"severity":"critical","group_id":"G","node_id":"E1","device_id":"D1","metric":"temp","kind":"threshold","op":">","value":50}`
	assert.Equal(t, 403, f.do("POST", "/api/alarm-rules", rule, op).Code, "rules are admin only")
	assert.Equal(t, 422, f.do("POST", "/api/alarm-rules", `{"name":"x","kind":"threshold","op":"==","group_id":"G","node_id":"E1","metric":"temp","value":1}`, admin).Code)
	w := f.do("POST", "/api/alarm-rules", rule, admin)
	require.Equal(t, 201, w.Code, w.Body.String())
	var created AlarmRuleDTO
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &created))
	require.NotEmpty(t, created.ID)

	assert.Equal(t, 200, f.do("GET", "/api/alarm-rules", "", viewer).Code)
	w = f.do("PUT", "/api/alarm-rules/"+created.ID, strings.Replace(rule, `"hot"`, `"very hot"`, 1), admin)
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.Equal(t, 404, f.do("PUT", "/api/alarm-rules/nope", rule, admin).Code)

	engine.Evaluate(&domain.Metric{GroupID: "G", NodeID: "E1", DeviceID: "D1", Name: "temp", Value: 77.0})
	w = f.do("GET", "/api/alarms/summary", "", viewer)
	assert.JSONEq(t, `{"active":1,"unacked":1,"critical":1}`, w.Body.String())

	w = f.do("GET", "/api/alarms", "", viewer)
	var list []AlarmDTO
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &list))
	require.Len(t, list, 1)
	assert.Equal(t, "very hot", list[0].RuleName)
	assert.Equal(t, 400, f.do("GET", "/api/alarms?state=x", "", viewer).Code)
	assert.Equal(t, 400, f.do("GET", "/api/alarms?limit=0", "", viewer).Code)

	assert.Equal(t, 403, f.do("POST", "/api/alarms/"+list[0].ID+"/ack", "", viewer).Code)
	w = f.do("POST", "/api/alarms/"+list[0].ID+"/ack", "", op)
	require.Equal(t, 200, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), `"acked_by":"op"`)
	assert.Equal(t, 404, f.do("POST", "/api/alarms/nope/ack", "", op).Code)

	assert.Equal(t, 204, f.do("DELETE", "/api/alarm-rules/"+created.ID, "", admin).Code)
	assert.Equal(t, 404, f.do("DELETE", "/api/alarm-rules/"+created.ID, "", admin).Code)

	entries, _ := f.audit.List(audit.Query{ActionPrefix: "alarm."})
	assert.GreaterOrEqual(t, len(entries), 4)
}

func TestAlarmsDisabled(t *testing.T) {
	f := newAPI(t)
	viewer := f.login("viewer")
	for _, p := range []string{"/api/alarms", "/api/alarms/summary", "/api/alarm-rules"} {
		assert.Equal(t, 404, f.do("GET", p, "", viewer).Code, p)
	}
	w := f.do("GET", "/api/info", "", nil)
	assert.Contains(t, w.Body.String(), `"alarms":false`)
}
