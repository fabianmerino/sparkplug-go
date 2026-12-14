package gin

import (
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// TestOpenAPICoversEveryRoute keeps openapi.yaml and the router in sync.
func TestOpenAPICoversEveryRoute(t *testing.T) {
	var spec struct {
		OpenAPI string                    `yaml:"openapi"`
		Paths   map[string]map[string]any `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(OpenAPISpec, &spec))
	assert.Equal(t, "3.1.0", spec.OpenAPI)

	documented := map[string]bool{}
	for path, ops := range spec.Paths {
		for method := range ops {
			documented[strings.ToUpper(method)+" "+path] = true
		}
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	NewHandler(&mockAppService{}).SetupRoutes(r)
	param := regexp.MustCompile(`[:*]([A-Za-z]+)`)
	registered := map[string]bool{}
	for _, rt := range r.Routes() {
		registered[rt.Method+" "+param.ReplaceAllString(rt.Path, "{$1}")] = true
	}

	var missing, stale []string
	for k := range registered {
		if !documented[k] {
			missing = append(missing, k)
		}
	}
	for k := range documented {
		if !registered[k] {
			stale = append(stale, k)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	assert.Empty(t, missing, "routes missing from openapi.yaml")
	assert.Empty(t, stale, "openapi.yaml documents routes that do not exist")
}
