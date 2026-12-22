package auth

import (
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/security"
)

// Handler exposes POST /api/auth/login, POST /api/auth/refresh,
// POST /api/auth/logout, GET /api/auth/me.
type Handler struct {
	sessions LoginProvider
	users    security.UserDirectory
	secure   bool // set to true in production (HTTPS only cookies)
}

// NewHandler creates an auth Handler.
// secure should be true when the server serves over HTTPS.
func NewHandler(login LoginProvider, users security.UserDirectory, secure bool) *Handler {
	return &Handler{sessions: login, users: users, secure: secure}
}

// Login modes a login route provider reports (Capabilities.login_mode):
// password for a form the UI posts to the login URL, redirect for an
// external sign-in page the browser is sent to.
const (
	LoginModePassword = "password"
	LoginModeRedirect = "redirect"
)

func (h *Handler) LoginMode() string { return LoginModePassword }

func (h *Handler) LoginURL() string { return "/api/auth/login" }

// RegisterPublicRoutes mounts routes that must work without an access token.
func (h *Handler) RegisterPublicRoutes(rg *gin.RouterGroup) {
	rg.POST("/auth/login", h.login)
	rg.POST("/auth/refresh", h.refresh)
}

// RegisterAuthenticatedRoutes mounts routes that consume the authenticated identity.
func (h *Handler) RegisterAuthenticatedRoutes(rg *gin.RouterGroup) {
	rg.POST("/auth/logout", h.logout)
	rg.GET("/auth/me", h.me)
}

// Credentials is the body of POST /api/auth/login and POST /api/auth/bootstrap.
type Credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// CreateUserRequest is the body of POST /api/system/users.
type CreateUserRequest struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	SystemAdmin bool   `json:"system_admin"`
}

// RefreshRequest is the optional body of POST /api/auth/refresh and
// /api/auth/logout, for API clients without the refresh cookie.
type RefreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

// BootstrapStatusResponse is the body of GET /api/auth/bootstrap-status.
type BootstrapStatusResponse struct {
	Required bool `json:"required"`
}

// SessionResponse is the body of a successful login or refresh.
type SessionResponse struct {
	User UserView `json:"user"`
}

func (h *Handler) login(c *gin.Context) {
	var req Credentials
	if !httpx.BindJSON(c, &req) {
		return
	}
	result, err := h.sessions.Login(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		respondError(c, err)
		return
	}
	h.setTokenCookies(c, result)
	c.JSON(http.StatusOK, SessionResponse{User: persistedUserView(result.User)})
}

func (h *Handler) refresh(c *gin.Context) {
	refreshToken := refreshTokenFromRequest(c)
	if refreshToken == "" {
		security.RespondUnauthorized(c, "missing refresh token")
		return
	}
	result, err := h.sessions.Refresh(c.Request.Context(), refreshToken)
	if err != nil {
		// Only a refused token is worthless; after an internal error the
		// browser can try again with it.
		if refused := (*RefusedError)(nil); errors.As(err, &refused) {
			h.clearTokenCookies(c)
		}
		respondError(c, err)
		return
	}
	h.setTokenCookies(c, result)
	c.JSON(http.StatusOK, SessionResponse{User: persistedUserView(result.User)})
}

func (h *Handler) logout(c *gin.Context) {
	// The browser is signed out either way; a session that could not be
	// revoked is reported.
	h.clearTokenCookies(c)
	// Try to revoke via refresh token (cookie or JSON body).
	var err error
	if refreshToken := refreshTokenFromRequest(c); refreshToken != "" {
		err = h.sessions.Logout(c.Request.Context(), refreshToken)
	} else {
		// Cookie path /api/auth/refresh means the cookie is unavailable at /api/auth/logout.
		// Fall back: revoke all sessions for the authenticated identity.
		if identity, ok := security.IdentityFromContext(c.Request.Context()); ok && identity != nil {
			err = h.sessions.RevokeAllSessions(c.Request.Context(), identity.ID)
		}
	}
	if err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *Handler) me(c *gin.Context) {
	identity, ok := security.IdentityFromContext(c.Request.Context())
	if !ok || identity == nil {
		security.RespondUnauthorized(c, "not authenticated")
		return
	}
	u, err := h.users.GetUser(c.Request.Context(), identity.ID)
	if err != nil {
		respondError(c, err)
		return
	}
	if u == nil {
		security.RespondUnauthorized(c, "user not found")
		return
	}
	c.JSON(http.StatusOK, securityUserView(u))
}

