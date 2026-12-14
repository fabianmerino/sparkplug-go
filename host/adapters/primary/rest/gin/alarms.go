package gin

import (
	"errors"
	"net/http"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/alarms"
	"github.com/gin-gonic/gin"
)

// AlarmService is the engine behind /api/alarms and /api/alarm-rules.
type AlarmService interface {
	Rules() ([]*alarms.Rule, error)
	Alarms(openOnly bool, limit int) ([]*alarms.Alarm, error)
	Summary() alarms.Summary
	Ack(who alarms.Who, id string) (*alarms.Alarm, error)
	SaveRule(who alarms.Who, r *alarms.Rule) (*alarms.Rule, error)
	DeleteRule(who alarms.Who, id string) error
}

var _ AlarmService = (*alarms.Engine)(nil)

// AlarmRuleDTO is a rule as exchanged with the API.
type AlarmRuleDTO struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Enabled   bool      `json:"enabled"`
	Severity  string    `json:"severity"`
	GroupID   string    `json:"group_id"`
	NodeID    string    `json:"node_id"`
	DeviceID  string    `json:"device_id"`
	Metric    string    `json:"metric"`
	Kind      string    `json:"kind"`
	Op        string    `json:"op"`
	Value     any       `json:"value,omitempty"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// AlarmRuleRequest creates or replaces a rule.
type AlarmRuleRequest struct {
	Name     string `json:"name"`
	Enabled  bool   `json:"enabled"`
	Severity string `json:"severity"`
	GroupID  string `json:"group_id"`
	NodeID   string `json:"node_id"`
	DeviceID string `json:"device_id"`
	Metric   string `json:"metric"`
	Kind     string `json:"kind"`
	Op       string `json:"op"`
	Value    any    `json:"value"`
}

// AlarmDTO is one alarm occurrence.
type AlarmDTO struct {
	ID           string     `json:"id"`
	RuleID       string     `json:"rule_id"`
	RuleName     string     `json:"rule_name"`
	Severity     string     `json:"severity"`
	Metric       string     `json:"metric"`
	Message      string     `json:"message"`
	Active       bool       `json:"active"`
	TriggeredAt  time.Time  `json:"triggered_at"`
	ClearedAt    *time.Time `json:"cleared_at,omitempty"`
	TriggerValue any        `json:"trigger_value,omitempty"`
	Value        any        `json:"value,omitempty"`
	Acked        bool       `json:"acked"`
	AckedAt      *time.Time `json:"acked_at,omitempty"`
	AckedBy      string     `json:"acked_by,omitempty"`
}

// AlarmSummaryDTO counts the open alarms.
type AlarmSummaryDTO struct {
	Active   int `json:"active"`
	Unacked  int `json:"unacked"`
	Critical int `json:"critical"`
}

func mapRule(r *alarms.Rule) AlarmRuleDTO {
	return AlarmRuleDTO{ID: r.ID, Name: r.Name, Enabled: r.Enabled, Severity: string(r.Severity),
		GroupID: r.Group, NodeID: r.Node, DeviceID: r.Device, Metric: r.Metric, Kind: string(r.Kind),
		Op: r.Op, Value: r.Value, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

func mapAlarm(a *alarms.Alarm) AlarmDTO {
	return AlarmDTO{ID: a.ID, RuleID: a.RuleID, RuleName: a.RuleName, Severity: string(a.Severity),
		Metric: a.Metric, Message: a.Message, Active: a.Active, TriggeredAt: a.TriggeredAt,
		ClearedAt: a.ClearedAt, TriggerValue: a.TriggerValue, Value: a.Value, Acked: a.Acked,
		AckedAt: a.AckedAt, AckedBy: a.AckedBy}
}

func (r AlarmRuleRequest) rule() *alarms.Rule {
	return &alarms.Rule{Name: r.Name, Enabled: r.Enabled, Severity: alarms.Severity(r.Severity),
		Group: r.GroupID, Node: r.NodeID, Device: r.DeviceID, Metric: r.Metric,
		Kind: alarms.Kind(r.Kind), Op: r.Op, Value: r.Value}
}

func alarmWho(c *gin.Context) alarms.Who {
	a := actorOf(c)
	return alarms.Who{Username: a.Username, Role: a.Role, RemoteAddr: a.RemoteAddr}
}

func alarmStatus(err error) int {
	switch {
	case errors.Is(err, alarms.ErrInvalid):
		return http.StatusUnprocessableEntity
	case errors.Is(err, alarms.ErrNotFound):
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}

// alarmsEnabled answers 404 when the engine is off.
func (h *Handler) alarmsEnabled(c *gin.Context) bool {
	if h.opts.Alarms == nil {
		errorJSON(c, http.StatusNotFound, "alarms are disabled")
		return false
	}
	return true
}

func (h *Handler) listAlarms(c *gin.Context) {
	if !h.alarmsEnabled(c) {
		return
	}
	state := c.DefaultQuery("state", "open")
	if state != "open" && state != "all" {
		errorJSON(c, http.StatusBadRequest, "state must be open or all")
		return
	}
	limit := 200
	if v := c.Query("limit"); v != "" {
		n, ok := parsePositive(v)
		if !ok || n > 1000 {
			errorJSON(c, http.StatusBadRequest, "limit must be between 1 and 1000")
			return
		}
		limit = n
	}
	list, err := h.opts.Alarms.Alarms(state == "open", limit)
	if err != nil {
		errorJSON(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]AlarmDTO, len(list))
	for i, a := range list {
		out[i] = mapAlarm(a)
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) alarmSummary(c *gin.Context) {
	if !h.alarmsEnabled(c) {
		return
	}
	s := h.opts.Alarms.Summary()
	c.JSON(http.StatusOK, AlarmSummaryDTO{Active: s.Active, Unacked: s.Unacked, Critical: s.Critical})
}

func (h *Handler) ackAlarm(c *gin.Context) {
	if !h.alarmsEnabled(c) {
		return
	}
	a, err := h.opts.Alarms.Ack(alarmWho(c), c.Param("alarmID"))
	if err != nil {
		errorJSON(c, alarmStatus(err), err.Error())
		return
	}
	c.JSON(http.StatusOK, mapAlarm(a))
}

func (h *Handler) listAlarmRules(c *gin.Context) {
	if !h.alarmsEnabled(c) {
		return
	}
	rules, err := h.opts.Alarms.Rules()
	if err != nil {
		errorJSON(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]AlarmRuleDTO, len(rules))
	for i, r := range rules {
		out[i] = mapRule(r)
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) saveAlarmRule(c *gin.Context) {
	if !h.alarmsEnabled(c) {
		return
	}
	var req AlarmRuleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errorJSON(c, http.StatusBadRequest, err.Error())
		return
	}
	rule := req.rule()
	rule.ID = c.Param("ruleID") // empty on POST
	r, err := h.opts.Alarms.SaveRule(alarmWho(c), rule)
	if err != nil {
		errorJSON(c, alarmStatus(err), err.Error())
		return
	}
	status := http.StatusOK
	if c.Request.Method == http.MethodPost {
		status = http.StatusCreated
	}
	c.JSON(status, mapRule(r))
}

func (h *Handler) deleteAlarmRule(c *gin.Context) {
	if !h.alarmsEnabled(c) {
		return
	}
	if err := h.opts.Alarms.DeleteRule(alarmWho(c), c.Param("ruleID")); err != nil {
		errorJSON(c, alarmStatus(err), err.Error())
		return
	}
	c.Status(http.StatusNoContent)
}

func parsePositive(s string) (int, bool) {
	n := 0
	if s == "" || len(s) > 6 {
		return 0, false
	}
	for _, ch := range s {
		if ch < '0' || ch > '9' {
			return 0, false
		}
		n = n*10 + int(ch-'0')
	}
	return n, n > 0
}
