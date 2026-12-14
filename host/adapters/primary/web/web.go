// Package web serves the web console, a single-page application built from
// the repository's web/ folder into dist/ and embedded in the binary. Build
// with -tags noweb to leave it out.
package web

import (
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/gin-gonic/gin"
)

// Options configures the console routes.
type Options struct {
	Title string
}

// testFS replaces the embedded files in tests.
var testFS fs.FS

func files() (fs.FS, error) {
	if testFS != nil {
		return testFS, nil
	}
	return distFS()
}

// Available reports whether a built console is embedded.
func Available() bool {
	f, err := files()
	if err != nil {
		return false
	}
	_, err = fs.Stat(f, "index.html")
	return err == nil
}

// SecurityHeaders sets conservative headers on every response. The CSP
// allows only same-origin scripts, styles, images, fonts and connections
// (including the WebSocket).
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; "+
			"img-src 'self' data:; font-src 'self' data:; connect-src 'self' ws: wss:; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		c.Next()
	}
}

// SetupRoutes serves the embedded files and falls back to index.html for
// client-side routes. API, WebSocket and health paths are never shadowed.
func SetupRoutes(router *gin.Engine, _ Options) {
	fsys, err := files()
	if err != nil {
		return
	}
	index, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		return
	}
	fileServer := http.FileServer(http.FS(fsys))
	router.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		if p == "/api" || strings.HasPrefix(p, "/api/") || p == "/ws" {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		name := strings.TrimPrefix(path.Clean(p), "/")
		if name != "" && name != "index.html" {
			if st, err := fs.Stat(fsys, name); err == nil && !st.IsDir() {
				if strings.HasPrefix(name, "assets/") {
					// Vite fingerprints these file names.
					c.Header("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					c.Header("Cache-Control", "no-cache")
				}
				fileServer.ServeHTTP(c.Writer, c.Request)
				return
			}
			if path.Ext(name) != "" {
				c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
				return
			}
		}
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, "text/html; charset=utf-8", index)
	})
}
