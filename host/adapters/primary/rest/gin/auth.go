package gin

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"time"

	"github.com/fabianmerino/sparkplug-go/host/application"
	"github.com/fabianmerino/sparkplug-go/host/audit"
	"github.com/fabianmerino/sparkplug-go/host/auth"
	"github.com/gin-gonic/gin"
)

const (
	// SessionCookie holds the opaque session token.
	SessionCookie = "sp_session"
	// CSRFHeader must echo the session's CSRF token on unsafe requests
	// authenticated by cookie.
	CSRFHeader = "X-CSRF-Token"

	principalKey = "sparkplug.principal"
)

// Principal is the authenticated caller of a request.
type Principal struct {
	Username  string
	Role      auth.Role
	CSRFToken string
	ExpiresAt time.Time
	viaCookie bool
}

// PrincipalOf returns the caller set by Authenticate.
func PrincipalOf(c *gin.Context) (*Principal, bool) {
	v, ok := c.Get(principalKey)
	if !ok {
		return nil, false
	}
	p, ok := v.(*Principal)
	return p, ok
}

func actorOf(c *gin.Context) application.Actor {
	a := application.Actor{Source: "rest", RemoteAddr: c.ClientIP()}
	if p, ok := PrincipalOf(c); ok {
		a.Username, a.Role = p.Username, string(p.Role)
	}
	return a
}

func isSafeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// Resolve identifies the caller of r without writing a response: a session
// cookie, or HTTP Basic credentials (for scripts). With auth disabled every
// caller is an anonymous admin. It is shared with the WebSocket upgrade.
func Resolve(svc *auth.Service, r *http.Request) (*Principal, error) {
	if svc == nil {
		return &Principal{Username: "anonymous", Role: auth.RoleAdmin}, nil
	}
	if ck, err := r.Cookie(SessionCookie); err == nil && ck.Value != "" {
		sess, err := svc.Authenticate(ck.Value)
		if err != nil {
			return nil, err
		}
		return &Principal{Username: sess.Username, Role: sess.Role, CSRFToken: sess.CSRFToken, ExpiresAt: sess.ExpiresAt, viaCookie: true}, nil
	}
	if user, pass, ok := r.BasicAuth(); ok {
		u, err := svc.CheckPassword(user, pass)
		if err != nil {
			return nil, err
		}
		return &Principal{Username: u.Username, Role: u.Role}, nil
	}
	return nil, auth.ErrUnauthenticated
}

// Authenticate requires a caller and, for cookie sessions, a matching CSRF
// token on unsafe methods.
func (h *Handler) Authenticate(c *gin.Context) {
	p, err := Resolve(h.auth, c.Request)
	if err != nil {
		if errors.Is(err, auth.ErrTooManyAttempts) {
			errorJSON(c, http.StatusTooManyRequests, err.Error())
			return
		}
		if _, _, basic := c.Request.BasicAuth(); basic {
			c.Header("WWW-Authenticate", `Basic realm="sparkplug"`)
		}
		errorJSON(c, http.StatusUnauthorized, "authentication required")
		return
	}
	if p.viaCookie && !isSafeMethod(c.Request.Method) {
		got := c.GetHeader(CSRFHeader)
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(p.CSRFToken)) != 1 {
			errorJSON(c, http.StatusForbidden, "missing or invalid CSRF token")
			return
		}
	}
	c.Set(principalKey, p)
	c.Next()
}

// RequireRole rejects callers below min.
func RequireRole(min auth.Role) gin.HandlerFunc {
	return func(c *gin.Context) {
		p, ok := PrincipalOf(c)
		if !ok || !p.Role.Allows(min) {
			errorJSON(c, http.StatusForbidden, "requires role "+string(min))
			return
		}
		c.Next()
	}
}

func (h *Handler) recordAudit(c *gin.Context, username, action, target string, err error) {
	if h.audit == nil {
		return
	}
	e := &audit.Entry{Username: username, Source: "rest", RemoteAddr: c.ClientIP(), Action: action, Target: target, Success: err == nil}
	if p, ok := PrincipalOf(c); ok {
		e.Role = string(p.Role)
	}
	if err != nil {
		e.Error = err.Error()
	}
	e.Time = nowFunc()
	_ = h.audit.Append(e)
}

func (h *Handler) setSessionCookie(c *gin.Context, token string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     SessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   h.opts.SecureCookie,
		SameSite: http.SameSiteStrictMode,
	})
}

func (h *Handler) getInfo(c *gin.Context) { c.JSON(http.StatusOK, h.opts.Info) }

func (h *Handler) login(c *gin.Context) {
	if h.auth == nil {
		c.JSON(http.StatusOK, SessionDTO{Username: "anonymous", Role: string(auth.RoleAdmin)})
		return
	}
	var req LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errorJSON(c, http.StatusBadRequest, "username and password are required")
		return
	}
	token, sess, err := h.auth.Login(req.Username, req.Password)
	if err != nil {
		h.recordAudit(c, req.Username, audit.ActionLoginFailed, "", err)
		switch {
		case errors.Is(err, auth.ErrTooManyAttempts):
			errorJSON(c, http.StatusTooManyRequests, err.Error())
		case errors.Is(err, auth.ErrInvalidCredentials):
			errorJSON(c, http.StatusUnauthorized, err.Error())
		default:
			errorJSON(c, http.StatusInternalServerError, "login failed")
		}
		return
	}
	h.recordAudit(c, sess.Username, audit.ActionLogin, "", nil)
	h.setSessionCookie(c, token, 0)
	c.JSON(http.StatusOK, SessionDTO{Username: sess.Username, Role: string(sess.Role), CSRFToken: sess.CSRFToken, ExpiresAt: sess.ExpiresAt})
}

