package alarms

import (
	"fmt"
	"sort"
	"sync"
)

// MemoryStore keeps rules and alarms in memory (tests, storage.type=memory).
type MemoryStore struct {
	mu     sync.Mutex
	rules  map[string]*Rule
	alarms map[string]*Alarm
	seq    uint64
}

// NewMemoryStore creates an empty store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{rules: map[string]*Rule{}, alarms: map[string]*Alarm{}}
}

var _ Store = (*MemoryStore)(nil)

func (m *MemoryStore) ListRules() ([]*Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Rule, 0, len(m.rules))
	for _, r := range m.rules {
		c := *r
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.Before(out[j].CreatedAt) || (out[i].CreatedAt.Equal(out[j].CreatedAt) && out[i].ID < out[j].ID)
	})
	return out, nil
}

func (m *MemoryStore) GetRule(id string) (*Rule, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rules[id]
	if !ok {
		return nil, ErrNotFound
	}
	c := *r
	return &c, nil
}

func (m *MemoryStore) SaveRule(r *Rule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := *r
	m.rules[r.ID] = &c
	return nil
}

func (m *MemoryStore) DeleteRule(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.rules[id]; !ok {
		return ErrNotFound
	}
	delete(m.rules, id)
	return nil
}

func (m *MemoryStore) ListAlarms(openOnly bool, limit int) ([]*Alarm, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*Alarm
	for _, a := range m.alarms {
		if openOnly && !a.Open() {
			continue
		}
		c := *a
		out = append(out, &c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) GetAlarm(id string) (*Alarm, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.alarms[id]
	if !ok {
		return nil, ErrNotFound
	}
	c := *a
	return &c, nil
}

// alarm ids sort by creation: zero-padded sequence.
func (m *MemoryStore) SaveAlarm(a *Alarm) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.ID == "" {
		m.seq++
		a.ID = fmt.Sprintf("%016d", m.seq)
	}
	c := *a
	m.alarms[a.ID] = &c
	return nil
}

func (m *MemoryStore) PruneAlarms(max int) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var closed []string
	for id, a := range m.alarms {
		if !a.Open() {
			closed = append(closed, id)
		}
	}
	if len(closed) <= max {
		return 0, nil
	}
	sort.Strings(closed)
	n := len(closed) - max
	for _, id := range closed[:n] {
		delete(m.alarms, id)
	}
	return n, nil
}
