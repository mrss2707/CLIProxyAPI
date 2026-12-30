package accessportal

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore implements Store backed by PostgreSQL with strict schema qualification.
type PostgresStore struct {
	pool              *pgxpool.Pool
	schema            string
	quotedSchema      string
	defaultMode       string
	defaultMaxTokens  int
	defaultDailyLimit int64
}

// NewPostgresStore creates a pgxpool-backed PostgresStore where every connection enforces SET search_path = ”.
func NewPostgresStore(ctx context.Context, dsn, schema, defaultMode string, defaultMaxTokens int, defaultDailyLimit int64) (*PostgresStore, error) {
	if errSchema := ValidateSchemaName(schema); errSchema != nil {
		return nil, errSchema
	}
	if strings.TrimSpace(dsn) == "" {
		return nil, fmt.Errorf("%w: empty postgres DSN", ErrInvalidInput)
	}
	if defaultMode == "" {
		defaultMode = RegModeInviteOnly
	}
	if defaultMaxTokens <= 0 {
		defaultMaxTokens = defaultMaxTokensValue()
	}

	poolCfg, errParse := pgxpool.ParseConfig(dsn)
	if errParse != nil {
		return nil, fmt.Errorf("parse postgres dsn: %w", errParse)
	}
	poolCfg.AfterConnect = func(connCtx context.Context, conn *pgx.Conn) error {
		_, errSearchPath := conn.Exec(connCtx, "SET search_path = ''")
		return errSearchPath
	}

	pool, errPool := pgxpool.NewWithConfig(ctx, poolCfg)
	if errPool != nil {
		return nil, fmt.Errorf("create postgres pool: %w", errPool)
	}

	return &PostgresStore{
		pool:              pool,
		schema:            schema,
		quotedSchema:      pgx.Identifier{schema}.Sanitize(),
		defaultMode:       defaultMode,
		defaultMaxTokens:  defaultMaxTokens,
		defaultDailyLimit: defaultDailyLimit,
	}, nil
}

func (s *PostgresStore) table(name string) string {
	return s.quotedSchema + "." + pgx.Identifier{name}.Sanitize()
}

func (s *PostgresStore) Close() error {
	if s == nil || s.pool == nil {
		return nil
	}
	s.pool.Close()
	return nil
}

func (s *PostgresStore) EnsureSchema(ctx context.Context) error {
	tx, errBegin := s.pool.Begin(ctx)
	if errBegin != nil {
		return fmt.Errorf("begin ensure schema: %w", errBegin)
	}
	defer rollbackTx(ctx, tx)

	if _, errLock := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", s.schema+":ensure_schema"); errLock != nil {
		return fmt.Errorf("advisory lock ensure schema: %w", errLock)
	}

	statements := []string{
		fmt.Sprintf(`CREATE SCHEMA IF NOT EXISTS %s`, s.quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
			registration_mode TEXT NOT NULL,
			default_user_max_tokens INT NOT NULL,
			default_daily_token_limit BIGINT NOT NULL DEFAULT 0,
			timezone TEXT NOT NULL DEFAULT '',
			updated_at TIMESTAMPTZ NOT NULL
		)`, s.table("portal_settings")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS timezone TEXT NOT NULL DEFAULT ''`, s.table("portal_settings")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id TEXT PRIMARY KEY,
			username TEXT NOT NULL,
			email TEXT NOT NULL,
			display_name TEXT NOT NULL DEFAULT '',
			password_hash TEXT NOT NULL,
			role TEXT NOT NULL,
			status TEXT NOT NULL,
			max_tokens INT NOT NULL,
			daily_token_limit BIGINT NOT NULL DEFAULT 0,
			weekly_token_limit BIGINT NOT NULL DEFAULT 0,
			monthly_token_limit BIGINT NOT NULL DEFAULT 0,
			allowed_models TEXT[] NOT NULL DEFAULT '{}',
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`, s.table("users")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS allowed_models TEXT[] NOT NULL DEFAULT '{}'`, s.table("users")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT ''`, s.table("users")),
		fmt.Sprintf(`CREATE UNIQUE INDEX IF NOT EXISTS users_username_lower_uidx ON %s (LOWER(username))`, s.table("users")),
		fmt.Sprintf(`CREATE UNIQUE INDEX IF NOT EXISTS users_email_lower_uidx ON %s (LOWER(email))`, s.table("users")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES %s(id) ON DELETE CASCADE,
			token_hash TEXT NOT NULL UNIQUE,
			user_agent TEXT NOT NULL DEFAULT '',
			ip_address TEXT NOT NULL DEFAULT '',
			expires_at TIMESTAMPTZ NOT NULL,
			created_at TIMESTAMPTZ NOT NULL
		)`, s.table("sessions"), s.table("users")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS sessions_user_id_idx ON %s (user_id)`, s.table("sessions")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS sessions_expires_at_idx ON %s (expires_at)`, s.table("sessions")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id TEXT PRIMARY KEY,
			code TEXT NOT NULL,
			created_by TEXT NOT NULL DEFAULT '',
			max_uses INT NOT NULL,
			used_count INT NOT NULL DEFAULT 0,
			expires_at TIMESTAMPTZ,
			disabled BOOLEAN NOT NULL DEFAULT FALSE,
			note TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL
		)`, s.table("invite_codes")),
		fmt.Sprintf(`CREATE UNIQUE INDEX IF NOT EXISTS invite_codes_code_lower_uidx ON %s (LOWER(code))`, s.table("invite_codes")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES %s(id) ON DELETE CASCADE,
			name TEXT NOT NULL,
			token_hash TEXT NOT NULL UNIQUE,
			token_prefix TEXT NOT NULL,
			disabled BOOLEAN NOT NULL DEFAULT FALSE,
			revoked_at TIMESTAMPTZ,
			expires_at TIMESTAMPTZ,
			daily_token_limit BIGINT NOT NULL DEFAULT 0,
			weekly_token_limit BIGINT NOT NULL DEFAULT 0,
			monthly_token_limit BIGINT NOT NULL DEFAULT 0,
			daily_request_limit BIGINT NOT NULL DEFAULT 0,
			rpm_limit INT NOT NULL DEFAULT 0,
			allowed_models TEXT[] NOT NULL DEFAULT '{}',
			allowed_ips TEXT[] NOT NULL DEFAULT '{}',
			last_used_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL,
			updated_at TIMESTAMPTZ NOT NULL
		)`, s.table("api_tokens"), s.table("users")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS api_tokens_user_id_idx ON %s (user_id)`, s.table("api_tokens")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			request_id TEXT PRIMARY KEY,
			trace_id TEXT NOT NULL DEFAULT '',
			token_id TEXT NOT NULL,
			user_id TEXT NOT NULL REFERENCES %s(id) ON DELETE CASCADE,
			provider TEXT NOT NULL DEFAULT '',
			executor_type TEXT NOT NULL DEFAULT '',
			model TEXT NOT NULL DEFAULT '',
			alias TEXT NOT NULL DEFAULT '',
			stream BOOLEAN NOT NULL DEFAULT FALSE,
			failed BOOLEAN NOT NULL DEFAULT FALSE,
			status_code INT NOT NULL DEFAULT 0,
			input_tokens BIGINT NOT NULL DEFAULT 0,
			uncached_input_tokens BIGINT NOT NULL DEFAULT 0,
			output_tokens BIGINT NOT NULL DEFAULT 0,
			non_reasoning_output_tokens BIGINT NOT NULL DEFAULT 0,
			reasoning_tokens BIGINT NOT NULL DEFAULT 0,
			cached_tokens BIGINT NOT NULL DEFAULT 0,
			cache_read_tokens BIGINT NOT NULL DEFAULT 0,
			cache_write_tokens BIGINT NOT NULL DEFAULT 0,
			cache_creation_tokens BIGINT NOT NULL DEFAULT 0,
			unclassified_tokens BIGINT NOT NULL DEFAULT 0,
			total_tokens BIGINT NOT NULL DEFAULT 0,
			latency_ms BIGINT NOT NULL DEFAULT 0,
			ttft_ms BIGINT NOT NULL DEFAULT 0,
			requested_at TIMESTAMPTZ NOT NULL,
			local_date DATE NOT NULL
		)`, s.table("usage_events"), s.table("users")),
		fmt.Sprintf(`ALTER TABLE %s DROP CONSTRAINT IF EXISTS usage_events_token_id_fkey`, s.table("usage_events")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS uncached_input_tokens BIGINT NOT NULL DEFAULT 0`, s.table("usage_events")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS non_reasoning_output_tokens BIGINT NOT NULL DEFAULT 0`, s.table("usage_events")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS cache_write_tokens BIGINT NOT NULL DEFAULT 0`, s.table("usage_events")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS unclassified_tokens BIGINT NOT NULL DEFAULT 0`, s.table("usage_events")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS usage_events_token_date_idx ON %s (token_id, local_date)`, s.table("usage_events")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS usage_events_user_date_idx ON %s (user_id, local_date)`, s.table("usage_events")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS usage_events_requested_at_idx ON %s (requested_at DESC)`, s.table("usage_events")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			local_date DATE NOT NULL,
			token_id TEXT NOT NULL,
			user_id TEXT NOT NULL REFERENCES %s(id) ON DELETE CASCADE,
			model TEXT NOT NULL DEFAULT '',
			requests BIGINT NOT NULL DEFAULT 0,
			failed_requests BIGINT NOT NULL DEFAULT 0,
			input_tokens BIGINT NOT NULL DEFAULT 0,
			uncached_input_tokens BIGINT NOT NULL DEFAULT 0,
			output_tokens BIGINT NOT NULL DEFAULT 0,
			non_reasoning_output_tokens BIGINT NOT NULL DEFAULT 0,
			reasoning_tokens BIGINT NOT NULL DEFAULT 0,
			cached_tokens BIGINT NOT NULL DEFAULT 0,
			cache_read_tokens BIGINT NOT NULL DEFAULT 0,
			cache_write_tokens BIGINT NOT NULL DEFAULT 0,
			unclassified_tokens BIGINT NOT NULL DEFAULT 0,
			total_tokens BIGINT NOT NULL DEFAULT 0,
			PRIMARY KEY (local_date, token_id, model)
		)`, s.table("usage_daily_rollups"), s.table("users")),
		fmt.Sprintf(`ALTER TABLE %s DROP CONSTRAINT IF EXISTS usage_daily_rollups_token_id_fkey`, s.table("usage_daily_rollups")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS uncached_input_tokens BIGINT NOT NULL DEFAULT 0`, s.table("usage_daily_rollups")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS non_reasoning_output_tokens BIGINT NOT NULL DEFAULT 0`, s.table("usage_daily_rollups")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS cache_read_tokens BIGINT NOT NULL DEFAULT 0`, s.table("usage_daily_rollups")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS cache_write_tokens BIGINT NOT NULL DEFAULT 0`, s.table("usage_daily_rollups")),
		fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS unclassified_tokens BIGINT NOT NULL DEFAULT 0`, s.table("usage_daily_rollups")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS usage_daily_rollups_user_date_idx ON %s (user_id, local_date)`, s.table("usage_daily_rollups")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS usage_daily_rollups_token_date_idx ON %s (token_id, local_date)`, s.table("usage_daily_rollups")),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s (
			id TEXT PRIMARY KEY,
			actor_id TEXT NOT NULL DEFAULT '',
			actor_name TEXT NOT NULL DEFAULT '',
			action TEXT NOT NULL,
			target_type TEXT NOT NULL DEFAULT '',
			target_id TEXT NOT NULL DEFAULT '',
			ip_address TEXT NOT NULL DEFAULT '',
			detail TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL
		)`, s.table("audit_logs")),
		fmt.Sprintf(`CREATE INDEX IF NOT EXISTS audit_logs_created_at_idx ON %s (created_at DESC)`, s.table("audit_logs")),
	}

	for _, stmt := range statements {
		if _, errExec := tx.Exec(ctx, stmt); errExec != nil {
			return fmt.Errorf("ensure schema statement: %w", errExec)
		}
	}

	seedQuery := fmt.Sprintf(`INSERT INTO %s (id, registration_mode, default_user_max_tokens, default_daily_token_limit, updated_at)
		VALUES (1, $1, $2, $3, $4) ON CONFLICT (id) DO NOTHING`, s.table("portal_settings"))
	if _, errSeed := tx.Exec(ctx, seedQuery, s.defaultMode, s.defaultMaxTokens, s.defaultDailyLimit, time.Now().UTC()); errSeed != nil {
		return fmt.Errorf("seed portal settings: %w", errSeed)
	}

	if errCommit := tx.Commit(ctx); errCommit != nil {
		return fmt.Errorf("commit ensure schema: %w", errCommit)
	}
	return nil
}

