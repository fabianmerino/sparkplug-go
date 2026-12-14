package application

import (
	"errors"
	"testing"

	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/repository"
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func commandFixture(t *testing.T, requireWritable bool, extra ...*domain.Metric) (*CommandService, *fakeSparkplug, *audit.MemoryStore) {
	t.Helper()
	metrics := repository.NewMemoryMetricRepository()
	sp := &domain.Metric{ID: "1", GroupID: "G", NodeID: "E1", DeviceID: "D1", Name: "setpoint", DataType: domain.MetricDataTypeInt16, Writable: true}
	ro := &domain.Metric{ID: "2", GroupID: "G", NodeID: "E1", DeviceID: "D1", Name: "temp", DataType: domain.MetricDataTypeFloat}
	other := &domain.Metric{ID: "3", GroupID: "OTHER", NodeID: "E1", DeviceID: "D1", Name: "temp", DataType: domain.MetricDataTypeFloat, Writable: true}
	for _, m := range append([]*domain.Metric{sp, ro, other}, extra...) {
		require.NoError(t, metrics.Save(m))
	}
	fake := &fakeSparkplug{}
	app := NewApplicationService(repository.NewMemoryNodeRepository(), repository.NewMemoryDeviceRepository(), metrics, fake)
	store := audit.NewMemoryStore(0)
	return NewCommandService(app, fake, store, requireWritable), fake, store
}

var op = Actor{Username: "ana", Role: "operator", Source: "rest"}

func TestWriteDeviceMetricsValidatesAndAudits(t *testing.T) {
	svc, fake, store := commandFixture(t, true)

	require.NoError(t, svc.WriteDeviceMetrics(op, "G", "E1", "D1", []ports.MetricPayload{{Name: "setpoint", Value: 42}}))
	require.Len(t, fake.commands, 1)
	assert.Equal(t, "Int16", fake.commands[0][0].DataType, "data type taken from the birth")

	err := svc.WriteDeviceMetrics(op, "G", "E1", "D1", []ports.MetricPayload{{Name: "temp", Value: 1.0}})
	assert.ErrorIs(t, err, ErrInvalidCommand)
	assert.Contains(t, err.Error(), "not writable")
	err = svc.WriteDeviceMetrics(op, "G", "E1", "D1", []ports.MetricPayload{{Name: "ghost", DataType: "Int16", Value: 1}})
	assert.ErrorIs(t, err, ErrInvalidCommand)
	err = svc.WriteDeviceMetrics(op, "G", "E1", "D1", nil)
	assert.ErrorIs(t, err, ErrInvalidCommand)
	err = svc.WriteDeviceMetrics(op, "G", "E1", "", []ports.MetricPayload{{Name: "setpoint", Value: 1}})
	assert.ErrorIs(t, err, ErrInvalidCommand)
	assert.Len(t, fake.commands, 1, "invalid commands are not sent")

	fake.fail = errors.New("broker down")
	err = svc.WriteDeviceMetrics(op, "G", "E1", "D1", []ports.MetricPayload{{Name: "setpoint", Value: 1}})
	assert.EqualError(t, err, "broker down")
	assert.NotErrorIs(t, err, ErrInvalidCommand)

	entries, _ := store.List(audit.Query{})
	require.Len(t, entries, 6)
	assert.Equal(t, audit.ActionDeviceCommand, entries[5].Action)
	assert.True(t, entries[5].Success)
	assert.Equal(t, "ana", entries[5].Username)
	assert.Equal(t, "G/E1/D1", entries[5].Target)
	assert.JSONEq(t, `[{"name":"setpoint","dataType":"Int16","value":42}]`, string(entries[5].Details))
	assert.False(t, entries[0].Success)
	assert.Equal(t, "broker down", entries[0].Error)
}

func TestWriteWithoutRequireWritable(t *testing.T) {
	svc, fake, _ := commandFixture(t, false)
	require.NoError(t, svc.WriteDeviceMetrics(op, "G", "E1", "D1", []ports.MetricPayload{{Name: "temp", Value: 1.5}}))
	err := svc.WriteDeviceMetrics(op, "G", "E1", "D1", []ports.MetricPayload{{Name: "ghost", Value: 1}})
	assert.ErrorIs(t, err, ErrInvalidCommand, "an unknown metric still needs a dataType")
	require.NoError(t, svc.WriteDeviceMetrics(op, "G", "E1", "D1", []ports.MetricPayload{{Name: "ghost", DataType: "Int32", Value: 1}}))
	assert.Len(t, fake.commands, 2)
}

func TestNodeControlIsAlwaysAllowed(t *testing.T) {
	svc, fake, store := commandFixture(t, true)
	require.NoError(t, svc.WriteNodeMetrics(op, "G", "E1", []ports.MetricPayload{{Name: "Node Control/Rebirth", Value: true}}))
	assert.Equal(t, "Boolean", fake.commands[0][0].DataType)
	require.NoError(t, svc.RebirthNode(op, "G", "E1"))
	assert.Equal(t, []string{"G/E1"}, fake.rebirths)
	entries, _ := store.List(audit.Query{ActionPrefix: "rebirth."})
	assert.Len(t, entries, 1)
}

func TestDriverConfigWriteNeedsAdminAndIsAudited(t *testing.T) {
	cfg := &domain.Metric{ID: "9", GroupID: "G", NodeID: "E1", Name: "Drivers/mb/Config", DataType: domain.MetricDataTypeString, Writable: true}
	svc, fake, store := commandFixture(t, true, cfg)
	write := []ports.MetricPayload{{Name: "Drivers/mb/Config", Value: "devices: []\n"}}

	err := svc.WriteNodeMetrics(op, "G", "E1", write)
	assert.ErrorIs(t, err, ErrForbiddenCommand)
	assert.Empty(t, fake.commands)

	admin := Actor{Username: "root", Role: "admin", Source: "rest"}
	err = svc.WriteNodeMetrics(admin, "G", "E1", append(write, ports.MetricPayload{Name: "Node Control/Rebirth", Value: true}))
	assert.ErrorIs(t, err, ErrInvalidCommand, "a configuration is written alone")

	require.NoError(t, svc.WriteNodeMetrics(admin, "G", "E1", write))
	require.Len(t, fake.commands, 1)
	assert.Equal(t, "String", fake.commands[0][0].DataType)

	entries, _ := store.List(audit.Query{ActionPrefix: audit.ActionConfigChange})
	require.Len(t, entries, 3)
	assert.True(t, entries[0].Success)
	assert.Equal(t, "G/E1/mb", entries[0].Target)
	assert.JSONEq(t, `{"driver":"mb","bytes":12,"content":"devices: []\n"}`, string(entries[0].Details))
	assert.False(t, entries[2].Success)
}

func TestDriverOfConfigMetric(t *testing.T) {
	d, ok := DriverOfConfigMetric("Drivers/modbus-1.2.3.4:502/Config")
	assert.True(t, ok)
	assert.Equal(t, "modbus-1.2.3.4:502", d)
	for _, n := range []string{"Drivers//Config", "Drivers/x/Status", "Other/x/Config"} {
		_, ok := DriverOfConfigMetric(n)
		assert.False(t, ok, n)
	}
}
