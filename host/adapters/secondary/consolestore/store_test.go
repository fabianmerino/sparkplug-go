package consolestore

import (
	"path/filepath"
	"testing"

	"github.com/fabianmerino/sparkplug-go/host/alarms/alarmtest"
	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/fabianmerino/sparkplug-go/host/audit/audittest"
	"github.com/fabianmerino/sparkplug-go/host/auth"
	"github.com/fabianmerino/sparkplug-go/host/auth/authtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func open(t *testing.T, max int) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "console.db"), max)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestAuthStoreContract(t *testing.T) { authtest.RunStoreContract(t, open(t, 0)) }

func TestAuditStoreContract(t *testing.T) {
	audittest.RunStoreContract(t, open(t, 0), func() audit.Store { return open(t, 3) })
}

func TestDataSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.db")
	s, err := Open(path, 0)
	require.NoError(t, err)
	require.NoError(t, s.CreateUser(&auth.User{Username: "ana", Role: auth.RoleAdmin}))
	require.NoError(t, s.Append(&audit.Entry{Action: "auth.login"}))
	require.NoError(t, s.Close())

	s, err = Open(path, 0)
	require.NoError(t, err)
	defer s.Close()
	_, err = s.GetUser("ana")
	assert.NoError(t, err)
	e := &audit.Entry{Action: "auth.logout"}
	require.NoError(t, s.Append(e))
	assert.Equal(t, uint64(2), e.ID, "IDs continue after a restart")
}

func TestAlarmStoreContract(t *testing.T) { alarmtest.RunStoreContract(t, open(t, 0)) }