func (s *PostgresStore) GetSettings(ctx context.Context) (PortalSettings, error) {
	query := fmt.Sprintf(`SELECT registration_mode, default_user_max_tokens, default_daily_token_limit, timezone, updated_at
		FROM %s WHERE id = 1`, s.table("portal_settings"))
	var out PortalSettings
	errRow := s.pool.QueryRow(ctx, query).Scan(&out.RegistrationMode, &out.DefaultUserMaxTokens, &out.DefaultDailyLimit, &out.Timezone, &out.UpdatedAt)
	if errors.Is(errRow, pgx.ErrNoRows) {
		return PortalSettings{}, ErrNotFound
	}
	if errRow != nil {
		return PortalSettings{}, fmt.Errorf("get settings: %w", errRow)
	}
	return out, nil
}

func (s *PostgresStore) UpdateSettings(ctx context.Context, input UpdateSettingsInput, now time.Time) (PortalSettings, error) {
	tx, errBegin := s.pool.Begin(ctx)
	if errBegin != nil {
		return PortalSettings{}, fmt.Errorf("begin update settings: %w", errBegin)
	}
	defer rollbackTx(ctx, tx)

	var current PortalSettings
	sel := fmt.Sprintf(`SELECT registration_mode, default_user_max_tokens, default_daily_token_limit, timezone, updated_at
		FROM %s WHERE id = 1 FOR UPDATE`, s.table("portal_settings"))
	if errRow := tx.QueryRow(ctx, sel).Scan(&current.RegistrationMode, &current.DefaultUserMaxTokens, &current.DefaultDailyLimit, &current.Timezone, &current.UpdatedAt); errRow != nil {
		return PortalSettings{}, fmt.Errorf("select settings for update: %w", errRow)
	}

	if input.RegistrationMode != nil {
		current.RegistrationMode = *input.RegistrationMode
	}
	if input.DefaultUserMaxTokens != nil {
		current.DefaultUserMaxTokens = *input.DefaultUserMaxTokens
	}
	if input.DefaultDailyLimit != nil {
		current.DefaultDailyLimit = *input.DefaultDailyLimit
	}
	if input.Timezone != nil {
		current.Timezone = *input.Timezone
	}
	current.UpdatedAt = now.UTC()

	upd := fmt.Sprintf(`UPDATE %s SET registration_mode = $1, default_user_max_tokens = $2, default_daily_token_limit = $3, timezone = $4, updated_at = $5
		WHERE id = 1`, s.table("portal_settings"))
	if _, errExec := tx.Exec(ctx, upd, current.RegistrationMode, current.DefaultUserMaxTokens, current.DefaultDailyLimit, current.Timezone, current.UpdatedAt); errExec != nil {
		return PortalSettings{}, fmt.Errorf("update settings: %w", errExec)
	}
	if errCommit := tx.Commit(ctx); errCommit != nil {
		return PortalSettings{}, fmt.Errorf("commit update settings: %w", errCommit)
	}
	return current, nil
}

