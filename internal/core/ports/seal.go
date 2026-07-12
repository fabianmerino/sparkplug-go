// Package ports contains the application's hexagonal ports — the
// interface contracts that adapters satisfy and the application
// layer consumes. The interfaces here are the seam between the
// domain and the outside world: nothing outside this package should
// implement them.
package ports

// Sealed is the type that implementers of port interfaces in this
// package embed to satisfy the seal. Every interface in this
// package declares an unexported `private()` method, and the
// unexported method is the seal: external packages cannot implement
// a port interface, because the unexported method is un-callable
// from outside this package.
//
// Existing implementers embed Sealed to receive the sealed method
// through promotion — no need to write a no-op `private()` method
// in every implementer. New ports that need to be added to a
// sealed interface just declare the new method on the interface;
// the embedded Sealed keeps every existing implementer compiling
// without further change.
//
// Example:
//
//	package storage
//
//	import "github.com/.../core/ports"
//
//	type boltNodeRepositoryAdapter struct {
//		ports.Sealed // satisfies the seal
//		repo *boltRepository
//	}
type Sealed struct{}

// private is the seal. It must be unexported and un-callable from
// outside this package, which is what blocks external packages
// from implementing the sealed interfaces.
func (Sealed) private() {}
