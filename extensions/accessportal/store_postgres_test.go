package accessportal

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
)

func TestPostgresStore(t *testing.T) {
	dsn := os.Getenv("ACCESS_PORTAL_TEST_DSN")
	if dsn == "" {
		t.Skip("ACCESS_PORTAL_TEST_DSN not set")
	}

	ctx := context.Background()

	runStoreSuite(t, func(t *testing.T) Store {
		schema := fmt.Sprintf("ap_test_%d", time.Now().UnixNano())
		store, errNew := NewPostgresStore(ctx, dsn, schema, RegModeOpen, 5, 0)
		if errNew != nil {
			t.Fatalf("NewPostgresStore: %v", errNew)
		}
		if errSchema := store.EnsureSchema(ctx); errSchema != nil {
			t.Fatalf("EnsureSchema: %v", errSchema)
		}
		t.Cleanup(func() {
			_, _ = store.pool.Exec(context.Background(), fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", store.quotedSchema))
			_ = store.Close()
		})
		return store
	})

	t.Run("user model limits and audit logs", func(t *testing.T) {
		store, errNew := NewPostgresStore(ctx, dsn, fmt.Sprintf("ap_extra_%d", time.Now().UnixNano()), RegModeOpen, 5, 0)
		if errNew != nil {
			t.Fatalf("NewPostgresStore: %v", errNew)
		}
		defer func() {
			_, _ = store.pool.Exec(ctx, fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", store.quotedSchema))
			_ = store.Close()
		}()
		// Running twice covers the upgrade path on an existing schema.
		for range 2 {
			if errSchema := store.EnsureSchema(ctx); errSchema != nil {
				t.Fatalf("EnsureSchema: %v", errSchema)
			}
		}
		runStoreExtrasSuite(t, store)
	})

	t.Run("UsagePlugin drains before pgxpool Close", func(t *testing.T) {
		schema := fmt.Sprintf("ap_plugin_%d", time.Now().UnixNano())
		store, errNew := NewPostgresStore(ctx, dsn, schema, RegModeOpen, 5, 0)
		if errNew != nil {
			t.Fatalf("NewPostgresStore: %v", errNew)
		}
		if errSchema := store.EnsureSchema(ctx); errSchema != nil {
			t.Fatalf("EnsureSchema: %v", errSchema)
		}
		defer func() {
			cleanupStore, errClean := NewPostgresStore(ctx, dsn, schema, RegModeOpen, 5, 0)
			if errClean == nil {
				_, _ = cleanupStore.pool.Exec(ctx, fmt.Sprintf("DROP SCHEMA IF EXISTS %s CASCADE", cleanupStore.quotedSchema))
				_ = cleanupStore.Close()
			}
		}()

		loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
		now := time.Date(2026, 12, 15, 10, 0, 0, 0, loc)
		pwHash, _ := HashPassword("SecretPass123!")
		user, errUser := store.RegisterUser(ctx, RegisterInput{Username: "pguser", Email: "pg@example.com"}, pwHash, 5, 0, now)
		if errUser != nil {
			t.Fatalf("RegisterUser: %v", errUser)
		}
		_, h, p, _ := GenerateAPIToken()
		tok, errTok := store.CreateToken(ctx, APIToken{
			ID: NewTokenID(), UserID: user.ID, Name: "pgtok", TokenHash: h, TokenPrefix: p, CreatedAt: now, UpdatedAt: now,
		})
		if errTok != nil {
			t.Fatalf("CreateToken: %v", errTok)
		}

		plugin := NewUsagePlugin(store, loc, true, nil)
		plugin.HandleUsage(ctx, usage.Record{
			RequestID:      "pg-req-1",
			AccessProvider: ProviderIdentifier,
			APIKey:         tok.ID,
			Provider:       "openai",
			Model:          "gpt-4o",
			RequestedAt:    now,
			Detail:         usage.Detail{InputTokens: 42, OutputTokens: 8},
		})
		if errClose := plugin.Close(ctx); errClose != nil {
			t.Fatalf("plugin.Close: %v", errClose)
		}

		verifyStore, errVerify := NewPostgresStore(ctx, dsn, schema, RegModeOpen, 5, 0)
		if errVerify != nil {
			t.Fatalf("verify NewPostgresStore: %v", errVerify)
		}
		defer func() { _ = verifyStore.Close() }()
		today, _, _, errSum := verifyStore.QueryUsageSummary(ctx, UsageFilter{TokenID: tok.ID}, "2026-12-15", "2026-12-14", "2026-12-01")
		if errSum != nil {
			t.Fatalf("QueryUsageSummary: %v", errSum)
		}
		if today.TotalTokens != 50 || today.Requests != 1 {
			t.Fatalf("expected drained usage to be persisted, got %+v", today)
		}
	})
}
