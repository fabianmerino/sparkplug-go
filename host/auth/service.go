package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Options configures a Service.
type Options struct {
	// SessionTTL is how long a session lives without activity. Each
	// authenticated request extends it. Default 12h.
	SessionTTL time.Duration
	// MaxFailures failed logins within LockoutWindow lock the username for
	// LockoutWindow. Defaults: 5 and 5 minutes.
	MaxFailures   int
	LockoutWindow time.Duration
	// Argon2 overrides the password hashing cost (tests use a cheap one).
	Argon2 *Argon2Params
	// Now overrides the clock (tests).
	Now func() time.Time
}

// Service implements login, sessions and user management.
type Service struct {
	store  Store
	ttl    time.Duration
	params Argon2Params
	now    func() time.Time

	maxFailures int
	window      time.Duration
	mu          sync.Mutex
	failures    map[string][]time.Time

	dummyHash string // verified when the user does not exist (timing)
	usersMu   sync.Mutex
}

// NewService creates a Service over store.
func NewService(store Store, opts Options) *Service {
	s := &Service{
		store:       store,
		ttl:         opts.SessionTTL,
		params:      DefaultArgon2Params,
		now:         opts.Now,
		maxFailures: opts.MaxFailures,
		window:      opts.LockoutWindow,
		failures:    map[string][]time.Time{},
	}
	if s.ttl <= 0 {
		s.ttl = 12 * time.Hour
	}
	if opts.Argon2 != nil {
		s.params = *opts.Argon2
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.maxFailures <= 0 {
		s.maxFailures = 5
	}
	if s.window <= 0 {
		s.window = 5 * time.Minute
	}
	s.dummyHash, _ = HashPassword("dummy-password", s.params)
	return s
}

// SessionTTL returns the idle lifetime of a session.
func (s *Service) SessionTTL() time.Duration { return s.ttl }

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func sessionKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func (s *Service) locked(username string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	cutoff := s.now().Add(-s.window)
	recent := s.failures[username][:0]
	for _, t := range s.failures[username] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	if len(recent) == 0 {
		delete(s.failures, username)
	} else {
		s.failures[username] = recent
	}
	return len(recent) >= s.maxFailures
}

func (s *Service) recordFailure(username string) {
	s.mu.Lock()
	s.failures[username] = append(s.failures[username], s.now())
	s.mu.Unlock()
}

func (s *Service) clearFailures(username string) {
	s.mu.Lock()
	delete(s.failures, username)
	s.mu.Unlock()
}

// CheckPassword verifies a username and password, applying the lockout
// policy. It is used by Login and by HTTP Basic authentication.
func (s *Service) CheckPassword(username, password string) (*User, error) {
	if s.locked(username) {
		return nil, ErrTooManyAttempts
	}
	u, err := s.store.GetUser(username)
	if err != nil {
		if !errors.Is(err, ErrNotFound) {
			return nil, err
		}
		_, _ = VerifyPassword(password, s.dummyHash)
		s.recordFailure(username)
		return nil, ErrInvalidCredentials
	}
	ok, err := VerifyPassword(password, u.PasswordHash)
	if err != nil || !ok || u.Disabled {
		s.recordFailure(username)
		return nil, ErrInvalidCredentials
	}
	s.clearFailures(username)
	return u, nil
}

// Login checks the credentials and opens a session. The returned token is
// the cookie value; only its hash is stored.
func (s *Service) Login(username, password string) (string, *Session, error) {
	u, err := s.CheckPassword(username, password)
	if err != nil {
		return "", nil, err
	}
	token, err := randomToken(32)
	if err != nil {
		return "", nil, err
	}
	csrf, err := randomToken(32)
	if err != nil {
		return "", nil, err
	}
	now := s.now()
	sess := &Session{Username: u.Username, Role: u.Role, CSRFToken: csrf, CreatedAt: now, ExpiresAt: now.Add(s.ttl)}
	if err := s.store.SaveSession(sessionKey(token), sess); err != nil {
		return "", nil, err
	}
	_ = s.store.PurgeSessions(now)
	return token, sess, nil
}

// Authenticate resolves a session token. The session's role is refreshed
// from the user, so a role change or a disabled account applies at once.
// The expiry slides forward once a tenth of the TTL has passed.
func (s *Service) Authenticate(token string) (*Session, error) {
	if token == "" {
		return nil, ErrUnauthenticated
	}
	key := sessionKey(token)
	sess, err := s.store.GetSession(key)
	if err != nil {
		return nil, ErrUnauthenticated
	}
	now := s.now()
	if !now.Before(sess.ExpiresAt) {
		_ = s.store.DeleteSession(key)
		return nil, ErrUnauthenticated
	}
	u, err := s.store.GetUser(sess.Username)
	if err != nil || u.Disabled {
		_ = s.store.DeleteSession(key)
		return nil, ErrUnauthenticated
	}
	changed := sess.Role != u.Role
	sess.Role = u.Role
	if sess.ExpiresAt.Sub(now) < s.ttl-s.ttl/10 {
		sess.ExpiresAt = now.Add(s.ttl)
		changed = true
	}
	if changed {
		_ = s.store.SaveSession(key, sess)
	}
	return sess, nil
}

// Logout ends a session.
func (s *Service) Logout(token string) error {
	if token == "" {
		return nil
	}
	return s.store.DeleteSession(sessionKey(token))
}

// --- User management ---

// HasUsers reports whether any account exists.
func (s *Service) HasUsers() (bool, error) {
	users, err := s.store.ListUsers()
	return len(users) > 0, err
}

// ListUsers returns every user sorted by name.
func (s *Service) ListUsers() ([]*User, error) {
	users, err := s.store.ListUsers()
	if err != nil {
		return nil, err
	}
	sort.Slice(users, func(i, j int) bool { return users[i].Username < users[j].Username })
	return users, nil
}

// GetUser returns one user.
func (s *Service) GetUser(username string) (*User, error) { return s.store.GetUser(username) }

// CreateUser adds an account.
func (s *Service) CreateUser(username, password string, role Role) (*User, error) {
	if err := ValidateUsername(username); err != nil {
		return nil, err
	}
	if err := ValidatePassword(password); err != nil {
		return nil, err
	}
	if _, err := ParseRole(string(role)); err != nil {
		return nil, err
	}
	hash, err := HashPassword(password, s.params)
	if err != nil {
		return nil, err
	}
	now := s.now()
	u := &User{Username: username, PasswordHash: hash, Role: role, CreatedAt: now, UpdatedAt: now}
	s.usersMu.Lock()
	defer s.usersMu.Unlock()
	if err := s.store.CreateUser(u); err != nil {
		return nil, err
	}
	return u, nil
}

// UserUpdate holds the fields to change; nil leaves a field as is.
type UserUpdate struct {
	Password *string
	Role     *Role
	Disabled *bool
}

// UpdateUser changes an account. Changing the password or disabling the
// account revokes its sessions. The last enabled admin cannot be demoted or
// disabled.
func (s *Service) UpdateUser(username string, upd UserUpdate) (*User, error) {
	s.usersMu.Lock()
	defer s.usersMu.Unlock()
	u, err := s.store.GetUser(username)
	if err != nil {
		return nil, err
	}
	revoke := false
	if upd.Password != nil {
		if err := ValidatePassword(*upd.Password); err != nil {
			return nil, err
		}
		hash, err := HashPassword(*upd.Password, s.params)
		if err != nil {
			return nil, err
		}
		u.PasswordHash = hash
		revoke = true
	}
	losesAdmin := false
	if upd.Role != nil {
		if _, err := ParseRole(string(*upd.Role)); err != nil {
			return nil, err
		}
		losesAdmin = u.Role == RoleAdmin && *upd.Role != RoleAdmin
		u.Role = *upd.Role
	}
	if upd.Disabled != nil {
		if *upd.Disabled && !u.Disabled {
			losesAdmin = losesAdmin || u.Role == RoleAdmin
			revoke = true
		}
		u.Disabled = *upd.Disabled
	}
	if losesAdmin {
		if err := s.ensureAnotherAdmin(username); err != nil {
			return nil, err
		}
	}
	u.UpdatedAt = s.now()
	if err := s.store.UpdateUser(u); err != nil {
		return nil, err
	}
	if revoke {
		_ = s.store.DeleteUserSessions(username)
	}
	return u, nil
}

// DeleteUser removes an account and its sessions.
func (s *Service) DeleteUser(username string) error {
	s.usersMu.Lock()
	defer s.usersMu.Unlock()
	u, err := s.store.GetUser(username)
	if err != nil {
		return err
	}
	if u.Role == RoleAdmin && !u.Disabled {
		if err := s.ensureAnotherAdmin(username); err != nil {
			return err
		}
	}
	if err := s.store.DeleteUser(username); err != nil {
		return err
	}
	return s.store.DeleteUserSessions(username)
}

func (s *Service) ensureAnotherAdmin(except string) error {
	users, err := s.store.ListUsers()
	if err != nil {
		return err
	}
	for _, other := range users {
		if other.Username != except && other.Role == RoleAdmin && !other.Disabled {
			return nil
		}
	}
	return ErrLastAdmin
}

// Bootstrap creates an admin account when no user exists yet. It reports
// whether the account was created.
func (s *Service) Bootstrap(username, password string) (bool, error) {
	has, err := s.HasUsers()
	if err != nil || has {
		return false, err
	}
	if _, err := s.CreateUser(username, password, RoleAdmin); err != nil {
		return false, fmt.Errorf("bootstrap admin: %w", err)
	}
	return true, nil
}