func (s *PostgresStore) RegisterUser(ctx context.Context, input RegisterInput, passwordHash string, defaultMaxTokens int, defaultDailyLimit int64, now time.Time) (User, error) {
	tx, errBegin := s.pool.Begin(ctx)
	if errBegin != nil {
		return User{}, fmt.Errorf("begin register user: %w", errBegin)
	}
	defer rollbackTx(ctx, tx)

	if _, errLock := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", s.schema+":register_user"); errLock != nil {
		return User{}, fmt.Errorf("advisory lock register user: %w", errLock)
	}

	var userCount int64
	if errCount := tx.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s`, s.table("users"))).Scan(&userCount); errCount != nil {
		return User{}, fmt.Errorf("count users: %w", errCount)
	}

	var settings PortalSettings
	settingsQuery := fmt.Sprintf(`SELECT registration_mode, default_user_max_tokens, default_daily_token_limit, timezone, updated_at
		FROM %s WHERE id = 1`, s.table("portal_settings"))
	if errSettings := tx.QueryRow(ctx, settingsQuery).Scan(&settings.RegistrationMode, &settings.DefaultUserMaxTokens, &settings.DefaultDailyLimit, &settings.Timezone, &settings.UpdatedAt); errSettings != nil {
		return User{}, fmt.Errorf("read registration settings: %w", errSettings)
	}

	utcNow := now.UTC()
	role := RoleMember
	status := UserStatusActive

	if input.BootstrapAdmin {
		if userCount != 0 {
			return User{}, ErrConflict
		}
		role = RoleAdmin
	} else {
		switch settings.RegistrationMode {
		case RegModeInviteOnly:
			code := strings.TrimSpace(input.InviteCode)
			if code == "" {
				return User{}, ErrInvalidInvite
			}
			consumeQuery := fmt.Sprintf(`UPDATE %s
				SET used_count = used_count + 1
				WHERE LOWER(code) = LOWER($1)
				  AND disabled = FALSE
				  AND (expires_at IS NULL OR expires_at > $2)
				  AND used_count < max_uses
				RETURNING id`, s.table("invite_codes"))
			var invID string
			errConsume := tx.QueryRow(ctx, consumeQuery, code, utcNow).Scan(&invID)
			if errors.Is(errConsume, pgx.ErrNoRows) {
				return User{}, s.classifyInviteFailure(ctx, tx, code, utcNow)
			}
			if errConsume != nil {
				return User{}, fmt.Errorf("consume invite code: %w", errConsume)
			}
			status = UserStatusActive
		case RegModeApprovalRequired:
			status = UserStatusPending
		default:
			status = UserStatusActive
		}
	}

	maxTokens := defaultMaxTokens
	if maxTokens <= 0 {
		maxTokens = settings.DefaultUserMaxTokens
	}
	dailyLimit := defaultDailyLimit
	if dailyLimit <= 0 {
		dailyLimit = settings.DefaultDailyLimit
	}

	user := User{
		ID:              uuid.NewString(),
		Username:        strings.TrimSpace(input.Username),
		Email:           strings.ToLower(strings.TrimSpace(input.Email)),
		PasswordHash:    passwordHash,
		Role:            role,
		Status:          status,
		MaxTokens:       maxTokens,
		DailyTokenLimit: dailyLimit,
		CreatedAt:       utcNow,
		UpdatedAt:       utcNow,
	}

	insertQuery := fmt.Sprintf(`INSERT INTO %s (
		id, username, email, display_name, password_hash, role, status, max_tokens,
		daily_token_limit, weekly_token_limit, monthly_token_limit, allowed_models, created_at, updated_at
	) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`, s.table("users"))
	if _, errInsert := tx.Exec(ctx, insertQuery,
		user.ID, user.Username, user.Email, user.DisplayName, user.PasswordHash, user.Role, user.Status,
		user.MaxTokens, user.DailyTokenLimit, user.WeeklyTokenLimit, user.MonthlyTokenLimit,
		nonNilStrings(user.AllowedModels), user.CreatedAt, user.UpdatedAt,
	); errInsert != nil {
		if isUniqueViolation(errInsert) {
			return User{}, ErrConflict
		}
		return User{}, fmt.Errorf("insert user: %w", errInsert)
	}

	if errCommit := tx.Commit(ctx); errCommit != nil {
		return User{}, fmt.Errorf("commit register user: %w", errCommit)
	}
	return user, nil
}

func (s *PostgresStore) classifyInviteFailure(ctx context.Context, tx pgx.Tx, code string, now time.Time) error {
	var (
		disabled  bool
		maxUses   int
		usedCount int
		expiresAt *time.Time
	)
	q := fmt.Sprintf(`SELECT disabled, max_uses, used_count, expires_at FROM %s WHERE LOWER(code) = LOWER($1)`, s.table("invite_codes"))
	errRow := tx.QueryRow(ctx, q, code).Scan(&disabled, &maxUses, &usedCount, &expiresAt)
	if errors.Is(errRow, pgx.ErrNoRows) || disabled {
		return ErrInvalidInvite
	}
	if errRow != nil {
		return fmt.Errorf("check invite failure: %w", errRow)
	}
	if expiresAt != nil && !now.Before(*expiresAt) {
		return ErrInviteExpired
	}
	if usedCount >= maxUses {
		return ErrInviteExhausted
	}
	return ErrInvalidInvite
}

func (s *PostgresStore) GetUserByID(ctx context.Context, id string) (User, error) {
	query := fmt.Sprintf(`SELECT id, username, email, display_name, password_hash, role, status, max_tokens,
		daily_token_limit, weekly_token_limit, monthly_token_limit, allowed_models, created_at, updated_at
		FROM %s WHERE id = $1`, s.table("users"))
	var u User
	errRow := s.pool.QueryRow(ctx, query, id).Scan(
		&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Status, &u.MaxTokens,
		&u.DailyTokenLimit, &u.WeeklyTokenLimit, &u.MonthlyTokenLimit, &u.AllowedModels, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(errRow, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if errRow != nil {
		return User{}, fmt.Errorf("get user by id: %w", errRow)
	}
	return u, nil
}

func (s *PostgresStore) GetUserByUsernameOrEmail(ctx context.Context, identifier string) (User, error) {
	query := fmt.Sprintf(`SELECT id, username, email, display_name, password_hash, role, status, max_tokens,
		daily_token_limit, weekly_token_limit, monthly_token_limit, allowed_models, created_at, updated_at
		FROM %s WHERE LOWER(username) = LOWER($1) OR LOWER(email) = LOWER($1) LIMIT 1`, s.table("users"))
	var u User
	errRow := s.pool.QueryRow(ctx, query, strings.TrimSpace(identifier)).Scan(
		&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Status, &u.MaxTokens,
		&u.DailyTokenLimit, &u.WeeklyTokenLimit, &u.MonthlyTokenLimit, &u.AllowedModels, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(errRow, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if errRow != nil {
		return User{}, fmt.Errorf("get user by username or email: %w", errRow)
	}
	return u, nil
}

func (s *PostgresStore) ListUsers(ctx context.Context, limit, offset int) ([]User, int, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if errCount := s.pool.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s`, s.table("users"))).Scan(&total); errCount != nil {
		return nil, 0, fmt.Errorf("count users: %w", errCount)
	}
	query := fmt.Sprintf(`SELECT id, username, email, display_name, password_hash, role, status, max_tokens,
		daily_token_limit, weekly_token_limit, monthly_token_limit, allowed_models, created_at, updated_at
		FROM %s ORDER BY created_at DESC, id ASC LIMIT $1 OFFSET $2`, s.table("users"))
	rows, errQuery := s.pool.Query(ctx, query, limit, offset)
	if errQuery != nil {
		return nil, 0, fmt.Errorf("list users: %w", errQuery)
	}
	defer rows.Close()

	out := make([]User, 0)
	for rows.Next() {
		var u User
		if errScan := rows.Scan(
			&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Status, &u.MaxTokens,
			&u.DailyTokenLimit, &u.WeeklyTokenLimit, &u.MonthlyTokenLimit, &u.AllowedModels, &u.CreatedAt, &u.UpdatedAt,
		); errScan != nil {
			return nil, 0, fmt.Errorf("scan user: %w", errScan)
		}
		out = append(out, u)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, 0, fmt.Errorf("iterate users: %w", errRows)
	}
	return out, total, nil
}

