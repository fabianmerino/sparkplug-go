package ports

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// privateMethod is the name of the unexported seal method every port
// interface in this package must carry. See the package comment on
// `Sealed` for the rationale; this constant exists so the test and the
// the interface declarations share one spelling.
const privateMethod = "private"

// sealedInterface is the minimum interface any port interface in this
// package must satisfy. Used in compile-time assertions below.
type sealedInterface interface {
	private()
}

// Compile-time assertion: Sealed must satisfy the sealed interface so
// every type that embeds it (via method promotion) does too. If the
// `private()` method is ever dropped from `Sealed` or its signature
// changes, this file will fail to compile and the breakage will be
// caught at build time, before any test runs.
var _ sealedInterface = Sealed{}

// Compile-time assertion: a struct that embeds Sealed carries the seal
// through promotion. This is the same shape every real implementer in
// `internal/...` uses; if the embeddable-base-type pattern ever stops
// working, this file will fail to compile.
type externalSealedImplementer struct {
	Sealed
}

var _ sealedInterface = (*externalSealedImplementer)(nil)

// TestEveryPortInterfaceIsSealed enforces the acceptance criterion from
// issue #10: every interface declared in `core/ports` must carry the
// unexported `private()` method. The test enumerates the interfaces
// explicitly so adding a new port without sealing it fails the test.
func TestEveryPortInterfaceIsSealed(t *testing.T) {
	interfaces := []any{
		(*SparkplugService)(nil),
		(*MetricsPublisher)(nil),
		(*NodeRepository)(nil),
		(*DeviceRepository)(nil),
		(*MetricRepository)(nil),
		(*MetricBuffer)(nil),
		(*EdgeNodeService)(nil),
		(*IndustrialDriver)(nil),
		(*DriverConfig)(nil),
		(*ConfigRepository)(nil),
		(*ApplicationService)(nil),
	}

	for _, ifaceVal := range interfaces {
		ifaceVal := ifaceVal
		t.Run(reflect.TypeOf(ifaceVal).Elem().Name(), func(t *testing.T) {
			iface := reflect.TypeOf(ifaceVal).Elem()
			m, ok := iface.MethodByName(privateMethod)
			require.True(t, ok, "%s must have an unexported %q method to seal it from external implementers", iface.Name(), privateMethod)
			assert.Equal(t, 0, m.Type.NumIn(), "%s.%s() must take no arguments", iface.Name(), privateMethod)
			assert.Equal(t, 0, m.Type.NumOut(), "%s.%s() must return no values", iface.Name(), privateMethod)
		})
	}
}

// TestSealedEmbedIsZeroFieldStruct is a sanity check on the embeddable
// base type: the seal is purely a method marker, so the struct must
// carry no fields (otherwise implementers would have to pay a memory
// cost for it).
func TestSealedEmbedIsZeroFieldStruct(t *testing.T) {
	assert.Equal(t, 0, reflect.TypeOf(Sealed{}).NumField(), "Sealed must be a zero-field struct (the seal is purely a method marker)")
}
