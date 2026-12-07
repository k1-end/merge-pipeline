package staff

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/k1-end/merge-pipeline/internal/platform/web"
)

const (
	sessionCookie = "mp_session"
	loginCookie   = "mp_login_csrf"
	contextKey    = "merge-pipeline/staff/session"
)

// Register returns the staff API group. Features register their own routes on
// it to inherit both the authorization and write protection middleware.
func (s *Service) Register(router *gin.Engine) *gin.RouterGroup {
	public := router.Group("/api/v1", privateResponse)
	public.GET("/auth/csrf", s.loginCSRF)
	public.POST("/session", s.login)
	protected := router.Group("/api/v1", s.RequireStaff, requireCSRF)
	protected.GET("/session", func(c *gin.Context) { sessionJSON(c, current(c)) })
	protected.DELETE("/session", s.logout)
	return protected
}

func privateResponse(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
}

// RequireStaff checks current privileges on each request, including when used
// outside the application API. It must run before CSRF checks or a handler.
func (s *Service) RequireStaff(c *gin.Context) {
	s.requireStaff(c, false)
}

// RequireStaffPage redirects an anonymous browser back to its protected page
// after sign-in; JSON endpoints and non-staff sessions keep their HTTP errors.
func (s *Service) RequireStaffPage(c *gin.Context) {
	s.requireStaff(c, true)
}

func (s *Service) requireStaff(c *gin.Context, page bool) {
	privateResponse(c)
	token := requestToken(c.Request, s.cookieName(sessionCookie))
	if token == "" {
		requireSignIn(c, page)
		return
	}
	row, err := s.queries.CurrentStaffSession(c.Request.Context(), digest(token))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		requireSignIn(c, page)
	case err != nil:
		s.unavailable(c, "lookup")
	case !row.IsStaff:
		web.Fail(c, http.StatusForbidden, "forbidden", "Staff access is required.")
	default:
		c.Set(contextKey, session{token: token, user: User{ID: row.ID, Email: row.Email, Name: row.Name}})
	}
}

func requireSignIn(c *gin.Context, page bool) {
	if page {
		target := url.Values{"next": {c.Request.URL.RequestURI()}}
		c.Redirect(http.StatusSeeOther, "/admin/login?"+target.Encode())
		c.Abort()
		return
	}
	web.Fail(c, http.StatusUnauthorized, "unauthorized", "Sign in to continue.")
}

// CurrentUser provides the authenticated actor to feature handlers, without
// exposing session material.
func CurrentUser(c *gin.Context) (User, bool) {
	value, _ := c.Get(contextKey)
	principal, ok := value.(session)
	return principal.user, ok
}

func current(c *gin.Context) session { return c.MustGet(contextKey).(session) }

func sessionJSON(c *gin.Context, session session) {
	c.JSON(http.StatusOK, gin.H{"user": session.user, "csrf_token": session.csrf()})
}

func requireCSRF(c *gin.Context) {
	switch c.Request.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return
	}
	if !validCSRF(c.Request, current(c).csrf()) {
		web.Fail(c, http.StatusForbidden, "invalid_csrf", "Missing or invalid CSRF token.")
	}
}

func validCSRF(r *http.Request, expected string) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" || site == "same-site" {
		return false
	}
	values := r.Header.Values("X-CSRF-Token")
	return expected != "" && len(values) == 1 && subtle.ConstantTimeCompare([]byte(values[0]), []byte(expected)) == 1
}

func (s *Service) loginCSRF(c *gin.Context) {
	token := requestToken(c.Request, s.cookieName(loginCookie))
	if token == "" {
		token = newToken()
		s.setCookie(c, loginCookie, token, time.Now().Add(loginCSRFMaxAge), loginCSRFMaxAge)
	}
	c.JSON(http.StatusOK, gin.H{"csrf_token": token})
}

