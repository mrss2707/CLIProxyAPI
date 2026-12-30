package accessportal

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/MoeForge/moego/regexp"
)

const (
	defaultSchema     = "access_portal"
	defaultTimezone   = "Asia/Ho_Chi_Minh"
	defaultSessionTTL = 7 * 24 * time.Hour
	defaultMaxTokens  = 5

	// defaultDailyTokenLimit seeds the per-user daily quota; admins can change it in settings.
	defaultDailyTokenLimit = 5_000_000
)

var schemaIdentifierPattern = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)

// Config holds runtime configuration for the access portal module.
type Config struct {
	Enabled                 bool
	DSN                     string
	Schema                  string
	BaseURL                 string
	CookieSecure            string
	TrustedProxies          []string
	Timezone                string
	Location                *time.Location
	AdminUsername           string
	AdminEmail              string
	AdminPassword           string
	SessionTTL              time.Duration
	DefaultRegistrationMode string
	DefaultMaxTokens        int
	DefaultDailyLimit       int64
}

// ValidateSchemaName verifies that schema is a safe SQL identifier.
func ValidateSchemaName(schema string) error {
	trimmed := strings.TrimSpace(schema)
	if trimmed == "" || !schemaIdentifierPattern.MatchString(trimmed) {
		return fmt.Errorf("%w: %q", ErrSchemaInvalid, schema)
	}
	return nil
}

// LoadConfigFromEnv reads configuration using os.Getenv and falls back to cfgTrustedProxies.
func LoadConfigFromEnv(cfgTrustedProxies []string) (Config, error) {
	return LoadConfig(cfgTrustedProxies, os.Getenv)
}

// LoadConfig parses access portal configuration from the supplied env lookup function.
func LoadConfig(cfgTrustedProxies []string, getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}

	dsn := strings.TrimSpace(getenv("ACCESS_PORTAL_DSN"))

	enabled := dsn != ""
	if rawEnabled := strings.TrimSpace(getenv("ACCESS_PORTAL_ENABLED")); rawEnabled != "" {
		switch strings.ToLower(rawEnabled) {
		case "true", "1", "yes", "on":
			enabled = true
		case "false", "0", "no", "off":
			enabled = false
		default:
			return Config{}, fmt.Errorf("%w: invalid ACCESS_PORTAL_ENABLED %q", ErrInvalidInput, rawEnabled)
		}
	}

	if enabled && dsn == "" {
		return Config{}, fmt.Errorf("%w: ACCESS_PORTAL_ENABLED requires ACCESS_PORTAL_DSN", ErrInvalidInput)
	}

	schema := strings.TrimSpace(getenv("ACCESS_PORTAL_SCHEMA"))
	if schema == "" {
		schema = defaultSchema
	}
	if errSchema := ValidateSchemaName(schema); errSchema != nil {
		return Config{}, errSchema
	}

	cookieSecure := strings.ToLower(strings.TrimSpace(getenv("ACCESS_PORTAL_COOKIE_SECURE")))
	if cookieSecure == "" {
		cookieSecure = CookieSecureAuto
	}
	switch cookieSecure {
	case CookieSecureAuto, CookieSecureTrue, CookieSecureFalse:
	default:
		return Config{}, fmt.Errorf("%w: invalid ACCESS_PORTAL_COOKIE_SECURE %q", ErrInvalidInput, cookieSecure)
	}

	trustedProxies := splitCommaList(getenv("ACCESS_PORTAL_TRUSTED_PROXIES"))
	if len(trustedProxies) == 0 && len(cfgTrustedProxies) > 0 {
		trustedProxies = append([]string(nil), cfgTrustedProxies...)
	}

	tz := strings.TrimSpace(getenv("TZ"))
	if tz == "" {
		tz = defaultTimezone
	}
	loc, errLoc := time.LoadLocation(tz)
	if errLoc != nil {
		return Config{}, fmt.Errorf("%w: load timezone %q: %v", ErrInvalidInput, tz, errLoc)
	}

	baseURL := strings.TrimRight(strings.TrimSpace(getenv("ACCESS_PORTAL_BASE_URL")), "/")

	return Config{
		Enabled:                 enabled,
		DSN:                     dsn,
		Schema:                  schema,
		BaseURL:                 baseURL,
		CookieSecure:            cookieSecure,
		TrustedProxies:          trustedProxies,
		Timezone:                tz,
		Location:                loc,
		AdminUsername:           strings.TrimSpace(getenv("ACCESS_PORTAL_ADMIN_USERNAME")),
		AdminEmail:              strings.TrimSpace(getenv("ACCESS_PORTAL_ADMIN_EMAIL")),
		AdminPassword:           getenv("ACCESS_PORTAL_ADMIN_PASSWORD"),
		SessionTTL:              defaultSessionTTL,
		DefaultRegistrationMode: RegModeInviteOnly,
		DefaultMaxTokens:        defaultMaxTokens,
		DefaultDailyLimit:       defaultDailyTokenLimit,
	}, nil
}

func splitCommaList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
