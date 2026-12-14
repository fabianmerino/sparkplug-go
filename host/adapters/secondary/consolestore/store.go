// Package consolestore persists the web console state of the Primary Host
// (users, sessions and the audit log) in its own BBolt file, separate from
// the Sparkplug state database.
package consolestore

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/alarms"
	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/fabianmerino/sparkplug-go/host/auth"
	bolt "go.etcd.io/bbolt"
)

var (
	bucketUsers    = []byte("users")
	bucketSessions = []byte("sessions")
	bucketAudit    = []byte("audit")
	bucketRules    = []byte("alarm_rules")
	bucketAlarms   = []byte("alarms")
)

// Store implements auth.Store and audit.Store on BBolt.
type Store struct {
	db       *bolt.DB
	maxAudit int
}

var (
	_ auth.Store   = (*Store)(nil)
	_ audit.Store  = (*Store)(nil)
	_ alarms.Store = (*Store)(nil)
)

// Open opens (creating if needed) the console database. maxAudit bounds the
// audit log; the oldest entries are dropped beyond it (default 100000).
func Open(path string, maxAudit int) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return nil, err
		}
	}
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: 5 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("open console db %s: %w", path, err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, b := range [][]byte{bucketUsers, bucketSessions, bucketAudit, bucketRules, bucketAlarms} {
			if _, err := tx.CreateBucketIfNotExists(b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	if maxAudit <= 0 {
		maxAudit = 100000
	}
	return &Store{db: db, maxAudit: maxAudit}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func get[T any](tx *bolt.Tx, bucket []byte, key string) (*T, error) {
	data := tx.Bucket(bucket).Get([]byte(key))
	if data == nil {
		return nil, auth.ErrNotFound
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

func put(tx *bolt.Tx, bucket []byte, key string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return tx.Bucket(bucket).Put([]byte(key), data)
}

// --- users ---

func (s *Store) GetUser(username string) (u *auth.User, err error) {
	err = s.db.View(func(tx *bolt.Tx) error {
		u, err = get[auth.User](tx, bucketUsers, username)
		return err
	})
	return u, err
}

func (s *Store) ListUsers() ([]*auth.User, error) {
	var out []*auth.User
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketUsers).ForEach(func(_, v []byte) error {
			var u auth.User
			if err := json.Unmarshal(v, &u); err != nil {
				return err
			}
			out = append(out, &u)
			return nil
		})
	})
	return out, err
}

func (s *Store) CreateUser(u *auth.User) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		if tx.Bucket(bucketUsers).Get([]byte(u.Username)) != nil {
			return auth.ErrUserExists
		}
		return put(tx, bucketUsers, u.Username, u)
	})
}

func (s *Store) UpdateUser(u *auth.User) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		if tx.Bucket(bucketUsers).Get([]byte(u.Username)) == nil {
			return auth.ErrNotFound
		}
		return put(tx, bucketUsers, u.Username, u)
	})
}

func (s *Store) DeleteUser(username string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketUsers)
		if b.Get([]byte(username)) == nil {
			return auth.ErrNotFound
		}
		return b.Delete([]byte(username))
	})
}

// --- sessions ---

func (s *Store) SaveSession(key string, sess *auth.Session) error {
	return s.db.Update(func(tx *bolt.Tx) error { return put(tx, bucketSessions, key, sess) })
}

func (s *Store) GetSession(key string) (sess *auth.Session, err error) {
	err = s.db.View(func(tx *bolt.Tx) error {
		sess, err = get[auth.Session](tx, bucketSessions, key)
		return err
	})
	return sess, err
}

func (s *Store) DeleteSession(key string) error {
	return s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(bucketSessions).Delete([]byte(key)) })
}

func (s *Store) deleteSessionsWhere(match func(*auth.Session) bool) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketSessions)
		var doomed [][]byte
		err := b.ForEach(func(k, v []byte) error {
			var sess auth.Session
			if json.Unmarshal(v, &sess) != nil || match(&sess) {
				doomed = append(doomed, append([]byte(nil), k...))
			}
			return nil
		})
		if err != nil {
			return err
		}
		for _, k := range doomed {
			if err := b.Delete(k); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) DeleteUserSessions(username string) error {
	return s.deleteSessionsWhere(func(sess *auth.Session) bool { return sess.Username == username })
}

func (s *Store) PurgeSessions(now time.Time) error {
	return s.deleteSessionsWhere(func(sess *auth.Session) bool { return !now.Before(sess.ExpiresAt) })
}

// --- audit ---

func itob(v uint64) []byte {
	b := make([]byte, 8)
	binary.BigEndian.PutUint64(b, v)
	return b
}

func (s *Store) Append(e *audit.Entry) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketAudit)
		id, err := b.NextSequence()
		if err != nil {
			return err
		}
		e.ID = id
		data, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if err := b.Put(itob(id), data); err != nil {
			return err
		}
		// Drop the oldest entries beyond the bound. IDs are consecutive and
		// only the oldest are deleted, so the count is last-first+1.
		c := b.Cursor()
		for k, _ := c.First(); k != nil && id-binary.BigEndian.Uint64(k)+1 > uint64(s.maxAudit); k, _ = c.First() {
			if err := b.Delete(k); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) List(q audit.Query) ([]*audit.Entry, error) {
	q = q.Normalize()
	var out []*audit.Entry
	err := s.db.View(func(tx *bolt.Tx) error {
		c := tx.Bucket(bucketAudit).Cursor()
		var k, v []byte
		if q.Before != 0 {
			if sk, _ := c.Seek(itob(q.Before)); sk == nil {
				k, v = c.Last()
			} else {
				k, v = c.Prev()
			}
		} else {
			k, v = c.Last()
		}
		for ; k != nil && len(out) < q.Limit; k, v = c.Prev() {
			var e audit.Entry
			if err := json.Unmarshal(v, &e); err != nil {
				return err
			}
			if q.Match(&e) {
				out = append(out, &e)
			}
		}
		return nil
	})
	return out, err
}
