package gin

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/gin-gonic/gin"
)

// ConfigServerPrefix is where the config server API is exposed:
// /api/config-server/settings -> <config_server.url>/api/config/settings.
const ConfigServerPrefix = "/api/config-server"

// maxConfigBody bounds request bodies forwarded to the config server.
const maxConfigBody = 1 << 20

// configProxy forwards admin requests to the configuration server. The
// server has no authentication of its own, so it should only be reachable
// from the host; the host adds authentication, CSRF protection and audit.
type configProxy struct {
	target *url.URL
	rp     *httputil.ReverseProxy
	client *http.Client
	h      *Handler
}

func newConfigProxy(h *Handler, raw string) (*configProxy, error) {
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("config_server.url must be an http(s) URL")
	}
	p := &configProxy{target: u, client: &http.Client{Timeout: 5 * time.Second}, h: h}
	p.rp = &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			sub := strings.TrimPrefix(r.In.URL.Path, ConfigServerPrefix)
			r.Out.URL.Scheme, r.Out.URL.Host = u.Scheme, u.Host
			r.Out.URL.Path = strings.TrimRight(u.Path, "/") + "/api/config" + sub
			r.Out.URL.RawPath = ""
			r.Out.URL.RawQuery = r.In.URL.RawQuery
			r.Out.Host = u.Host
			// Never leak the console credentials upstream.
			r.Out.Header.Del("Cookie")
			r.Out.Header.Del("Authorization")
			r.Out.Header.Del("X-CSRF-Token")
			r.Out.Header.Del("X-Forwarded-For")
		},
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"error":"config server unreachable"}`)
		},
	}
	return p, nil
}

// status reports whether the config server answers.
func (p *configProxy) status(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.target.String()+"/health", nil)
	resp, err := p.client.Do(req)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"configured": true, "reachable": false, "error": "config server unreachable"})
		return
	}
	defer resp.Body.Close()
	c.JSON(http.StatusOK, gin.H{"configured": true, "reachable": resp.StatusCode == http.StatusOK})
}

func (p *configProxy) forward(c *gin.Context) {
	sub := strings.TrimPrefix(c.Request.URL.Path, ConfigServerPrefix)
	if sub == "/status" {
		p.status(c)
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxConfigBody)
	rec := &statusWriter{w: c.Writer}
	p.rp.ServeHTTP(rec, c.Request)
	if !isSafeMethod(c.Request.Method) {
		var err error
		if rec.status >= 400 {
			err = errors.New(http.StatusText(rec.status))
		}
		p.h.recordAudit(c, actorName(c), audit.ActionConfigChange, c.Request.Method+" "+strings.TrimPrefix(sub, "/"), err)
	}
}

func actorName(c *gin.Context) string {
	if p, ok := PrincipalOf(c); ok {
		return p.Username
	}
	return ""
}

// statusWriter records the status code. It deliberately wraps a plain
// http.ResponseWriter: gin's writer implements the deprecated
// http.CloseNotifier, which httputil.ReverseProxy would call.
type statusWriter struct {
	w      http.ResponseWriter
	status int
}

func (s *statusWriter) Header() http.Header { return s.w.Header() }

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.w.WriteHeader(code)
}

func (s *statusWriter) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.w.Write(b)
}

func (s *statusWriter) Flush() {
	if f, ok := s.w.(http.Flusher); ok {
		f.Flush()
	}
}

var configProxyMethods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete}

func (h *Handler) setupConfigProxy(admin *gin.RouterGroup) {
	if h.opts.ConfigServerURL == "" {
		for _, m := range configProxyMethods {
			admin.Handle(m, "/config-server/*path", func(c *gin.Context) {
				if c.Param("path") == "/status" {
					c.JSON(http.StatusOK, gin.H{"configured": false, "reachable": false})
					return
				}
				errorJSON(c, http.StatusNotFound, "config server is not configured (config_server.url)")
			})
		}
		return
	}
	p, err := newConfigProxy(h, h.opts.ConfigServerURL)
	if err != nil {
		panic(err)
	}
	for _, m := range configProxyMethods {
		admin.Handle(m, "/config-server/*path", p.forward)
	}
}