func (s *Service) login(c *gin.Context) {
	if !validCSRF(c.Request, requestToken(c.Request, s.cookieName(loginCookie))) {
		web.Fail(c, http.StatusForbidden, "invalid_csrf", "Missing or invalid CSRF token.")
		return
	}
	mediaType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if mediaType != "application/json" {
		web.Fail(c, http.StatusUnsupportedMediaType, "unsupported_media_type", "Send an application/json request body.")
		return
	}
	var input struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		loginBodyError(c, err)
		return
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		loginBodyError(c, err)
		return
	}
	input.Email = normalizeEmail(input.Email)
	fields := make(map[string]string)
	if !validEmail(input.Email) {
		fields["email"] = "Enter a valid email address."
	}
	if input.Password == "" || len(input.Password) > 72 {
		fields["password"] = "Enter a password of at most 72 bytes."
	}
	if len(fields) > 0 {
		c.AbortWithStatusJSON(http.StatusUnprocessableEntity, web.ErrorBody{Code: "validation_failed", Message: "Check the highlighted fields.", Fields: fields})
		return
	}
	token := requestToken(c.Request, s.cookieName(sessionCookie))
	session, err := s.signIn(c.Request.Context(), c.ClientIP(), input.Email, input.Password, token)
	switch {
	case errors.Is(err, errCredentials):
		web.Fail(c, http.StatusUnauthorized, "invalid_credentials", "The credentials could not be verified.")
	case errors.Is(err, errThrottled):
		c.Header("Retry-After", "60")
		web.Fail(c, http.StatusTooManyRequests, "sign_in_throttled", "Too many sign-in attempts. Try again in a minute.")
	case errors.Is(err, errBusy):
		c.Header("Retry-After", "2")
		web.Fail(c, http.StatusTooManyRequests, "sign_in_busy", "Sign-in is busy. Try again shortly.")
	case err != nil:
		s.unavailable(c, "login")
	default:
		s.setCookie(c, sessionCookie, session.token, session.expires, sessionLifetime)
		s.clearCookie(c, loginCookie)
		sessionJSON(c, session)
	}
}

func loginBodyError(c *gin.Context, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		web.Fail(c, http.StatusRequestEntityTooLarge, "body_too_large", "The request body is too large.")
		return
	}
	web.Fail(c, http.StatusBadRequest, "invalid_json", "Send a single JSON object with email and password.")
}

func (s *Service) logout(c *gin.Context) {
	if err := s.queries.RevokeStaffSession(c.Request.Context(), digest(current(c).token)); err != nil {
		s.unavailable(c, "logout")
		return
	}
	s.clearCookie(c, sessionCookie)
	s.clearCookie(c, loginCookie)
	c.Status(http.StatusNoContent)
}

func (s *Service) unavailable(c *gin.Context, operation string) {
	// Store errors can include raw credential/session values. Never log them.
	s.logger.ErrorContext(c.Request.Context(), "staff authentication unavailable", "operation", operation)
	web.Fail(c, http.StatusServiceUnavailable, "auth_unavailable", "Staff authentication is unavailable.")
}

func requestToken(r *http.Request, name string) string {
	cookies := r.CookiesNamed(name)
	if len(cookies) != 1 || !validToken(cookies[0].Value) {
		return ""
	}
	return cookies[0].Value
}

func (s *Service) cookieName(name string) string {
	if s.secure {
		return "__Host-" + name
	}
	return name
}

func (s *Service) setCookie(c *gin.Context, name, value string, expires time.Time, maxAge time.Duration) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: s.cookieName(name), Value: value, Path: "/", HttpOnly: true, Secure: s.secure,
		SameSite: http.SameSiteLaxMode, Expires: expires, MaxAge: int(maxAge / time.Second),
	})
}

func (s *Service) clearCookie(c *gin.Context, name string) {
	s.setCookie(c, name, "", time.Unix(1, 0).UTC(), -time.Second)
}