func (s *PostgresStore) UpdateUser(ctx context.Context, id string, input UpdateUserInput, now time.Time) (User, error) {
	tx, errBegin := s.pool.Begin(ctx)
	if errBegin != nil {
		return User{}, fmt.Errorf("begin update user: %w", errBegin)
	}
	defer rollbackTx(ctx, tx)

	if _, errLock := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('supermeo:access-portal-admin-mutation')::bigint)"); errLock != nil {
		return User{}, fmt.Errorf("advisory lock update user: %w", errLock)
	}

	sel := fmt.Sprintf(`SELECT id, username, email, display_name, password_hash, role, status, max_tokens,
		daily_token_limit, weekly_token_limit, monthly_token_limit, allowed_models, created_at, updated_at
		FROM %s WHERE id = $1 FOR UPDATE`, s.table("users"))
	var u User
	errRow := tx.QueryRow(ctx, sel, id).Scan(
		&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Status, &u.MaxTokens,
		&u.DailyTokenLimit, &u.WeeklyTokenLimit, &u.MonthlyTokenLimit, &u.AllowedModels, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(errRow, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if errRow != nil {
		return User{}, fmt.Errorf("select user for update: %w", errRow)
	}

	nextRole := u.Role
	if input.Role != nil {
		nextRole = *input.Role
	}
	nextStatus := u.Status
	if input.Status != nil {
		nextStatus = *input.Status
	}

	wasActiveAdmin := u.Role == RoleAdmin && u.Status == UserStatusActive
	willBeActiveAdmin := nextRole == RoleAdmin && nextStatus == UserStatusActive
	if wasActiveAdmin && !willBeActiveAdmin {
		var otherAdmins int
		adminCountQuery := fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE role = $1 AND status = $2 AND id <> $3`, s.table("users"))
		if errAdmin := tx.QueryRow(ctx, adminCountQuery, RoleAdmin, UserStatusActive, id).Scan(&otherAdmins); errAdmin != nil {
			return User{}, fmt.Errorf("count active admins: %w", errAdmin)
		}
		if otherAdmins == 0 {
			return User{}, ErrLastAdmin
		}
	}

	u.Role = nextRole
	u.Status = nextStatus
	if input.MaxTokens != nil {
		u.MaxTokens = *input.MaxTokens
	}
	if input.DailyTokenLimit != nil {
		u.DailyTokenLimit = *input.DailyTokenLimit
	}
	if input.WeeklyTokenLimit != nil {
		u.WeeklyTokenLimit = *input.WeeklyTokenLimit
	}
	if input.MonthlyTokenLimit != nil {
		u.MonthlyTokenLimit = *input.MonthlyTokenLimit
	}
	if input.AllowedModels != nil {
		u.AllowedModels = *input.AllowedModels
	}
	u.UpdatedAt = now.UTC()

	upd := fmt.Sprintf(`UPDATE %s SET role = $1, status = $2, max_tokens = $3,
		daily_token_limit = $4, weekly_token_limit = $5, monthly_token_limit = $6, allowed_models = $7, updated_at = $8
		WHERE id = $9`, s.table("users"))
	if _, errExec := tx.Exec(ctx, upd, u.Role, u.Status, u.MaxTokens, u.DailyTokenLimit, u.WeeklyTokenLimit, u.MonthlyTokenLimit, nonNilStrings(u.AllowedModels), u.UpdatedAt, u.ID); errExec != nil {
		return User{}, fmt.Errorf("update user: %w", errExec)
	}

	if u.Status != UserStatusActive || (wasActiveAdmin && !willBeActiveAdmin) {
		delSess := fmt.Sprintf(`DELETE FROM %s WHERE user_id = $1`, s.table("sessions"))
		if _, errDel := tx.Exec(ctx, delSess, u.ID); errDel != nil {
			return User{}, fmt.Errorf("revoke user sessions: %w", errDel)
		}
	}

	if errCommit := tx.Commit(ctx); errCommit != nil {
		return User{}, fmt.Errorf("commit update user: %w", errCommit)
	}
	return u, nil
}

func (s *PostgresStore) UpdateDisplayName(ctx context.Context, userID, displayName string, now time.Time) (User, error) {
	query := fmt.Sprintf(`UPDATE %s SET display_name = $1, updated_at = $2 WHERE id = $3
		RETURNING id, username, email, display_name, password_hash, role, status, max_tokens,
			daily_token_limit, weekly_token_limit, monthly_token_limit, allowed_models, created_at, updated_at`, s.table("users"))
	var u User
	errRow := s.pool.QueryRow(ctx, query, displayName, now.UTC(), userID).Scan(
		&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Status, &u.MaxTokens,
		&u.DailyTokenLimit, &u.WeeklyTokenLimit, &u.MonthlyTokenLimit, &u.AllowedModels, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(errRow, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if errRow != nil {
		return User{}, fmt.Errorf("update display name: %w", errRow)
	}
	return u, nil
}

func (s *PostgresStore) UpdatePassword(ctx context.Context, userID, newPasswordHash, keepSessionID string, now time.Time) error {
	tx, errBegin := s.pool.Begin(ctx)
	if errBegin != nil {
		return fmt.Errorf("begin update password: %w", errBegin)
	}
	defer rollbackTx(ctx, tx)

	upd := fmt.Sprintf(`UPDATE %s SET password_hash = $1, updated_at = $2 WHERE id = $3`, s.table("users"))
	tag, errExec := tx.Exec(ctx, upd, newPasswordHash, now.UTC(), userID)
	if errExec != nil {
		return fmt.Errorf("update password: %w", errExec)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if keepSessionID != "" {
		del := fmt.Sprintf(`DELETE FROM %s WHERE user_id = $1 AND id <> $2`, s.table("sessions"))
		if _, errDel := tx.Exec(ctx, del, userID, keepSessionID); errDel != nil {
			return fmt.Errorf("revoke other sessions: %w", errDel)
		}
	} else {
		del := fmt.Sprintf(`DELETE FROM %s WHERE user_id = $1`, s.table("sessions"))
		if _, errDel := tx.Exec(ctx, del, userID); errDel != nil {
			return fmt.Errorf("revoke all sessions: %w", errDel)
		}
	}

	if errCommit := tx.Commit(ctx); errCommit != nil {
		return fmt.Errorf("commit update password: %w", errCommit)
	}
	return nil
}

func (s *PostgresStore) DeleteUser(ctx context.Context, id string) error {
	tx, errBegin := s.pool.Begin(ctx)
	if errBegin != nil {
		return fmt.Errorf("begin delete user: %w", errBegin)
	}
	defer rollbackTx(ctx, tx)

	if _, errLock := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext('supermeo:access-portal-admin-mutation')::bigint)"); errLock != nil {
		return fmt.Errorf("advisory lock delete user: %w", errLock)
	}

	var role, status string
	sel := fmt.Sprintf(`SELECT role, status FROM %s WHERE id = $1 FOR UPDATE`, s.table("users"))
	errRow := tx.QueryRow(ctx, sel, id).Scan(&role, &status)
	if errors.Is(errRow, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if errRow != nil {
		return fmt.Errorf("select user for delete: %w", errRow)
	}

	if role == RoleAdmin && status == UserStatusActive {
		var otherAdmins int
		adminCountQuery := fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE role = $1 AND status = $2 AND id <> $3`, s.table("users"))
		if errAdmin := tx.QueryRow(ctx, adminCountQuery, RoleAdmin, UserStatusActive, id).Scan(&otherAdmins); errAdmin != nil {
			return fmt.Errorf("count active admins: %w", errAdmin)
		}
		if otherAdmins == 0 {
			return ErrLastAdmin
		}
	}

	if _, errDel := tx.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE id = $1`, s.table("users")), id); errDel != nil {
		return fmt.Errorf("delete user: %w", errDel)
	}

	if errCommit := tx.Commit(ctx); errCommit != nil {
		return fmt.Errorf("commit delete user: %w", errCommit)
	}
	return nil
}

func (s *PostgresStore) CreateSession(ctx context.Context, session Session) error {
	query := fmt.Sprintf(`INSERT INTO %s (id, user_id, token_hash, user_agent, ip_address, expires_at, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, s.table("sessions"))
	if _, errExec := s.pool.Exec(ctx, query,
		session.ID, session.UserID, session.TokenHash, session.UserAgent, session.IPAddress,
		session.ExpiresAt.UTC(), session.CreatedAt.UTC(),
	); errExec != nil {
		return fmt.Errorf("create session: %w", errExec)
	}
	return nil
}

func (s *PostgresStore) GetSessionByTokenHash(ctx context.Context, tokenHash string, now time.Time) (Session, User, error) {
	query := fmt.Sprintf(`SELECT
		s.id, s.user_id, s.token_hash, s.user_agent, s.ip_address, s.expires_at, s.created_at,
		u.id, u.username, u.email, u.display_name, u.password_hash, u.role, u.status, u.max_tokens,
		u.daily_token_limit, u.weekly_token_limit, u.monthly_token_limit, u.allowed_models, u.created_at, u.updated_at
		FROM %s s
		JOIN %s u ON u.id = s.user_id
		WHERE s.token_hash = $1`, s.table("sessions"), s.table("users"))
	var sess Session
	var u User
	errRow := s.pool.QueryRow(ctx, query, tokenHash).Scan(
		&sess.ID, &sess.UserID, &sess.TokenHash, &sess.UserAgent, &sess.IPAddress, &sess.ExpiresAt, &sess.CreatedAt,
		&u.ID, &u.Username, &u.Email, &u.DisplayName, &u.PasswordHash, &u.Role, &u.Status, &u.MaxTokens,
		&u.DailyTokenLimit, &u.WeeklyTokenLimit, &u.MonthlyTokenLimit, &u.AllowedModels, &u.CreatedAt, &u.UpdatedAt,
	)
	if errors.Is(errRow, pgx.ErrNoRows) {
		return Session{}, User{}, ErrNotFound
	}
	if errRow != nil {
		return Session{}, User{}, fmt.Errorf("get session by token hash: %w", errRow)
	}
	if !now.UTC().Before(sess.ExpiresAt) {
		return Session{}, User{}, ErrUnauthorized
	}
	return sess, u, nil
}

func (s *PostgresStore) DeleteSession(ctx context.Context, tokenHash string) error {
	query := fmt.Sprintf(`DELETE FROM %s WHERE token_hash = $1`, s.table("sessions"))
	if _, errExec := s.pool.Exec(ctx, query, tokenHash); errExec != nil {
		return fmt.Errorf("delete session: %w", errExec)
	}
	return nil
}

func (s *PostgresStore) DeleteUserSessions(ctx context.Context, userID, keepSessionID string) error {
	if keepSessionID != "" {
		query := fmt.Sprintf(`DELETE FROM %s WHERE user_id = $1 AND id <> $2`, s.table("sessions"))
		if _, errExec := s.pool.Exec(ctx, query, userID, keepSessionID); errExec != nil {
			return fmt.Errorf("delete user sessions: %w", errExec)
		}
		return nil
	}
	query := fmt.Sprintf(`DELETE FROM %s WHERE user_id = $1`, s.table("sessions"))
	if _, errExec := s.pool.Exec(ctx, query, userID); errExec != nil {
		return fmt.Errorf("delete all user sessions: %w", errExec)
	}
	return nil
}

func (s *PostgresStore) CreateInvite(ctx context.Context, invite InviteCode) (InviteCode, error) {
	query := fmt.Sprintf(`INSERT INTO %s (id, code, created_by, max_uses, used_count, expires_at, disabled, note, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, s.table("invite_codes"))
	if _, errExec := s.pool.Exec(ctx, query,
		invite.ID, invite.Code, invite.CreatedBy, invite.MaxUses, invite.UsedCount,
		invite.ExpiresAt, invite.Disabled, invite.Note, invite.CreatedAt.UTC(),
	); errExec != nil {
		if isUniqueViolation(errExec) {
			return InviteCode{}, ErrConflict
		}
		return InviteCode{}, fmt.Errorf("create invite: %w", errExec)
	}
	return invite, nil
}

func (s *PostgresStore) ListInvites(ctx context.Context, limit, offset int) ([]InviteCode, int, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var total int
	if errCount := s.pool.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s`, s.table("invite_codes"))).Scan(&total); errCount != nil {
		return nil, 0, fmt.Errorf("count invites: %w", errCount)
	}
	query := fmt.Sprintf(`SELECT id, code, created_by, max_uses, used_count, expires_at, disabled, note, created_at
		FROM %s ORDER BY created_at DESC, id ASC LIMIT $1 OFFSET $2`, s.table("invite_codes"))
	rows, errQuery := s.pool.Query(ctx, query, limit, offset)
	if errQuery != nil {
		return nil, 0, fmt.Errorf("list invites: %w", errQuery)
	}
	defer rows.Close()

	out := make([]InviteCode, 0)
	for rows.Next() {
		var inv InviteCode
		if errScan := rows.Scan(&inv.ID, &inv.Code, &inv.CreatedBy, &inv.MaxUses, &inv.UsedCount, &inv.ExpiresAt, &inv.Disabled, &inv.Note, &inv.CreatedAt); errScan != nil {
			return nil, 0, fmt.Errorf("scan invite: %w", errScan)
		}
		out = append(out, inv)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, 0, fmt.Errorf("iterate invites: %w", errRows)
	}
	return out, total, nil
}

