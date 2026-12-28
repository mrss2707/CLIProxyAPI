package accessportal

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestLoadConfig(t *testing.T) {
	t.Run("auto enabled when DSN set and explicit false disables", func(t *testing.T) {
		cfg, err := LoadConfig([]string{"10.0.0.0/8"}, func(k string) string {
			switch k {
			case "ACCESS_PORTAL_DSN":
				return "postgres://user:pass@localhost:5432/db"
			default:
				return ""
			}
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !cfg.Enabled {
			t.Fatal("expected Enabled=true when ACCESS_PORTAL_DSN is set")
		}
		if cfg.Schema != "access_portal" {
			t.Fatalf("Schema = %q, want access_portal", cfg.Schema)
		}
		if cfg.Timezone != "Asia/Ho_Chi_Minh" || cfg.Location == nil {
			t.Fatalf("expected Asia/Ho_Chi_Minh location, got %q", cfg.Timezone)
		}
		if cfg.CookieSecure != "auto" {
			t.Fatalf("CookieSecure = %q, want auto", cfg.CookieSecure)
		}
		if len(cfg.TrustedProxies) != 1 || cfg.TrustedProxies[0] != "10.0.0.0/8" {
			t.Fatalf("TrustedProxies = %v, want fallback [10.0.0.0/8]", cfg.TrustedProxies)
		}
		if cfg.DefaultRegistrationMode != RegModeInviteOnly || cfg.DefaultDailyLimit <= 0 {
			t.Fatalf("unsafe defaults: mode=%q daily=%d", cfg.DefaultRegistrationMode, cfg.DefaultDailyLimit)
		}
		if cfg.SessionTTL != 7*24*time.Hour {
			t.Fatalf("SessionTTL = %v, want 7d", cfg.SessionTTL)
		}

		cfgDisabled, errDis := LoadConfig(nil, func(k string) string {
			switch k {
			case "ACCESS_PORTAL_DSN":
				return "postgres://localhost/db"
			case "ACCESS_PORTAL_ENABLED":
				return "false"
			default:
				return ""
			}
		})
		if errDis != nil {
			t.Fatalf("unexpected error: %v", errDis)
		}
		if cfgDisabled.Enabled {
			t.Fatal("expected explicit ACCESS_PORTAL_ENABLED=false to disable even with DSN")
		}
	})

	t.Run("invalid schema and cookie_secure rejected", func(t *testing.T) {
		for _, badSchema := range []string{"access-portal", "1bad", "a;DROP TABLE users", "bad.schema"} {
			_, err := LoadConfig(nil, func(k string) string {
				if k == "ACCESS_PORTAL_SCHEMA" {
					return badSchema
				}
				return ""
			})
			if err == nil {
				t.Fatalf("expected error for invalid schema %q", badSchema)
			}
		}
		_, errCookie := LoadConfig(nil, func(k string) string {
			if k == "ACCESS_PORTAL_COOKIE_SECURE" {
				return "maybe"
			}
			return ""
		})
		if errCookie == nil {
			t.Fatal("expected error for invalid cookie secure mode")
		}
	})
}

func TestCryptoHelpers(t *testing.T) {
	raw, hash, prefix, err := GenerateAPIToken()
	if err != nil {
		t.Fatalf("GenerateAPIToken: %v", err)
	}
	if !strings.HasPrefix(raw, "sk-sm-") || len(raw) != len("sk-sm-")+48 {
		t.Fatalf("unexpected token format: %q (len=%d)", raw, len(raw))
	}
	if hash != HashToken(raw) || len(hash) != 64 {
		t.Fatalf("unexpected hash: %q", hash)
	}
	if !strings.HasPrefix(prefix, "sk-sm-") || !strings.Contains(prefix, "...") || len(prefix) != len("sk-sm-")+4+3+4 {
		t.Fatalf("unexpected prefix: %q", prefix)
	}

	sessRaw, sessHash, errSess := GenerateSessionToken()
	if errSess != nil {
		t.Fatalf("GenerateSessionToken: %v", errSess)
	}
	if sessRaw == "" || sessHash != HashToken(sessRaw) {
		t.Fatal("invalid session token")
	}

	inv, errInv := GenerateInviteCode()
	if errInv != nil {
		t.Fatalf("GenerateInviteCode: %v", errInv)
	}
	if !strings.HasPrefix(inv, "SM-") || len(inv) != 12 || inv[7] != '-' {
		t.Fatalf("unexpected invite code %q", inv)
	}

	if _, errShort := HashPassword("1234567"); errShort == nil {
		t.Fatal("expected 7-byte password to fail")
	}
	if _, errLong := HashPassword(strings.Repeat("a", 73)); errLong == nil {
		t.Fatal("expected 73-byte password to fail")
	}
	// Vietnamese diacritics: "mậtkhẩu1" has multi-byte UTF-8 chars within 8..72 bytes.
	pw := "mậtkhẩu1"
	pwHash, errPW := HashPassword(pw)
	if errPW != nil {
		t.Fatalf("HashPassword Vietnamese: %v", errPW)
	}
	if !VerifyPassword(pwHash, pw) {
		t.Fatal("VerifyPassword failed for valid password")
	}
	if VerifyPassword(pwHash, "wrongpass") {
		t.Fatal("VerifyPassword accepted wrong password")
	}
	// 73 bytes using multi-byte Vietnamese character
	if _, errMultiLong := HashPassword(strings.Repeat("ệ", 25)); errMultiLong == nil {
		t.Fatal("expected >72 UTF-8 byte password to fail")
	}
}

func TestNetutil(t *testing.T) {
	matcher, err := NewTrustedProxyMatcher([]string{"10.0.0.0/8", "127.0.0.1"})
	if err != nil {
		t.Fatalf("NewTrustedProxyMatcher: %v", err)
	}

	// Untrusted peer: ignore XFF
	reqUntrusted := httptest.NewRequest(http.MethodGet, "/", nil)
	reqUntrusted.RemoteAddr = "203.0.113.5:12345"
	reqUntrusted.Header.Set("X-Forwarded-For", "198.51.100.99")
	if got := ResolveClientIP(reqUntrusted, matcher); got != netip.MustParseAddr("203.0.113.5") {
		t.Fatalf("untrusted ResolveClientIP = %v, want 203.0.113.5", got)
	}

	// Trusted peer: walk XFF right-to-left, stop at rightmost untrusted IP
	reqTrusted := httptest.NewRequest(http.MethodGet, "/", nil)
	reqTrusted.RemoteAddr = "10.1.2.3:443"
	reqTrusted.Header.Set("X-Forwarded-For", "198.51.100.1, 203.0.113.7, 10.9.9.9")
	if got := ResolveClientIP(reqTrusted, matcher); got != netip.MustParseAddr("203.0.113.7") {
		t.Fatalf("trusted ResolveClientIP = %v, want 203.0.113.7", got)
	}

	// HTTPS detection
	if IsRequestHTTPS(reqUntrusted, matcher) {
		t.Fatal("expected false for untrusted HTTP request")
	}
	reqTrusted.Header.Set("X-Forwarded-Proto", "https")
	if !IsRequestHTTPS(reqTrusted, matcher) {
		t.Fatal("expected true for trusted X-Forwarded-Proto: https")
	}

	// IP allowlist validation & matching
	allowlist, errAllow := ValidateIPAllowlist([]string{"203.0.113.0/24", "198.51.100.5"})
	if errAllow != nil {
		t.Fatalf("ValidateIPAllowlist: %v", errAllow)
	}
	if !MatchIPAllowlist(netip.MustParseAddr("203.0.113.42"), allowlist) {
		t.Fatal("expected 203.0.113.42 to match allowlist")
	}
	if MatchIPAllowlist(netip.MustParseAddr("192.0.2.1"), allowlist) {
		t.Fatal("expected 192.0.2.1 not to match allowlist")
	}
	if _, errBad := ValidateIPAllowlist([]string{"not-an-ip"}); errBad == nil {
		t.Fatal("expected invalid CIDR error")
	}

	// Multi-header spoofing protection for X-Forwarded-For and X-Forwarded-Proto
	reqMultiXFF := httptest.NewRequest(http.MethodGet, "/", nil)
	reqMultiXFF.RemoteAddr = "10.1.2.3:443"
	reqMultiXFF.Header.Add("X-Forwarded-For", "198.51.100.99")
	reqMultiXFF.Header.Add("X-Forwarded-For", "203.0.113.7, 10.9.9.9")
	if got := ResolveClientIP(reqMultiXFF, matcher); got != netip.MustParseAddr("203.0.113.7") {
		t.Fatalf("multi-header ResolveClientIP = %v, want 203.0.113.7", got)
	}

	reqMultiXFP := httptest.NewRequest(http.MethodGet, "/", nil)
	reqMultiXFP.RemoteAddr = "10.1.2.3:443"
	reqMultiXFP.Header.Add("X-Forwarded-Proto", "https")
	reqMultiXFP.Header.Add("X-Forwarded-Proto", "http")
	if IsRequestHTTPS(reqMultiXFP, matcher) {
		t.Fatal("expected false when last X-Forwarded-Proto header is http")
	}
	reqMultiXFP2 := httptest.NewRequest(http.MethodGet, "/", nil)
	reqMultiXFP2.RemoteAddr = "10.1.2.3:443"
	reqMultiXFP2.Header.Add("X-Forwarded-Proto", "http")
	reqMultiXFP2.Header.Add("X-Forwarded-Proto", "https")
	if !IsRequestHTTPS(reqMultiXFP2, matcher) {
		t.Fatal("expected true when last X-Forwarded-Proto header is https")
	}
}

func TestRateLimiter(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	limiter := NewRateLimiter(func() time.Time { return now })

	ok1, rem1, _ := limiter.Allow("tok1", 2)
	ok2, rem2, _ := limiter.Allow("tok1", 2)
	ok3, _, retry3 := limiter.Allow("tok1", 2)
	if !ok1 || rem1 != 1 || !ok2 || rem2 != 0 || ok3 || retry3 != time.Minute {
		t.Fatalf("unexpected limiter state: (%v,%d) (%v,%d) (%v,%v)", ok1, rem1, ok2, rem2, ok3, retry3)
	}

	now = now.Add(61 * time.Second)
	ok4, rem4, _ := limiter.Allow("tok1", 2)
	if !ok4 || rem4 != 1 {
		t.Fatalf("expected window to reset after 61s, got ok=%v rem=%d", ok4, rem4)
	}
}