// ── helpers ──────────────────────────────────────────────────────────────────

// respondError answers an error of the login provider or the user manager:
// what they refuse by its own status and text, anything else as an internal
// error whose cause only the log carries.
func respondError(c *gin.Context, err error) {
	var refused *RefusedError
	switch {
	case errors.As(err, &refused):
		security.RespondUnauthorized(c, refused.Reason)
	case errors.Is(err, security.ErrUserInvalid):
		httpx.Error(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, security.ErrUsernameTaken):
		httpx.Error(c, http.StatusConflict, err.Error())
	default:
		httpx.InternalError(c, err)
	}
}

func (h *Handler) setTokenCookies(c *gin.Context, result *LoginResult) {
	accessTTL := int(h.sessions.AccessTTL().Seconds())
	refreshTTL := int(time.Until(result.ExpiresAt).Seconds())

	c.SetCookie(security.AccessCookie, result.AccessToken, accessTTL, "/", "", h.secure, true)
	// path=/api/auth ensures the refresh cookie is sent to /api/auth/refresh AND /api/auth/logout
	// but not to arbitrary API endpoints (CSRF mitigation).
	c.SetCookie(security.RefreshCookie, result.RefreshToken, refreshTTL, "/api/auth", "", h.secure, true)
}

func (h *Handler) clearTokenCookies(c *gin.Context) {
	c.SetCookie(security.AccessCookie, "", -1, "/", "", h.secure, true)
	c.SetCookie(security.RefreshCookie, "", -1, "/api/auth", "", h.secure, true)
}

func refreshTokenFromRequest(c *gin.Context) string {
	if cookie, err := c.Request.Cookie(security.RefreshCookie); err == nil && cookie.Value != "" {
		return cookie.Value
	}
	// Also accept Bearer in Authorization for API clients.
	var req RefreshRequest
	if err := c.ShouldBindJSON(&req); err == nil && req.RefreshToken != "" {
		return req.RefreshToken
	}
	return ""
}

// UserHandler exposes optional system-admin user directory and management APIs.
type UserHandler struct {
	directory   security.UserDirectory
	manager     security.UserManager
	memberships security.UserMembershipDirectory
	// bootstrapMu serializes bootstrap() so two concurrent first-run requests
	// can't both observe zero users and both create an admin account.
	bootstrapMu sync.Mutex
}

func NewUserHandler(
	directory security.UserDirectory,
	manager security.UserManager,
	memberships ...security.UserMembershipDirectory,
) *UserHandler {
	h := &UserHandler{directory: directory, manager: manager}
	if len(memberships) > 0 {
		h.memberships = memberships[0]
	}
	return h
}

// RegisterRoutes mounts the routes supported by the configured capabilities.
// The caller must supply a system-admin-only route group.
func (h *UserHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/users", h.listUsers)
	if h.memberships != nil {
		rg.GET("/users/:id/memberships", h.listUserMemberships)
	}
	if h.manager != nil {
		rg.POST("/users", h.createUser)
		rg.DELETE("/users/:id", h.deleteUser)
	}
}

func (h *UserHandler) listUserMemberships(c *gin.Context) {
	memberships, err := h.memberships.ListUserMemberships(c.Request.Context(), c.Param("id"))
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	out := make([]UserMembership, len(memberships))
	for i, membership := range memberships {
		out[i] = UserMembership{
			ProjectID: membership.ProjectID,
			UserID:    membership.UserID,
			Role:      membership.Role,
		}
	}
	c.JSON(http.StatusOK, out)
}