func (s *PostgresStore) UpdateInviteDisabled(ctx context.Context, id string, disabled bool) (InviteCode, error) {
	query := fmt.Sprintf(`UPDATE %s SET disabled = $1 WHERE id = $2
		RETURNING id, code, created_by, max_uses, used_count, expires_at, disabled, note, created_at`, s.table("invite_codes"))
	var inv InviteCode
	errRow := s.pool.QueryRow(ctx, query, disabled, id).Scan(
		&inv.ID, &inv.Code, &inv.CreatedBy, &inv.MaxUses, &inv.UsedCount, &inv.ExpiresAt, &inv.Disabled, &inv.Note, &inv.CreatedAt,
	)
	if errors.Is(errRow, pgx.ErrNoRows) {
		return InviteCode{}, ErrNotFound
	}
	if errRow != nil {
		return InviteCode{}, fmt.Errorf("update invite disabled: %w", errRow)
	}
	return inv, nil
}

func (s *PostgresStore) DeleteInvite(ctx context.Context, id string) error {
	tag, errExec := s.pool.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE id = $1`, s.table("invite_codes")), id)
	if errExec != nil {
		return fmt.Errorf("delete invite: %w", errExec)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) CreateToken(ctx context.Context, token APIToken) (APIToken, error) {
	tx, errBegin := s.pool.Begin(ctx)
	if errBegin != nil {
		return APIToken{}, fmt.Errorf("begin create token: %w", errBegin)
	}
	defer rollbackTx(ctx, tx)

	var maxTokens int
	selUser := fmt.Sprintf(`SELECT max_tokens FROM %s WHERE id = $1 FOR UPDATE`, s.table("users"))
	errUser := tx.QueryRow(ctx, selUser, token.UserID).Scan(&maxTokens)
	if errors.Is(errUser, pgx.ErrNoRows) {
		return APIToken{}, ErrNotFound
	}
	if errUser != nil {
		return APIToken{}, fmt.Errorf("lock user for create token: %w", errUser)
	}

	var activeCount int
	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE user_id = $1 AND revoked_at IS NULL`, s.table("api_tokens"))
	if errCount := tx.QueryRow(ctx, countQuery, token.UserID).Scan(&activeCount); errCount != nil {
		return APIToken{}, fmt.Errorf("count active tokens: %w", errCount)
	}
	if maxTokens > 0 && activeCount >= maxTokens {
		return APIToken{}, ErrMaxTokensReached
	}

	models := nonNilStrings(token.AllowedModels)
	ips := nonNilStrings(token.AllowedIPs)
	ins := fmt.Sprintf(`INSERT INTO %s (
		id, user_id, name, token_hash, token_prefix, disabled, revoked_at, expires_at,
		daily_token_limit, weekly_token_limit, monthly_token_limit, daily_request_limit,
		rpm_limit, allowed_models, allowed_ips, last_used_at, created_at, updated_at
	) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)`, s.table("api_tokens"))
	if _, errExec := tx.Exec(ctx, ins,
		token.ID, token.UserID, token.Name, token.TokenHash, token.TokenPrefix,
		token.Disabled, token.RevokedAt, token.ExpiresAt,
		token.DailyTokenLimit, token.WeeklyTokenLimit, token.MonthlyTokenLimit, token.DailyRequestLimit,
		token.RPMLimit, models, ips, token.LastUsedAt, token.CreatedAt.UTC(), token.UpdatedAt.UTC(),
	); errExec != nil {
		return APIToken{}, fmt.Errorf("insert token: %w", errExec)
	}

	if errCommit := tx.Commit(ctx); errCommit != nil {
		return APIToken{}, fmt.Errorf("commit create token: %w", errCommit)
	}
	return cloneAPIToken(token), nil
}

func (s *PostgresStore) GetTokenByID(ctx context.Context, id string) (APIToken, error) {
	query := fmt.Sprintf(`SELECT
		id, user_id, name, token_hash, token_prefix, disabled, revoked_at, expires_at,
		daily_token_limit, weekly_token_limit, monthly_token_limit, daily_request_limit,
		rpm_limit, allowed_models, allowed_ips, last_used_at, created_at, updated_at
		FROM %s WHERE id = $1`, s.table("api_tokens"))
	tok, errScan := scanAPIToken(s.pool.QueryRow(ctx, query, id))
	if errors.Is(errScan, pgx.ErrNoRows) {
		return APIToken{}, ErrNotFound
	}
	if errScan != nil {
		return APIToken{}, fmt.Errorf("get token by id: %w", errScan)
	}
	return tok, nil
}

func (s *PostgresStore) ListTokensByUser(ctx context.Context, userID string) ([]APIToken, error) {
	query := fmt.Sprintf(`SELECT
		id, user_id, name, token_hash, token_prefix, disabled, revoked_at, expires_at,
		daily_token_limit, weekly_token_limit, monthly_token_limit, daily_request_limit,
		rpm_limit, allowed_models, allowed_ips, last_used_at, created_at, updated_at
		FROM %s WHERE user_id = $1 ORDER BY created_at DESC, id ASC`, s.table("api_tokens"))
	rows, errQuery := s.pool.Query(ctx, query, userID)
	if errQuery != nil {
		return nil, fmt.Errorf("list tokens by user: %w", errQuery)
	}
	defer rows.Close()

	out := make([]APIToken, 0)
	for rows.Next() {
		tok, errScan := scanAPIToken(rows)
		if errScan != nil {
			return nil, fmt.Errorf("scan token: %w", errScan)
		}
		out = append(out, tok)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate tokens: %w", errRows)
	}
	return out, nil
}

