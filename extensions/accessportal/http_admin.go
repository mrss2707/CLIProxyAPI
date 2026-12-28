package accessportal

import (
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
)

func (p *PortalHTTP) handleAdminOverview(c *gin.Context) {
	ctx := c.Request.Context()
	_, usersTotal, errUsers := p.svc.ListUsers(ctx, 1, 0)
	if errUsers != nil {
		writeServiceError(c, errUsers)
		return
	}
	_, tokensTotal, errTokens := p.svc.ListAllTokens(ctx, "", 1, 0)
	if errTokens != nil {
		writeServiceError(c, errTokens)
		return
	}
	settings, errSettings := p.svc.GetSettings(ctx)
	if errSettings != nil {
		writeServiceError(c, errSettings)
		return
	}
	today, week, month, errUsage := p.svc.QueryUsageSummary(ctx, UsageFilter{})
	if errUsage != nil {
		writeServiceError(c, errUsage)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"users_total":  usersTotal,
		"tokens_total": tokensTotal,
		"settings":     settings,
		"usage": gin.H{
			"today": today,
			"week":  week,
			"month": month,
		},
	})
}

type adminModelEntry struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	OwnedBy     string `json:"owned_by"`
	DisplayName string `json:"display_name,omitempty"`
}

func (p *PortalHTTP) handleAdminModels(c *gin.Context) {
	reg := registry.GetGlobalRegistry()
	if reg == nil {
		c.JSON(http.StatusOK, gin.H{"models": []adminModelEntry{}})
		return
	}
	infos := reg.GetAvailableModelInfos()
	models := make([]adminModelEntry, 0, len(infos))
	for _, info := range infos {
		if info == nil || strings.TrimSpace(info.ID) == "" {
			continue
		}
		models = append(models, adminModelEntry{
			ID:          info.ID,
			Type:        info.Type,
			OwnedBy:     info.OwnedBy,
			DisplayName: info.DisplayName,
		})
	}
	sort.Slice(models, func(i, j int) bool {
		return models[i].ID < models[j].ID
	})
	c.JSON(http.StatusOK, gin.H{"models": models, "total": len(models)})
}

func (p *PortalHTTP) handleAdminListUsers(c *gin.Context) {
	limit, offset := parsePagination(c, defaultPageLimit)
	users, total, errList := p.svc.ListUsers(c.Request.Context(), limit, offset)
	if errList != nil {
		writeServiceError(c, errList)
		return
	}
	if users == nil {
		users = []User{}
	}
	c.JSON(http.StatusOK, gin.H{"users": users, "total": total, "limit": limit, "offset": offset})
}

type adminCreateUserRequest struct {
	Username          string `json:"username"`
	Email             string `json:"email"`
	Password          string `json:"password"`
	Role              string `json:"role"`
	Status            string `json:"status"`
	MaxTokens         *int   `json:"max_tokens"`
	DailyTokenLimit   *int64 `json:"daily_token_limit"`
	WeeklyTokenLimit  *int64 `json:"weekly_token_limit"`
	MonthlyTokenLimit *int64 `json:"monthly_token_limit"`

	AllowedModels *[]string `json:"allowed_models"`
}

