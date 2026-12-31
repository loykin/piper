package project

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/loykin/piper/internal/httpx"
	"github.com/loykin/piper/internal/listing"
	"github.com/loykin/piper/internal/security"
)

// MemberHandler owns project membership HTTP endpoints.
type MemberHandler struct {
	members security.ProjectMemberManager
	users   security.UserDirectory
	lookup  security.UserLookup
}

func NewMemberHandler(members security.ProjectMemberManager, users ...security.UserDirectory) *MemberHandler {
	h := &MemberHandler{members: members}
	if len(users) > 0 {
		h.users = users[0]
		h.lookup, _ = users[0].(security.UserLookup)
	}
	return h
}

// RegisterRoutes mounts member management routes on a project-scoped group.
func (h *MemberHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/members", h.list)
	rg.GET("/members/:user_id", h.get)

	admin := rg.Group("", RequireRole(security.ProjectRoleAdmin))
	admin.GET("/members/candidates", h.candidates)
	admin.POST("/members", h.add)
	admin.PATCH("/members/:user_id", h.update)
	admin.DELETE("/members/:user_id", h.remove)
}

func (h *MemberHandler) candidates(c *gin.Context) {
	if h.users == nil {
		httpx.Error(c, http.StatusNotImplemented, "user directory is unavailable")
		return
	}
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	projectContext, _ := FromContext(c.Request.Context())
	users, err := h.users.ListUsers(c.Request.Context(), security.PeopleFilter{})
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	members, err := h.members.ListMembers(c.Request.Context(), projectContext.ID, security.PeopleFilter{})
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	existing := make(map[string]struct{}, members.Total)
	for _, member := range members.Items {
		existing[member.UserID] = struct{}{}
	}
	out := make([]MemberCandidate, 0, users.Total)
	for _, user := range users.Items {
		if user == nil || user.Disabled || user.Pending || user.Username == "" {
			continue
		}
		if _, found := existing[user.ID]; found {
			continue
		}
		out = append(out, MemberCandidate{Username: user.Username})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Username < out[j].Username })
	page, err := listing.Slice(out, q, func(m MemberCandidate) string { return m.Username }, nil)
	httpx.WriteList(c, page, err, func(items []MemberCandidate) []MemberCandidate { return items })
}

func (h *MemberHandler) list(c *gin.Context) {
	projectContext, _ := FromContext(c.Request.Context())
	q, ok := httpx.ListQuery(c)
	if !ok {
		return
	}
	page, err := h.members.ListMembers(c.Request.Context(), projectContext.ID, security.PeopleFilter{IDs: c.QueryArray("user_id"), Query: q})
	httpx.WriteList(c, page, err, func(members []*security.ProjectMember) []MemberView {
		out := make([]MemberView, len(members))
		for i, member := range members {
			out[i] = h.memberView(c, member)
		}
		return out
	})
}

func (h *MemberHandler) get(c *gin.Context) {
	projectContext, _ := FromContext(c.Request.Context())
	member, err := h.members.GetMember(c.Request.Context(), projectContext.ID, c.Param("user_id"))
	if httpx.LookupFailed(c, err, member != nil, "member not found") {
		return
	}
	c.JSON(http.StatusOK, h.memberView(c, member))
}

func (h *MemberHandler) add(c *gin.Context) {
	projectContext, _ := FromContext(c.Request.Context())
	var req AddMemberRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	role, err := security.ParseProjectRole(req.Role)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	if req.UserID == "" && req.Username == "" {
		httpx.Error(c, http.StatusBadRequest, "username is required")
		return
	}
	user, err := h.findUser(c.Request.Context(), req)
	if err != nil {
		httpx.InternalError(c, err)
		return
	}
	if user == nil {
		httpx.Error(c, http.StatusBadRequest, "user not found")
		return
	}
	now := time.Now().UTC()
	member := &security.ProjectMember{
		ProjectID: projectContext.ID,
		UserID:    user.ID,
		Role:      role.String(),
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := h.members.AddMember(c.Request.Context(), member); errors.Is(err, security.ErrMemberExists) {
		httpx.Error(c, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusCreated, h.memberView(c, member))
}

// findUser resolves the user an add names, nil when there is none. Without a
// user directory (an external identity provider) a user id is taken as given
// and a username cannot be resolved.
func (h *MemberHandler) findUser(ctx context.Context, req AddMemberRequest) (*security.User, error) {
	switch {
	case req.UserID != "" && h.users != nil:
		return h.users.GetUser(ctx, req.UserID)
	case req.UserID != "":
		return &security.User{ID: req.UserID}, nil
	case h.lookup != nil:
		return h.lookup.FindUser(ctx, req.Username)
	default:
		return nil, nil
	}
}

func (h *MemberHandler) update(c *gin.Context) {
	projectContext, _ := FromContext(c.Request.Context())
	userID := c.Param("user_id")
	var req UpdateMemberRequest
	if !httpx.BindJSON(c, &req) {
		return
	}
	role, err := security.ParseProjectRole(req.Role)
	if err != nil {
		httpx.Error(c, http.StatusBadRequest, err.Error())
		return
	}
	member, err := h.members.GetMember(c.Request.Context(), projectContext.ID, userID)
	if httpx.LookupFailed(c, err, member != nil, "member not found") {
		return
	}
	member.Role = role.String()
	if err := h.members.UpdateMember(c.Request.Context(), member); err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.JSON(http.StatusOK, h.memberView(c, member))
}

func (h *MemberHandler) memberView(c *gin.Context, member *security.ProjectMember) MemberView {
	view := MemberView{ProjectID: member.ProjectID, UserID: member.UserID, Role: member.Role}
	if h.users != nil {
		if user, err := h.users.GetUser(c.Request.Context(), member.UserID); err == nil && user != nil {
			view.Username = user.Username
		}
	}
	return view
}

func (h *MemberHandler) remove(c *gin.Context) {
	projectContext, _ := FromContext(c.Request.Context())
	member, err := h.members.GetMember(c.Request.Context(), projectContext.ID, c.Param("user_id"))
	if httpx.LookupFailed(c, err, member != nil, "member not found") {
		return
	}
	if err := h.members.RemoveMember(c.Request.Context(), projectContext.ID, member.UserID); err != nil {
		httpx.InternalError(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
