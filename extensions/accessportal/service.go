package accessportal

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Service coordinates access portal business logic across users, sessions, invites, tokens, and usage.
type Service struct {
	store   Store
	cfg     Config
	trusted *TrustedProxyMatcher
	limiter *RateLimiter
	nowFunc func() time.Time
}

// NewService constructs a Service.
func NewService(store Store, cfg Config, limiter *RateLimiter, nowFunc func() time.Time) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: store is required", ErrInvalidInput)
	}
	if cfg.Location == nil {
		loc, errLoc := time.LoadLocation(defaultTimezone)
		if errLoc != nil {
			loc = time.UTC
		}
		cfg.Location = loc
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = defaultSessionTTL
	}
	if cfg.DefaultMaxTokens <= 0 {
		cfg.DefaultMaxTokens = defaultMaxTokens
	}
	if cfg.DefaultRegistrationMode == "" {
		cfg.DefaultRegistrationMode = RegModeOpen
	}
	trusted, errTrusted := NewTrustedProxyMatcher(cfg.TrustedProxies)
	if errTrusted != nil {
		return nil, errTrusted
	}
	if limiter == nil {
		limiter = NewRateLimiter(nowFunc)
	}
	if nowFunc == nil {
		nowFunc = time.Now
	}
	return &Service{
		store:   store,
		cfg:     cfg,
		trusted: trusted,
		limiter: limiter,
		nowFunc: nowFunc,
	}, nil
}

// TrustedProxies returns the configured TrustedProxyMatcher.
func (s *Service) TrustedProxies() *TrustedProxyMatcher {
	return s.trusted
}

// Config returns the service configuration.
func (s *Service) Config() Config {
	return s.cfg
}

// BootstrapAdmin creates the initial admin from environment credentials when no users exist.
// Public registration never grants admin, so an empty portal without credentials is an error.
func (s *Service) BootstrapAdmin(ctx context.Context) error {
	_, total, errList := s.store.ListUsers(ctx, 1, 0)
	if errList != nil {
		return errList
	}
	if total > 0 {
		return nil
	}
	if s.cfg.AdminUsername == "" || s.cfg.AdminEmail == "" || s.cfg.AdminPassword == "" {
		return fmt.Errorf("%w: ACCESS_PORTAL_ADMIN_USERNAME, ACCESS_PORTAL_ADMIN_EMAIL and ACCESS_PORTAL_ADMIN_PASSWORD are required until the first admin exists", ErrInvalidInput)
	}
	_, _, errReg := s.Register(ctx, RegisterInput{
		Username:       s.cfg.AdminUsername,
		Email:          s.cfg.AdminEmail,
		Password:       s.cfg.AdminPassword,
		BootstrapAdmin: true,
	})
	if errors.Is(errReg, ErrConflict) {
		return nil
	}
	return errReg
}

// Register validates input, hashes the password, registers a new user, and issues a default API token if active.
func (s *Service) Register(ctx context.Context, input RegisterInput) (User, string, error) {
	username := strings.TrimSpace(input.Username)
	if len(username) < 3 || len(username) > 64 {
		return User{}, "", fmt.Errorf("%w: username must be 3-64 characters", ErrInvalidInput)
	}
	email := strings.ToLower(strings.TrimSpace(input.Email))
	if _, errMail := mail.ParseAddress(email); errMail != nil || !strings.Contains(email, "@") {
		return User{}, "", fmt.Errorf("%w: invalid email address", ErrInvalidInput)
	}
	pwHash, errHash := HashPassword(input.Password)
	if errHash != nil {
		return User{}, "", errHash
	}
	input.Username = username
	input.Email = email
	user, errReg := s.store.RegisterUser(ctx, input, pwHash, 0, 0, s.nowFunc())
	if errReg != nil {
		return User{}, "", errReg
	}
	var rawToken string
	// The bootstrap admin has no client to show a one-time token to.
	if user.Status == UserStatusActive && !input.BootstrapAdmin {
		_, tokRaw, errTok := s.CreateToken(ctx, CreateTokenInput{
			UserID: user.ID,
			Name:   "Default Token",
		})
		if errTok != nil {
			return User{}, "", errTok
		}
		rawToken = tokRaw
	}
	return user, rawToken, nil
}