// logout ends the cookie session, if any. It needs no CSRF token: the
// cookie is SameSite=Strict and logging out is harmless.
func (h *Handler) logout(c *gin.Context) {
	if h.auth != nil {
		if ck, err := c.Request.Cookie(SessionCookie); err == nil && ck.Value != "" {
			if sess, err := h.auth.Authenticate(ck.Value); err == nil {
				h.recordAudit(c, sess.Username, audit.ActionLogout, "", nil)
			}
			_ = h.auth.Logout(ck.Value)
		}
		h.setSessionCookie(c, "", -1)
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) me(c *gin.Context) {
	p, _ := PrincipalOf(c)
	c.JSON(http.StatusOK, SessionDTO{Username: p.Username, Role: string(p.Role), CSRFToken: p.CSRFToken, ExpiresAt: p.ExpiresAt})
}

func (h *Handler) changePassword(c *gin.Context) {
	if h.auth == nil {
		errorJSON(c, http.StatusNotFound, "authentication is disabled")
		return
	}
	var req PasswordChangeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errorJSON(c, http.StatusBadRequest, err.Error())
		return
	}
	p, _ := PrincipalOf(c)
	if _, err := h.auth.CheckPassword(p.Username, req.CurrentPassword); err != nil {
		errorJSON(c, http.StatusForbidden, "current password is wrong")
		return
	}
	_, err := h.auth.UpdateUser(p.Username, auth.UserUpdate{Password: &req.NewPassword})
	h.recordAudit(c, p.Username, audit.ActionUserUpdate, p.Username, err)
	if err != nil {
		errorJSON(c, http.StatusUnprocessableEntity, err.Error())
		return
	}
	// Every session was revoked: open a fresh one for this browser.
	if p.viaCookie {
		token, sess, err := h.auth.Login(p.Username, req.NewPassword)
		if err == nil {
			h.setSessionCookie(c, token, 0)
			c.JSON(http.StatusOK, SessionDTO{Username: sess.Username, Role: string(sess.Role), CSRFToken: sess.CSRFToken, ExpiresAt: sess.ExpiresAt})
			return
		}
	}
	c.Status(http.StatusNoContent)
}

// --- users (admin) ---

func mapUser(u *auth.User) UserDTO {
	return UserDTO{Username: u.Username, Role: string(u.Role), Disabled: u.Disabled, CreatedAt: u.CreatedAt, UpdatedAt: u.UpdatedAt}
}

func userErrorStatus(err error) int {
	switch {
	case errors.Is(err, auth.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, auth.ErrUserExists), errors.Is(err, auth.ErrLastAdmin):
		return http.StatusConflict
	default:
		return http.StatusUnprocessableEntity
	}
}

func (h *Handler) requireAuthService(c *gin.Context) bool {
	if h.auth == nil {
		errorJSON(c, http.StatusNotFound, "authentication is disabled")
		return false
	}
	return true
}

func (h *Handler) listUsers(c *gin.Context) {
	if !h.requireAuthService(c) {
		return
	}
	users, err := h.auth.ListUsers()
	if err != nil {
		errorJSON(c, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]UserDTO, len(users))
	for i, u := range users {
		out[i] = mapUser(u)
	}
	c.JSON(http.StatusOK, out)
}

func (h *Handler) createUser(c *gin.Context) {
	if !h.requireAuthService(c) {
		return
	}
	var req UserCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errorJSON(c, http.StatusBadRequest, err.Error())
		return
	}
	actor, _ := PrincipalOf(c)
	role, err := auth.ParseRole(req.Role)
	var u *auth.User
	if err == nil {
		u, err = h.auth.CreateUser(req.Username, req.Password, role)
	}
	h.recordAudit(c, actor.Username, audit.ActionUserCreate, req.Username, err)
	if err != nil {
		errorJSON(c, userErrorStatus(err), err.Error())
		return
	}
	c.JSON(http.StatusCreated, mapUser(u))
}

func (h *Handler) updateUser(c *gin.Context) {
	if !h.requireAuthService(c) {
		return
	}
	var req UserUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errorJSON(c, http.StatusBadRequest, err.Error())
		return
	}
	actor, _ := PrincipalOf(c)
	target := c.Param("username")
	upd := auth.UserUpdate{Password: req.Password, Disabled: req.Disabled}
	var err error
	if req.Role != nil {
		var r auth.Role
		if r, err = auth.ParseRole(*req.Role); err == nil {
			upd.Role = &r
		}
	}
	var u *auth.User
	if err == nil {
		u, err = h.auth.UpdateUser(target, upd)
	}
	h.recordAudit(c, actor.Username, audit.ActionUserUpdate, target, err)
	if err != nil {
		errorJSON(c, userErrorStatus(err), err.Error())
		return
	}
	c.JSON(http.StatusOK, mapUser(u))
}

func (h *Handler) deleteUser(c *gin.Context) {
	if !h.requireAuthService(c) {
		return
	}
	actor, _ := PrincipalOf(c)
	target := c.Param("username")
	err := h.auth.DeleteUser(target)
	h.recordAudit(c, actor.Username, audit.ActionUserDelete, target, err)
	if err != nil {
		errorJSON(c, userErrorStatus(err), err.Error())
		return
	}
	c.Status(http.StatusNoContent)
}
