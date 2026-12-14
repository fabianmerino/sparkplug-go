// Package audittest holds the behaviour every audit.Store must have.
package audittest

import (
	"fmt"
	"testing"

	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// RunStoreContract exercises s, which must be empty and keep at least 5
// entries; newBounded must return an empty store bounded to 3 entries.
func RunStoreContract(t *testing.T, s audit.Store, newBounded func() audit.Store) {
	t.Helper()
	list := func(st audit.Store, q audit.Query) []uint64 {
		es, err := st.List(q)
		require.NoError(t, err)
		ids := []uint64{}
		for _, e := range es {
			ids = append(ids, e.ID)
		}
		return ids
	}
	assert.Empty(t, list(s, audit.Query{}))

	actions := []string{"command.device", "auth.login", "command.node", "user.create", "command.device"}
	for i, a := range actions {
		e := &audit.Entry{Action: a, Username: fmt.Sprintf("u%d", i%2), Success: true}
		require.NoError(t, s.Append(e))
		assert.Equal(t, uint64(i+1), e.ID)
	}
	assert.Equal(t, []uint64{5, 4, 3, 2, 1}, list(s, audit.Query{}))
	assert.Equal(t, []uint64{5, 4}, list(s, audit.Query{Limit: 2}))
	assert.Equal(t, []uint64{3, 2}, list(s, audit.Query{Limit: 2, Before: 4}))
	assert.Equal(t, []uint64{5, 3, 1}, list(s, audit.Query{ActionPrefix: "command."}))
	assert.Equal(t, []uint64{4, 2}, list(s, audit.Query{Username: "u1"}))
	assert.Equal(t, []uint64{5, 4, 3, 2, 1}, list(s, audit.Query{Before: 99}))

	b := newBounded()
	for i := 0; i < 5; i++ {
		require.NoError(t, b.Append(&audit.Entry{Action: "x"}))
	}
	assert.Equal(t, []uint64{5, 4, 3}, list(b, audit.Query{}), "only the newest entries are kept")
}