func (s *PostgresStore) ListAllTokens(ctx context.Context, userID string, limit, offset int) ([]APIToken, int, error) {
	if limit <= 0 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	var (
		total int
		args  []any
		where string
	)
	if userID != "" {
		where = "WHERE user_id = $1"
		args = append(args, userID)
	}
	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM %s %s`, s.table("api_tokens"), where)
	if errCount := s.pool.QueryRow(ctx, countQuery, args...).Scan(&total); errCount != nil {
		return nil, 0, fmt.Errorf("count tokens: %w", errCount)
	}

	limitPlaceholder := fmt.Sprintf("$%d", len(args)+1)
	offsetPlaceholder := fmt.Sprintf("$%d", len(args)+2)
	args = append(args, limit, offset)
	query := fmt.Sprintf(`SELECT
		id, user_id, name, token_hash, token_prefix, disabled, revoked_at, expires_at,
		daily_token_limit, weekly_token_limit, monthly_token_limit, daily_request_limit,
		rpm_limit, allowed_models, allowed_ips, last_used_at, created_at, updated_at
		FROM %s %s ORDER BY created_at DESC, id ASC LIMIT %s OFFSET %s`,
		s.table("api_tokens"), where, limitPlaceholder, offsetPlaceholder)
	rows, errQuery := s.pool.Query(ctx, query, args...)
	if errQuery != nil {
		return nil, 0, fmt.Errorf("list all tokens: %w", errQuery)
	}
	defer rows.Close()

	out := make([]APIToken, 0)
	for rows.Next() {
		tok, errScan := scanAPIToken(rows)
		if errScan != nil {
			return nil, 0, fmt.Errorf("scan token: %w", errScan)
		}
		out = append(out, tok)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, 0, fmt.Errorf("iterate all tokens: %w", errRows)
	}
	return out, total, nil
}

func (s *PostgresStore) UpdateToken(ctx context.Context, id string, input UpdateTokenInput, now time.Time) (APIToken, error) {
	tx, errBegin := s.pool.Begin(ctx)
	if errBegin != nil {
		return APIToken{}, fmt.Errorf("begin update token: %w", errBegin)
	}
	defer rollbackTx(ctx, tx)

	sel := fmt.Sprintf(`SELECT
		id, user_id, name, token_hash, token_prefix, disabled, revoked_at, expires_at,
		daily_token_limit, weekly_token_limit, monthly_token_limit, daily_request_limit,
		rpm_limit, allowed_models, allowed_ips, last_used_at, created_at, updated_at
		FROM %s WHERE id = $1 FOR UPDATE`, s.table("api_tokens"))
	tok, errScan := scanAPIToken(tx.QueryRow(ctx, sel, id))
	if errors.Is(errScan, pgx.ErrNoRows) {
		return APIToken{}, ErrNotFound
	}
	if errScan != nil {
		return APIToken{}, fmt.Errorf("select token for update: %w", errScan)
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

	upd := fmt.Sprintf(`UPDATE %s SET
		name = $1, disabled = $2, revoked_at = $3, expires_at = $4,
		daily_token_limit = $5, weekly_token_limit = $6, monthly_token_limit = $7,
		daily_request_limit = $8, rpm_limit = $9, allowed_models = $10, allowed_ips = $11,
		updated_at = $12
		WHERE id = $13`, s.table("api_tokens"))
	if _, errExec := tx.Exec(ctx, upd,
		tok.Name, tok.Disabled, tok.RevokedAt, tok.ExpiresAt,
		tok.DailyTokenLimit, tok.WeeklyTokenLimit, tok.MonthlyTokenLimit,
		tok.DailyRequestLimit, tok.RPMLimit, nonNilStrings(tok.AllowedModels), nonNilStrings(tok.AllowedIPs),
		tok.UpdatedAt, tok.ID,
	); errExec != nil {
		return APIToken{}, fmt.Errorf("update token: %w", errExec)
	}

	if errCommit := tx.Commit(ctx); errCommit != nil {
		return APIToken{}, fmt.Errorf("commit update token: %w", errCommit)
	}
	return tok, nil
}

func (s *PostgresStore) RotateToken(ctx context.Context, id, newHash, newPrefix string, now time.Time) (APIToken, error) {
	query := fmt.Sprintf(`UPDATE %s
		SET token_hash = $1, token_prefix = $2, updated_at = $3
		WHERE id = $4 AND revoked_at IS NULL
		RETURNING id, user_id, name, token_hash, token_prefix, disabled, revoked_at, expires_at,
			daily_token_limit, weekly_token_limit, monthly_token_limit, daily_request_limit,
			rpm_limit, allowed_models, allowed_ips, last_used_at, created_at, updated_at`,
		s.table("api_tokens"))
	tok, errScan := scanAPIToken(s.pool.QueryRow(ctx, query, newHash, newPrefix, now.UTC(), id))
	if errors.Is(errScan, pgx.ErrNoRows) {
		return APIToken{}, ErrNotFound
	}
	if errScan != nil {
		return APIToken{}, fmt.Errorf("rotate token: %w", errScan)
	}
	return tok, nil
}

func (s *PostgresStore) DeleteToken(ctx context.Context, id string) error {
	tag, errExec := s.pool.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE id = $1`, s.table("api_tokens")), id)
	if errExec != nil {
		return fmt.Errorf("delete token: %w", errExec)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PostgresStore) LookupTokenForAuth(ctx context.Context, tokenHash, todayDate, weekStartDate, monthStartDate string) (TokenAuthLookup, error) {
	query := fmt.Sprintf(`
		WITH matched AS (
			SELECT
				t.id, t.user_id, t.name, t.token_hash, t.token_prefix, t.disabled, t.revoked_at, t.expires_at,
				t.daily_token_limit, t.weekly_token_limit, t.monthly_token_limit, t.daily_request_limit,
				t.rpm_limit, t.allowed_models, t.allowed_ips, t.last_used_at, t.created_at, t.updated_at,
				u.id AS u_id, u.username, u.email, u.display_name, u.password_hash, u.role, u.status, u.max_tokens,
				u.daily_token_limit AS u_daily, u.weekly_token_limit AS u_weekly, u.monthly_token_limit AS u_monthly, u.allowed_models AS u_models,
				u.created_at AS u_created, u.updated_at AS u_updated
			FROM %s t
			JOIN %s u ON u.id = t.user_id
			WHERE t.token_hash = $1
		),
		tok_agg AS (
			SELECT
				COALESCE(SUM(CASE WHEN r.local_date = $2::date THEN r.requests ELSE 0 END), 0)::bigint AS d_req,
				COALESCE(SUM(CASE WHEN r.local_date = $2::date THEN r.total_tokens ELSE 0 END), 0)::bigint AS d_tok,
				COALESCE(SUM(CASE WHEN r.local_date >= $3::date AND r.local_date <= $2::date THEN r.requests ELSE 0 END), 0)::bigint AS w_req,
				COALESCE(SUM(CASE WHEN r.local_date >= $3::date AND r.local_date <= $2::date THEN r.total_tokens ELSE 0 END), 0)::bigint AS w_tok,
				COALESCE(SUM(CASE WHEN r.local_date >= $4::date AND r.local_date <= $2::date THEN r.requests ELSE 0 END), 0)::bigint AS m_req,
				COALESCE(SUM(CASE WHEN r.local_date >= $4::date AND r.local_date <= $2::date THEN r.total_tokens ELSE 0 END), 0)::bigint AS m_tok
			FROM %s r, matched m
			WHERE r.token_id = m.id
			  AND r.local_date >= LEAST($3::date, $4::date)
			  AND r.local_date <= $2::date
		),
		usr_agg AS (
			SELECT
				COALESCE(SUM(CASE WHEN r.local_date = $2::date THEN r.requests ELSE 0 END), 0)::bigint AS d_req,
				COALESCE(SUM(CASE WHEN r.local_date = $2::date THEN r.total_tokens ELSE 0 END), 0)::bigint AS d_tok,
				COALESCE(SUM(CASE WHEN r.local_date >= $3::date AND r.local_date <= $2::date THEN r.requests ELSE 0 END), 0)::bigint AS w_req,
				COALESCE(SUM(CASE WHEN r.local_date >= $3::date AND r.local_date <= $2::date THEN r.total_tokens ELSE 0 END), 0)::bigint AS w_tok,
				COALESCE(SUM(CASE WHEN r.local_date >= $4::date AND r.local_date <= $2::date THEN r.requests ELSE 0 END), 0)::bigint AS m_req,
				COALESCE(SUM(CASE WHEN r.local_date >= $4::date AND r.local_date <= $2::date THEN r.total_tokens ELSE 0 END), 0)::bigint AS m_tok
			FROM %s r, matched m
			WHERE r.user_id = m.u_id
			  AND r.local_date >= LEAST($3::date, $4::date)
			  AND r.local_date <= $2::date
		)
		SELECT
			m.id, m.user_id, m.name, m.token_hash, m.token_prefix, m.disabled, m.revoked_at, m.expires_at,
			m.daily_token_limit, m.weekly_token_limit, m.monthly_token_limit, m.daily_request_limit,
			m.rpm_limit, m.allowed_models, m.allowed_ips, m.last_used_at, m.created_at, m.updated_at,
			m.u_id, m.username, m.email, m.display_name, m.password_hash, m.role, m.status, m.max_tokens,
			m.u_daily, m.u_weekly, m.u_monthly, m.u_models, m.u_created, m.u_updated,
			ta.d_req, ta.d_tok, ta.w_req, ta.w_tok, ta.m_req, ta.m_tok,
			ua.d_req, ua.d_tok, ua.w_req, ua.w_tok, ua.m_req, ua.m_tok
		FROM matched m, tok_agg ta, usr_agg ua`,
		s.table("api_tokens"), s.table("users"), s.table("usage_daily_rollups"), s.table("usage_daily_rollups"))

	var out TokenAuthLookup
	errRow := s.pool.QueryRow(ctx, query, tokenHash, todayDate, weekStartDate, monthStartDate).Scan(
		&out.Token.ID, &out.Token.UserID, &out.Token.Name, &out.Token.TokenHash, &out.Token.TokenPrefix,
		&out.Token.Disabled, &out.Token.RevokedAt, &out.Token.ExpiresAt,
		&out.Token.DailyTokenLimit, &out.Token.WeeklyTokenLimit, &out.Token.MonthlyTokenLimit,
		&out.Token.DailyRequestLimit, &out.Token.RPMLimit, &out.Token.AllowedModels, &out.Token.AllowedIPs,
		&out.Token.LastUsedAt, &out.Token.CreatedAt, &out.Token.UpdatedAt,
		&out.User.ID, &out.User.Username, &out.User.Email, &out.User.DisplayName, &out.User.PasswordHash,
		&out.User.Role, &out.User.Status, &out.User.MaxTokens,
		&out.User.DailyTokenLimit, &out.User.WeeklyTokenLimit, &out.User.MonthlyTokenLimit, &out.User.AllowedModels,
		&out.User.CreatedAt, &out.User.UpdatedAt,
		&out.TokenDaily.Requests, &out.TokenDaily.TotalTokens,
		&out.TokenWeekly.Requests, &out.TokenWeekly.TotalTokens,
		&out.TokenMonthly.Requests, &out.TokenMonthly.TotalTokens,
		&out.UserDaily.Requests, &out.UserDaily.TotalTokens,
		&out.UserWeekly.Requests, &out.UserWeekly.TotalTokens,
		&out.UserMonthly.Requests, &out.UserMonthly.TotalTokens,
	)
	if errors.Is(errRow, pgx.ErrNoRows) {
		return TokenAuthLookup{}, ErrNotFound
	}
	if errRow != nil {
		return TokenAuthLookup{}, fmt.Errorf("lookup token for auth: %w", errRow)
	}
	return out, nil
}

func (s *PostgresStore) TouchTokenLastUsed(ctx context.Context, tokenID string, usedAt time.Time) error {
	query := fmt.Sprintf(`UPDATE %s SET last_used_at = $1 WHERE id = $2`, s.table("api_tokens"))
	if _, errExec := s.pool.Exec(ctx, query, usedAt.UTC(), tokenID); errExec != nil {
		return fmt.Errorf("touch token last_used_at: %w", errExec)
	}
	return nil
}