func (p *PortalHTTP) handleAdminCreateUser(c *gin.Context) {
	var req adminCreateUserRequest
	if !bindJSONBody(c, &req) {
		return
	}
	ctx := c.Request.Context()
	actor, _ := currentUser(c)

	settings, errSettings := p.svc.GetSettings(ctx)
	if errSettings != nil {
		writeServiceError(c, errSettings)
		return
	}

	inviteCode := ""
	var createdInviteID string
	if settings.RegistrationMode == RegModeInviteOnly {
		inv, errInv := p.svc.CreateInvite(ctx, CreateInviteInput{
			CreatedBy: actor.ID,
			MaxUses:   1,
			Note:      "auto-created by admin user creation",
		})
		if errInv != nil {
			writeServiceError(c, errInv)
			return
		}
		inviteCode = inv.Code
		createdInviteID = inv.ID
	}

	user, _, errReg := p.svc.Register(ctx, RegisterInput{
		Username:   req.Username,
		Email:      req.Email,
		Password:   req.Password,
		InviteCode: inviteCode,
	})
	if errReg != nil {
		if createdInviteID != "" {
			_ = p.svc.DeleteInvite(ctx, createdInviteID)
		}
		writeServiceError(c, errReg)
		return
	}

	var updateInput UpdateUserInput
	needsUpdate := false
	if req.Role != "" && req.Role != user.Role {
		updateInput.Role = &req.Role
		needsUpdate = true
	}
	targetStatus := req.Status
	if targetStatus == "" && user.Status == UserStatusPending {
		targetStatus = UserStatusActive
	}
	if targetStatus != "" && targetStatus != user.Status {
		updateInput.Status = &targetStatus
		needsUpdate = true
	}
	if req.MaxTokens != nil {
		updateInput.MaxTokens = req.MaxTokens
		needsUpdate = true
	}
	if req.DailyTokenLimit != nil {
		updateInput.DailyTokenLimit = req.DailyTokenLimit
		needsUpdate = true
	}
	if req.WeeklyTokenLimit != nil {
		updateInput.WeeklyTokenLimit = req.WeeklyTokenLimit
		needsUpdate = true
	}
	if req.MonthlyTokenLimit != nil {
		updateInput.MonthlyTokenLimit = req.MonthlyTokenLimit
		needsUpdate = true
	}
	if req.AllowedModels != nil {
		updateInput.AllowedModels = req.AllowedModels
		needsUpdate = true
	}
	if needsUpdate {
		updated, errUpd := p.svc.UpdateUser(ctx, user.ID, updateInput)
		if errUpd != nil {
			writeServiceError(c, errUpd)
			return
		}
		user = updated
	}

	p.audit.Add(AuditLogEntry{
		ActorID:    actor.ID,
		ActorName:  actor.Username,
		Action:     "admin.user.create",
		TargetType: "user",
		TargetID:   user.ID,
		IPAddress:  c.GetString(ctxClientIPKey),
		Detail:     "username=" + user.Username,
	})
	c.JSON(http.StatusCreated, gin.H{"user": user})
}

