//go:build !windows
// +build !windows

package opcda

import (
	"errors"

	"github.com/fabianmerino/sparkplug-go/internal/core/ports"
)

func NewOPCDADriver(configPath string) (ports.IndustrialDriver, error) {
	_ = configPath
	return nil, errors.New("opcda driver is only supported on Windows")
}
