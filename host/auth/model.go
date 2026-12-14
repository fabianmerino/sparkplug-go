// Package auth holds the users, roles and sessions of the Primary Host web
// console and API: local accounts with argon2id password hashes and
// server-side sessions referenced by an opaque cookie token.
package auth

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Role is the access level of a user. Each role includes the ones below it.
type Role string

const (
	// RoleViewer can read everything but change nothing.
	RoleViewer Role = "viewer"
	// RoleOperator can also send commands (writes, rebirth).
	RoleOperator Role = "operator"
	// RoleAdmin can also manage users, configuration and the audit log.
	RoleAdmin Role = "admin"
)

var roleRank = map[Role]int{RoleViewer: 1, RoleOperator: 2, RoleAdmin: 3}

// ParseRole validates a role name.
func ParseRole(s string) (Role, error) {
	r := Role(strings.ToLower(strings.TrimSpace(s)))
	if _, ok := roleRank[r]; !ok {
		return "", fmt.Errorf("unknown role %q (want viewer, operator or admin)", s)
	}
	return r, nil
}

// Allows reports whether r grants at least the access of min.
func (r Role) Allows(min Role) bool {
	return roleRank[r] > 0 && roleRank[r] >= roleRank[min]
}

// User is a local account.
type User struct {
	Username     string    `json:"username"`
	PasswordHash string    `json:"password_hash"`
	Role         Role      `json:"role"`
	Disabled     bool      `json:"disabled"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// Session is a server-side login session. Only a hash of its token is
// stored, so a copy of the database cannot be used to log in.
type Session struct {
	Username  string    `json:"username"`
	Role      Role      `json:"role"`
	CSRFToken string    `json:"csrf_token"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

var (
	// ErrNotFound is returned by stores for a missing user or session.
	ErrNotFound = errors.New("not found")
	// ErrInvalidCredentials hides whether the user or the password was wrong.
	ErrInvalidCredentials = errors.New("invalid username or password")
	// ErrUnauthenticated means no valid session.
	ErrUnauthenticated = errors.New("not authenticated")
	// ErrTooManyAttempts is returned while a login is locked out.
	ErrTooManyAttempts = errors.New("too many failed login attempts, try again later")
	// ErrUserExists is returned when creating a duplicate user.
	ErrUserExists = errors.New("user already exists")
	// ErrLastAdmin protects the only enabled administrator.
	ErrLastAdmin = errors.New("cannot remove or demote the last enabled admin")
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{1,63}$`)

// ValidateUsername checks the allowed username syntax.
func ValidateUsername(u string) error {
	if !usernameRe.MatchString(u) {
		return errors.New("username must be 2-64 characters: letters, digits, '.', '_', '@' or '-'")
	}
	return nil
}

// MinPasswordLength is the shortest password accepted.
const MinPasswordLength = 8

// ValidatePassword checks the password policy.
func ValidatePassword(p string) error {
	if len([]rune(p)) < MinPasswordLength {
		return fmt.Errorf("password must have at least %d characters", MinPasswordLength)
	}
	if len(p) > 1024 {
		return errors.New("password too long")
	}
	return nil
}

// Store persists users and sessions.
type Store interface {
	GetUser(username string) (*User, error)
	ListUsers() ([]*User, error)
	// CreateUser fails with ErrUserExists if the username is taken.
	CreateUser(u *User) error
	UpdateUser(u *User) error
	DeleteUser(username string) error

	SaveSession(key string, s *Session) error
	GetSession(key string) (*Session, error)
	DeleteSession(key string) error
	// DeleteUserSessions revokes every session of a user.
	DeleteUserSessions(username string) error
	// PurgeSessions removes sessions that expired before now.
	PurgeSessions(now time.Time) error
}