func (p *PortalHTTP) handleAdminGetUser(c *gin.Context) {
	user, errGet := p.svc.GetUserByID(c.Request.Context(), c.Param("id"))
	if errGet != nil {
		writeServiceError(c, errGet)
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": user})
}

type adminUpdateUserRequest struct {
	Role              *string `json:"role"`
	Status            *string `json:"status"`
	MaxTokens         *int    `json:"max_tokens"`
	DailyTokenLimit   *int64  `json:"daily_token_limit"`
	WeeklyTokenLimit  *int64  `json:"weekly_token_limit"`
	MonthlyTokenLimit *int64  `json:"monthly_token_limit"`

	AllowedModels *[]string `json:"allowed_models"`
}

func (p *PortalHTTP) handleAdminUpdateUser(c *gin.Context) {
	var req adminUpdateUserRequest
	if !bindJSONBody(c, &req) {
		return
	}
	updated, errUpd := p.svc.UpdateUser(c.Request.Context(), c.Param("id"), UpdateUserInput{
		Role:              req.Role,
		Status:            req.Status,
		MaxTokens:         req.MaxTokens,
		DailyTokenLimit:   req.DailyTokenLimit,
		WeeklyTokenLimit:  req.WeeklyTokenLimit,
		MonthlyTokenLimit: req.MonthlyTokenLimit,
		AllowedModels:     req.AllowedModels,
	})
	if errUpd != nil {
		writeServiceError(c, errUpd)
		return
	}
	actor, _ := currentUser(c)
	p.audit.Add(AuditLogEntry{
		ActorID:    actor.ID,
		ActorName:  actor.Username,
		Action:     "admin.user.update",
		TargetType: "user",
		TargetID:   updated.ID,
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"user": updated})
}

func (p *PortalHTTP) handleAdminDeleteUser(c *gin.Context) {
	id := c.Param("id")
	if errDel := p.svc.DeleteUser(c.Request.Context(), id); errDel != nil {
		writeServiceError(c, errDel)
		return
	}
	actor, _ := currentUser(c)
	p.audit.Add(AuditLogEntry{
		ActorID:    actor.ID,
		ActorName:  actor.Username,
		Action:     "admin.user.delete",
		TargetType: "user",
		TargetID:   id,
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (p *PortalHTTP) handleAdminListTokens(c *gin.Context) {
	limit, offset := parsePagination(c, defaultPageLimit)
	userID := strings.TrimSpace(c.Query("user_id"))
	tokens, total, errList := p.svc.ListAllTokens(c.Request.Context(), userID, limit, offset)
	if errList != nil {
		writeServiceError(c, errList)
		return
	}
	if tokens == nil {
		tokens = []APIToken{}
	}
	c.JSON(http.StatusOK, gin.H{"tokens": tokens, "total": total, "limit": limit, "offset": offset})
}

func (p *PortalHTTP) handleAdminCreateUserToken(c *gin.Context) {
	var req createTokenRequest
	if !bindJSONBody(c, &req) {
		return
	}
	targetUserID := c.Param("id")
	tok, raw, errCreate := p.svc.CreateToken(c.Request.Context(), CreateTokenInput{
		UserID:            targetUserID,
		Name:              req.Name,
		ExpiresAt:         req.ExpiresAt,
		DailyTokenLimit:   req.DailyTokenLimit,
		WeeklyTokenLimit:  req.WeeklyTokenLimit,
		MonthlyTokenLimit: req.MonthlyTokenLimit,
		DailyRequestLimit: req.DailyRequestLimit,
		RPMLimit:          req.RPMLimit,
		AllowedModels:     req.AllowedModels,
		AllowedIPs:        req.AllowedIPs,
	})
	if errCreate != nil {
		writeServiceError(c, errCreate)
		return
	}
	actor, _ := currentUser(c)
	p.audit.Add(AuditLogEntry{
		ActorID:    actor.ID,
		ActorName:  actor.Username,
		Action:     "admin.token.create",
		TargetType: "token",
		TargetID:   tok.ID,
		IPAddress:  c.GetString(ctxClientIPKey),
		Detail:     "user_id=" + targetUserID,
	})
	c.JSON(http.StatusCreated, gin.H{"token": tok, "raw_token": raw})
}

func (p *PortalHTTP) handleAdminUpdateToken(c *gin.Context) {
	var req updateTokenRequest
	if !bindJSONBody(c, &req) {
		return
	}
	id := c.Param("id")
	updated, errUpd := p.svc.UpdateToken(c.Request.Context(), id, UpdateTokenInput{
		Name:              req.Name,
		Disabled:          req.Disabled,
		Revoked:           req.Revoked,
		ExpiresAt:         req.ExpiresAt,
		ClearExpiresAt:    req.ClearExpiresAt,
		DailyTokenLimit:   req.DailyTokenLimit,
		WeeklyTokenLimit:  req.WeeklyTokenLimit,
		MonthlyTokenLimit: req.MonthlyTokenLimit,
		DailyRequestLimit: req.DailyRequestLimit,
		RPMLimit:          req.RPMLimit,
		AllowedModels:     req.AllowedModels,
		AllowedIPs:        req.AllowedIPs,
	})
	if errUpd != nil {
		writeServiceError(c, errUpd)
		return
	}
	actor, _ := currentUser(c)
	p.audit.Add(AuditLogEntry{
		ActorID:    actor.ID,
		ActorName:  actor.Username,
		Action:     "admin.token.update",
		TargetType: "token",
		TargetID:   id,
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"token": updated})
}

func (p *PortalHTTP) handleAdminRotateToken(c *gin.Context) {
	id := c.Param("id")
	updated, raw, errRotate := p.svc.RotateToken(c.Request.Context(), id)
	if errRotate != nil {
		writeServiceError(c, errRotate)
		return
	}
	actor, _ := currentUser(c)
	p.audit.Add(AuditLogEntry{
		ActorID:    actor.ID,
		ActorName:  actor.Username,
		Action:     "admin.token.rotate",
		TargetType: "token",
		TargetID:   id,
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"token": updated, "raw_token": raw})
}

func (p *PortalHTTP) handleAdminDeleteToken(c *gin.Context) {
	id := c.Param("id")
	if errDel := p.svc.DeleteToken(c.Request.Context(), id); errDel != nil {
		writeServiceError(c, errDel)
		return
	}
	actor, _ := currentUser(c)
	p.audit.Add(AuditLogEntry{
		ActorID:    actor.ID,
		ActorName:  actor.Username,
		Action:     "admin.token.delete",
		TargetType: "token",
		TargetID:   id,
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (p *PortalHTTP) handleAdminListInvites(c *gin.Context) {
	limit, offset := parsePagination(c, defaultPageLimit)
	invites, total, errList := p.svc.ListInvites(c.Request.Context(), limit, offset)
	if errList != nil {
		writeServiceError(c, errList)
		return
	}
	if invites == nil {
		invites = []InviteCode{}
	}
	c.JSON(http.StatusOK, gin.H{"invites": invites, "total": total, "limit": limit, "offset": offset})
}

type createInviteRequest struct {
	MaxUses   int        `json:"max_uses"`
	ExpiresAt *time.Time `json:"expires_at"`
	Note      string     `json:"note"`
}

func (p *PortalHTTP) handleAdminCreateInvite(c *gin.Context) {
	var req createInviteRequest
	if !bindJSONBody(c, &req) {
		return
	}
	actor, _ := currentUser(c)
	inv, errCreate := p.svc.CreateInvite(c.Request.Context(), CreateInviteInput{
		CreatedBy: actor.ID,
		MaxUses:   req.MaxUses,
		ExpiresAt: req.ExpiresAt,
		Note:      req.Note,
	})
	if errCreate != nil {
		writeServiceError(c, errCreate)
		return
	}
	p.audit.Add(AuditLogEntry{
		ActorID:    actor.ID,
		ActorName:  actor.Username,
		Action:     "admin.invite.create",
		TargetType: "invite",
		TargetID:   inv.ID,
		IPAddress:  c.GetString(ctxClientIPKey),
		Detail:     "code=" + inv.Code,
	})
	c.JSON(http.StatusCreated, gin.H{"invite": inv})
}

func (p *PortalHTTP) handleAdminDeleteInvite(c *gin.Context) {
	ctx := c.Request.Context()
	param := strings.TrimSpace(c.Param("code"))
	errDel := p.svc.DeleteInvite(ctx, param)
	if errors.Is(errDel, ErrNotFound) {
		invites, _, errList := p.svc.ListInvites(ctx, maxPageLimit, 0)
		if errList != nil {
			writeServiceError(c, errList)
			return
		}
		for _, inv := range invites {
			if strings.EqualFold(inv.Code, param) {
				errDel = p.svc.DeleteInvite(ctx, inv.ID)
				break
			}
		}
	}
	if errDel != nil {
		writeServiceError(c, errDel)
		return
	}
	actor, _ := currentUser(c)
	p.audit.Add(AuditLogEntry{
		ActorID:    actor.ID,
		ActorName:  actor.Username,
		Action:     "admin.invite.delete",
		TargetType: "invite",
		TargetID:   param,
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (p *PortalHTTP) handleAdminGetSettings(c *gin.Context) {
	settings, errGet := p.svc.GetSettings(c.Request.Context())
	if errGet != nil {
		writeServiceError(c, errGet)
		return
	}
	c.JSON(http.StatusOK, gin.H{"settings": settings})
}

type updateSettingsRequest struct {
	RegistrationMode     *string `json:"registration_mode"`
	DefaultUserMaxTokens *int    `json:"default_user_max_tokens"`
	DefaultDailyLimit    *int64  `json:"default_daily_token_limit"`
	Timezone             *string `json:"timezone"`
}

func (p *PortalHTTP) handleAdminUpdateSettings(c *gin.Context) {
	var req updateSettingsRequest
	if !bindJSONBody(c, &req) {
		return
	}
	settings, errUpd := p.svc.UpdateSettings(c.Request.Context(), UpdateSettingsInput{
		RegistrationMode:     req.RegistrationMode,
		DefaultUserMaxTokens: req.DefaultUserMaxTokens,
		DefaultDailyLimit:    req.DefaultDailyLimit,
		Timezone:             req.Timezone,
	})
	if errUpd != nil {
		writeServiceError(c, errUpd)
		return
	}
	actor, _ := currentUser(c)
	p.audit.Add(AuditLogEntry{
		ActorID:    actor.ID,
		ActorName:  actor.Username,
		Action:     "admin.settings.update",
		TargetType: "settings",
		TargetID:   "portal_settings",
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"settings": settings})
}

func (p *PortalHTTP) handleAdminAuditLogs(c *gin.Context) {
	limit, offset := parsePagination(c, defaultPageLimit)
	entries, total, errList := p.svc.store.ListAuditLogs(c.Request.Context(), limit, offset)
	if errList != nil {
		writeServiceError(c, errList)
		return
	}
	c.JSON(http.StatusOK, gin.H{"audit_logs": entries, "total": total, "limit": limit, "offset": offset})
}

func (p *PortalHTTP) handleAdminUsageSeries(c *gin.Context) {
	filter, errFilter := parseUsageFilter(c, "")
	if errFilter != nil {
		writeServiceError(c, errFilter)
		return
	}
	series, errQuery := p.svc.QueryUsageDaily(c.Request.Context(), filter)
	if errQuery != nil {
		writeServiceError(c, errQuery)
		return
	}
	if series == nil {
		series = []UsageDailyPoint{}
	}
	c.JSON(http.StatusOK, gin.H{"series": series})
}

func (p *PortalHTTP) handleAdminUsageModels(c *gin.Context) {
	filter, errFilter := parseUsageFilter(c, "")
	if errFilter != nil {
		writeServiceError(c, errFilter)
		return
	}
	models, errQuery := p.svc.QueryUsageByModel(c.Request.Context(), filter)
	if errQuery != nil {
		writeServiceError(c, errQuery)
		return
	}
	if models == nil {
		models = []UsageModelPoint{}
	}
	c.JSON(http.StatusOK, gin.H{"models": models})
}
