package lifecycle

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fabianmerino/sparkplug-go/edge/adapters/secondary/drivers"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// remoteSetup creates one driver whose file must contain "valid".
func remoteSetup(t *testing.T, mode RemoteMode) (*Manager, *fakeInventory, *fakeDriver, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "dev.yaml")
	require.NoError(t, os.WriteFile(path, []byte("valid: 1\n"), 0o640))
	d := &fakeDriver{name: "drv", devices: []string{"D1"}, connected: true}
	d.check = func(p string) error {
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !strings.Contains(string(b), "valid") {
			return fmt.Errorf("%w: missing key", drivers.ErrReloadRejected)
		}
		return nil
	}
	inv := &fakeInventory{}
	m := New(inv, []Entry{{ConfigPath: path, Driver: d}})
	m.SetRemoteMode(mode)
	require.NoError(t, m.Apply())
	return m, inv, d, path
}

func TestParseRemoteMode(t *testing.T) {
	for in, want := range map[string]RemoteMode{"": RemoteOff, "off": RemoteOff, "READ": RemoteRead, " write ": RemoteWrite} {
		got, err := ParseRemoteMode(in)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	}
	_, err := ParseRemoteMode("yes")
	assert.Error(t, err)
}

func TestRemote_OffPublishesNoConfig(t *testing.T) {
	_, inv, _, _ := remoteSetup(t, RemoteOff)
	assert.NotContains(t, inv.node, "Drivers/drv/Config")
}

func TestRemote_ReadPublishesFileReadOnly(t *testing.T) {
	m, inv, _, _ := remoteSetup(t, RemoteRead)
	assert.Equal(t, "valid: 1\n", inv.node["Drivers/drv/Config"])
	assert.Len(t, inv.node["Drivers/drv/ConfigHash"], 12)
	assert.Equal(t, int64(0), inv.node["Drivers/drv/ConfigRevision"])

	handled, err := m.HandleNodeCommand("Drivers/drv/Config", "valid: 2\n")
	assert.True(t, handled)
	assert.ErrorIs(t, err, ErrRemoteDisabled)
}

func TestRemote_WriteAppliesValidFile(t *testing.T) {
	m, inv, d, path := remoteSetup(t, RemoteWrite)
	before := inv.node["Drivers/drv/ConfigHash"]

	handled, err := m.HandleNodeCommand("Drivers/drv/Config", "valid: 2\n")
	require.True(t, handled)
	require.NoError(t, err)

	b, _ := os.ReadFile(path)
	assert.Equal(t, "valid: 2\n", string(b))
	if runtime.GOOS != "windows" { // Windows has no Unix permission bits
		fi, _ := os.Stat(path)
		assert.Equal(t, os.FileMode(0o640), fi.Mode().Perm(), "file mode kept")
	}
	assert.Equal(t, "valid: 2\n", inv.node["Drivers/drv/Config"])
	assert.NotEqual(t, before, inv.node["Drivers/drv/ConfigHash"])
	assert.Equal(t, int64(1), inv.node["Drivers/drv/ConfigRevision"])
	assert.Equal(t, "applied", inv.node["Drivers/drv/ConfigResult"])
	assert.Equal(t, 1, d.reloads)

	// The watcher event caused by our own write is skipped.
	m.Reload(path)
	assert.Equal(t, 1, d.reloads)
}

func TestRemote_WriteRejectedRestoresFile(t *testing.T) {
	m, inv, _, path := remoteSetup(t, RemoteWrite)
	before := inv.node["Drivers/drv/ConfigHash"]

	_, err := m.HandleNodeCommand("Drivers/drv/Config", "broken: true\n")
	require.Error(t, err)

	b, _ := os.ReadFile(path)
	assert.Equal(t, "valid: 1\n", string(b), "previous file restored")
	assert.Equal(t, before, inv.node["Drivers/drv/ConfigHash"])
	assert.Equal(t, int64(1), inv.node["Drivers/drv/ConfigRevision"])
	assert.Contains(t, inv.node["Drivers/drv/ConfigResult"], "rejected: ")
	assert.Contains(t, inv.node["Drivers/drv/ConfigResult"], "missing key")
	// The driver still runs its previous configuration: healthy.
	assert.Equal(t, "", inv.node["Drivers/drv/LastError"])
	assert.Equal(t, "RUNNING", inv.node["Drivers/drv/Status"])
}

func TestRemote_RejectsBadInput(t *testing.T) {
	m, inv, d, _ := remoteSetup(t, RemoteWrite)

	_, err := m.HandleNodeCommand("Drivers/drv/Config", 42)
	assert.Error(t, err)
	_, err = m.HandleNodeCommand("Drivers/nope/Config", "valid")
	assert.ErrorIs(t, err, ErrUnknownDriver)
	_, err = m.HandleNodeCommand("Drivers/drv/Config", "  \n")
	assert.Error(t, err)
	_, err = m.HandleNodeCommand("Drivers/drv/Config", strings.Repeat("valid", MaxRemoteConfig))
	assert.ErrorContains(t, err, "too large")
	assert.Equal(t, 0, d.reloads)
	assert.Equal(t, int64(2), inv.node["Drivers/drv/ConfigRevision"])

	handled, err := m.HandleNodeCommand("Some/Other", true)
	assert.False(t, handled)
	assert.NoError(t, err)
}

func TestRemote_FileEditRetriedAfterFailure(t *testing.T) {
	m, inv, d, path := remoteSetup(t, RemoteRead)
	require.NoError(t, os.WriteFile(path, []byte("oops\n"), 0o640))
	m.Reload(path)
	assert.Contains(t, inv.node["Drivers/drv/ConfigResult"], "rejected")
	assert.NotEmpty(t, inv.node["Drivers/drv/LastError"])
	// Reverting the file to the running content reloads it, clearing the error.
	require.NoError(t, os.WriteFile(path, []byte("valid: 1\n"), 0o640))
	m.Reload(path)
	assert.Equal(t, 2, d.reloads)
	assert.Equal(t, "", inv.node["Drivers/drv/LastError"])
	assert.Equal(t, "applied", inv.node["Drivers/drv/ConfigResult"])
}
