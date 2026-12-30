package accessportal

import (
	"context"
	"time"
)

// Store defines the persistence contract for the access portal.
type Store interface {
	EnsureSchema(ctx context.Context) error
	Close() error

	GetSettings(ctx context.Context) (PortalSettings, error)
	UpdateSettings(ctx context.Context, input UpdateSettingsInput, now time.Time) (PortalSettings, error)

	RegisterUser(ctx context.Context, input RegisterInput, passwordHash string, defaultMaxTokens int, defaultDailyLimit int64, now time.Time) (User, error)
	GetUserByID(ctx context.Context, id string) (User, error)
	GetUserByUsernameOrEmail(ctx context.Context, identifier string) (User, error)
	ListUsers(ctx context.Context, limit, offset int) ([]User, int, error)
	UpdateUser(ctx context.Context, id string, input UpdateUserInput, now time.Time) (User, error)
	UpdateDisplayName(ctx context.Context, userID, displayName string, now time.Time) (User, error)
	UpdatePassword(ctx context.Context, userID, newPasswordHash, keepSessionID string, now time.Time) error
	DeleteUser(ctx context.Context, id string) error

	CreateSession(ctx context.Context, session Session) error
	GetSessionByTokenHash(ctx context.Context, tokenHash string, now time.Time) (Session, User, error)
	DeleteSession(ctx context.Context, tokenHash string) error
	DeleteUserSessions(ctx context.Context, userID, keepSessionID string) error

	CreateInvite(ctx context.Context, invite InviteCode) (InviteCode, error)
	ListInvites(ctx context.Context, limit, offset int) ([]InviteCode, int, error)
	UpdateInviteDisabled(ctx context.Context, id string, disabled bool) (InviteCode, error)
	DeleteInvite(ctx context.Context, id string) error

	CreateToken(ctx context.Context, token APIToken) (APIToken, error)
	GetTokenByID(ctx context.Context, id string) (APIToken, error)
	ListTokensByUser(ctx context.Context, userID string) ([]APIToken, error)
	ListAllTokens(ctx context.Context, userID string, limit, offset int) ([]APIToken, int, error)
	UpdateToken(ctx context.Context, id string, input UpdateTokenInput, now time.Time) (APIToken, error)
	RotateToken(ctx context.Context, id, newHash, newPrefix string, now time.Time) (APIToken, error)
	DeleteToken(ctx context.Context, id string) error
	LookupTokenForAuth(ctx context.Context, tokenHash, todayDate, weekStartDate, monthStartDate string) (TokenAuthLookup, error)
	TouchTokenLastUsed(ctx context.Context, tokenID string, usedAt time.Time) error

	RecordUsage(ctx context.Context, event UsageEvent) (bool, error)
	QueryUsageSummary(ctx context.Context, filter UsageFilter, todayDate, weekStartDate, monthStartDate string) (today UsageTotals, week UsageTotals, month UsageTotals, err error)
	QueryUsageDaily(ctx context.Context, filter UsageFilter) ([]UsageDailyPoint, error)
	QueryUsageByModel(ctx context.Context, filter UsageFilter) ([]UsageModelPoint, error)
	QueryUsageEvents(ctx context.Context, filter UsageFilter) ([]UsageEvent, int, error)

	AddAuditLog(ctx context.Context, entry AuditLogEntry) error
	ListAuditLogs(ctx context.Context, limit, offset int) ([]AuditLogEntry, int, error)
}

// PortalDates returns today's YYYY-MM-DD date, the ISO week start (Monday) YYYY-MM-DD date,
// and the month start YYYY-MM-DD date in the configured portal location.
func PortalDates(now time.Time, loc *time.Location) (todayDate, weekStartDate, monthStartDate string) {
	if loc == nil {
		loc = time.UTC
	}
	local := now.In(loc)
	todayDate = local.Format("2006-01-02")
	offset := (int(local.Weekday()) + 6) % 7
	weekStart := local.AddDate(0, 0, -offset)
	weekStartDate = weekStart.Format("2006-01-02")
	monthStartDate = time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, loc).Format("2006-01-02")
	return todayDate, weekStartDate, monthStartDate
}
