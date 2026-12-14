package dnp3

import (
	"testing"

	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCounterDataType(t *testing.T) {
	assert.Equal(t, "UInt32", counterDataType(DNP3Point{Scale: 1}))
	assert.Equal(t, "Double", counterDataType(DNP3Point{Scale: 0.001}), "a scaled count is fractional")
	assert.Equal(t, "Double", counterDataType(DNP3Point{Scale: 1, Offset: 0.5}))
	assert.Equal(t, "Float", counterDataType(DNP3Point{Scale: 0.001, DataType: "Float"}), "explicit type wins")
}

// The type declared in the birth is the type the data is published with.
func TestScaledCounterDeclaredAsDouble(t *testing.T) {
	cfg, devices, err := LoadDNP3Config("../../../../config/dnp3_devices.yaml")
	require.NoError(t, err)
	require.NotEmpty(t, devices)

	declared := map[string]domain.MetricDataType{}
	for _, m := range devices[0].Metrics {
		declared[m.Name] = m.DataType
	}
	counter := cfg.Outstations[0].Points.Counters[0]
	require.Equal(t, "energy_import", counter.Name)
	assert.Equal(t, domain.MetricDataTypeDouble, declared["energy_import"])
	assert.Equal(t, domain.ParseMetricDataType(counterDataType(counter)), declared["energy_import"])
}
