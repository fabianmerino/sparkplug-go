// Package alarms evaluates simple alarm rules against live metrics.
//
// A rule watches one metric. A "threshold" rule compares a number (>, >=, <,
// <=); a "state" rule compares any value for equality (==, !=) or fires when
// the metric quality is not GOOD (bad_quality). When the condition becomes
// true an alarm is raised; it stays open until the condition clears and
// someone acknowledges it.
package alarms

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
)

// Kind of a rule.
type Kind string

const (
	KindThreshold Kind = "threshold"
	KindState     Kind = "state"
)

// Severity of an alarm.
type Severity string

const (
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

// Operators.
const (
	OpGT         = ">"
	OpGE         = ">="
	OpLT         = "<"
	OpLE         = "<="
	OpEQ         = "=="
	OpNE         = "!="
	OpBadQuality = "bad_quality"
)

var (
	// ErrNotFound means the rule or alarm does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalid wraps rule validation failures.
	ErrInvalid = errors.New("invalid rule")
)

// Rule watches one metric.
type Rule struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Enabled  bool     `json:"enabled"`
	Severity Severity `json:"severity"`
	Group    string   `json:"group_id"`
	Node     string   `json:"node_id"`
	Device   string   `json:"device_id"` // empty: a node metric
	Metric   string   `json:"metric"`
	Kind     Kind     `json:"kind"`
	Op       string   `json:"op"`
	// Value is the number (threshold) or the value to compare (state).
	Value     any       `json:"value,omitempty"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Alarm is one occurrence of a rule's condition.
type Alarm struct {
	ID       string   `json:"id"`
	RuleID   string   `json:"rule_id"`
	RuleName string   `json:"rule_name"`
	Severity Severity `json:"severity"`
	// Metric is "group/node[/device]/name".
	Metric       string     `json:"metric"`
	Message      string     `json:"message"`
	Active       bool       `json:"active"` // the condition still holds
	TriggeredAt  time.Time  `json:"triggered_at"`
	ClearedAt    *time.Time `json:"cleared_at,omitempty"`
	TriggerValue any        `json:"trigger_value,omitempty"`
	Value        any        `json:"value,omitempty"` // latest value seen
	Acked        bool       `json:"acked"`
	AckedAt      *time.Time `json:"acked_at,omitempty"`
	AckedBy      string     `json:"acked_by,omitempty"`
}

// Open reports whether the alarm still needs attention: its condition holds
// or nobody acknowledged it yet.
func (a *Alarm) Open() bool { return a.Active || !a.Acked }

// Summary counts open alarms.
type Summary struct {
	Active   int `json:"active"`
	Unacked  int `json:"unacked"`
	Critical int `json:"critical"`
}

// Store persists rules and alarms.
type Store interface {
	ListRules() ([]*Rule, error)
	GetRule(id string) (*Rule, error)
	SaveRule(r *Rule) error
	DeleteRule(id string) error
	// ListAlarms returns alarms newest first. openOnly keeps those that are
	// still active or unacknowledged.
	ListAlarms(openOnly bool, limit int) ([]*Alarm, error)
	GetAlarm(id string) (*Alarm, error)
	// SaveAlarm creates (empty ID: one is assigned) or updates an alarm.
	SaveAlarm(a *Alarm) error
	// PruneAlarms keeps the newest max closed alarms; it returns how many
	// were deleted. Open alarms are never deleted.
	PruneAlarms(max int) (int, error)
}

// Ref builds the "group/node[/device]/name" reference of a metric.
func Ref(group, node, device, name string) string {
	if device == "" {
		return group + "/" + node + "/" + name
	}
	return group + "/" + node + "/" + device + "/" + name
}

// Ref of the rule's metric.
func (r *Rule) Ref() string { return Ref(r.Group, r.Node, r.Device, r.Metric) }

// Validate checks a rule and normalizes its value.
func (r *Rule) Validate() error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
	}
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		return bad("name is required")
	}
	if r.Group == "" || r.Node == "" || r.Metric == "" {
		return bad("group_id, node_id and metric are required")
	}
	switch r.Severity {
	case SeverityWarning, SeverityCritical:
	case "":
		r.Severity = SeverityWarning
	default:
		return bad("severity must be warning or critical")
	}
	switch r.Kind {
	case KindThreshold:
		switch r.Op {
		case OpGT, OpGE, OpLT, OpLE:
		default:
			return bad("threshold operator must be >, >=, < or <=")
		}
		n, ok := number(r.Value)
		if !ok {
			return bad("threshold value must be a number")
		}
		r.Value = n
	case KindState:
		switch r.Op {
		case OpEQ, OpNE:
			if r.Value == nil || r.Value == "" {
				return bad("state value is required")
			}
		case OpBadQuality:
			r.Value = nil
		default:
			return bad("state operator must be ==, != or bad_quality")
		}
	default:
		return bad("kind must be threshold or state")
	}
	return nil
}

// number converts a value to float64 (booleans become 0/1).
func number(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case float32:
		f = float64(n)
	case int:
		f = float64(n)
	case int8:
		f = float64(n)
	case int16:
		f = float64(n)
	case int32:
		f = float64(n)
	case int64:
		f = float64(n)
	case uint:
		f = float64(n)
	case uint8:
		f = float64(n)
	case uint16:
		f = float64(n)
	case uint32:
		f = float64(n)
	case uint64:
		f = float64(n)
	case bool:
		if n {
			f = 1
		}
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

// Violated reports whether the metric breaks the rule. A metric with bad
// quality never violates a threshold or value rule (its value is unknown);
// only bad_quality rules look at the quality.
func (r *Rule) Violated(m *domain.Metric) bool {
	goodQuality := m.Quality == "" || m.Quality == domain.MetricQualityGood
	if r.Kind == KindState && r.Op == OpBadQuality {
		return !goodQuality
	}
	if !goodQuality {
		return false
	}
	switch r.Kind {
	case KindThreshold:
		v, ok := number(m.Value)
		t, _ := number(r.Value)
		if !ok {
			return false
		}
		switch r.Op {
		case OpGT:
			return v > t
		case OpGE:
			return v >= t
		case OpLT:
			return v < t
		case OpLE:
			return v <= t
		}
	case KindState:
		eq := equal(m.Value, r.Value)
		if r.Op == OpEQ {
			return eq
		}
		return !eq
	}
	return false
}

func equal(a, b any) bool {
	if x, ok := number(a); ok {
		if y, ok := number(b); ok {
			return x == y
		}
		if s, ok := b.(string); ok {
			switch strings.ToLower(s) { // "true"/"false" against booleans
			case "true":
				y, _ := number(true)
				return x == y
			case "false":
				return x == 0
			}
		}
	}
	return strings.EqualFold(fmt.Sprint(a), fmt.Sprint(b))
}

// Message describes why a rule fired.
func (r *Rule) Message(v any) string {
	switch {
	case r.Kind == KindState && r.Op == OpBadQuality:
		return "quality is not good"
	case r.Kind == KindThreshold:
		return fmt.Sprintf("value %v %s %v", v, r.Op, r.Value)
	default:
		return fmt.Sprintf("value %v %s %v", v, r.Op, r.Value)
	}
}
