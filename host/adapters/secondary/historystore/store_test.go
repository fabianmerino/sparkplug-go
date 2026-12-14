package historystore

import (
	"path/filepath"
	"testing"

	"github.com/fabianmerino/sparkplug-go/host/history/historytest"
	"github.com/stretchr/testify/require"
)

func TestStoreContract(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "history.db"))
	require.NoError(t, err)
	defer s.Close()
	historytest.RunStoreContract(t, s)
}