func (s *PostgresStore) RecordUsage(ctx context.Context, event UsageEvent) (bool, error) {
	tx, errBegin := s.pool.Begin(ctx)
	if errBegin != nil {
		return false, fmt.Errorf("begin record usage: %w", errBegin)
	}
	defer rollbackTx(ctx, tx)

	insEvent := fmt.Sprintf(`INSERT INTO %s (
		request_id, trace_id, token_id, user_id, provider, executor_type, model, alias,
		stream, failed, status_code, input_tokens, uncached_input_tokens, output_tokens, non_reasoning_output_tokens,
		reasoning_tokens, cached_tokens, cache_read_tokens, cache_write_tokens, cache_creation_tokens,
		unclassified_tokens, total_tokens, latency_ms, ttft_ms, requested_at, local_date
	) VALUES (
		$1, $2, $3, $4, $5, $6, $7, $8,
		$9, $10, $11, $12, $13, $14, $15,
		$16, $17, $18, $19, $20,
		$21, $22, $23, $24, $25, $26::date
	) ON CONFLICT (request_id) DO NOTHING`, s.table("usage_events"))

	tag, errIns := tx.Exec(ctx, insEvent,
		event.RequestID, event.TraceID, event.TokenID, event.UserID, event.Provider, event.ExecutorType, event.Model, event.Alias,
		event.Stream, event.Failed, event.StatusCode, event.InputTokens, event.UncachedInputTokens, event.OutputTokens, event.NonReasoningOutputTokens,
		event.ReasoningTokens, event.CachedTokens, event.CacheReadTokens, event.CacheWriteTokens, event.CacheCreationTokens,
		event.UnclassifiedTokens, event.TotalTokens, event.LatencyMs, event.TTFTMs, event.RequestedAt.UTC(), event.LocalDate,
	)
	if errIns != nil {
		return false, fmt.Errorf("insert usage event: %w", errIns)
	}
	if tag.RowsAffected() == 0 {
		if errCommit := tx.Commit(ctx); errCommit != nil {
			return false, fmt.Errorf("commit deduplicated usage: %w", errCommit)
		}
		return false, nil
	}

	var failedInc int64
	if event.Failed {
		failedInc = 1
	}

	rollupTbl := s.table("usage_daily_rollups")
	upsertRollup := fmt.Sprintf(`INSERT INTO %s (
		local_date, token_id, user_id, model,
		requests, failed_requests, input_tokens, uncached_input_tokens, output_tokens, non_reasoning_output_tokens,
		reasoning_tokens, cached_tokens, cache_read_tokens, cache_write_tokens, unclassified_tokens, total_tokens
	) VALUES ($1::date, $2, $3, $4, 1, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
	ON CONFLICT (local_date, token_id, model) DO UPDATE SET
		requests = %s.requests + 1,
		failed_requests = %s.failed_requests + EXCLUDED.failed_requests,
		input_tokens = %s.input_tokens + EXCLUDED.input_tokens,
		uncached_input_tokens = %s.uncached_input_tokens + EXCLUDED.uncached_input_tokens,
		output_tokens = %s.output_tokens + EXCLUDED.output_tokens,
		non_reasoning_output_tokens = %s.non_reasoning_output_tokens + EXCLUDED.non_reasoning_output_tokens,
		reasoning_tokens = %s.reasoning_tokens + EXCLUDED.reasoning_tokens,
		cached_tokens = %s.cached_tokens + EXCLUDED.cached_tokens,
		cache_read_tokens = %s.cache_read_tokens + EXCLUDED.cache_read_tokens,
		cache_write_tokens = %s.cache_write_tokens + EXCLUDED.cache_write_tokens,
		unclassified_tokens = %s.unclassified_tokens + EXCLUDED.unclassified_tokens,
		total_tokens = %s.total_tokens + EXCLUDED.total_tokens`,
		rollupTbl,
		rollupTbl, rollupTbl, rollupTbl, rollupTbl, rollupTbl, rollupTbl,
		rollupTbl, rollupTbl, rollupTbl, rollupTbl, rollupTbl, rollupTbl,
	)
	if _, errUpsert := tx.Exec(ctx, upsertRollup,
		event.LocalDate, event.TokenID, event.UserID, event.Model,
		failedInc, event.InputTokens, event.UncachedInputTokens, event.OutputTokens, event.NonReasoningOutputTokens,
		event.ReasoningTokens, event.CachedTokens, event.CacheReadTokens, event.CacheWriteTokens, event.UnclassifiedTokens, event.TotalTokens,
	); errUpsert != nil {
		return false, fmt.Errorf("upsert usage daily rollup: %w", errUpsert)
	}

	if errCommit := tx.Commit(ctx); errCommit != nil {
		return false, fmt.Errorf("commit record usage: %w", errCommit)
	}
	return true, nil
}

func (s *PostgresStore) QueryUsageSummary(ctx context.Context, filter UsageFilter, todayDate, weekStartDate, monthStartDate string) (today UsageTotals, week UsageTotals, month UsageTotals, err error) {
	where, args := buildRollupWhere(filter, 4, todayDate, weekStartDate, monthStartDate)
	query := fmt.Sprintf(`SELECT
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN requests ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN failed_requests ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN input_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN uncached_input_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN output_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN non_reasoning_output_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN reasoning_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN cached_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN cache_read_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN cache_write_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN unclassified_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date = $1::date THEN total_tokens ELSE 0 END), 0)::bigint,

		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN requests ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN failed_requests ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN input_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN uncached_input_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN output_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN non_reasoning_output_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN reasoning_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN cached_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN cache_read_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN cache_write_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN unclassified_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $2::date AND local_date <= $1::date THEN total_tokens ELSE 0 END), 0)::bigint,

		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN requests ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN failed_requests ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN input_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN uncached_input_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN output_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN non_reasoning_output_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN reasoning_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN cached_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN cache_read_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN cache_write_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN unclassified_tokens ELSE 0 END), 0)::bigint,
		COALESCE(SUM(CASE WHEN local_date >= $3::date AND local_date <= $1::date THEN total_tokens ELSE 0 END), 0)::bigint
		FROM %s WHERE local_date >= LEAST($2::date, $3::date) AND local_date <= $1::date %s`,
		s.table("usage_daily_rollups"), where)

	errRow := s.pool.QueryRow(ctx, query, args...).Scan(
		&today.Requests, &today.FailedRequests, &today.InputTokens, &today.UncachedInputTokens, &today.OutputTokens, &today.NonReasoningOutputTokens, &today.ReasoningTokens, &today.CachedTokens, &today.CacheReadTokens, &today.CacheWriteTokens, &today.UnclassifiedTokens, &today.TotalTokens,
		&week.Requests, &week.FailedRequests, &week.InputTokens, &week.UncachedInputTokens, &week.OutputTokens, &week.NonReasoningOutputTokens, &week.ReasoningTokens, &week.CachedTokens, &week.CacheReadTokens, &week.CacheWriteTokens, &week.UnclassifiedTokens, &week.TotalTokens,
		&month.Requests, &month.FailedRequests, &month.InputTokens, &month.UncachedInputTokens, &month.OutputTokens, &month.NonReasoningOutputTokens, &month.ReasoningTokens, &month.CachedTokens, &month.CacheReadTokens, &month.CacheWriteTokens, &month.UnclassifiedTokens, &month.TotalTokens,
	)
	if errRow != nil {
		return UsageTotals{}, UsageTotals{}, UsageTotals{}, fmt.Errorf("query usage summary: %w", errRow)
	}
	return today, week, month, nil
}

func (s *PostgresStore) QueryUsageDaily(ctx context.Context, filter UsageFilter) ([]UsageDailyPoint, error) {
	clauses, args := buildFilterClauses(filter, true)
	where := ""
	if len(clauses) > 0 {
		where = "WHERE " + strings.Join(clauses, " AND ")
	}
	query := fmt.Sprintf(`SELECT
		TO_CHAR(local_date, 'YYYY-MM-DD'),
		SUM(requests)::bigint,
		SUM(failed_requests)::bigint,
		SUM(input_tokens)::bigint,
		SUM(uncached_input_tokens)::bigint,
		SUM(output_tokens)::bigint,
		SUM(non_reasoning_output_tokens)::bigint,
		SUM(reasoning_tokens)::bigint,
		SUM(cached_tokens)::bigint,
		SUM(cache_read_tokens)::bigint,
		SUM(cache_write_tokens)::bigint,
		SUM(unclassified_tokens)::bigint,
		SUM(total_tokens)::bigint
		FROM %s %s GROUP BY local_date ORDER BY local_date ASC`, s.table("usage_daily_rollups"), where)
	rows, errQuery := s.pool.Query(ctx, query, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("query usage daily: %w", errQuery)
	}
	defer rows.Close()

	out := make([]UsageDailyPoint, 0)
	for rows.Next() {
		var pt UsageDailyPoint
		if errScan := rows.Scan(
			&pt.Date, &pt.Requests, &pt.FailedRequests, &pt.InputTokens, &pt.UncachedInputTokens,
			&pt.OutputTokens, &pt.NonReasoningOutputTokens, &pt.ReasoningTokens,
			&pt.CachedTokens, &pt.CacheReadTokens, &pt.CacheWriteTokens, &pt.UnclassifiedTokens, &pt.TotalTokens,
		); errScan != nil {
			return nil, fmt.Errorf("scan usage daily: %w", errScan)
		}
		out = append(out, pt)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate usage daily: %w", errRows)
	}
	return out, nil
}

