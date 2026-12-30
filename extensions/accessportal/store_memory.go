package accessportal

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

type rollupKey struct {
	localDate string
	tokenID   string
	model     string
}

type rollupRecord struct {
	userID string
	totals UsageTotals
}

// MemoryStore is a thread-safe in-memory Store implementation matching Postgres semantics.
type MemoryStore struct {
	mu       sync.RWMutex
	settings PortalSettings
	users    map[string]User
	sessions map[string]Session
	invites  map[string]InviteCode
	tokens   map[string]APIToken
	events   map[string]UsageEvent
	rollups  map[rollupKey]rollupRecord
	audit    []AuditLogEntry
}

// NewMemoryStore constructs an initialized MemoryStore.
func NewMemoryStore(defaultMode string, defaultMaxTokens int) *MemoryStore {
	if defaultMode == "" {
		defaultMode = RegModeInviteOnly
	}
	if defaultMaxTokens <= 0 {
		defaultMaxTokens = defaultMaxTokensValue()
	}
	return &MemoryStore{
		settings: PortalSettings{
			RegistrationMode:     defaultMode,
			DefaultUserMaxTokens: defaultMaxTokens,
			UpdatedAt:            time.Now().UTC(),
		},
		users:    make(map[string]User),
		sessions: make(map[string]Session),
		invites:  make(map[string]InviteCode),
		tokens:   make(map[string]APIToken),
		events:   make(map[string]UsageEvent),
		rollups:  make(map[rollupKey]rollupRecord),
	}
}

func defaultMaxTokensValue() int {
	return defaultMaxTokens
}

func (s *MemoryStore) EnsureSchema(_ context.Context) error {
	return nil
}

func (s *MemoryStore) Close() error {
	return nil
}

func (s *MemoryStore) GetSettings(_ context.Context) (PortalSettings, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.settings, nil
}

func (s *MemoryStore) UpdateSettings(_ context.Context, input UpdateSettingsInput, now time.Time) (PortalSettings, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if input.RegistrationMode != nil {
		s.settings.RegistrationMode = *input.RegistrationMode
	}
	if input.DefaultUserMaxTokens != nil {
		s.settings.DefaultUserMaxTokens = *input.DefaultUserMaxTokens
	}
	if input.DefaultDailyLimit != nil {
		s.settings.DefaultDailyLimit = *input.DefaultDailyLimit
	}
	if input.Timezone != nil {
		s.settings.Timezone = *input.Timezone
	}
	s.settings.UpdatedAt = now.UTC()
	return s.settings, nil
}

func (s *MemoryStore) RegisterUser(_ context.Context, input RegisterInput, passwordHash string, defaultMaxTokens int, defaultDailyLimit int64, now time.Time) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	username := strings.TrimSpace(input.Username)
	email := strings.ToLower(strings.TrimSpace(input.Email))
	for _, existing := range s.users {
		if strings.EqualFold(existing.Username, username) || strings.EqualFold(existing.Email, email) {
			return User{}, ErrConflict
		}
	}

	utcNow := now.UTC()
	role := RoleMember
	status := UserStatusActive

	if input.BootstrapAdmin {
		if len(s.users) != 0 {
			return User{}, ErrConflict
		}
		role = RoleAdmin
	} else {
		switch s.settings.RegistrationMode {
		case RegModeInviteOnly:
			code := strings.TrimSpace(input.InviteCode)
			if code == "" {
				return User{}, ErrInvalidInvite
			}
			var matchedID string
			for id, inv := range s.invites {
				if strings.EqualFold(inv.Code, code) {
					matchedID = id
					break
				}
			}
			if matchedID == "" {
				return User{}, ErrInvalidInvite
			}
			inv := s.invites[matchedID]
			if inv.Disabled {
				return User{}, ErrInvalidInvite
			}
			if inv.ExpiresAt != nil && !utcNow.Before(*inv.ExpiresAt) {
				return User{}, ErrInviteExpired
			}
			if inv.UsedCount >= inv.MaxUses {
				return User{}, ErrInviteExhausted
			}
			inv.UsedCount++
			s.invites[matchedID] = inv
			status = UserStatusActive
		case RegModeApprovalRequired:
			status = UserStatusPending
		default:
			status = UserStatusActive
		}
	}

	maxTokens := defaultMaxTokens
	if maxTokens <= 0 {
		maxTokens = s.settings.DefaultUserMaxTokens
	}
	dailyLimit := defaultDailyLimit
	if dailyLimit <= 0 {
		dailyLimit = s.settings.DefaultDailyLimit
	}

	user := User{
		ID:              NewTokenID(),
		Username:        username,
		Email:           email,
		PasswordHash:    passwordHash,
		Role:            role,
		Status:          status,
		MaxTokens:       maxTokens,
		DailyTokenLimit: dailyLimit,
		CreatedAt:       utcNow,
		UpdatedAt:       utcNow,
	}
	user.ID = strings.TrimPrefix(user.ID, TokenIDPrefix)
	s.users[user.ID] = user
	return user, nil
}

