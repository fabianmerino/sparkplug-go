package audit_test

import (
	"testing"

	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/fabianmerino/sparkplug-go/host/audit/audittest"
)

func TestMemoryStore(t *testing.T) {
	audittest.RunStoreContract(t, audit.NewMemoryStore(0), func() audit.Store { return audit.NewMemoryStore(3) })
}