func (s *PostgresStore) QueryUsageByModel(ctx context.Context, filter UsageFilter) ([]UsageModelPoint, error) {
	clauses, args := buildFilterClauses(filter, true)
	where := ""
	if len(clauses) > 0 {
		where = "WHERE " + strings.Join(clauses, " AND ")
	}
	query := fmt.Sprintf(`SELECT
		model,
		SUM(requests)::bigint,
		SUM(failed_requests)::bigint,
		SUM(input_tokens)::bigint,
		SUM(uncached_input_tokens)::bigint,
		SUM(output_tokens)::bigint,
		SUM(non_reasoning_output_tokens)::bigint,
		SUM(reasoning_tokens)::bigint,
		SUM(cached_tokens)::bigint,
		SUM(cache_read_tokens)::bigint,
		SUM(cache_write_tokens)::bigint,
		SUM(unclassified_tokens)::bigint,
		SUM(total_tokens)::bigint
		FROM %s %s GROUP BY model ORDER BY SUM(total_tokens) DESC, model ASC`, s.table("usage_daily_rollups"), where)
	rows, errQuery := s.pool.Query(ctx, query, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("query usage by model: %w", errQuery)
	}
	defer rows.Close()

	out := make([]UsageModelPoint, 0)
	for rows.Next() {
		var pt UsageModelPoint
		if errScan := rows.Scan(
			&pt.Model, &pt.Requests, &pt.FailedRequests, &pt.InputTokens, &pt.UncachedInputTokens,
			&pt.OutputTokens, &pt.NonReasoningOutputTokens, &pt.ReasoningTokens,
			&pt.CachedTokens, &pt.CacheReadTokens, &pt.CacheWriteTokens, &pt.UnclassifiedTokens, &pt.TotalTokens,
		); errScan != nil {
			return nil, fmt.Errorf("scan usage by model: %w", errScan)
		}
		out = append(out, pt)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate usage by model: %w", errRows)
	}
	return out, nil
}

func (s *PostgresStore) QueryUsageEvents(ctx context.Context, filter UsageFilter) ([]UsageEvent, int, error) {
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	clauses, args := buildFilterClauses(filter, true)
	where := ""
	if len(clauses) > 0 {
		where = "WHERE " + strings.Join(clauses, " AND ")
	}

	var total int
	countQuery := fmt.Sprintf(`SELECT COUNT(*) FROM %s %s`, s.table("usage_events"), where)
	if errCount := s.pool.QueryRow(ctx, countQuery, args...).Scan(&total); errCount != nil {
		return nil, 0, fmt.Errorf("count usage events: %w", errCount)
	}

	limitPlaceholder := fmt.Sprintf("$%d", len(args)+1)
	offsetPlaceholder := fmt.Sprintf("$%d", len(args)+2)
	args = append(args, limit, offset)

	query := fmt.Sprintf(`SELECT
		request_id, trace_id, token_id, user_id, provider, executor_type, model, alias,
		stream, failed, status_code, input_tokens, uncached_input_tokens, output_tokens, non_reasoning_output_tokens,
		reasoning_tokens, cached_tokens, cache_read_tokens, cache_write_tokens, cache_creation_tokens,
		unclassified_tokens, total_tokens, latency_ms, ttft_ms, requested_at, TO_CHAR(local_date, 'YYYY-MM-DD')
		FROM %s %s ORDER BY requested_at DESC, request_id ASC LIMIT %s OFFSET %s`,
		s.table("usage_events"), where, limitPlaceholder, offsetPlaceholder)
	rows, errQuery := s.pool.Query(ctx, query, args...)
	if errQuery != nil {
		return nil, 0, fmt.Errorf("query usage events: %w", errQuery)
	}
	defer rows.Close()

	out := make([]UsageEvent, 0)
	for rows.Next() {
		var ev UsageEvent
		if errScan := rows.Scan(
			&ev.RequestID, &ev.TraceID, &ev.TokenID, &ev.UserID, &ev.Provider, &ev.ExecutorType, &ev.Model, &ev.Alias,
			&ev.Stream, &ev.Failed, &ev.StatusCode, &ev.InputTokens, &ev.UncachedInputTokens, &ev.OutputTokens, &ev.NonReasoningOutputTokens,
			&ev.ReasoningTokens, &ev.CachedTokens, &ev.CacheReadTokens, &ev.CacheWriteTokens, &ev.CacheCreationTokens,
			&ev.UnclassifiedTokens, &ev.TotalTokens, &ev.LatencyMs, &ev.TTFTMs, &ev.RequestedAt, &ev.LocalDate,
		); errScan != nil {
			return nil, 0, fmt.Errorf("scan usage event: %w", errScan)
		}
		out = append(out, ev)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, 0, fmt.Errorf("iterate usage events: %w", errRows)
	}
	return out, total, nil
}

func buildRollupWhere(filter UsageFilter, startArg int, todayDate, weekStartDate, monthStartDate string) (string, []any) {
	args := []any{todayDate, weekStartDate, monthStartDate}
	var clauses []string
	if filter.UserID != "" {
		clauses = append(clauses, fmt.Sprintf("user_id = $%d", startArg))
		args = append(args, filter.UserID)
		startArg++
	}
	if filter.TokenID != "" {
		clauses = append(clauses, fmt.Sprintf("token_id = $%d", startArg))
		args = append(args, filter.TokenID)
		startArg++
	}
	if filter.Model != "" {
		clauses = append(clauses, fmt.Sprintf("model = $%d", startArg))
		args = append(args, filter.Model)
	}
	if len(clauses) == 0 {
		return "", args
	}
	return " AND " + strings.Join(clauses, " AND "), args
}

func buildFilterClauses(filter UsageFilter, includeDates bool) ([]string, []any) {
	var clauses []string
	var args []any
	add := func(col string, val string, castDate bool) {
		args = append(args, val)
		placeholder := fmt.Sprintf("$%d", len(args))
		if castDate {
			placeholder += "::date"
		}
		clauses = append(clauses, fmt.Sprintf(col, placeholder))
	}
	if filter.UserID != "" {
		add("user_id = %s", filter.UserID, false)
	}
	if filter.TokenID != "" {
		add("token_id = %s", filter.TokenID, false)
	}
	if filter.Model != "" {
		add("model = %s", filter.Model, false)
	}
	if includeDates && filter.FromDate != "" {
		add("local_date >= %s", filter.FromDate, true)
	}
	if includeDates && filter.ToDate != "" {
		add("local_date <= %s", filter.ToDate, true)
	}
	return clauses, args
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanAPIToken(scanner rowScanner) (APIToken, error) {
	var tok APIToken
	errScan := scanner.Scan(
		&tok.ID, &tok.UserID, &tok.Name, &tok.TokenHash, &tok.TokenPrefix,
		&tok.Disabled, &tok.RevokedAt, &tok.ExpiresAt,
		&tok.DailyTokenLimit, &tok.WeeklyTokenLimit, &tok.MonthlyTokenLimit,
		&tok.DailyRequestLimit, &tok.RPMLimit, &tok.AllowedModels, &tok.AllowedIPs,
		&tok.LastUsedAt, &tok.CreatedAt, &tok.UpdatedAt,
	)
	if errScan != nil {
		return APIToken{}, errScan
	}
	return tok, nil
}

func nonNilStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	return in
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func rollbackTx(ctx context.Context, tx pgx.Tx) {
	if errRollback := tx.Rollback(ctx); errRollback != nil && !errors.Is(errRollback, pgx.ErrTxClosed) {
		_ = errRollback
	}
}

// AddAuditLog persists an administrative or security-relevant action.
func (s *PostgresStore) AddAuditLog(ctx context.Context, entry AuditLogEntry) error {
	query := fmt.Sprintf(`INSERT INTO %s (id, actor_id, actor_name, action, target_type, target_id, ip_address, detail, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, s.table("audit_logs"))
	if _, errExec := s.pool.Exec(ctx, query, entry.ID, entry.ActorID, entry.ActorName, entry.Action, entry.TargetType,
		entry.TargetID, entry.IPAddress, entry.Detail, entry.CreatedAt.UTC()); errExec != nil {
		return fmt.Errorf("insert audit log: %w", errExec)
	}
	return nil
}

// ListAuditLogs returns audit entries, newest first, and the total count.
func (s *PostgresStore) ListAuditLogs(ctx context.Context, limit, offset int) ([]AuditLogEntry, int, error) {
	var total int
	if errCount := s.pool.QueryRow(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM %s`, s.table("audit_logs"))).Scan(&total); errCount != nil {
		return nil, 0, fmt.Errorf("count audit logs: %w", errCount)
	}
	query := fmt.Sprintf(`SELECT id, actor_id, actor_name, action, target_type, target_id, ip_address, detail, created_at
		FROM %s ORDER BY created_at DESC, id ASC LIMIT $1 OFFSET $2`, s.table("audit_logs"))
	rows, errQuery := s.pool.Query(ctx, query, limit, offset)
	if errQuery != nil {
		return nil, 0, fmt.Errorf("list audit logs: %w", errQuery)
	}
	defer rows.Close()
	out := make([]AuditLogEntry, 0)
	for rows.Next() {
		var e AuditLogEntry
		if errScan := rows.Scan(&e.ID, &e.ActorID, &e.ActorName, &e.Action, &e.TargetType, &e.TargetID, &e.IPAddress, &e.Detail, &e.CreatedAt); errScan != nil {
			return nil, 0, fmt.Errorf("scan audit log: %w", errScan)
		}
		out = append(out, e)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, 0, fmt.Errorf("iterate audit logs: %w", errRows)
	}
	return out, total, nil
}