// RegisterBootstrapRoutes mounts the unauthenticated first-run setup routes.
// The caller must supply a public route group (no access token required) —
// bootstrap() enforces its own one-time-only guard by checking that zero
// users exist, so it stays safe to expose without session auth. This exists
// so a fresh deployment doesn't require shell/kubectl-exec access to the
// server process just to create the very first admin account.
func (h *UserHandler) RegisterBootstrapRoutes(rg *gin.RouterGroup) {
	rg.GET("/auth/bootstrap-status", h.bootstrapStatus)
	if h.manager != nil {
		rg.POST("/auth/bootstrap", h.bootstrap)
	}
}

func (h *UserHandler) bootstrapStatus(c *gin.Context) {
	if h.manager == nil {
		c.JSON(http.StatusOK, BootstrapStatusResponse{Required: false})
		return
	}
	total, err := h.directory.CountUsers(c.Request.Context())
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, BootstrapStatusResponse{Required: total == 0})
}

// bootstrap creates the first system-admin account. It only succeeds once —
// once any user exists, it always returns 409, matching the CLI's
// `piper user create` in every other way except not requiring a terminal.
func (h *UserHandler) bootstrap(c *gin.Context) {
	h.bootstrapMu.Lock()
	defer h.bootstrapMu.Unlock()

	total, err := h.directory.CountUsers(c.Request.Context())
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if total > 0 {
		httpx.Error(c, http.StatusConflict, "setup already completed; sign in or ask an existing admin to create your account")
		return
	}
	var req Credentials
	if !httpx.BindJSON(c, &req) {
		return
	}
	u, err := h.manager.CreateUser(c.Request.Context(), security.CreateUserInput{
		Username:    req.Username,
		Password:    req.Password,
		SystemAdmin: true,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, securityUserView(u))
}

func (h *UserHandler) listUsers(c *gin.Context) {
	limit, offset := httpx.ParseLimitOffset(c)
	users, err := h.directory.ListUsers(c.Request.Context(), limit, offset)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if limit > 0 {
		total, err := h.directory.CountUsers(c.Request.Context())
		if err != nil {
			httpx.InternalError(c, err)
			return
		}
		httpx.SetTotalCountHeader(c, limit, total)
	}
	out := make([]UserView, len(users))
	for i, u := range users {
		out[i] = securityUserView(u)
	}
	c.JSON(http.StatusOK, out)
}

func (h *UserHandler) createUser(c *gin.Context) {
	var req CreateUserRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	u, err := h.manager.CreateUser(c.Request.Context(), security.CreateUserInput{
		Username:    req.Username,
		Password:    req.Password,
		SystemAdmin: req.SystemAdmin,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, securityUserView(u))
}

func (h *UserHandler) deleteUser(c *gin.Context) {
	id := c.Param("id")
	if err := h.manager.DeleteUser(c.Request.Context(), id); err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

// ── DTO helpers ───────────────────────────────────────────────────────────────

// UserView is the API shape of a user account.
type UserView struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	SystemAdmin bool   `json:"system_admin"`
	Disabled    bool   `json:"disabled"`
}

// UserMembership is one project membership of a user
// (GET /api/system/users/{id}/memberships).
type UserMembership struct {
	ProjectID string `json:"project_id"`
	UserID    string `json:"user_id"`
	Role      string `json:"role"`
}

func persistedUserView(u *User) UserView {
	return UserView{
		ID:          u.ID,
		Username:    u.Username,
		SystemAdmin: u.SystemAdmin,
		Disabled:    u.Disabled,
	}
}

func securityUserView(u *security.User) UserView {
	return UserView{
		ID:          u.ID,
		Username:    u.Username,
		SystemAdmin: u.SystemAdmin,
		Disabled:    u.Disabled,
	}
}
