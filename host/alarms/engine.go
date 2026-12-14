package alarms

import (
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/host/audit"
)

// Options tunes the engine.
type Options struct {
	// Audit records acknowledgements and rule changes; may be nil.
	Audit audit.Store
	// Snapshot returns the current metrics. It is used to evaluate a rule
	// right after it is created or changed (births carry no new data for a
	// value that does not change). May be nil.
	Snapshot func() []*domain.Metric
	// MaxHistory bounds the closed alarms kept (default 5000).
	MaxHistory int
	Now        func() time.Time
}

// Engine evaluates rules on every metric update.
type Engine struct {
	store Store
	opts  Options

	mu     sync.Mutex
	rules  map[string][]*Rule // metric ref -> enabled rules
	all    map[string]*Rule
	active map[string]*Alarm // rule id -> alarm whose condition holds
}

// NewEngine loads rules and open alarms from store.
func NewEngine(store Store, opts Options) (*Engine, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.MaxHistory <= 0 {
		opts.MaxHistory = 5000
	}
	e := &Engine{store: store, opts: opts}
	rules, err := store.ListRules()
	if err != nil {
		return nil, err
	}
	e.index(rules)
	open, err := store.ListAlarms(true, 0)
	if err != nil {
		return nil, err
	}
	e.active = map[string]*Alarm{}
	for _, a := range open {
		if a.Active {
			e.active[a.RuleID] = a
		}
	}
	return e, nil
}

func (e *Engine) index(rules []*Rule) {
	e.all = map[string]*Rule{}
	e.rules = map[string][]*Rule{}
	for _, r := range rules {
		e.all[r.ID] = r
		if r.Enabled {
			e.rules[r.Ref()] = append(e.rules[r.Ref()], r)
		}
	}
}

func (e *Engine) reindex() {
	rules := make([]*Rule, 0, len(e.all))
	for _, r := range e.all {
		rules = append(rules, r)
	}
	e.index(rules)
}

// Evaluate checks a metric update against its rules. It is cheap when no
// rule watches the metric.
func (e *Engine) Evaluate(m *domain.Metric) {
	if m == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.evaluateLocked(m)
}

func (e *Engine) evaluateLocked(m *domain.Metric) {
	for _, r := range e.rules[Ref(m.GroupID, m.NodeID, m.DeviceID, m.Name)] {
		cur := e.active[r.ID]
		if r.Violated(m) {
			if cur != nil {
				cur.Value = m.Value // not persisted on every update
				continue
			}
			a := &Alarm{
				RuleID: r.ID, RuleName: r.Name, Severity: r.Severity, Metric: r.Ref(),
				Message: r.Message(m.Value), Active: true, TriggeredAt: e.opts.Now(),
				TriggerValue: m.Value, Value: m.Value,
			}
			if err := e.store.SaveAlarm(a); err != nil {
				log.Printf("Alarms: saving alarm for rule %s: %v", r.Name, err)
				continue
			}
			e.active[r.ID] = a
			log.Printf("Alarms: %s raised (%s)", r.Name, a.Message)
		} else if cur != nil && (m.Quality == "" || m.Quality == domain.MetricQualityGood || r.Op == OpBadQuality) {
			e.clearLocked(cur, m.Value)
		}
	}
}

func (e *Engine) clearLocked(a *Alarm, value any) {
	now := e.opts.Now()
	a.Active, a.ClearedAt, a.Value = false, &now, value
	if err := e.store.SaveAlarm(a); err != nil {
		log.Printf("Alarms: saving cleared alarm %s: %v", a.ID, err)
	}
	delete(e.active, a.RuleID)
	if a.Acked {
		_, _ = e.store.PruneAlarms(e.opts.MaxHistory)
	}
	log.Printf("Alarms: %s cleared", a.RuleName)
}

// Rules lists every rule.
func (e *Engine) Rules() ([]*Rule, error) { return e.store.ListRules() }

// Alarms lists alarms newest first.
func (e *Engine) Alarms(openOnly bool, limit int) ([]*Alarm, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	list, err := e.store.ListAlarms(openOnly, limit)
	if err != nil {
		return nil, err
	}
	// Show the latest value of active alarms (kept in memory only).
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, a := range list {
		if cur := e.active[a.RuleID]; cur != nil && cur.ID == a.ID {
			list[i] = cloneAlarm(cur)
		}
	}
	return list, nil
}

func cloneAlarm(a *Alarm) *Alarm { c := *a; return &c }