// Login authenticates a user by username or email and creates a new session.
func (s *Service) Login(ctx context.Context, identifier, password, userAgent, ip string) (User, string, Session, error) {
	if strings.TrimSpace(identifier) == "" || password == "" {
		return User{}, "", Session{}, ErrUnauthorized
	}
	user, errUser := s.store.GetUserByUsernameOrEmail(ctx, identifier)
	if errors.Is(errUser, ErrNotFound) {
		// Spend the same bcrypt time as a real check so timing does not reveal valid accounts.
		VerifyPassword(dummyPasswordHash(), password)
		return User{}, "", Session{}, ErrUnauthorized
	}
	if errUser != nil {
		return User{}, "", Session{}, errUser
	}
	if !VerifyPassword(user.PasswordHash, password) {
		return User{}, "", Session{}, ErrUnauthorized
	}
	switch user.Status {
	case UserStatusPending:
		return User{}, "", Session{}, ErrUserPending
	case UserStatusSuspended:
		return User{}, "", Session{}, ErrUserSuspended
	case UserStatusActive:
	default:
		return User{}, "", Session{}, ErrForbidden
	}

	rawToken, tokenHash, errTok := GenerateSessionToken()
	if errTok != nil {
		return User{}, "", Session{}, errTok
	}
	now := s.nowFunc().UTC()
	sess := Session{
		ID:        uuid.NewString(),
		UserID:    user.ID,
		TokenHash: tokenHash,
		UserAgent: userAgent,
		IPAddress: ip,
		ExpiresAt: now.Add(s.cfg.SessionTTL),
		CreatedAt: now,
	}
	if errCreate := s.store.CreateSession(ctx, sess); errCreate != nil {
		return User{}, "", Session{}, errCreate
	}
	return user, rawToken, sess, nil
}

// Logout invalidates the session for rawToken.
func (s *Service) Logout(ctx context.Context, rawToken string) error {
	if strings.TrimSpace(rawToken) == "" {
		return nil
	}
	return s.store.DeleteSession(ctx, HashToken(rawToken))
}

// AuthenticateSession validates a raw session token and returns the session and active user.
func (s *Service) AuthenticateSession(ctx context.Context, rawToken string) (Session, User, error) {
	if strings.TrimSpace(rawToken) == "" {
		return Session{}, User{}, ErrUnauthorized
	}
	sess, user, errSess := s.store.GetSessionByTokenHash(ctx, HashToken(rawToken), s.nowFunc())
	if errors.Is(errSess, ErrNotFound) || errors.Is(errSess, ErrUnauthorized) {
		return Session{}, User{}, ErrUnauthorized
	}
	if errSess != nil {
		return Session{}, User{}, errSess
	}
	if user.Status != UserStatusActive {
		return Session{}, User{}, ErrForbidden
	}
	return sess, user, nil
}

// CreateToken creates a new API token for a user, returning the persisted token and one-time raw secret.
func (s *Service) CreateToken(ctx context.Context, input CreateTokenInput) (APIToken, string, error) {
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return APIToken{}, "", fmt.Errorf("%w: token name is required", ErrInvalidInput)
	}
	if input.DailyTokenLimit < 0 || input.WeeklyTokenLimit < 0 || input.MonthlyTokenLimit < 0 || input.DailyRequestLimit < 0 || input.RPMLimit < 0 {
		return APIToken{}, "", fmt.Errorf("%w: token limits cannot be negative", ErrInvalidInput)
	}
	ips, errIPs := ValidateIPAllowlist(input.AllowedIPs)
	if errIPs != nil {
		return APIToken{}, "", errIPs
	}
	models := normalizeAllowedModels(input.AllowedModels)

	raw, hash, prefix, errGen := GenerateAPIToken()
	if errGen != nil {
		return APIToken{}, "", errGen
	}
	now := s.nowFunc().UTC()
	var exp *time.Time
	if input.ExpiresAt != nil {
		t := input.ExpiresAt.UTC()
		exp = &t
	}
	tok := APIToken{
		ID:                NewTokenID(),
		UserID:            input.UserID,
		Name:              name,
		TokenHash:         hash,
		TokenPrefix:       prefix,
		ExpiresAt:         exp,
		DailyTokenLimit:   maxInt64(0, input.DailyTokenLimit),
		WeeklyTokenLimit:  maxInt64(0, input.WeeklyTokenLimit),
		MonthlyTokenLimit: maxInt64(0, input.MonthlyTokenLimit),
		DailyRequestLimit: maxInt64(0, input.DailyRequestLimit),
		RPMLimit:          maxInt(0, input.RPMLimit),
		AllowedModels:     models,
		AllowedIPs:        ips,
		CreatedAt:         now,
		UpdatedAt:         now,
	}
	created, errCreate := s.store.CreateToken(ctx, tok)
	if errCreate != nil {
		return APIToken{}, "", errCreate
	}
	return created, raw, nil
}

