// Package alarmtest holds the contract every alarms.Store must satisfy.
package alarmtest

import (
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/alarms"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// RunStoreContract exercises a fresh, empty store.
func RunStoreContract(t *testing.T, s alarms.Store) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)

	_, err := s.GetRule("nope")
	assert.ErrorIs(t, err, alarms.ErrNotFound)
	assert.ErrorIs(t, s.DeleteRule("nope"), alarms.ErrNotFound)
	_, err = s.GetAlarm("nope")
	assert.ErrorIs(t, err, alarms.ErrNotFound)

	r := &alarms.Rule{ID: "r1", Name: "hot", Enabled: true, Severity: alarms.SeverityCritical,
		Group: "g", Node: "n", Metric: "temp", Kind: alarms.KindThreshold, Op: ">", Value: 80.0, CreatedAt: now}
	require.NoError(t, s.SaveRule(r))
	got, err := s.GetRule("r1")
	require.NoError(t, err)
	assert.Equal(t, "hot", got.Name)
	assert.EqualValues(t, 80, got.Value)
	rules, err := s.ListRules()
	require.NoError(t, err)
	assert.Len(t, rules, 1)
	require.NoError(t, s.DeleteRule("r1"))
	rules, _ = s.ListRules()
	assert.Empty(t, rules)

	// Alarms: ids are assigned and ordered newest first.
	var ids []string
	for i := 0; i < 5; i++ {
		a := &alarms.Alarm{RuleID: "r", RuleName: "hot", Active: i == 4, TriggeredAt: now}
		require.NoError(t, s.SaveAlarm(a))
		require.NotEmpty(t, a.ID)
		ids = append(ids, a.ID)
	}
	all, err := s.ListAlarms(false, 0)
	require.NoError(t, err)
	require.Len(t, all, 5)
	assert.Equal(t, ids[4], all[0].ID)
	assert.Equal(t, ids[0], all[4].ID)
	limited, _ := s.ListAlarms(false, 2)
	assert.Len(t, limited, 2)

	// Everything but the active one is unacked → still open.
	open, _ := s.ListAlarms(true, 0)
	assert.Len(t, open, 5)
	for _, id := range ids[:3] {
		a, err := s.GetAlarm(id)
		require.NoError(t, err)
		a.Acked = true
		require.NoError(t, s.SaveAlarm(a))
	}
	open, _ = s.ListAlarms(true, 0)
	assert.Len(t, open, 2) // ids[3] (unacked) and ids[4] (active)

	// Pruning keeps the newest closed alarms and never touches open ones.
	n, err := s.PruneAlarms(1)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	all, _ = s.ListAlarms(false, 0)
	require.Len(t, all, 3)
	assert.Equal(t, []string{ids[4], ids[3], ids[2]}, []string{all[0].ID, all[1].ID, all[2].ID})
}