func (s *MemoryStore) GetUserByID(_ context.Context, id string) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	user, ok := s.users[id]
	if !ok {
		return User{}, ErrNotFound
	}
	return user, nil
}

func (s *MemoryStore) GetUserByUsernameOrEmail(_ context.Context, identifier string) (User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	trimmed := strings.TrimSpace(identifier)
	for _, user := range s.users {
		if strings.EqualFold(user.Username, trimmed) || strings.EqualFold(user.Email, trimmed) {
			return user, nil
		}
	}
	return User{}, ErrNotFound
}

func (s *MemoryStore) ListUsers(_ context.Context, limit, offset int) ([]User, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	all := make([]User, 0, len(s.users))
	for _, user := range s.users {
		all = append(all, user)
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].ID < all[j].ID
	})
	total := len(all)
	return paginateSlice(all, limit, offset), total, nil
}

func (s *MemoryStore) UpdateUser(_ context.Context, id string, input UpdateUserInput, now time.Time) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.users[id]
	if !ok {
		return User{}, ErrNotFound
	}

	nextRole := user.Role
	if input.Role != nil {
		nextRole = *input.Role
	}
	nextStatus := user.Status
	if input.Status != nil {
		nextStatus = *input.Status
	}

	wasActiveAdmin := user.Role == RoleAdmin && user.Status == UserStatusActive
	willBeActiveAdmin := nextRole == RoleAdmin && nextStatus == UserStatusActive
	if wasActiveAdmin && !willBeActiveAdmin {
		if s.countOtherActiveAdminsLocked(id) == 0 {
			return User{}, ErrLastAdmin
		}
	}

	user.Role = nextRole
	user.Status = nextStatus
	if input.MaxTokens != nil {
		user.MaxTokens = *input.MaxTokens
	}
	if input.DailyTokenLimit != nil {
		user.DailyTokenLimit = *input.DailyTokenLimit
	}
	if input.WeeklyTokenLimit != nil {
		user.WeeklyTokenLimit = *input.WeeklyTokenLimit
	}
	if input.MonthlyTokenLimit != nil {
		user.MonthlyTokenLimit = *input.MonthlyTokenLimit
	}
	if input.AllowedModels != nil {
		user.AllowedModels = append([]string(nil), *input.AllowedModels...)
	}
	user.UpdatedAt = now.UTC()
	s.users[id] = user

	if user.Status != UserStatusActive || (wasActiveAdmin && !willBeActiveAdmin) {
		s.deleteUserSessionsLocked(id, "")
	}
	return user, nil
}

func (s *MemoryStore) UpdateDisplayName(_ context.Context, userID, displayName string, now time.Time) (User, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.users[userID]
	if !ok {
		return User{}, ErrNotFound
	}
	user.DisplayName = displayName
	user.UpdatedAt = now.UTC()
	s.users[userID] = user
	return user, nil
}

func (s *MemoryStore) UpdatePassword(_ context.Context, userID, newPasswordHash, keepSessionID string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.users[userID]
	if !ok {
		return ErrNotFound
	}
	user.PasswordHash = newPasswordHash
	user.UpdatedAt = now.UTC()
	s.users[userID] = user
	s.deleteUserSessionsLocked(userID, keepSessionID)
	return nil
}