// RotateToken replaces a token's secret in-place while preserving its ID and usage counters.
func (s *Service) RotateToken(ctx context.Context, id string) (APIToken, string, error) {
	raw, hash, prefix, errGen := GenerateAPIToken()
	if errGen != nil {
		return APIToken{}, "", errGen
	}
	updated, errRotate := s.store.RotateToken(ctx, id, hash, prefix, s.nowFunc())
	if errRotate != nil {
		return APIToken{}, "", errRotate
	}
	return updated, raw, nil
}

// UpdateToken validates and applies mutable fields on an API token.
func (s *Service) UpdateToken(ctx context.Context, id string, input UpdateTokenInput) (APIToken, error) {
	if input.Name != nil {
		trimmed := strings.TrimSpace(*input.Name)
		if trimmed == "" {
			return APIToken{}, fmt.Errorf("%w: token name cannot be empty", ErrInvalidInput)
		}
		input.Name = &trimmed
	}
	if input.AllowedIPs != nil {
		ips, errIPs := ValidateIPAllowlist(*input.AllowedIPs)
		if errIPs != nil {
			return APIToken{}, errIPs
		}
		input.AllowedIPs = &ips
	}
	if input.AllowedModels != nil {
		models := normalizeAllowedModels(*input.AllowedModels)
		input.AllowedModels = &models
	}
	if (input.DailyTokenLimit != nil && *input.DailyTokenLimit < 0) ||
		(input.WeeklyTokenLimit != nil && *input.WeeklyTokenLimit < 0) ||
		(input.MonthlyTokenLimit != nil && *input.MonthlyTokenLimit < 0) ||
		(input.DailyRequestLimit != nil && *input.DailyRequestLimit < 0) ||
		(input.RPMLimit != nil && *input.RPMLimit < 0) {
		return APIToken{}, fmt.Errorf("%w: token limits cannot be negative", ErrInvalidInput)
	}
	return s.store.UpdateToken(ctx, id, input, s.nowFunc())
}

func (s *Service) GetTokenByID(ctx context.Context, id string) (APIToken, error) {
	return s.store.GetTokenByID(ctx, id)
}

func (s *Service) ListTokensByUser(ctx context.Context, userID string) ([]APIToken, error) {
	return s.store.ListTokensByUser(ctx, userID)
}

func (s *Service) ListAllTokens(ctx context.Context, userID string, limit, offset int) ([]APIToken, int, error) {
	return s.store.ListAllTokens(ctx, userID, limit, offset)
}

func (s *Service) DeleteToken(ctx context.Context, id string) error {
	return s.store.DeleteToken(ctx, id)
}

func (s *Service) CreateInvite(ctx context.Context, input CreateInviteInput) (InviteCode, error) {
	if input.MaxUses <= 0 {
		input.MaxUses = 1
	}
	code, errCode := GenerateInviteCode()
	if errCode != nil {
		return InviteCode{}, errCode
	}
	var exp *time.Time
	if input.ExpiresAt != nil {
		t := input.ExpiresAt.UTC()
		exp = &t
	}
	inv := InviteCode{
		ID:        uuid.NewString(),
		Code:      code,
		CreatedBy: input.CreatedBy,
		MaxUses:   input.MaxUses,
		ExpiresAt: exp,
		Note:      strings.TrimSpace(input.Note),
		CreatedAt: s.nowFunc().UTC(),
	}
	return s.store.CreateInvite(ctx, inv)
}

func (s *Service) ListInvites(ctx context.Context, limit, offset int) ([]InviteCode, int, error) {
	return s.store.ListInvites(ctx, limit, offset)
}

func (s *Service) UpdateInviteDisabled(ctx context.Context, id string, disabled bool) (InviteCode, error) {
	return s.store.UpdateInviteDisabled(ctx, id, disabled)
}

func (s *Service) DeleteInvite(ctx context.Context, id string) error {
	return s.store.DeleteInvite(ctx, id)
}

func (s *Service) GetSettings(ctx context.Context) (PortalSettings, error) {
	return s.store.GetSettings(ctx)
}

func (s *Service) UpdateSettings(ctx context.Context, input UpdateSettingsInput) (PortalSettings, error) {
	if input.RegistrationMode != nil {
		switch *input.RegistrationMode {
		case RegModeOpen, RegModeApprovalRequired, RegModeInviteOnly:
		default:
			return PortalSettings{}, fmt.Errorf("%w: invalid registration mode %q", ErrInvalidInput, *input.RegistrationMode)
		}
	}
	if input.DefaultUserMaxTokens != nil && *input.DefaultUserMaxTokens < 1 {
		return PortalSettings{}, fmt.Errorf("%w: default_user_max_tokens must be >= 1", ErrInvalidInput)
	}
	if input.DefaultDailyLimit != nil && *input.DefaultDailyLimit < 0 {
		return PortalSettings{}, fmt.Errorf("%w: default_daily_token_limit cannot be negative", ErrInvalidInput)
	}
	if input.Timezone != nil {
		trimmed := strings.TrimSpace(*input.Timezone)
		if trimmed != "" {
			if _, errLoc := time.LoadLocation(trimmed); errLoc != nil {
				return PortalSettings{}, fmt.Errorf("%w: invalid timezone %q", ErrInvalidInput, trimmed)
			}
		}
		input.Timezone = &trimmed
	}
	return s.store.UpdateSettings(ctx, input, s.nowFunc())
}

