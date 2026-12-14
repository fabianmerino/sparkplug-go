package application

import (
	"errors"
	"testing"

	"github.com/fabianmerino/sparkplug-go/core/adapters/secondary/repository"
	"github.com/fabianmerino/sparkplug-go/core/domain"
	"github.com/fabianmerino/sparkplug-go/core/ports"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSparkplug records the commands the use cases send.
type fakeSparkplug struct {
	ports.Sealed
	rebirths []string
	commands [][]ports.MetricPayload
	fail     error
}

func (f *fakeSparkplug) Connect() error                       { return nil }
func (f *fakeSparkplug) Disconnect() error                    { return nil }
func (f *fakeSparkplug) HandleNodeBirth(string, string) error { return nil }
func (f *fakeSparkplug) HandleNodeDeath(string, string) error { return nil }
func (f *fakeSparkplug) HandleDeviceBirth(string, string, string) error {
	return nil
}
func (f *fakeSparkplug) HandleDeviceDeath(string, string, string) error { return nil }
func (f *fakeSparkplug) HandleMetricUpdate(string, string, string, string, domain.MetricDataType, any) error {
	return nil
}
func (f *fakeSparkplug) SendNodeCommand(_, _ string, m []ports.MetricPayload) error {
	f.commands = append(f.commands, m)
	return f.fail
}
func (f *fakeSparkplug) SendDeviceCommand(_, _, _ string, m []ports.MetricPayload) error {
	f.commands = append(f.commands, m)
	return f.fail
}
func (f *fakeSparkplug) SendDeviceRebirthCommand(g, n, d string) error {
	f.rebirths = append(f.rebirths, g+"/"+n+"/"+d)
	return f.fail
}
func (f *fakeSparkplug) SendNodeRebirthCommand(g, n string) error {
	f.rebirths = append(f.rebirths, g+"/"+n)
	return f.fail
}

func TestAddNodeAndDeviceRequestRebirth(t *testing.T) {
	nodes := repository.NewMemoryNodeRepository()
	devices := repository.NewMemoryDeviceRepository()
	sp := &fakeSparkplug{}
	svc := NewApplicationService(nodes, devices, repository.NewMemoryMetricRepository(), sp)

	n, err := svc.AddNode("G", "E1")
	require.NoError(t, err)
	again, err := svc.AddNode("G", "E1")
	require.NoError(t, err)
	assert.Equal(t, n.ID, again.ID, "an existing node is reused")

	d, err := svc.AddDevice("G", "E1", "D1")
	require.NoError(t, err)
	assert.Equal(t, "D1", d.DeviceID)
	assert.Equal(t, []string{"G/E1", "G/E1", "G/E1/D1"}, sp.rebirths)

	all, _ := svc.GetDevicesByNodeID("E1")
	assert.Len(t, all, 1)

	sp.fail = errors.New("offline")
	_, err = svc.AddNode("G", "E2")
	assert.Error(t, err)
}