func (s *MemoryStore) DeleteUser(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.users[id]
	if !ok {
		return ErrNotFound
	}
	if user.Role == RoleAdmin && user.Status == UserStatusActive {
		if s.countOtherActiveAdminsLocked(id) == 0 {
			return ErrLastAdmin
		}
	}
	delete(s.users, id)
	s.deleteUserSessionsLocked(id, "")
	for tokID, tok := range s.tokens {
		if tok.UserID == id {
			delete(s.tokens, tokID)
		}
	}
	return nil
}

func (s *MemoryStore) countOtherActiveAdminsLocked(excludeID string) int {
	count := 0
	for id, u := range s.users {
		if id != excludeID && u.Role == RoleAdmin && u.Status == UserStatusActive {
			count++
		}
	}
	return count
}

func (s *MemoryStore) CreateSession(_ context.Context, session Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[session.TokenHash] = session
	return nil
}

func (s *MemoryStore) GetSessionByTokenHash(_ context.Context, tokenHash string, now time.Time) (Session, User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, ok := s.sessions[tokenHash]
	if !ok {
		return Session{}, User{}, ErrNotFound
	}
	if !now.UTC().Before(sess.ExpiresAt) {
		return Session{}, User{}, ErrUnauthorized
	}
	user, okUser := s.users[sess.UserID]
	if !okUser {
		return Session{}, User{}, ErrNotFound
	}
	return sess, user, nil
}

func (s *MemoryStore) DeleteSession(_ context.Context, tokenHash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.sessions, tokenHash)
	return nil
}

func (s *MemoryStore) DeleteUserSessions(_ context.Context, userID, keepSessionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deleteUserSessionsLocked(userID, keepSessionID)
	return nil
}

func (s *MemoryStore) deleteUserSessionsLocked(userID, keepSessionID string) {
	for hash, sess := range s.sessions {
		if sess.UserID == userID && (keepSessionID == "" || sess.ID != keepSessionID) {
			delete(s.sessions, hash)
		}
	}
}

func (s *MemoryStore) CreateInvite(_ context.Context, invite InviteCode) (InviteCode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.invites {
		if strings.EqualFold(existing.Code, invite.Code) {
			return InviteCode{}, ErrConflict
		}
	}
	s.invites[invite.ID] = invite
	return invite, nil
}

func (s *MemoryStore) ListInvites(_ context.Context, limit, offset int) ([]InviteCode, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	all := make([]InviteCode, 0, len(s.invites))
	for _, inv := range s.invites {
		all = append(all, inv)
	}
	sort.Slice(all, func(i, j int) bool {
		if !all[i].CreatedAt.Equal(all[j].CreatedAt) {
			return all[i].CreatedAt.After(all[j].CreatedAt)
		}
		return all[i].ID < all[j].ID
	})
	total := len(all)
	return paginateSlice(all, limit, offset), total, nil
}

func (s *MemoryStore) UpdateInviteDisabled(_ context.Context, id string, disabled bool) (InviteCode, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	inv, ok := s.invites[id]
	if !ok {
		return InviteCode{}, ErrNotFound
	}
	inv.Disabled = disabled
	s.invites[id] = inv
	return inv, nil
}

func (s *MemoryStore) DeleteInvite(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.invites[id]; !ok {
		return ErrNotFound
	}
	delete(s.invites, id)
	return nil
}

func (s *MemoryStore) CreateToken(_ context.Context, token APIToken) (APIToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	user, ok := s.users[token.UserID]
	if !ok {
		return APIToken{}, ErrNotFound
	}
	activeCount := 0
	for _, existing := range s.tokens {
		if existing.UserID == token.UserID && existing.RevokedAt == nil {
			activeCount++
		}
	}
	if user.MaxTokens > 0 && activeCount >= user.MaxTokens {
		return APIToken{}, ErrMaxTokensReached
	}
	token.AllowedModels = append([]string(nil), token.AllowedModels...)
	token.AllowedIPs = append([]string(nil), token.AllowedIPs...)
	s.tokens[token.ID] = token
	return token, nil
}

