package accessportal

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/router-for-me/CLIProxyAPI/v8/extensions/accessportal/webui"
	log "github.com/sirupsen/logrus"
)

const (
	sessionCookieName   = "ap_session"
	sessionCookiePath   = "/access"
	csrfHeaderName      = "X-Access-Portal"
	csrfHeaderValue     = "1"
	maxJSONRequestBytes = 1 << 20
	authRateLimitPerMin = 20
	defaultPageLimit    = 50
	maxPageLimit        = 200
	minPageLimit        = 1
	ctxUserKey          = "accessportal_user"
	ctxSessionKey       = "accessportal_session"
	ctxSessionRawKey    = "accessportal_session_raw"
	ctxClientIPKey      = "accessportal_client_ip"
)

// AuditLogEntry records an administrative or security-relevant portal action.
type AuditLogEntry struct {
	ID         string    `json:"id"`
	ActorID    string    `json:"actor_id"`
	ActorName  string    `json:"actor_name"`
	Action     string    `json:"action"`
	TargetType string    `json:"target_type"`
	TargetID   string    `json:"target_id"`
	IPAddress  string    `json:"ip_address"`
	Detail     string    `json:"detail,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// auditLogger persists audit entries without failing the action that produced them.
type auditLogger struct {
	store Store
}

func (a *auditLogger) Add(entry AuditLogEntry) {
	entry.ID = uuid.NewString()
	entry.CreatedAt = time.Now().UTC()
	// The action already happened, so record it even if the client has disconnected.
	if errAdd := a.store.AddAuditLog(context.Background(), entry); errAdd != nil {
		log.WithError(errAdd).WithFields(log.Fields{
			"action":    entry.Action,
			"actor_id":  entry.ActorID,
			"target_id": entry.TargetID,
		}).Error("accessportal: failed to persist audit log entry")
	}
}

// PortalHTTP hosts the private Gin sub-router for /access and /access/api/v1.
type PortalHTTP struct {
	svc         *Service
	engine      *gin.Engine
	distFS      fs.FS
	authLimiter *RateLimiter
	audit       *auditLogger
}

// NewPortalHTTP constructs a PortalHTTP instance with its own isolated Gin sub-router.
func NewPortalHTTP(svc *Service, distFS fs.FS) (*PortalHTTP, error) {
	if svc == nil {
		return nil, fmt.Errorf("%w: service is required", ErrInvalidInput)
	}
	if distFS == nil {
		distFS = webui.DistFS()
	}

	sub := gin.New()
	sub.RedirectTrailingSlash = false
	sub.RedirectFixedPath = false

	trusted := svc.Config().TrustedProxies
	if len(trusted) == 0 {
		// Pass nil explicitly so Gin never defaults to trusting 0.0.0.0/0.
		if errTrust := sub.SetTrustedProxies(nil); errTrust != nil {
			return nil, fmt.Errorf("configure trusted proxies: %w", errTrust)
		}
	} else {
		if errTrust := sub.SetTrustedProxies(trusted); errTrust != nil {
			return nil, fmt.Errorf("configure trusted proxies: %w", errTrust)
		}
	}

	p := &PortalHTTP{
		svc:         svc,
		engine:      sub,
		distFS:      distFS,
		authLimiter: NewRateLimiter(svc.nowFunc),
		audit:       &auditLogger{store: svc.store},
	}
	p.registerSubRoutes()
	return p, nil
}

// RegisterRoutes mounts the access portal sub-router onto the parent Gin engine.
func (p *PortalHTTP) RegisterRoutes(engine *gin.Engine) {
	if p == nil || p.engine == nil || engine == nil {
		return
	}
	engine.GET("/access", p.serveSubRouter)
	engine.HEAD("/access", p.serveSubRouter)
	engine.Any("/access/*filepath", p.serveSubRouter)
}

// ServeHTTP implements http.Handler for direct testing.
func (p *PortalHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.engine.ServeHTTP(w, r)
}

func (p *PortalHTTP) serveSubRouter(c *gin.Context) {
	p.engine.ServeHTTP(c.Writer, c.Request)
}

func (p *PortalHTTP) registerSubRoutes() {
	p.engine.Use(gin.Recovery())

	p.engine.GET("/access", p.serveIndex)
	p.engine.HEAD("/access", p.serveIndex)
	p.engine.GET("/access/", p.serveIndex)
	p.engine.HEAD("/access/", p.serveIndex)
	p.engine.GET("/access/assets/*filepath", p.serveAsset)
	p.engine.HEAD("/access/assets/*filepath", p.serveAsset)

	v1 := p.engine.Group("/access/api/v1")
	{
		v1.GET("/public/info", p.handlePublicInfo)
		v1.POST("/auth/register", p.handleRegister)
		v1.POST("/auth/login", p.handleLogin)

		authed := v1.Group("")
		authed.Use(p.requireSession(), p.requireCSRF())
		{
			authed.POST("/auth/logout", p.handleLogout)
			authed.POST("/auth/logout-all", p.handleLogoutAll)

			authed.GET("/me", p.handleGetMe)
			authed.PATCH("/me", p.handlePatchMe)
			authed.POST("/me/password", p.handleChangePassword)
			authed.GET("/me/sessions", p.handleListMySessions)

			authed.GET("/tokens", p.handleListTokens)
			authed.POST("/tokens", p.handleCreateToken)
			authed.POST("/tokens/:id/rotate", p.handleRotateToken)
			authed.PATCH("/tokens/:id", p.handleUpdateToken)
			authed.DELETE("/tokens/:id", p.handleDeleteToken)

			authed.GET("/usage/summary", p.handleUsageSummary)
			authed.GET("/usage/series", p.handleUsageSeries)
			authed.GET("/usage/models", p.handleUsageModels)
			authed.GET("/usage/events", p.handleUsageEvents)
			authed.GET("/usage/export", p.handleUserUsageExport)

			admin := authed.Group("/admin")
			admin.Use(p.requireAdmin())
			{
				admin.GET("/overview", p.handleAdminOverview)
				admin.GET("/models", p.handleAdminModels)
				admin.GET("/users", p.handleAdminListUsers)
				admin.POST("/users", p.handleAdminCreateUser)
				admin.GET("/users/:id", p.handleAdminGetUser)
				admin.PATCH("/users/:id", p.handleAdminUpdateUser)
				admin.DELETE("/users/:id", p.handleAdminDeleteUser)
				admin.GET("/tokens", p.handleAdminListTokens)
				admin.POST("/users/:id/tokens", p.handleAdminCreateUserToken)
				admin.PATCH("/tokens/:id", p.handleAdminUpdateToken)
				admin.POST("/tokens/:id/rotate", p.handleAdminRotateToken)
				admin.DELETE("/tokens/:id", p.handleAdminDeleteToken)
				admin.GET("/invites", p.handleAdminListInvites)
				admin.POST("/invites", p.handleAdminCreateInvite)
				admin.DELETE("/invites/:code", p.handleAdminDeleteInvite)
				admin.GET("/settings", p.handleAdminGetSettings)
				admin.PATCH("/settings", p.handleAdminUpdateSettings)
				admin.GET("/audit-logs", p.handleAdminAuditLogs)
				admin.GET("/usage/series", p.handleAdminUsageSeries)
				admin.GET("/usage/models", p.handleAdminUsageModels)
				admin.GET("/usage/export", p.handleAdminUsageExport)
			}
		}
	}

	p.engine.NoRoute(func(c *gin.Context) {
		reqPath := c.Request.URL.Path
		if reqPath == "/access/api" || strings.HasPrefix(reqPath, "/access/api/") {
			c.JSON(http.StatusNotFound, gin.H{"error": "not_found", "message": "API endpoint not found"})
			return
		}
		if strings.HasPrefix(reqPath, "/access/assets/") {
			c.String(http.StatusNotFound, "404 page not found")
			return
		}
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead {
			p.serveIndex(c)
			return
		}
		c.String(http.StatusNotFound, "404 page not found")
	})
}

func (p *PortalHTTP) serveIndex(c *gin.Context) {
	data, errRead := fs.ReadFile(p.distFS, "index.html")
	if errRead != nil {
		c.String(http.StatusNotFound, "404 page not found")
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/html; charset=utf-8", data)
}

func (p *PortalHTTP) serveAsset(c *gin.Context) {
	rel := strings.TrimPrefix(c.Param("filepath"), "/")
	cleaned := path.Clean(rel)
	if cleaned == "." || cleaned == "" || strings.HasPrefix(cleaned, "..") || strings.Contains(cleaned, "/../") {
		c.String(http.StatusNotFound, "404 page not found")
		return
	}
	assetPath := path.Join("assets", cleaned)
	info, errStat := fs.Stat(p.distFS, assetPath)
	if errStat != nil || info.IsDir() {
		c.String(http.StatusNotFound, "404 page not found")
		return
	}
	data, errRead := fs.ReadFile(p.distFS, assetPath)
	if errRead != nil {
		c.String(http.StatusNotFound, "404 page not found")
		return
	}
	contentType := mime.TypeByExtension(path.Ext(assetPath))
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	c.Header("Cache-Control", "public, max-age=31536000, immutable")
	c.Data(http.StatusOK, contentType, data)
}

func (p *PortalHTTP) requireSession() gin.HandlerFunc {
	return func(c *gin.Context) {
		rawCookie, errCookie := c.Cookie(sessionCookieName)
		if errCookie != nil || strings.TrimSpace(rawCookie) == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": "authentication required"})
			return
		}
		sess, user, errAuth := p.svc.AuthenticateSession(c.Request.Context(), rawCookie)
		if errAuth != nil {
			writeServiceError(c, errAuth)
			c.Abort()
			return
		}
		c.Set(ctxUserKey, user)
		c.Set(ctxSessionKey, sess)
		c.Set(ctxSessionRawKey, rawCookie)
		c.Set(ctxClientIPKey, ResolveClientIP(c.Request, p.svc.TrustedProxies()).String())
		c.Next()
	}
}

func (p *PortalHTTP) requireCSRF() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
			if strings.TrimSpace(c.GetHeader(csrfHeaderName)) != csrfHeaderValue {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "csrf_required", "message": "missing or invalid X-Access-Portal header"})
				return
			}
		}
		c.Next()
	}
}

func (p *PortalHTTP) requireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentUser(c)
		if !ok || user.Role != RoleAdmin || user.Status != UserStatusActive {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "forbidden", "message": "admin access required"})
			return
		}
		c.Next()
	}
}

func (p *PortalHTTP) enforceAuthRateLimit(c *gin.Context, action string) bool {
	ip := ResolveClientIP(c.Request, p.svc.TrustedProxies())
	key := "auth:" + action + ":unknown"
	if ip.IsValid() {
		key = "auth:" + action + ":" + ip.String()
	}
	allowed, _, retryAfter := p.authLimiter.Allow(key, authRateLimitPerMin)
	if !allowed {
		secs := int(retryAfter.Seconds())
		if secs < 1 {
			secs = 1
		}
		c.Header("Retry-After", strconv.Itoa(secs))
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "rate_limited", "message": "too many authentication attempts"})
		return false
	}
	return true
}

func (p *PortalHTTP) setSessionCookie(c *gin.Context, rawToken string, ttl time.Duration) {
	maxAge := int(ttl.Seconds())
	if maxAge <= 0 {
		maxAge = int(defaultSessionTTL.Seconds())
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     sessionCookieName,
		Value:    rawToken,
		Path:     sessionCookiePath,
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   p.isCookieSecure(c.Request),
		SameSite: http.SameSiteLaxMode,
	})
}

func (p *PortalHTTP) clearSessionCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     sessionCookiePath,
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   p.isCookieSecure(c.Request),
		SameSite: http.SameSiteLaxMode,
	})
}

func (p *PortalHTTP) isCookieSecure(r *http.Request) bool {
	switch p.svc.Config().CookieSecure {
	case CookieSecureTrue:
		return true
	case CookieSecureFalse:
		return false
	default:
		return IsRequestHTTPS(r, p.svc.TrustedProxies())
	}
}

func (p *PortalHTTP) handlePublicInfo(c *gin.Context) {
	ctx := c.Request.Context()
	settings, errSettings := p.svc.GetSettings(ctx)
	if errSettings != nil {
		writeServiceError(c, errSettings)
		return
	}
	_, totalUsers, errUsers := p.svc.ListUsers(ctx, 1, 0)
	if errUsers != nil {
		writeServiceError(c, errUsers)
		return
	}
	cfg := p.svc.Config()
	tz := settings.Timezone
	if tz == "" {
		tz = cfg.Timezone
	}
	c.JSON(http.StatusOK, gin.H{
		"registration_mode":         settings.RegistrationMode,
		"default_user_max_tokens":   settings.DefaultUserMaxTokens,
		"default_daily_token_limit": settings.DefaultDailyLimit,
		"base_url":                  cfg.BaseURL,
		"timezone":                  tz,
		"has_users":                 totalUsers > 0,
	})
}

type registerRequest struct {
	Username   string `json:"username"`
	Email      string `json:"email"`
	Password   string `json:"password"`
	InviteCode string `json:"invite_code"`
}

func (p *PortalHTTP) handleRegister(c *gin.Context) {
	if !p.enforceAuthRateLimit(c, "register") {
		return
	}
	var req registerRequest
	if !bindJSONBody(c, &req) {
		return
	}
	user, rawToken, errReg := p.svc.Register(c.Request.Context(), RegisterInput{
		Username:   req.Username,
		Email:      req.Email,
		Password:   req.Password,
		InviteCode: req.InviteCode,
	})
	if errReg != nil {
		writeServiceError(c, errReg)
		return
	}
	clientIP := ResolveClientIP(c.Request, p.svc.TrustedProxies()).String()
	p.audit.Add(AuditLogEntry{
		ActorID:    user.ID,
		ActorName:  user.Username,
		Action:     "user.register",
		TargetType: "user",
		TargetID:   user.ID,
		IPAddress:  clientIP,
		Detail:     "status=" + user.Status,
	})
	resp := gin.H{"user": user}
	if rawToken != "" {
		resp["api_token"] = rawToken
	}
	c.JSON(http.StatusCreated, resp)
}

type loginRequest struct {
	Identifier string `json:"identifier"`
	Username   string `json:"username"`
	Email      string `json:"email"`
	Password   string `json:"password"`
}

func (p *PortalHTTP) handleLogin(c *gin.Context) {
	if !p.enforceAuthRateLimit(c, "login") {
		return
	}
	var req loginRequest
	if !bindJSONBody(c, &req) {
		return
	}
	identifier := strings.TrimSpace(req.Identifier)
	if identifier == "" {
		identifier = strings.TrimSpace(req.Username)
	}
	if identifier == "" {
		identifier = strings.TrimSpace(req.Email)
	}
	clientIP := ResolveClientIP(c.Request, p.svc.TrustedProxies()).String()
	user, rawToken, sess, errLogin := p.svc.Login(c.Request.Context(), identifier, req.Password, c.Request.UserAgent(), clientIP)
	if errLogin != nil {
		writeServiceError(c, errLogin)
		return
	}
	p.setSessionCookie(c, rawToken, p.svc.Config().SessionTTL)
	p.audit.Add(AuditLogEntry{
		ActorID:    user.ID,
		ActorName:  user.Username,
		Action:     "auth.login",
		TargetType: "session",
		TargetID:   sess.ID,
		IPAddress:  clientIP,
	})
	c.JSON(http.StatusOK, gin.H{"user": user, "expires_at": sess.ExpiresAt})
}

func (p *PortalHTTP) handleLogout(c *gin.Context) {
	rawToken, _ := c.Get(ctxSessionRawKey)
	if tok, ok := rawToken.(string); ok && tok != "" {
		if errOut := p.svc.Logout(c.Request.Context(), tok); errOut != nil {
			writeServiceError(c, errOut)
			return
		}
	}
	p.clearSessionCookie(c)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (p *PortalHTTP) handleLogoutAll(c *gin.Context) {
	user, _ := currentUser(c)
	if errDel := p.svc.store.DeleteUserSessions(c.Request.Context(), user.ID, ""); errDel != nil {
		writeServiceError(c, errDel)
		return
	}
	p.clearSessionCookie(c)
	p.audit.Add(AuditLogEntry{
		ActorID:    user.ID,
		ActorName:  user.Username,
		Action:     "auth.logout_all",
		TargetType: "user",
		TargetID:   user.ID,
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (p *PortalHTTP) handleGetMe(c *gin.Context) {
	user, _ := currentUser(c)
	c.JSON(http.StatusOK, gin.H{"user": user})
}

func (p *PortalHTTP) handlePatchMe(c *gin.Context) {
	var body map[string]any
	if !bindJSONBody(c, &body) {
		return
	}
	for _, forbidden := range []string{"role", "status", "max_tokens", "daily_token_limit", "weekly_token_limit", "monthly_token_limit"} {
		if _, exists := body[forbidden]; exists {
			c.JSON(http.StatusForbidden, gin.H{"error": "forbidden", "message": "cannot modify privileged field " + forbidden})
			return
		}
	}
	user, _ := currentUser(c)
	if rawDN, exists := body["display_name"]; exists {
		dn, okStr := rawDN.(string)
		if !okStr {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_input", "message": "display_name must be a string"})
			return
		}
		updated, errUpd := p.svc.UpdateDisplayName(c.Request.Context(), user.ID, dn)
		if errUpd != nil {
			writeServiceError(c, errUpd)
			return
		}
		user = updated
	}
	c.JSON(http.StatusOK, gin.H{"user": user})
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (p *PortalHTTP) handleChangePassword(c *gin.Context) {
	var req changePasswordRequest
	if !bindJSONBody(c, &req) {
		return
	}
	user, _ := currentUser(c)
	sess, _ := currentSession(c)
	if errPw := p.svc.UpdatePassword(c.Request.Context(), user.ID, req.CurrentPassword, req.NewPassword, sess.ID); errPw != nil {
		writeServiceError(c, errPw)
		return
	}
	p.audit.Add(AuditLogEntry{
		ActorID:    user.ID,
		ActorName:  user.Username,
		Action:     "user.password_change",
		TargetType: "user",
		TargetID:   user.ID,
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (p *PortalHTTP) handleListMySessions(c *gin.Context) {
	sess, ok := currentSession(c)
	if !ok {
		c.JSON(http.StatusOK, gin.H{"sessions": []Session{}, "total": 0})
		return
	}
	c.JSON(http.StatusOK, gin.H{"sessions": []Session{sess}, "total": 1})
}

func (p *PortalHTTP) handleListTokens(c *gin.Context) {
	user, _ := currentUser(c)
	tokens, errList := p.svc.ListTokensByUser(c.Request.Context(), user.ID)
	if errList != nil {
		writeServiceError(c, errList)
		return
	}
	if tokens == nil {
		tokens = []APIToken{}
	}
	c.JSON(http.StatusOK, gin.H{"tokens": tokens, "total": len(tokens)})
}

type createTokenRequest struct {
	Name              string     `json:"name"`
	ExpiresAt         *time.Time `json:"expires_at"`
	DailyTokenLimit   int64      `json:"daily_token_limit"`
	WeeklyTokenLimit  int64      `json:"weekly_token_limit"`
	MonthlyTokenLimit int64      `json:"monthly_token_limit"`
	DailyRequestLimit int64      `json:"daily_request_limit"`
	RPMLimit          int        `json:"rpm_limit"`
	AllowedModels     []string   `json:"allowed_models"`
	AllowedIPs        []string   `json:"allowed_ips"`
}

func (p *PortalHTTP) handleCreateToken(c *gin.Context) {
	var req createTokenRequest
	if !bindJSONBody(c, &req) {
		return
	}
	user, _ := currentUser(c)
	tok, raw, errCreate := p.svc.CreateToken(c.Request.Context(), CreateTokenInput{
		UserID:            user.ID,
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
	p.audit.Add(AuditLogEntry{
		ActorID:    user.ID,
		ActorName:  user.Username,
		Action:     "token.create",
		TargetType: "token",
		TargetID:   tok.ID,
		IPAddress:  c.GetString(ctxClientIPKey),
		Detail:     "name=" + tok.Name,
	})
	c.JSON(http.StatusCreated, gin.H{"token": tok, "raw_token": raw})
}

func (p *PortalHTTP) handleRotateToken(c *gin.Context) {
	user, _ := currentUser(c)
	tok, errGet := p.svc.GetTokenByID(c.Request.Context(), c.Param("id"))
	if errGet != nil {
		writeServiceError(c, errGet)
		return
	}
	if tok.UserID != user.ID {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden", "message": "token belongs to another user"})
		return
	}
	updated, raw, errRotate := p.svc.RotateToken(c.Request.Context(), tok.ID)
	if errRotate != nil {
		writeServiceError(c, errRotate)
		return
	}
	p.audit.Add(AuditLogEntry{
		ActorID:    user.ID,
		ActorName:  user.Username,
		Action:     "token.rotate",
		TargetType: "token",
		TargetID:   tok.ID,
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"token": updated, "raw_token": raw})
}

type updateTokenRequest struct {
	Name              *string    `json:"name"`
	Disabled          *bool      `json:"disabled"`
	Revoked           *bool      `json:"revoked"`
	ExpiresAt         *time.Time `json:"expires_at"`
	ClearExpiresAt    bool       `json:"clear_expires_at"`
	DailyTokenLimit   *int64     `json:"daily_token_limit"`
	WeeklyTokenLimit  *int64     `json:"weekly_token_limit"`
	MonthlyTokenLimit *int64     `json:"monthly_token_limit"`
	DailyRequestLimit *int64     `json:"daily_request_limit"`
	RPMLimit          *int       `json:"rpm_limit"`
	AllowedModels     *[]string  `json:"allowed_models"`
	AllowedIPs        *[]string  `json:"allowed_ips"`
}

func (p *PortalHTTP) handleUpdateToken(c *gin.Context) {
	var req updateTokenRequest
	if !bindJSONBody(c, &req) {
		return
	}
	user, _ := currentUser(c)
	tok, errGet := p.svc.GetTokenByID(c.Request.Context(), c.Param("id"))
	if errGet != nil {
		writeServiceError(c, errGet)
		return
	}
	if tok.UserID != user.ID {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden", "message": "token belongs to another user"})
		return
	}
	if user.Role != RoleAdmin {
		if req.DailyTokenLimit != nil || req.WeeklyTokenLimit != nil || req.MonthlyTokenLimit != nil ||
			req.DailyRequestLimit != nil || req.RPMLimit != nil ||
			req.AllowedModels != nil || req.AllowedIPs != nil ||
			req.ExpiresAt != nil || req.ClearExpiresAt {
			c.JSON(http.StatusForbidden, gin.H{"error": "forbidden", "message": "only administrators can modify token limits or restrictions"})
			return
		}
	}
	updated, errUpd := p.svc.UpdateToken(c.Request.Context(), tok.ID, UpdateTokenInput{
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
	p.audit.Add(AuditLogEntry{
		ActorID:    user.ID,
		ActorName:  user.Username,
		Action:     "token.update",
		TargetType: "token",
		TargetID:   tok.ID,
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"token": updated})
}

func (p *PortalHTTP) handleDeleteToken(c *gin.Context) {
	user, _ := currentUser(c)
	tok, errGet := p.svc.GetTokenByID(c.Request.Context(), c.Param("id"))
	if errGet != nil {
		writeServiceError(c, errGet)
		return
	}
	if tok.UserID != user.ID {
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden", "message": "token belongs to another user"})
		return
	}
	if errDel := p.svc.DeleteToken(c.Request.Context(), tok.ID); errDel != nil {
		writeServiceError(c, errDel)
		return
	}
	p.audit.Add(AuditLogEntry{
		ActorID:    user.ID,
		ActorName:  user.Username,
		Action:     "token.delete",
		TargetType: "token",
		TargetID:   tok.ID,
		IPAddress:  c.GetString(ctxClientIPKey),
	})
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (p *PortalHTTP) handleUsageSummary(c *gin.Context) {
	user, _ := currentUser(c)
	loc, errLoc := parseOptionalLocation(c, p.svc.Config().Location)
	if errLoc != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_timezone", "message": errLoc.Error()})
		return
	}
	filter, errFilter := parseUsageFilter(c, user.ID)
	if errFilter != nil {
		writeServiceError(c, errFilter)
		return
	}
	todayDate, weekStart, monthStart := PortalDates(p.svc.nowFunc(), loc)
	today, week, month, errQuery := p.svc.store.QueryUsageSummary(c.Request.Context(), filter, todayDate, weekStart, monthStart)
	if errQuery != nil {
		writeServiceError(c, errQuery)
		return
	}
	c.JSON(http.StatusOK, gin.H{"today": today, "week": week, "month": month})
}

func (p *PortalHTTP) handleUsageSeries(c *gin.Context) {
	user, _ := currentUser(c)
	filter, errFilter := parseUsageFilter(c, user.ID)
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

func (p *PortalHTTP) handleUsageModels(c *gin.Context) {
	user, _ := currentUser(c)
	filter, errFilter := parseUsageFilter(c, user.ID)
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

func (p *PortalHTTP) handleUsageEvents(c *gin.Context) {
	user, _ := currentUser(c)
	limit, offset := parsePagination(c, defaultPageLimit)
	filter, errFilter := parseUsageFilter(c, user.ID)
	if errFilter != nil {
		writeServiceError(c, errFilter)
		return
	}
	filter.Limit = limit
	filter.Offset = offset
	events, total, errQuery := p.svc.QueryUsageEvents(c.Request.Context(), filter)
	if errQuery != nil {
		writeServiceError(c, errQuery)
		return
	}
	if events == nil {
		events = []UsageEvent{}
	}
	c.JSON(http.StatusOK, gin.H{"events": events, "total": total, "limit": limit, "offset": offset})
}

func currentUser(c *gin.Context) (User, bool) {
	val, exists := c.Get(ctxUserKey)
	if !exists {
		return User{}, false
	}
	u, ok := val.(User)
	return u, ok
}

func currentSession(c *gin.Context) (Session, bool) {
	val, exists := c.Get(ctxSessionKey)
	if !exists {
		return Session{}, false
	}
	s, ok := val.(Session)
	return s, ok
}

func bindJSONBody(c *gin.Context, dst any) bool {
	if c.Request == nil || c.Request.Body == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json", "message": "request body is required"})
		return false
	}
	raw, errRead := io.ReadAll(io.LimitReader(c.Request.Body, maxJSONRequestBytes+1))
	if errRead != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json", "message": "failed to read request body"})
		return false
	}
	if int64(len(raw)) > maxJSONRequestBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "body_too_large", "message": "request body exceeds maximum size"})
		return false
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json", "message": "empty JSON body"})
		return false
	}
	if errUnmarshal := json.Unmarshal(raw, dst); errUnmarshal != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_json", "message": "malformed JSON request body"})
		return false
	}
	return true
}

func parsePagination(c *gin.Context, defaultLimit int) (limit, offset int) {
	limit = defaultLimit
	if rawLimit := strings.TrimSpace(c.Query("limit")); rawLimit != "" {
		if parsed, errConv := strconv.Atoi(rawLimit); errConv == nil {
			limit = parsed
		}
	}
	if limit < minPageLimit {
		limit = minPageLimit
	}
	if limit > maxPageLimit {
		limit = maxPageLimit
	}

	if rawOffset := strings.TrimSpace(c.Query("offset")); rawOffset != "" {
		if parsed, errConv := strconv.Atoi(rawOffset); errConv == nil && parsed >= 0 {
			offset = parsed
		}
	} else if rawPage := strings.TrimSpace(c.Query("page")); rawPage != "" {
		if page, errConv := strconv.Atoi(rawPage); errConv == nil && page > 1 {
			offset = (page - 1) * limit
		}
	}
	return limit, offset
}

func parseUsageFilter(c *gin.Context, forcedUserID string) (UsageFilter, error) {
	userID := forcedUserID
	if userID == "" {
		userID = strings.TrimSpace(c.Query("user_id"))
	}
	fromDate := strings.TrimSpace(c.Query("from"))
	if fromDate != "" {
		if _, errFrom := time.Parse("2006-01-02", fromDate); errFrom != nil {
			return UsageFilter{}, fmt.Errorf("%w: invalid from date %q (expected YYYY-MM-DD)", ErrInvalidInput, fromDate)
		}
	}
	toDate := strings.TrimSpace(c.Query("to"))
	if toDate != "" {
		if _, errTo := time.Parse("2006-01-02", toDate); errTo != nil {
			return UsageFilter{}, fmt.Errorf("%w: invalid to date %q (expected YYYY-MM-DD)", ErrInvalidInput, toDate)
		}
	}
	return UsageFilter{
		UserID:   userID,
		TokenID:  strings.TrimSpace(c.Query("token_id")),
		Model:    strings.TrimSpace(c.Query("model")),
		FromDate: fromDate,
		ToDate:   toDate,
	}, nil
}

func parseOptionalLocation(c *gin.Context, fallback *time.Location) (*time.Location, error) {
	tz := strings.TrimSpace(c.Query("tz"))
	if tz == "" {
		if fallback != nil {
			return fallback, nil
		}
		return time.UTC, nil
	}
	loc, errLoc := time.LoadLocation(tz)
	if errLoc != nil {
		return nil, fmt.Errorf("invalid timezone %q", tz)
	}
	return loc, nil
}

func writeServiceError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found", "message": err.Error()})
	case errors.Is(err, ErrConflict), errors.Is(err, ErrLastAdmin):
		c.JSON(http.StatusConflict, gin.H{"error": "conflict", "message": err.Error()})
	case errors.Is(err, ErrUnauthorized):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "unauthorized", "message": err.Error()})
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrUserPending), errors.Is(err, ErrUserSuspended),
		errors.Is(err, ErrModelNotAllowed), errors.Is(err, ErrIPNotAllowed):
		c.JSON(http.StatusForbidden, gin.H{"error": "forbidden", "message": err.Error()})
	case errors.Is(err, ErrRateLimited), errors.Is(err, ErrQuotaExceeded):
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "rate_limited", "message": err.Error()})
	case errors.Is(err, ErrInvalidInput), errors.Is(err, ErrInvalidInvite),
		errors.Is(err, ErrInviteExhausted), errors.Is(err, ErrInviteExpired),
		errors.Is(err, ErrMaxTokensReached), errors.Is(err, ErrSchemaInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid_input", "message": err.Error()})
	default:
		log.WithError(err).Error("accessportal: internal HTTP error")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "internal_error", "message": "internal server error"})
	}
}
