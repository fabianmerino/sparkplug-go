package consolestore

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/fabianmerino/sparkplug-go/host/alarms"
	"github.com/fabianmerino/sparkplug-go/host/auth"
	bolt "go.etcd.io/bbolt"
)

func (s *Store) ListRules() ([]*alarms.Rule, error) {
	var out []*alarms.Rule
	err := s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(bucketRules).ForEach(func(_, v []byte) error {
			var r alarms.Rule
			if err := json.Unmarshal(v, &r); err != nil {
				return err
			}
			out = append(out, &r)
			return nil
		})
	})
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.Before(out[j].CreatedAt) || (out[i].CreatedAt.Equal(out[j].CreatedAt) && out[i].ID < out[j].ID)
	})
	return out, err
}

func (s *Store) GetRule(id string) (r *alarms.Rule, err error) {
	err = s.db.View(func(tx *bolt.Tx) error {
		r, err = get[alarms.Rule](tx, bucketRules, id)
		return err
	})
	return r, notFound(err)
}

func (s *Store) SaveRule(r *alarms.Rule) error {
	return s.db.Update(func(tx *bolt.Tx) error { return put(tx, bucketRules, r.ID, r) })
}

func (s *Store) DeleteRule(id string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketRules)
		if b.Get([]byte(id)) == nil {
			return alarms.ErrNotFound
		}
		return b.Delete([]byte(id))
	})
}

func (s *Store) ListAlarms(openOnly bool, limit int) ([]*alarms.Alarm, error) {
	var out []*alarms.Alarm
	err := s.db.View(func(tx *bolt.Tx) error {
		c := tx.Bucket(bucketAlarms).Cursor()
		for k, v := c.Last(); k != nil; k, v = c.Prev() {
			var a alarms.Alarm
			if err := json.Unmarshal(v, &a); err != nil {
				return err
			}
			if openOnly && !a.Open() {
				continue
			}
			out = append(out, &a)
			if limit > 0 && len(out) >= limit {
				break
			}
		}
		return nil
	})
	return out, err
}

func (s *Store) GetAlarm(id string) (a *alarms.Alarm, err error) {
	err = s.db.View(func(tx *bolt.Tx) error {
		a, err = get[alarms.Alarm](tx, bucketAlarms, id)
		return err
	})
	return a, notFound(err)
}

func (s *Store) SaveAlarm(a *alarms.Alarm) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		if a.ID == "" {
			seq, err := tx.Bucket(bucketAlarms).NextSequence()
			if err != nil {
				return err
			}
			a.ID = fmt.Sprintf("%016x", seq) // fixed width: byte order = creation order
		}
		return put(tx, bucketAlarms, a.ID, a)
	})
}

func (s *Store) PruneAlarms(max int) (int, error) {
	deleted := 0
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketAlarms)
		var closed [][]byte
		err := b.ForEach(func(k, v []byte) error {
			var a alarms.Alarm
			if err := json.Unmarshal(v, &a); err != nil {
				return err
			}
			if !a.Open() {
				closed = append(closed, append([]byte(nil), k...))
			}
			return nil
		})
		if err != nil || len(closed) <= max {
			return err
		}
		for _, k := range closed[:len(closed)-max] { // keys ascend: oldest first
			if err := b.Delete(k); err != nil {
				return err
			}
			deleted++
		}
		return nil
	})
	return deleted, err
}

// notFound maps the generic bucket lookup error to the alarms one.
func notFound(err error) error {
	if errors.Is(err, auth.ErrNotFound) {
		return alarms.ErrNotFound
	}
	return err
}