func (s *MemoryStore) GetTokenByID(_ context.Context, id string) (APIToken, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	tok, ok := s.tokens[id]
	if !ok {
		return APIToken{}, ErrNotFound
	}
	return cloneAPIToken(tok), nil
}

func (s *MemoryStore) ListTokensByUser(_ context.Context, userID string) ([]APIToken, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]APIToken, 0)
	for _, tok := range s.tokens {
		if tok.UserID == userID {
			out = append(out, cloneAPIToken(tok))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func (s *MemoryStore) ListAllTokens(_ context.Context, userID string, limit, offset int) ([]APIToken, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]APIToken, 0, len(s.tokens))
	for _, tok := range s.tokens {
		if userID != "" && tok.UserID != userID {
			continue
		}
		out = append(out, cloneAPIToken(tok))
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	total := len(out)
	return paginateSlice(out, limit, offset), total, nil
}

func (s *MemoryStore) UpdateToken(_ context.Context, id string, input UpdateTokenInput, now time.Time) (APIToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tok, ok := s.tokens[id]
	if !ok {
		return APIToken{}, ErrNotFound
	}
	utcNow := now.UTC()
	if input.Name != nil {
		tok.Name = *input.Name
	}
	if input.Disabled != nil {
		tok.Disabled = *input.Disabled
	}
	if input.Revoked != nil {
		if *input.Revoked && tok.RevokedAt == nil {
			tok.RevokedAt = &utcNow
		} else if !*input.Revoked {
			tok.RevokedAt = nil
		}
	}
	if input.ClearExpiresAt {
		tok.ExpiresAt = nil
	} else if input.ExpiresAt != nil {
		exp := input.ExpiresAt.UTC()
		tok.ExpiresAt = &exp
	}
	if input.DailyTokenLimit != nil {
		tok.DailyTokenLimit = *input.DailyTokenLimit
	}
	if input.WeeklyTokenLimit != nil {
		tok.WeeklyTokenLimit = *input.WeeklyTokenLimit
	}
	if input.MonthlyTokenLimit != nil {
		tok.MonthlyTokenLimit = *input.MonthlyTokenLimit
	}
	if input.DailyRequestLimit != nil {
		tok.DailyRequestLimit = *input.DailyRequestLimit
	}
	if input.RPMLimit != nil {
		tok.RPMLimit = *input.RPMLimit
	}
	if input.AllowedModels != nil {
		tok.AllowedModels = append([]string(nil), (*input.AllowedModels)...)
	}
	if input.AllowedIPs != nil {
		tok.AllowedIPs = append([]string(nil), (*input.AllowedIPs)...)
	}
	tok.UpdatedAt = utcNow
	s.tokens[id] = tok
	return cloneAPIToken(tok), nil
}

func (s *MemoryStore) RotateToken(_ context.Context, id, newHash, newPrefix string, now time.Time) (APIToken, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	tok, ok := s.tokens[id]
	if !ok || tok.RevokedAt != nil {
		return APIToken{}, ErrNotFound
	}
	tok.TokenHash = newHash
	tok.TokenPrefix = newPrefix
	tok.UpdatedAt = now.UTC()
	s.tokens[id] = tok
	return cloneAPIToken(tok), nil
}

func (s *MemoryStore) DeleteToken(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tokens[id]; !ok {
		return ErrNotFound
	}
	delete(s.tokens, id)
	return nil
}

func (s *MemoryStore) LookupTokenForAuth(_ context.Context, tokenHash, todayDate, weekStartDate, monthStartDate string) (TokenAuthLookup, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var matched APIToken
	var found bool
	for _, tok := range s.tokens {
		if ConstantTimeEqualHex(tok.TokenHash, tokenHash) {
			matched = cloneAPIToken(tok)
			found = true
			break
		}
	}
	if !found {
		return TokenAuthLookup{}, ErrNotFound
	}
	user, okUser := s.users[matched.UserID]
	if !okUser {
		return TokenAuthLookup{}, ErrNotFound
	}

	out := TokenAuthLookup{
		Token: matched,
		User:  user,
	}
	for key, rec := range s.rollups {
		if key.localDate > todayDate {
			continue
		}
		if key.tokenID == matched.ID {
			if key.localDate == todayDate {
				addUsageTotals(&out.TokenDaily, rec.totals)
			}
			if key.localDate >= weekStartDate {
				addUsageTotals(&out.TokenWeekly, rec.totals)
			}
			if key.localDate >= monthStartDate {
				addUsageTotals(&out.TokenMonthly, rec.totals)
			}
		}
		if rec.userID == user.ID {
			if key.localDate == todayDate {
				addUsageTotals(&out.UserDaily, rec.totals)
			}
			if key.localDate >= weekStartDate {
				addUsageTotals(&out.UserWeekly, rec.totals)
			}
			if key.localDate >= monthStartDate {
				addUsageTotals(&out.UserMonthly, rec.totals)
			}
		}
	}
	return out, nil
}

func (s *MemoryStore) TouchTokenLastUsed(_ context.Context, tokenID string, usedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tok, ok := s.tokens[tokenID]
	if !ok {
		return ErrNotFound
	}
	t := usedAt.UTC()
	tok.LastUsedAt = &t
	s.tokens[tokenID] = tok
	return nil
}

func (s *MemoryStore) RecordUsage(_ context.Context, event UsageEvent) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.events[event.RequestID]; exists {
		return false, nil
	}
	s.events[event.RequestID] = event

	key := rollupKey{
		localDate: event.LocalDate,
		tokenID:   event.TokenID,
		model:     event.Model,
	}
	rec := s.rollups[key]
	rec.userID = event.UserID
	rec.totals.Requests++
	if event.Failed {
		rec.totals.FailedRequests++
	}
	rec.totals.InputTokens += event.InputTokens
	rec.totals.UncachedInputTokens += event.UncachedInputTokens
	rec.totals.OutputTokens += event.OutputTokens
	rec.totals.NonReasoningOutputTokens += event.NonReasoningOutputTokens
	rec.totals.ReasoningTokens += event.ReasoningTokens
	rec.totals.CachedTokens += event.CachedTokens
	rec.totals.CacheReadTokens += event.CacheReadTokens
	rec.totals.CacheWriteTokens += event.CacheWriteTokens
	rec.totals.UnclassifiedTokens += event.UnclassifiedTokens
	rec.totals.TotalTokens += event.TotalTokens
	s.rollups[key] = rec
	return true, nil
}

