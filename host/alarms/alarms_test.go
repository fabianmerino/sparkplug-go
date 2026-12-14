package alarms_test

import (
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/host/alarms"
	"github.com/fabianmerino/sparkplug-go/host/alarms/alarmtest"
	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMemoryStoreContract(t *testing.T) { alarmtest.RunStoreContract(t, alarms.NewMemoryStore()) }

func metric(name string, v any) *domain.Metric {
	return &domain.Metric{GroupID: "g", NodeID: "n", DeviceID: "d", Name: name, Value: v, Quality: domain.MetricQualityGood}
}

func newEngine(t *testing.T, snap func() []*domain.Metric) (*alarms.Engine, audit.Store) {
	t.Helper()
	au := audit.NewMemoryStore(100)
	e, err := alarms.NewEngine(alarms.NewMemoryStore(), alarms.Options{Audit: au, Snapshot: snap, MaxHistory: 10})
	require.NoError(t, err)
	return e, au
}

var admin = alarms.Who{Username: "ana", Role: "admin"}

func hot() *alarms.Rule {
	return &alarms.Rule{Name: "hot", Enabled: true, Severity: alarms.SeverityCritical,
		Group: "g", Node: "n", Device: "d", Metric: "temp", Kind: alarms.KindThreshold, Op: ">", Value: 80}
}

func TestRuleValidation(t *testing.T) {
	for name, mut := range map[string]func(*alarms.Rule){
		"no name":        func(r *alarms.Rule) { r.Name = " " },
		"no metric":      func(r *alarms.Rule) { r.Metric = "" },
		"bad severity":   func(r *alarms.Rule) { r.Severity = "x" },
		"bad kind":       func(r *alarms.Rule) { r.Kind = "x" },
		"bad op":         func(r *alarms.Rule) { r.Op = "==" },
		"non numeric":    func(r *alarms.Rule) { r.Value = "abc" },
		"state no value": func(r *alarms.Rule) { r.Kind, r.Op, r.Value = alarms.KindState, "==", nil },
	} {
		r := hot()
		mut(r)
		assert.ErrorIs(t, r.Validate(), alarms.ErrInvalid, name)
	}
	r := hot()
	r.Severity = ""
	require.NoError(t, r.Validate())
	assert.Equal(t, alarms.SeverityWarning, r.Severity)
}

func TestThresholdLifecycle(t *testing.T) {
	e, au := newEngine(t, nil)
	r, err := e.SaveRule(admin, hot())
	require.NoError(t, err)
	require.NotEmpty(t, r.ID)

	e.Evaluate(metric("temp", 70.0))
	assert.Equal(t, alarms.Summary{}, e.Summary())

	e.Evaluate(metric("temp", 85.0))
	e.Evaluate(metric("temp", 90.0)) // same alarm, new value
	list, _ := e.Alarms(true, 0)
	require.Len(t, list, 1)
	assert.True(t, list[0].Active)
	assert.EqualValues(t, 85, list[0].TriggerValue)
	assert.EqualValues(t, 90, list[0].Value)
	assert.Equal(t, alarms.Summary{Active: 1, Unacked: 1, Critical: 1}, e.Summary())

	// Acknowledged but still active: stays open.
	_, err = e.Ack(alarms.Who{Username: "bob", Role: "operator"}, list[0].ID)
	require.NoError(t, err)
	assert.Equal(t, alarms.Summary{Active: 1, Critical: 1}, e.Summary())

	// Condition clears: closed because it was already acknowledged.
	e.Evaluate(metric("temp", 60.0))
	open, _ := e.Alarms(true, 0)
	assert.Empty(t, open)
	all, _ := e.Alarms(false, 0)
	require.Len(t, all, 1)
	assert.False(t, all[0].Active)
	assert.NotNil(t, all[0].ClearedAt)
	assert.Equal(t, "bob", all[0].AckedBy)

	// A new excursion raises a new alarm.
	e.Evaluate(metric("temp", 95.0))
	all, _ = e.Alarms(false, 0)
	assert.Len(t, all, 2)

	entries, _ := au.List(audit.Query{})
	actions := map[string]int{}
	for _, en := range entries {
		actions[en.Action]++
	}
	assert.Equal(t, 1, actions[audit.ActionAlarmRule])
	assert.Equal(t, 1, actions[audit.ActionAlarmAck])
}

func TestClearedButUnackedStaysOpen(t *testing.T) {
	e, _ := newEngine(t, nil)
	_, err := e.SaveRule(admin, hot())
	require.NoError(t, err)
	e.Evaluate(metric("temp", 99.0))
	e.Evaluate(metric("temp", 10.0))
	open, _ := e.Alarms(true, 0)
	require.Len(t, open, 1)
	assert.False(t, open[0].Active)
	assert.Equal(t, alarms.Summary{Unacked: 1}, e.Summary())
}

func TestBadQualityDoesNotClearOrRaiseThreshold(t *testing.T) {
	e, _ := newEngine(t, nil)
	_, _ = e.SaveRule(admin, hot())
	bad := metric("temp", 99.0)
	bad.Quality = domain.MetricQualityBad
	e.Evaluate(bad)
	assert.Equal(t, 0, e.Summary().Active)
	e.Evaluate(metric("temp", 99.0))
	e.Evaluate(bad) // unknown value: the alarm stays
	assert.Equal(t, 1, e.Summary().Active)
}

func TestStateRules(t *testing.T) {
	e, _ := newEngine(t, nil)
	_, err := e.SaveRule(admin, &alarms.Rule{Name: "pump off", Enabled: true, Group: "g", Node: "n", Device: "d",
		Metric: "pump", Kind: alarms.KindState, Op: "==", Value: false})
	require.NoError(t, err)
	_, err = e.SaveRule(admin, &alarms.Rule{Name: "stale", Enabled: true, Group: "g", Node: "n", Device: "d",
		Metric: "level", Kind: alarms.KindState, Op: alarms.OpBadQuality})
	require.NoError(t, err)

	e.Evaluate(metric("pump", true))
	assert.Equal(t, 0, e.Summary().Active)
	e.Evaluate(metric("pump", false))
	assert.Equal(t, 1, e.Summary().Active)

	bad := metric("level", 1.0)
	bad.Quality = domain.MetricQualityStale
	e.Evaluate(bad)
	assert.Equal(t, 2, e.Summary().Active)
	e.Evaluate(metric("level", 1.0))
	assert.Equal(t, 1, e.Summary().Active)
}

func TestNewRuleEvaluatesSnapshot(t *testing.T) {
	e, _ := newEngine(t, func() []*domain.Metric { return []*domain.Metric{metric("temp", 99.0)} })
	_, err := e.SaveRule(admin, hot())
	require.NoError(t, err)
	assert.Equal(t, 1, e.Summary().Active)
}

func TestUpdateDisableDelete(t *testing.T) {
	e, _ := newEngine(t, nil)
	r, _ := e.SaveRule(admin, hot())
	e.Evaluate(metric("temp", 99.0))
	require.Equal(t, 1, e.Summary().Active)

	// Disabling clears the active alarm and stops evaluation.
	upd := *r
	upd.Enabled = false
	_, err := e.SaveRule(admin, &upd)
	require.NoError(t, err)
	assert.Equal(t, 0, e.Summary().Active)
	e.Evaluate(metric("temp", 99.0))
	assert.Equal(t, 0, e.Summary().Active)

	missing := hot()
	missing.ID = "zzz"
	_, err = e.SaveRule(admin, missing)
	assert.ErrorIs(t, err, alarms.ErrNotFound)

	require.NoError(t, e.DeleteRule(admin, r.ID))
	assert.ErrorIs(t, e.DeleteRule(admin, r.ID), alarms.ErrNotFound)
	rules, _ := e.Rules()
	assert.Empty(t, rules)
}

func TestAckUnknownAndIdempotent(t *testing.T) {
	e, _ := newEngine(t, nil)
	_, err := e.Ack(admin, "nope")
	assert.ErrorIs(t, err, alarms.ErrNotFound)
	_, _ = e.SaveRule(admin, hot())
	e.Evaluate(metric("temp", 99.0))
	list, _ := e.Alarms(true, 0)
	a1, err := e.Ack(admin, list[0].ID)
	require.NoError(t, err)
	at := *a1.AckedAt
	time.Sleep(2 * time.Millisecond)
	a2, err := e.Ack(alarms.Who{Username: "other"}, list[0].ID)
	require.NoError(t, err)
	assert.Equal(t, at, *a2.AckedAt)
	assert.Equal(t, "ana", a2.AckedBy)
}

func TestRestartKeepsActiveAlarm(t *testing.T) {
	store := alarms.NewMemoryStore()
	e1, _ := alarms.NewEngine(store, alarms.Options{})
	_, _ = e1.SaveRule(admin, hot())
	e1.Evaluate(metric("temp", 99.0))

	e2, err := alarms.NewEngine(store, alarms.Options{})
	require.NoError(t, err)
	e2.Evaluate(metric("temp", 99.0)) // no duplicate
	all, _ := e2.Alarms(false, 0)
	assert.Len(t, all, 1)
	e2.Evaluate(metric("temp", 1.0))
	assert.Equal(t, 0, e2.Summary().Active)
}

func TestHistoryBound(t *testing.T) {
	e, _ := newEngine(t, nil) // MaxHistory 10
	_, _ = e.SaveRule(admin, hot())
	for i := 0; i < 20; i++ {
		e.Evaluate(metric("temp", 99.0))
		list, _ := e.Alarms(true, 0)
		_, err := e.Ack(admin, list[0].ID)
		require.NoError(t, err)
		e.Evaluate(metric("temp", 1.0))
	}
	all, _ := e.Alarms(false, 0)
	assert.Len(t, all, 10)
}
