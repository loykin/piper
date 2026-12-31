package auth

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/security"
)

// Handler exposes the /api/auth routes: login, sign-up, refresh, logout, the
// signed-in user and their password.
type Handler struct {
	sessions LoginProvider
	users    security.UserDirectory
	secure   bool // set to true in production (HTTPS only cookies)
	attempts *attemptLimiter
}

// NewHandler creates an auth Handler.
// secure should be true when the server serves over HTTPS.
func NewHandler(login LoginProvider, users security.UserDirectory, secure bool) *Handler {
	return &Handler{sessions: login, users: users, secure: secure, attempts: newAttemptLimiter()}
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

// SignUp reports whether the server registers POST /api/auth/signup.
func (h *Handler) SignUp() bool { return h.sessions.SignUpEnabled() }

// RegisterPublicRoutes mounts routes that must work without an access token.
func (h *Handler) RegisterPublicRoutes(rg *gin.RouterGroup) {
	rg.POST("/auth/login", h.login)
	rg.POST("/auth/refresh", h.refresh)
	if h.SignUp() {
		rg.POST("/auth/signup", h.signUp)
	}
}

// RegisterAuthenticatedRoutes mounts routes that consume the authenticated identity.
func (h *Handler) RegisterAuthenticatedRoutes(rg *gin.RouterGroup) {
	rg.POST("/auth/logout", h.logout)
	rg.GET("/auth/me", h.me)
	rg.POST("/auth/password", h.changePassword)
}

// Credentials is the body of POST /api/auth/login, /signup and /bootstrap.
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

// UpdateUserRequest is the body of PATCH /api/system/users/{id}: the fields
// to change.
type UpdateUserRequest struct {
	SystemAdmin *bool `json:"system_admin,omitempty"`
	Disabled    *bool `json:"disabled,omitempty"`
}

// ResetPasswordRequest is the body of POST /api/system/users/{id}/reset-password.
type ResetPasswordRequest struct {
	Password string `json:"password"`
}

// ChangePasswordRequest is the body of POST /api/auth/password.
type ChangePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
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
	key := attemptKey(c, "login", normalizeUsername(req.Username))
	if !h.allowAttempt(c, key) {
		return
	}
	result, err := h.sessions.Login(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		respondError(c, err)
		return
	}
	h.attempts.forget(key)
	h.setTokenCookies(c, result)
	c.JSON(http.StatusOK, SessionResponse{User: persistedUserView(result.User)})
}

// signUp creates an account that an admin has to approve. It answers no
// session: the account cannot do anything yet.
func (h *Handler) signUp(c *gin.Context) {
	var req Credentials
	if !httpx.BindJSON(c, &req) {
		return
	}
	if !h.allowAttempt(c, attemptKey(c, "signup", "")) {
		return
	}
	u, err := h.sessions.SignUp(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, securityUserView(u))
}

func (h *Handler) changePassword(c *gin.Context) {
	identity, ok := security.IdentityFromContext(c.Request.Context())
	if !ok || identity == nil {
		security.RespondUnauthorized(c, "not authenticated")
		return
	}
	var req ChangePasswordRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	// Whoever got hold of a session must not find the password with it.
	key := attemptKey(c, "password", identity.ID)
	if !h.allowAttempt(c, key) {
		return
	}
	result, err := h.sessions.ChangePassword(c.Request.Context(), identity.ID, req.CurrentPassword, req.NewPassword)
	if err != nil {
		respondError(c, err)
		return
	}
	h.attempts.forget(key)
	h.setTokenCookies(c, result)
	c.JSON(http.StatusOK, SessionResponse{User: persistedUserView(result.User)})
}

// attemptKey is what the attempt limiter counts by: the account together
// with the address of the connection, so guessing from one address does not
// hold up the owner at another. The address is never read from a header,
// which the caller could change at every attempt.
func attemptKey(c *gin.Context, action, account string) string {
	if len(account) > 128 {
		account = account[:128]
	}
	return action + "\x00" + c.RemoteIP() + "\x00" + account
}

