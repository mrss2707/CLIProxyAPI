package accessportal

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/api"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v8/sdk/access"
)

func TestBootstrapRejectsInvalidConfig(t *testing.T) {
	const dsn = "postgres://user:pass@127.0.0.1:1/db"
	for name, env := range map[string]map[string]string{
		"invalid schema":      {"ACCESS_PORTAL_DSN": dsn, "ACCESS_PORTAL_SCHEMA": "bad-name!"},
		"enabled without DSN": {"ACCESS_PORTAL_ENABLED": "true"},
		"malformed DSN":       {"ACCESS_PORTAL_DSN": "postgres://%zz"},
		"bad trusted proxy":   {"ACCESS_PORTAL_DSN": dsn, "ACCESS_PORTAL_TRUSTED_PROXIES": "nope"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, key := range []string{"ACCESS_PORTAL_DSN", "ACCESS_PORTAL_SCHEMA", "ACCESS_PORTAL_ENABLED", "ACCESS_PORTAL_TRUSTED_PROXIES"} {
				t.Setenv(key, env[key])
			}
			var opts []api.ServerOption
			if _, errBoot := Bootstrap(context.Background(), nil, &opts); errBoot == nil {
				t.Fatal("Bootstrap succeeded, want an error so the server does not start")
			}
			if len(opts) != 0 {
				t.Fatalf("routes were registered despite the error")
			}
		})
	}
}

func TestBootstrapDatabaseDownFailsClosed(t *testing.T) {
	t.Setenv("ACCESS_PORTAL_DSN", "postgres://user:pass@127.0.0.1:1/db?connect_timeout=1")
	var opts []api.ServerOption
	cleanup, errBoot := Bootstrap(context.Background(), nil, &opts)
	if errBoot != nil {
		t.Fatalf("Bootstrap: %v", errBoot)
	}
	defer cleanup()

	manager := sdkaccess.NewManager()
	manager.SetProviders(sdkaccess.RegisteredProviders())
	for _, key := range []string{"", TokenPrefix + "abc"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		if _, authErr := manager.Authenticate(context.Background(), req); authErr == nil || authErr.HTTPStatusCode() != http.StatusServiceUnavailable {
			t.Fatalf("key %q: authErr = %v, want 503", key, authErr)
		}
	}
}

func TestBootstrapAdminRequiresCredentials(t *testing.T) {
	store := NewMemoryStore(RegModeInviteOnly, 5)
	svc, errSvc := NewService(store, Config{}, NewRateLimiter(nil), nil)
	if errSvc != nil {
		t.Fatalf("NewService: %v", errSvc)
	}
	if errBoot := svc.BootstrapAdmin(context.Background()); errBoot == nil {
		t.Fatal("empty portal without admin credentials must be an error")
	}
	svc.cfg.AdminUsername, svc.cfg.AdminEmail, svc.cfg.AdminPassword = "root", "root@example.com", "password123"
	for range 2 {
		if errBoot := svc.BootstrapAdmin(context.Background()); errBoot != nil {
			t.Fatalf("BootstrapAdmin: %v", errBoot)
		}
	}
	admin, errGet := store.GetUserByUsernameOrEmail(context.Background(), "root")
	if errGet != nil || admin.Role != RoleAdmin {
		t.Fatalf("admin = %+v err=%v", admin, errGet)
	}
}

func TestIsRequestHTTPSIgnoresZeroTLSState(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/access", nil)
	req.TLS = &tls.ConnectionState{}
	if IsRequestHTTPS(req, nil) {
		t.Fatal("zero-value TLS state must not count as HTTPS")
	}
	req.TLS.HandshakeComplete = true
	if !IsRequestHTTPS(req, nil) {
		t.Fatal("completed TLS handshake must count as HTTPS")
	}
}

func TestProviderUserAllowedModelsApplyToEveryToken(t *testing.T) {
	_, svc, prov, user, _, _, _ := setupProviderFixture(t)
	ctx := context.Background()
	if _, errUpd := svc.UpdateUser(ctx, user.ID, UpdateUserInput{AllowedModels: &[]string{"gpt-4*"}}); errUpd != nil {
		t.Fatalf("UpdateUser: %v", errUpd)
	}
	// A token created later, even with its own wildcard, must stay inside the user limit.
	_, raw, errTok := svc.CreateToken(ctx, CreateTokenInput{UserID: user.ID, Name: "fresh", AllowedModels: []string{"*"}})
	if errTok != nil {
		t.Fatalf("CreateToken: %v", errTok)
	}
	for _, tc := range []struct {
		method, path, body string
		ok                 bool
	}{
		{http.MethodPost, "/v1/chat/completions", `{"model":"gpt-4o"}`, true},
		{http.MethodPost, "/v1/chat/completions", `{"model":"claude-opus"}`, false},
		{http.MethodPost, "/v1/chat/completions", `{}`, false},
		{http.MethodGet, "/v1/responses?model=gpt-4o", "", false},
		{http.MethodGet, "/v1/realtime", "", false},
		{http.MethodGet, "/v1/models", "", true},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+raw)
		_, authErr := prov.Authenticate(ctx, req)
		if (authErr == nil) != tc.ok {
			t.Errorf("%s %s %s: authErr = %v, want ok=%v", tc.method, tc.path, tc.body, authErr, tc.ok)
		}
	}
}
