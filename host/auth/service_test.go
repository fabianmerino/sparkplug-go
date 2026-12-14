package auth_test

import (
	"strings"
	"testing"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/auth"
	"github.com/fabianmerino/sparkplug-go/host/auth/authtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newService(c *clock) *auth.Service {
	return auth.NewService(auth.NewMemoryStore(), auth.Options{
		SessionTTL: time.Hour, Argon2: authtest.CheapArgon2, Now: c.now, MaxFailures: 3, LockoutWindow: time.Minute,
	})
}

func TestMemoryStoreContract(t *testing.T) { authtest.RunStoreContract(t, auth.NewMemoryStore()) }

func TestPasswordHashing(t *testing.T) {
	h, err := auth.HashPassword("correct horse", auth.DefaultArgon2Params)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$"))
	ok, err := auth.VerifyPassword("correct horse", h)
	require.NoError(t, err)
	assert.True(t, ok)
	ok, _ = auth.VerifyPassword("wrong", h)
	assert.False(t, ok)
	h2, _ := auth.HashPassword("correct horse", auth.DefaultArgon2Params)
	assert.NotEqual(t, h, h2, "salted")
	_, err = auth.VerifyPassword("x", "$2a$10$bcrypt")
	assert.Error(t, err)
}

func TestRoles(t *testing.T) {
	assert.True(t, auth.RoleAdmin.Allows(auth.RoleOperator))
	assert.True(t, auth.RoleOperator.Allows(auth.RoleOperator))
	assert.False(t, auth.RoleViewer.Allows(auth.RoleOperator))
	assert.False(t, auth.Role("root").Allows(auth.RoleViewer))
	r, err := auth.ParseRole(" Operator ")
	require.NoError(t, err)
	assert.Equal(t, auth.RoleOperator, r)
	_, err = auth.ParseRole("root")
	assert.Error(t, err)
}

func TestLoginSessionLifecycle(t *testing.T) {
	c := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	s := newService(c)
	created, err := s.Bootstrap("admin", "s3cret-pass")
	require.NoError(t, err)
	assert.True(t, created)
	created, err = s.Bootstrap("other", "s3cret-pass")
	require.NoError(t, err)
	assert.False(t, created, "bootstrap only on an empty store")

	_, _, err = s.Login("admin", "nope")
	assert.ErrorIs(t, err, auth.ErrInvalidCredentials)
	_, _, err = s.Login("ghost", "nope")
	assert.ErrorIs(t, err, auth.ErrInvalidCredentials)

	token, sess, err := s.Login("admin", "s3cret-pass")
	require.NoError(t, err)
	assert.Equal(t, auth.RoleAdmin, sess.Role)
	assert.NotEmpty(t, sess.CSRFToken)

	got, err := s.Authenticate(token)
	require.NoError(t, err)
	assert.Equal(t, "admin", got.Username)
	_, err = s.Authenticate("forged")
	assert.ErrorIs(t, err, auth.ErrUnauthenticated)

	// Activity slides the expiry; idleness ends the session.
	c.add(50 * time.Minute)
	_, err = s.Authenticate(token)
	require.NoError(t, err)
	c.add(50 * time.Minute)
	_, err = s.Authenticate(token)
	require.NoError(t, err, "still valid: last activity was 50 minutes ago")
	c.add(61 * time.Minute)
	_, err = s.Authenticate(token)
	assert.ErrorIs(t, err, auth.ErrUnauthenticated)

	token, _, err = s.Login("admin", "s3cret-pass")
	require.NoError(t, err)
	require.NoError(t, s.Logout(token))
	_, err = s.Authenticate(token)
	assert.ErrorIs(t, err, auth.ErrUnauthenticated)
}

func TestLockoutAfterRepeatedFailures(t *testing.T) {
	c := &clock{t: time.Now()}
	s := newService(c)
	_, err := s.CreateUser("ana", "good-password", auth.RoleViewer)
	require.NoError(t, err)
	for i := 0; i < 3; i++ {
		_, _, err = s.Login("ana", "bad")
		assert.ErrorIs(t, err, auth.ErrInvalidCredentials)
	}
	_, _, err = s.Login("ana", "good-password")
	assert.ErrorIs(t, err, auth.ErrTooManyAttempts)
	c.add(61 * time.Second)
	_, _, err = s.Login("ana", "good-password")
	assert.NoError(t, err)
}

func TestUserChangesApplyToSessions(t *testing.T) {
	c := &clock{t: time.Now()}
	s := newService(c)
	_, err := s.CreateUser("admin", "admin-pass", auth.RoleAdmin)
	require.NoError(t, err)
	_, err = s.CreateUser("op", "op-password", auth.RoleOperator)
	require.NoError(t, err)
	_, err = s.CreateUser("op", "op-password", auth.RoleOperator)
	assert.ErrorIs(t, err, auth.ErrUserExists)
	_, err = s.CreateUser("x", "op-password", auth.RoleOperator)
	assert.Error(t, err, "username too short")
	_, err = s.CreateUser("short", "1234", auth.RoleOperator)
	assert.Error(t, err, "password too short")

	token, _, err := s.Login("op", "op-password")
	require.NoError(t, err)
	viewer := auth.RoleViewer
	_, err = s.UpdateUser("op", auth.UserUpdate{Role: &viewer})
	require.NoError(t, err)
	sess, err := s.Authenticate(token)
	require.NoError(t, err)
	assert.Equal(t, auth.RoleViewer, sess.Role, "role change applies to open sessions")

	pw := "new-password"
	_, err = s.UpdateUser("op", auth.UserUpdate{Password: &pw})
	require.NoError(t, err)
	_, err = s.Authenticate(token)
	assert.ErrorIs(t, err, auth.ErrUnauthenticated, "password change revokes sessions")

	token, _, err = s.Login("op", pw)
	require.NoError(t, err)
	disabled := true
	_, err = s.UpdateUser("op", auth.UserUpdate{Disabled: &disabled})
	require.NoError(t, err)
	_, err = s.Authenticate(token)
	assert.ErrorIs(t, err, auth.ErrUnauthenticated)
	_, _, err = s.Login("op", pw)
	assert.ErrorIs(t, err, auth.ErrInvalidCredentials, "disabled accounts cannot log in")

	// The last admin is protected.
	_, err = s.UpdateUser("admin", auth.UserUpdate{Role: &viewer})
	assert.ErrorIs(t, err, auth.ErrLastAdmin)
	_, err = s.UpdateUser("admin", auth.UserUpdate{Disabled: &disabled})
	assert.ErrorIs(t, err, auth.ErrLastAdmin)
	assert.ErrorIs(t, s.DeleteUser("admin"), auth.ErrLastAdmin)
	require.NoError(t, s.DeleteUser("op"))
}