func (s *MemoryStore) QueryUsageSummary(_ context.Context, filter UsageFilter, todayDate, weekStartDate, monthStartDate string) (today UsageTotals, week UsageTotals, month UsageTotals, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for key, rec := range s.rollups {
		if !matchesRollupFilter(key, rec.userID, filter) || key.localDate > todayDate {
			continue
		}
		if key.localDate == todayDate {
			addUsageTotals(&today, rec.totals)
		}
		if key.localDate >= weekStartDate {
			addUsageTotals(&week, rec.totals)
		}
		if key.localDate >= monthStartDate {
			addUsageTotals(&month, rec.totals)
		}
	}
	return today, week, month, nil
}

func (s *MemoryStore) QueryUsageDaily(_ context.Context, filter UsageFilter) ([]UsageDailyPoint, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	byDate := make(map[string]UsageTotals)
	for key, rec := range s.rollups {
		if !matchesRollupFilter(key, rec.userID, filter) {
			continue
		}
		if filter.FromDate != "" && key.localDate < filter.FromDate {
			continue
		}
		if filter.ToDate != "" && key.localDate > filter.ToDate {
			continue
		}
		cur := byDate[key.localDate]
		addUsageTotals(&cur, rec.totals)
		byDate[key.localDate] = cur
	}
	out := make([]UsageDailyPoint, 0, len(byDate))
	for date, totals := range byDate {
		out = append(out, UsageDailyPoint{Date: date, UsageTotals: totals})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Date < out[j].Date
	})
	return out, nil
}

