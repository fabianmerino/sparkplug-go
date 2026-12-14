// Package audit records who did what through the Primary Host: commands
// sent to Edge Nodes, logins and user or configuration changes.
package audit

import (
	"encoding/json"
	"strings"
	"sync"
	"time"
)

// Well-known actions.
const (
	ActionNodeCommand   = "command.node"
	ActionDeviceCommand = "command.device"
	ActionNodeRebirth   = "rebirth.node"
	ActionDeviceRebirth = "rebirth.device"
	ActionNodeAdd       = "node.add"
	ActionDeviceAdd     = "device.add"
	ActionLogin         = "auth.login"
	ActionLoginFailed   = "auth.login_failed"
	ActionLogout        = "auth.logout"
	ActionUserCreate    = "user.create"
	ActionUserUpdate    = "user.update"
	ActionUserDelete    = "user.delete"
	ActionConfigChange  = "config.change"
	ActionAlarmRule     = "alarm.rule"
	ActionAlarmAck      = "alarm.ack"
)

// Entry is one audit record.
type Entry struct {
	ID         uint64          `json:"id"`
	Time       time.Time       `json:"time"`
	Username   string          `json:"username"`
	Role       string          `json:"role,omitempty"`
	Source     string          `json:"source,omitempty"` // rest, ws, cli...
	RemoteAddr string          `json:"remote_addr,omitempty"`
	Action     string          `json:"action"`
	Target     string          `json:"target,omitempty"`
	Details    json.RawMessage `json:"details,omitempty"`
	Success    bool            `json:"success"`
	Error      string          `json:"error,omitempty"`
}

// Query selects entries, newest first.
type Query struct {
	// Limit caps the result (default 100, max 1000).
	Limit int
	// Before returns entries with an ID lower than this one (paging).
	Before uint64
	// ActionPrefix keeps entries whose action starts with it ("command.").
	ActionPrefix string
	// Username keeps the entries of one user.
	Username string
}

// Normalize applies defaults and bounds.
func (q Query) Normalize() Query {
	if q.Limit <= 0 {
		q.Limit = 100
	}
	if q.Limit > 1000 {
		q.Limit = 1000
	}
	return q
}

// Match reports whether e passes the filters (not the paging).
func (q Query) Match(e *Entry) bool {
	if q.ActionPrefix != "" && !strings.HasPrefix(e.Action, q.ActionPrefix) {
		return false
	}
	if q.Username != "" && e.Username != q.Username {
		return false
	}
	return true
}

// Store appends and lists entries.
type Store interface {
	// Append assigns e.ID (increasing) and stores it.
	Append(e *Entry) error
	List(q Query) ([]*Entry, error)
}

// MemoryStore keeps the most recent entries in memory.
type MemoryStore struct {
	mu      sync.Mutex
	max     int
	next    uint64
	entries []*Entry
}

// NewMemoryStore keeps at most max entries (default 10000).
func NewMemoryStore(max int) *MemoryStore {
	if max <= 0 {
		max = 10000
	}
	return &MemoryStore{max: max}
}

func (m *MemoryStore) Append(e *Entry) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next++
	e.ID = m.next
	cp := *e
	m.entries = append(m.entries, &cp)
	if len(m.entries) > m.max {
		m.entries = m.entries[len(m.entries)-m.max:]
	}
	return nil
}

func (m *MemoryStore) List(q Query) ([]*Entry, error) {
	q = q.Normalize()
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Entry
	for i := len(m.entries) - 1; i >= 0 && len(out) < q.Limit; i-- {
		e := m.entries[i]
		if q.Before != 0 && e.ID >= q.Before {
			continue
		}
		if q.Match(e) {
			cp := *e
			out = append(out, &cp)
		}
	}
	return out, nil
}