func (s *Service) ListUsers(ctx context.Context, limit, offset int) ([]User, int, error) {
	return s.store.ListUsers(ctx, limit, offset)
}

func (s *Service) GetUserByID(ctx context.Context, id string) (User, error) {
	return s.store.GetUserByID(ctx, id)
}

func (s *Service) UpdateUser(ctx context.Context, id string, input UpdateUserInput) (User, error) {
	if input.Role != nil {
		switch *input.Role {
		case RoleAdmin, RoleMember:
		default:
			return User{}, fmt.Errorf("%w: invalid role %q", ErrInvalidInput, *input.Role)
		}
	}
	if input.Status != nil {
		switch *input.Status {
		case UserStatusActive, UserStatusPending, UserStatusSuspended:
		default:
			return User{}, fmt.Errorf("%w: invalid status %q", ErrInvalidInput, *input.Status)
		}
	}
	if (input.MaxTokens != nil && *input.MaxTokens < 0) ||
		(input.DailyTokenLimit != nil && *input.DailyTokenLimit < 0) ||
		(input.WeeklyTokenLimit != nil && *input.WeeklyTokenLimit < 0) ||
		(input.MonthlyTokenLimit != nil && *input.MonthlyTokenLimit < 0) {
		return User{}, fmt.Errorf("%w: user limits cannot be negative", ErrInvalidInput)
	}
	if input.AllowedModels != nil {
		models := normalizeAllowedModels(*input.AllowedModels)
		if len(models) == 0 && len(*input.AllowedModels) > 0 {
			return User{}, fmt.Errorf("%w: allowed_models contains no valid model", ErrInvalidInput)
		}
		input.AllowedModels = &models
	}
	return s.store.UpdateUser(ctx, id, input, s.nowFunc())
}

func (s *Service) UpdateDisplayName(ctx context.Context, userID, displayName string) (User, error) {
	trimmed := strings.TrimSpace(displayName)
	if utf8.RuneCountInString(trimmed) > 80 {
		return User{}, fmt.Errorf("%w: display_name must be at most 80 characters", ErrInvalidInput)
	}
	return s.store.UpdateDisplayName(ctx, userID, trimmed, s.nowFunc())
}

func (s *Service) UpdatePassword(ctx context.Context, userID, currentPassword, newPassword, keepSessionID string) error {
	user, errUser := s.store.GetUserByID(ctx, userID)
	if errUser != nil {
		return errUser
	}
	if !VerifyPassword(user.PasswordHash, currentPassword) {
		return ErrUnauthorized
	}
	newHash, errHash := HashPassword(newPassword)
	if errHash != nil {
		return errHash
	}
	return s.store.UpdatePassword(ctx, userID, newHash, keepSessionID, s.nowFunc())
}

func (s *Service) DeleteUser(ctx context.Context, id string) error {
	return s.store.DeleteUser(ctx, id)
}

func (s *Service) QueryUsageSummary(ctx context.Context, filter UsageFilter) (today, week, month UsageTotals, err error) {
	todayDate, weekStart, monthStart := PortalDates(s.nowFunc(), s.cfg.Location)
	return s.store.QueryUsageSummary(ctx, filter, todayDate, weekStart, monthStart)
}

func (s *Service) QueryUsageDaily(ctx context.Context, filter UsageFilter) ([]UsageDailyPoint, error) {
	return s.store.QueryUsageDaily(ctx, filter)
}

func (s *Service) QueryUsageByModel(ctx context.Context, filter UsageFilter) ([]UsageModelPoint, error) {
	return s.store.QueryUsageByModel(ctx, filter)
}

func (s *Service) QueryUsageEvents(ctx context.Context, filter UsageFilter) ([]UsageEvent, int, error) {
	return s.store.QueryUsageEvents(ctx, filter)
}

func normalizeAllowedModels(models []string) []string {
	if len(models) == 0 {
		return nil
	}
	out := make([]string, 0, len(models))
	seen := make(map[string]struct{}, len(models))
	for _, m := range models {
		norm := normalizeModelPattern(m)
		if norm == "" {
			continue
		}
		if _, ok := seen[norm]; ok {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