func (s *MemoryStore) QueryUsageByModel(_ context.Context, filter UsageFilter) ([]UsageModelPoint, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	byModel := make(map[string]UsageTotals)
	for key, rec := range s.rollups {
		if !matchesRollupFilter(key, rec.userID, filter) {
			continue
		}
		if filter.FromDate != "" && key.localDate < filter.FromDate {
			continue
		}
		if filter.ToDate != "" && key.localDate > filter.ToDate {
			continue
		}
		cur := byModel[key.model]
		addUsageTotals(&cur, rec.totals)
		byModel[key.model] = cur
	}
	out := make([]UsageModelPoint, 0, len(byModel))
	for model, totals := range byModel {
		out = append(out, UsageModelPoint{Model: model, UsageTotals: totals})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalTokens != out[j].TotalTokens {
			return out[i].TotalTokens > out[j].TotalTokens
		}
		return out[i].Model < out[j].Model
	})
	return out, nil
}

func (s *MemoryStore) QueryUsageEvents(_ context.Context, filter UsageFilter) ([]UsageEvent, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]UsageEvent, 0)
	for _, ev := range s.events {
		if filter.UserID != "" && ev.UserID != filter.UserID {
			continue
		}
		if filter.TokenID != "" && ev.TokenID != filter.TokenID {
			continue
		}
		if filter.Model != "" && ev.Model != filter.Model {
			continue
		}
		if filter.FromDate != "" && ev.LocalDate < filter.FromDate {
			continue
		}
		if filter.ToDate != "" && ev.LocalDate > filter.ToDate {
			continue
		}
		out = append(out, ev)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].RequestedAt.Equal(out[j].RequestedAt) {
			return out[i].RequestedAt.After(out[j].RequestedAt)
		}
		return out[i].RequestID < out[j].RequestID
	})
	total := len(out)
	return paginateSlice(out, filter.Limit, filter.Offset), total, nil
}

func matchesRollupFilter(key rollupKey, userID string, filter UsageFilter) bool {
	if filter.UserID != "" && userID != filter.UserID {
		return false
	}
	if filter.TokenID != "" && key.tokenID != filter.TokenID {
		return false
	}
	if filter.Model != "" && key.model != filter.Model {
		return false
	}
	return true
}

func addUsageTotals(dst *UsageTotals, add UsageTotals) {
	dst.Requests += add.Requests
	dst.FailedRequests += add.FailedRequests
	dst.InputTokens += add.InputTokens
	dst.UncachedInputTokens += add.UncachedInputTokens
	dst.OutputTokens += add.OutputTokens
	dst.NonReasoningOutputTokens += add.NonReasoningOutputTokens
	dst.ReasoningTokens += add.ReasoningTokens
	dst.CachedTokens += add.CachedTokens
	dst.CacheReadTokens += add.CacheReadTokens
	dst.CacheWriteTokens += add.CacheWriteTokens
	dst.UnclassifiedTokens += add.UnclassifiedTokens
	dst.TotalTokens += add.TotalTokens
}

func cloneAPIToken(tok APIToken) APIToken {
	tok.AllowedModels = append([]string(nil), tok.AllowedModels...)
	tok.AllowedIPs = append([]string(nil), tok.AllowedIPs...)
	return tok
}

func paginateSlice[T any](items []T, limit, offset int) []T {
	if offset < 0 {
		offset = 0
	}
	if offset >= len(items) {
		return []T{}
	}
	end := len(items)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	res := make([]T, end-offset)
	copy(res, items[offset:end])
	return res
}

// AddAuditLog records an audit entry.
func (s *MemoryStore) AddAuditLog(_ context.Context, entry AuditLogEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audit = append([]AuditLogEntry{entry}, s.audit...)
	return nil
}

// ListAuditLogs returns audit entries, newest first, and the total count.
func (s *MemoryStore) ListAuditLogs(_ context.Context, limit, offset int) ([]AuditLogEntry, int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]AuditLogEntry{}, paginateSlice(s.audit, limit, offset)...), len(s.audit), nil
}
