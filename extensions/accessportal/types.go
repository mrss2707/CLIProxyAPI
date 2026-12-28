package accessportal

import (
	"errors"
	"time"
)

const (
	// ProviderIdentifier is the sdk/access provider name for the access portal.
	ProviderIdentifier = "access-portal"

	// TokenPrefix is the prefix for all issued API tokens.
	TokenPrefix = "sk-sm-"

	// TokenIDPrefix is the prefix for opaque token IDs used as Principal.
	TokenIDPrefix = "ap_tok_"

	// InviteCodePrefix is the prefix for generated invite codes.
	InviteCodePrefix = "SM-"

	RoleAdmin  = "admin"
	RoleMember = "member"

	UserStatusActive    = "active"
	UserStatusPending   = "pending"
	UserStatusSuspended = "suspended"

	RegModeOpen             = "open"
	RegModeApprovalRequired = "approval_required"
	RegModeInviteOnly       = "invite_only"

	CookieSecureAuto  = "auto"
	CookieSecureTrue  = "true"
	CookieSecureFalse = "false"
)

var (
	ErrNotFound         = errors.New("access portal: not found")
	ErrConflict         = errors.New("access portal: already exists")
	ErrUnauthorized     = errors.New("access portal: unauthorized")
	ErrForbidden        = errors.New("access portal: forbidden")
	ErrInvalidInput     = errors.New("access portal: invalid input")
	ErrInvalidInvite    = errors.New("access portal: invalid invite code")
	ErrInviteExhausted  = errors.New("access portal: invite code exhausted")
	ErrInviteExpired    = errors.New("access portal: invite code expired")
	ErrUserPending      = errors.New("access portal: account pending approval")
	ErrUserSuspended    = errors.New("access portal: account suspended")
	ErrLastAdmin        = errors.New("access portal: cannot remove or demote last active admin")
	ErrMaxTokensReached = errors.New("access portal: maximum token limit reached")
	ErrTokenDisabled    = errors.New("access portal: token disabled")
	ErrTokenRevoked     = errors.New("access portal: token revoked")
	ErrTokenExpired     = errors.New("access portal: token expired")
	ErrQuotaExceeded    = errors.New("access portal: quota exceeded")
	ErrRateLimited      = errors.New("access portal: rate limit exceeded")
	ErrModelNotAllowed  = errors.New("access portal: model not allowed")
	ErrIPNotAllowed     = errors.New("access portal: ip address not allowed")
	ErrSchemaInvalid    = errors.New("access portal: invalid schema identifier")
)

