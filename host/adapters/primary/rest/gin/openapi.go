package gin

import (
	_ "embed"
	"net/http"

	"github.com/gin-gonic/gin"
)

// OpenAPISpec is the OpenAPI 3.1 description of this API. A test fails when
// a registered route is missing from it (or the other way round).
//
//go:embed openapi.yaml
var OpenAPISpec []byte

func (h *Handler) getOpenAPI(c *gin.Context) {
	c.Data(http.StatusOK, "application/yaml; charset=utf-8", OpenAPISpec)
}