// allowAttempt answers 429 and returns false when key has to wait.
func (h *Handler) allowAttempt(c *gin.Context, key string) bool {
	wait := h.attempts.take(key)
	if wait <= 0 {
		return true
	}
	seconds := int(math.Ceil(wait.Seconds()))
	unit := "seconds"
	if seconds == 1 {
		unit = "second"
	}
	c.Header("Retry-After", strconv.Itoa(seconds))
	c.JSON(http.StatusTooManyRequests, httpx.ErrorResponse{
		Error:     fmt.Sprintf("too many attempts; try again in %d %s", seconds, unit),
		Retryable: true,
	})
	return false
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
		if security.Refused(err) {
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
	var err error
	if refreshToken := refreshTokenFromRequest(c); refreshToken != "" {
		err = h.sessions.Logout(c.Request.Context(), refreshToken)
	} else {
		// Without the token the caller's session is unknown: revoke all of
		// the authenticated identity's.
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
// a request they refuse by its own status and text, anything else as
// security.RespondAuthenticationError does.
func respondError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, security.ErrUserInvalid):
		httpx.Error(c, http.StatusBadRequest, err.Error())
	case errors.Is(err, security.ErrWrongPassword):
		httpx.Error(c, http.StatusForbidden, err.Error())
	case errors.Is(err, security.ErrUserNotFound):
		httpx.Error(c, http.StatusNotFound, err.Error())
	case errors.Is(err, security.ErrUsernameTaken), errors.Is(err, security.ErrLastAdmin), errors.Is(err, security.ErrSignUpClosed):
		httpx.Error(c, http.StatusConflict, err.Error())
	default:
		security.RespondAuthenticationError(c, err)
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
	rg.GET("/users/:id", h.getUser)
	if h.memberships != nil {
		rg.GET("/users/:id/memberships", h.listUserMemberships)
	}
	if h.manager != nil {
		rg.POST("/users", h.createUser)
		rg.PATCH("/users/:id", h.updateUser)
		rg.DELETE("/users/:id", h.deleteUser)
		rg.POST("/users/:id/approve", h.approveUser)
		rg.POST("/users/:id/reset-password", h.resetPassword)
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
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	page, err := h.directory.ListUsers(c.Request.Context(), security.PeopleFilter{IDs: c.QueryArray("id"), Query: q})
	httpx.WriteList(c, page, err, func(users []*security.User) []UserView {
		out := make([]UserView, len(users))
		for i, u := range users {
			out[i] = securityUserView(u)
		}
		return out
	})
}

func (h *UserHandler) getUser(c *gin.Context) {
	u, err := h.directory.GetUser(c.Request.Context(), c.Param("id"))
	if httpx.LookupFailed(c, err, u != nil, "user not found") {
		return
	}
	c.JSON(http.StatusOK, securityUserView(u))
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
		// The admin chose this password, so the user must not keep it.
		MustChangePassword: true,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusCreated, securityUserView(u))
}

func (h *UserHandler) updateUser(c *gin.Context) {
	var req UpdateUserRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	u, err := h.manager.UpdateUser(c.Request.Context(), c.Param("id"), security.UpdateUserInput{
		SystemAdmin: req.SystemAdmin,
		Disabled:    req.Disabled,
	})
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, securityUserView(u))
}

func (h *UserHandler) approveUser(c *gin.Context) {
	u, err := h.manager.ApproveUser(c.Request.Context(), c.Param("id"))
	if err != nil {
		respondError(c, err)
		return
	}
	c.JSON(http.StatusOK, securityUserView(u))
}

func (h *UserHandler) resetPassword(c *gin.Context) {
	var req ResetPasswordRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	if err := h.manager.ResetPassword(c.Request.Context(), c.Param("id"), req.Password, true); err != nil {
		respondError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *UserHandler) deleteUser(c *gin.Context) {
	id := c.Param("id")
	if err := h.manager.DeleteUser(c.Request.Context(), id); err != nil {
		respondError(c, err)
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
	// Pending: signed up and not approved yet.
	Pending bool `json:"pending"`
	// MustChangePassword: the server answers 403 password_change_required
	// to everything but /api/auth until the user has changed it.
	MustChangePassword bool `json:"must_change_password"`
}

// UserMembership is one project membership of a user
// (GET /api/system/users/{id}/memberships).
type UserMembership struct {
	ProjectID string `json:"project_id"`
	UserID    string `json:"user_id"`
	Role      string `json:"role"`
}

func persistedUserView(u *User) UserView { return securityUserView(userView(u)) }

func securityUserView(u *security.User) UserView {
	return UserView{
		ID:          u.ID,
		Username:    u.Username,
		SystemAdmin: u.SystemAdmin,
		Disabled:    u.Disabled,
		Pending:     u.Pending,

		MustChangePassword: u.MustChangePassword,
	}
}