// Summary counts the open alarms.
func (e *Engine) Summary() Summary {
	list, _ := e.store.ListAlarms(true, 0)
	var s Summary
	for _, a := range list {
		if a.Active {
			s.Active++
			if a.Severity == SeverityCritical {
				s.Critical++
			}
		}
		if !a.Acked {
			s.Unacked++
		}
	}
	return s
}

func (e *Engine) record(actor, role, remote, action, target string, details any, err error) {
	if e.opts.Audit == nil {
		return
	}
	entry := &audit.Entry{
		Time: e.opts.Now(), Username: actor, Role: role, Source: "rest", RemoteAddr: remote,
		Action: action, Target: target, Success: err == nil,
	}
	if details != nil {
		entry.Details = mustJSON(details)
	}
	if err != nil {
		entry.Error = err.Error()
	}
	_ = e.opts.Audit.Append(entry)
}

// Who identifies the user behind a change, for the audit log.
type Who struct{ Username, Role, RemoteAddr string }

// Ack acknowledges an alarm.
func (e *Engine) Ack(who Who, id string) (*Alarm, error) {
	e.mu.Lock()
	a, err := e.store.GetAlarm(id)
	if err == nil && a.Acked {
		err = nil // idempotent
	} else if err == nil {
		now := e.opts.Now()
		a.Acked, a.AckedAt, a.AckedBy = true, &now, who.Username
		if cur := e.active[a.RuleID]; cur != nil && cur.ID == a.ID {
			cur.Acked, cur.AckedAt, cur.AckedBy = true, &now, who.Username
			a.Value = cur.Value
		}
		err = e.store.SaveAlarm(a)
		if err == nil && !a.Active {
			_, _ = e.store.PruneAlarms(e.opts.MaxHistory)
		}
	}
	e.mu.Unlock()
	target := id
	if a != nil {
		target = a.RuleName + " (" + a.Metric + ")"
	}
	e.record(who.Username, who.Role, who.RemoteAddr, audit.ActionAlarmAck, target, nil, err)
	return a, err
}

// SaveRule creates (empty ID) or updates a rule and evaluates it against
// the current metrics.
func (e *Engine) SaveRule(who Who, r *Rule) (*Rule, error) {
	if err := r.Validate(); err != nil {
		e.record(who.Username, who.Role, who.RemoteAddr, audit.ActionAlarmRule, r.Name, nil, err)
		return nil, err
	}
	e.mu.Lock()
	now := e.opts.Now()
	action := "update"
	if r.ID == "" {
		r.ID, r.CreatedAt, r.CreatedBy = newID(), now, who.Username
		action = "create"
	} else {
		old, ok := e.all[r.ID]
		if !ok {
			e.mu.Unlock()
			return nil, ErrNotFound
		}
		r.CreatedAt, r.CreatedBy = old.CreatedAt, old.CreatedBy
	}
	r.UpdatedAt = now
	err := e.store.SaveRule(r)
	if err == nil {
		e.all[r.ID] = r
		e.reindex()
		// A changed rule restarts from a clean state.
		if cur := e.active[r.ID]; cur != nil {
			e.clearLocked(cur, cur.Value)
		}
		if r.Enabled && e.opts.Snapshot != nil {
			for _, m := range e.opts.Snapshot() {
				if Ref(m.GroupID, m.NodeID, m.DeviceID, m.Name) == r.Ref() {
					e.evaluateLocked(m)
				}
			}
		}
	}
	e.mu.Unlock()
	e.record(who.Username, who.Role, who.RemoteAddr, audit.ActionAlarmRule, r.Name, map[string]any{"op": action, "rule": r}, err)
	if err != nil {
		return nil, err
	}
	return r, nil
}

// DeleteRule removes a rule; its open alarm is cleared.
func (e *Engine) DeleteRule(who Who, id string) error {
	e.mu.Lock()
	r, ok := e.all[id]
	var err error
	if !ok {
		err = ErrNotFound
	} else if err = e.store.DeleteRule(id); err == nil {
		if cur := e.active[id]; cur != nil {
			e.clearLocked(cur, cur.Value)
		}
		delete(e.all, id)
		e.reindex()
	}
	e.mu.Unlock()
	name := id
	if r != nil {
		name = r.Name
	}
	e.record(who.Username, who.Role, who.RemoteAddr, audit.ActionAlarmRule, name, map[string]any{"op": "delete"}, err)
	return err
}

var idSeq uint64
var idMu sync.Mutex

func newID() string {
	idMu.Lock()
	defer idMu.Unlock()
	idSeq++
	return fmt.Sprintf("%x%04x", time.Now().UnixNano(), idSeq&0xffff)
}
