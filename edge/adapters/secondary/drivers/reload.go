package drivers

import "errors"

// Reload contract shared by the industrial drivers.
//
// ReloadConfig must validate and prepare the new configuration before
// touching the running one. When activation fails the driver restores its
// last valid configuration and returns an error wrapping ErrReloadRejected;
// it keeps working with the previous configuration. When the restoration
// fails too, the driver returns an error wrapping ErrRollbackFailed: it is
// degraded (not polling) until a later reload succeeds.
var (
	// ErrReloadRejected means the new configuration was not applied and the
	// previous one is still active.
	ErrReloadRejected = errors.New("configuration reload rejected; previous configuration kept")
	// ErrRollbackFailed means the new configuration failed and the previous
	// one could not be restored either.
	ErrRollbackFailed = errors.New("configuration reload failed and rollback failed; driver degraded")
)
