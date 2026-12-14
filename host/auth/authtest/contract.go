// Package authtest holds the behaviour every auth.Store must have.
package authtest

import (
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CheapArgon2 makes password hashing fast in tests.
var CheapArgon2 = &auth.Argon2Params{Memory: 64, Time: 1, Threads: 1, KeyLen: 16, SaltLen: 8}

// RunStoreContract exercises s, which must be empty.
func RunStoreContract(t *testing.T, s auth.Store) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)

	_, err := s.GetUser("ana")
	assert.ErrorIs(t, err, auth.ErrNotFound)
	require.NoError(t, s.CreateUser(&auth.User{Username: "ana", PasswordHash: "h", Role: auth.RoleAdmin, CreatedAt: now}))
	assert.ErrorIs(t, s.CreateUser(&auth.User{Username: "ana"}), auth.ErrUserExists)
	require.NoError(t, s.CreateUser(&auth.User{Username: "bob", Role: auth.RoleViewer}))

	u, err := s.GetUser("ana")
	require.NoError(t, err)
	assert.Equal(t, auth.RoleAdmin, u.Role)
	assert.True(t, now.Equal(u.CreatedAt))

	u.Role = auth.RoleOperator
	require.NoError(t, s.UpdateUser(u))
	u, _ = s.GetUser("ana")
	assert.Equal(t, auth.RoleOperator, u.Role)
	assert.ErrorIs(t, s.UpdateUser(&auth.User{Username: "nobody"}), auth.ErrNotFound)

	users, err := s.ListUsers()
	require.NoError(t, err)
	assert.Len(t, users, 2)

	require.NoError(t, s.SaveSession("k1", &auth.Session{Username: "ana", ExpiresAt: now.Add(time.Hour)}))
	require.NoError(t, s.SaveSession("k2", &auth.Session{Username: "ana", ExpiresAt: now.Add(-time.Second)}))
	require.NoError(t, s.SaveSession("k3", &auth.Session{Username: "bob", ExpiresAt: now.Add(time.Hour)}))
	sess, err := s.GetSession("k1")
	require.NoError(t, err)
	assert.Equal(t, "ana", sess.Username)

	require.NoError(t, s.PurgeSessions(now))
	_, err = s.GetSession("k2")
	assert.ErrorIs(t, err, auth.ErrNotFound, "expired session purged")

	require.NoError(t, s.DeleteUserSessions("ana"))
	_, err = s.GetSession("k1")
	assert.ErrorIs(t, err, auth.ErrNotFound)
	_, err = s.GetSession("k3")
	assert.NoError(t, err, "other users keep their sessions")

	require.NoError(t, s.DeleteSession("k3"))
	_, err = s.GetSession("k3")
	assert.ErrorIs(t, err, auth.ErrNotFound)

	require.NoError(t, s.DeleteUser("bob"))
	assert.ErrorIs(t, s.DeleteUser("bob"), auth.ErrNotFound)
}
