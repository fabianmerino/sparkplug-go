//go:build !windows

package opcda

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewOPCDADriver_StubReturnsWindowsOnlyError(t *testing.T) {
	for _, configPath := range []string{"", "relative/path.yaml", "/absolute/path/opcda_config.yaml"} {
		t.Run(configPath, func(t *testing.T) {
			driver, err := NewOPCDADriver(configPath)
			require.Error(t, err)
			assert.Contains(t, strings.ToLower(err.Error()), "windows")
			assert.Nil(t, driver)
		})
	}
}