// User represents an access portal account.
type User struct {
	ID                string    `json:"id"`
	Username          string    `json:"username"`
	Email             string    `json:"email"`
	DisplayName       string    `json:"display_name"`
	PasswordHash      string    `json:"-"`
	Role              string    `json:"role"`
	Status            string    `json:"status"`
	MaxTokens         int       `json:"max_tokens"`
	DailyTokenLimit   int64     `json:"daily_token_limit"`
	WeeklyTokenLimit  int64     `json:"weekly_token_limit"`
	MonthlyTokenLimit int64     `json:"monthly_token_limit"`
	AllowedModels     []string  `json:"allowed_models"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// APIToken represents a user-owned API key with quota and access restrictions.
type APIToken struct {
	ID                string     `json:"id"`
	UserID            string     `json:"user_id"`
	Name              string     `json:"name"`
	TokenHash         string     `json:"-"`
	TokenPrefix       string     `json:"token_prefix"`
	Disabled          bool       `json:"disabled"`
	RevokedAt         *time.Time `json:"revoked_at,omitempty"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	DailyTokenLimit   int64      `json:"daily_token_limit"`
	WeeklyTokenLimit  int64      `json:"weekly_token_limit"`
	MonthlyTokenLimit int64      `json:"monthly_token_limit"`
	DailyRequestLimit int64      `json:"daily_request_limit"`
	RPMLimit          int        `json:"rpm_limit"`
	AllowedModels     []string   `json:"allowed_models"`
	AllowedIPs        []string   `json:"allowed_ips"`
	LastUsedAt        *time.Time `json:"last_used_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
}

// Session represents an authenticated web portal session.
type Session struct {
	ID        string    `json:"id"`
	UserID    string    `json:"user_id"`
	TokenHash string    `json:"-"`
	UserAgent string    `json:"user_agent"`
	IPAddress string    `json:"ip_address"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

// InviteCode represents an invitation code for invite_only registration.
type InviteCode struct {
	ID        string     `json:"id"`
	Code      string     `json:"code"`
	CreatedBy string     `json:"created_by"`
	MaxUses   int        `json:"max_uses"`
	UsedCount int        `json:"used_count"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	Disabled  bool       `json:"disabled"`
	Note      string     `json:"note"`
	CreatedAt time.Time  `json:"created_at"`
}

// PortalSettings holds global access portal configuration persisted in the store.
type PortalSettings struct {
	RegistrationMode     string    `json:"registration_mode"`
	DefaultUserMaxTokens int       `json:"default_user_max_tokens"`
	DefaultDailyLimit    int64     `json:"default_daily_token_limit"`
	Timezone             string    `json:"timezone"`
	UpdatedAt            time.Time `json:"updated_at"`
}

// UsageEvent records a single proxy execution attributed to an access portal token.
type UsageEvent struct {
	RequestID                string    `json:"request_id"`
	TraceID                  string    `json:"trace_id"`
	TokenID                  string    `json:"token_id"`
	UserID                   string    `json:"user_id"`
	Provider                 string    `json:"provider"`
	ExecutorType             string    `json:"executor_type"`
	Model                    string    `json:"model"`
	Alias                    string    `json:"alias"`
	Stream                   bool      `json:"stream"`
	Failed                   bool      `json:"failed"`
	StatusCode               int       `json:"status_code"`
	InputTokens              int64     `json:"input_tokens"`
	UncachedInputTokens      int64     `json:"uncached_input_tokens"`
	OutputTokens             int64     `json:"output_tokens"`
	NonReasoningOutputTokens int64     `json:"non_reasoning_output_tokens"`
	ReasoningTokens          int64     `json:"reasoning_tokens"`
	CachedTokens             int64     `json:"cached_tokens"`
	CacheReadTokens          int64     `json:"cache_read_tokens"`
	CacheWriteTokens         int64     `json:"cache_write_tokens"`
	CacheCreationTokens      int64     `json:"cache_creation_tokens"`
	UnclassifiedTokens       int64     `json:"unclassified_tokens"`
	TotalTokens              int64     `json:"total_tokens"`
	LatencyMs                int64     `json:"latency_ms"`
	TTFTMs                   int64     `json:"ttft_ms"`
	RequestedAt              time.Time `json:"requested_at"`
	LocalDate                string    `json:"local_date"`
}

// UsageTotals aggregates request and token counters.
type UsageTotals struct {
	Requests                 int64 `json:"requests"`
	FailedRequests           int64 `json:"failed_requests"`
	InputTokens              int64 `json:"input_tokens"`
	UncachedInputTokens      int64 `json:"uncached_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	NonReasoningOutputTokens int64 `json:"non_reasoning_output_tokens"`
	ReasoningTokens          int64 `json:"reasoning_tokens"`
	CachedTokens             int64 `json:"cached_tokens"`
	CacheReadTokens          int64 `json:"cache_read_tokens"`
	CacheWriteTokens         int64 `json:"cache_write_tokens"`
	UnclassifiedTokens       int64 `json:"unclassified_tokens"`
	TotalTokens              int64 `json:"total_tokens"`
}

// TokenAuthLookup holds all data needed to authenticate and enforce quotas for a token.
type TokenAuthLookup struct {
	Token        APIToken
	User         User
	TokenDaily   UsageTotals
	TokenWeekly  UsageTotals
	TokenMonthly UsageTotals
	UserDaily    UsageTotals
	UserWeekly   UsageTotals
	UserMonthly  UsageTotals
}

// UsageDailyPoint represents aggregated usage for a single local date.
type UsageDailyPoint struct {
	Date string `json:"date"`
	UsageTotals
}

// UsageModelPoint represents aggregated usage for a single model.
type UsageModelPoint struct {
	Model string `json:"model"`
	UsageTotals
}

// UsageFilter filters usage queries.
type UsageFilter struct {
	UserID   string
	TokenID  string
	Model    string
	FromDate string
	ToDate   string
	Limit    int
	Offset   int
}

// RegisterInput contains parameters for user registration.
type RegisterInput struct {
	Username   string
	Email      string
	Password   string
	InviteCode string
	// BootstrapAdmin creates the initial administrator. It must never be set from client input.
	BootstrapAdmin bool
}

// UpdateUserInput contains mutable user fields for admin updates.
type UpdateUserInput struct {
	Role              *string
	Status            *string
	MaxTokens         *int
	DailyTokenLimit   *int64
	WeeklyTokenLimit  *int64
	MonthlyTokenLimit *int64
	AllowedModels     *[]string
}

// CreateTokenInput contains parameters for creating a new API token.
type CreateTokenInput struct {
	UserID            string
	Name              string
	ExpiresAt         *time.Time
	DailyTokenLimit   int64
	WeeklyTokenLimit  int64
	MonthlyTokenLimit int64
	DailyRequestLimit int64
	RPMLimit          int
	AllowedModels     []string
	AllowedIPs        []string
}

// UpdateTokenInput contains mutable API token fields.
type UpdateTokenInput struct {
	Name              *string
	Disabled          *bool
	Revoked           *bool
	ExpiresAt         *time.Time
	ClearExpiresAt    bool
	DailyTokenLimit   *int64
	WeeklyTokenLimit  *int64
	MonthlyTokenLimit *int64
	DailyRequestLimit *int64
	RPMLimit          *int
	AllowedModels     *[]string
	AllowedIPs        *[]string
}

// CreateInviteInput contains parameters for creating an invite code.
type CreateInviteInput struct {
	CreatedBy string
	MaxUses   int
	ExpiresAt *time.Time
	Note      string
}

// UpdateSettingsInput contains mutable portal settings.
type UpdateSettingsInput struct {
	RegistrationMode     *string
	DefaultUserMaxTokens *int
	DefaultDailyLimit    *int64
	Timezone             *string
}
