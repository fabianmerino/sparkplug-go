package drivers

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type changes struct {
	mu    sync.Mutex
	paths []string
}

func (c *changes) add(p string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.paths = append(c.paths, p)
}

func (c *changes) get() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.paths...)
}

func startWatcher(t *testing.T, files ...string) *changes {
	t.Helper()
	c := &changes{}
	w, err := NewConfigWatcher(c.add, 50*time.Millisecond)
	require.NoError(t, err)
	for _, f := range files {
		require.NoError(t, w.Watch(f))
	}
	w.Start()
	t.Cleanup(func() { _ = w.Stop() })
	return c
}

func TestConfigWatcher_DebouncesWrites(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.yaml")
	require.NoError(t, os.WriteFile(f, []byte("v1"), 0o600))
	c := startWatcher(t, f)

	for i := 0; i < 5; i++ {
		require.NoError(t, os.WriteFile(f, []byte("v2"), 0o600))
	}
	require.Eventually(t, func() bool { return len(c.get()) == 1 }, 2*time.Second, 10*time.Millisecond)
	time.Sleep(150 * time.Millisecond)
	assert.Equal(t, []string{f}, c.get(), "a burst produces one notification")
}

func TestConfigWatcher_AtomicSaveIsDetectedRepeatedly(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.yaml")
	require.NoError(t, os.WriteFile(f, []byte("v1"), 0o600))
	c := startWatcher(t, f)

	// Editors save by writing a temporary file and renaming it over the
	// original; a watch on the file itself would be lost after the first.
	for i := 1; i <= 3; i++ {
		tmp := filepath.Join(dir, ".a.yaml.swp")
		require.NoError(t, os.WriteFile(tmp, []byte("v"), 0o600))
		require.NoError(t, os.Rename(tmp, f))
		require.Eventually(t, func() bool { return len(c.get()) == i }, 2*time.Second, 10*time.Millisecond,
			"save %d detected", i)
	}
}

func TestConfigWatcher_IgnoresOtherFiles(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.yaml")
	require.NoError(t, os.WriteFile(f, []byte("v1"), 0o600))
	c := startWatcher(t, f)

	require.NoError(t, os.WriteFile(filepath.Join(dir, "other.yaml"), []byte("x"), 0o600))
	time.Sleep(200 * time.Millisecond)
	assert.Empty(t, c.get())
}

func TestConfigWatcher_ConfigMapSymlinkSwap(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.yaml")
	require.NoError(t, os.WriteFile(f, []byte("v1"), 0o600))
	c := startWatcher(t, f)

	require.NoError(t, os.Symlink(".", filepath.Join(dir, "..data_tmp")))
	require.NoError(t, os.Rename(filepath.Join(dir, "..data_tmp"), filepath.Join(dir, "..data")))
	require.Eventually(t, func() bool { return len(c.get()) == 1 }, 2*time.Second, 10*time.Millisecond)
	assert.Equal(t, f, c.get()[0])
}

func TestConfigWatcher_StopDropsPendingAndIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "a.yaml")
	require.NoError(t, os.WriteFile(f, []byte("v1"), 0o600))
	c := &changes{}
	w, err := NewConfigWatcher(c.add, 300*time.Millisecond)
	require.NoError(t, err)
	require.NoError(t, w.Watch(f))
	w.Start()

	require.NoError(t, os.WriteFile(f, []byte("v2"), 0o600))
	time.Sleep(50 * time.Millisecond)
	require.NoError(t, w.Stop())
	require.NoError(t, w.Stop())
	time.Sleep(400 * time.Millisecond)
	assert.Empty(t, c.get())
	assert.Error(t, w.Watch(f))
}
