//go:build !windows
// +build !windows

package opcda

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNewOPCDADriver_StubReturnsWindowsOnlyError(t *testing.T) {
	for _, configPath := range []string{"", "relative/path.yaml", "/absolute/path/opcda_config.yaml"} {
		t.Run(configPath, func(t *testing.T) {
			driver, err := NewOPCDADriver(configPath)
			assert.Error(t, err)
			assert.ErrorContains(t, err, "windows")
			assert.Nil(t, driver)
		})
	}
}
