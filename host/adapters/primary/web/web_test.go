package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestSPARouting(t *testing.T) {
	gin.SetMode(gin.TestMode)
	orig := testFS
	testFS = fstest.MapFS{
		"index.html":      {Data: []byte("<html>app</html>")},
		"assets/app-1.js": {Data: []byte("js")},
		"favicon.svg":     {Data: []byte("<svg/>")},
	}
	defer func() { testFS = orig }()

	r := gin.New()
	r.Use(SecurityHeaders())
	r.GET("/api/nodes", func(c *gin.Context) { c.String(200, "api") })
	SetupRoutes(r, Options{})

	get := func(p string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		return w
	}
	w := get("/")
	assert.Equal(t, 200, w.Code)
	assert.Contains(t, w.Body.String(), "app")
	assert.Contains(t, w.Header().Get("Content-Security-Policy"), "default-src 'self'")

	w = get("/nodes/G1/E1")
	assert.Equal(t, 200, w.Code, "client-side route falls back to index.html")
	assert.Contains(t, w.Body.String(), "app")

	w = get("/assets/app-1.js")
	assert.Equal(t, "js", w.Body.String())
	assert.Contains(t, w.Header().Get("Cache-Control"), "immutable")

	assert.Equal(t, 404, get("/assets/missing.js").Code)
	assert.Equal(t, 404, get("/api/unknown").Code, "API paths never get the SPA")
	assert.Equal(t, "api", get("/api/nodes").Body.String())
}
