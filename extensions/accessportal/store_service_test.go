package accessportal

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func runStoreSuite(t *testing.T, newStore func(t *testing.T) Store) {
	t.Helper()
	ctx := context.Background()

	t.Run("bootstrap admin is created once and public registration never becomes admin", func(t *testing.T) {
		store := newStore(t)
		loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
		now := time.Date(2026, 12, 15, 10, 0, 0, 0, loc)

		if _, errUpd := store.UpdateSettings(ctx, UpdateSettingsInput{
			RegistrationMode: ptrStr(RegModeInviteOnly),
		}, now); errUpd != nil {
			t.Fatalf("UpdateSettings: %v", errUpd)
		}

		if _, errPublic := store.RegisterUser(ctx, RegisterInput{Username: "stranger", Email: "stranger@example.com"}, "hash", 5, 0, now); !errors.Is(errPublic, ErrInvalidInvite) {
			t.Fatalf("public registration without invite: err = %v, want ErrInvalidInvite", errPublic)
		}

		const workers = 8
		var wg sync.WaitGroup
		var adminCount atomic.Int32
		var successCount atomic.Int32
		pwHash, _ := HashPassword("SecretPass123!")

		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				u, errReg := store.RegisterUser(ctx, RegisterInput{
					Username: fmt.Sprintf("user_%d", idx),
					Email:    fmt.Sprintf("user_%d@example.com", idx),
					Password: "SecretPass123!",

					BootstrapAdmin: true,
				}, pwHash, 5, 0, now)
				if errReg == nil {
					successCount.Add(1)
					if u.Role == RoleAdmin && u.Status == UserStatusActive {
						adminCount.Add(1)
					}
				}
			}(i)
		}
		wg.Wait()

		if successCount.Load() != 1 || adminCount.Load() != 1 {
			t.Fatalf("expected exactly 1 bootstrap admin, got success=%d admin=%d", successCount.Load(), adminCount.Load())
		}
	})

	t.Run("invite_only concurrent max_uses=1 race", func(t *testing.T) {
		store := newStore(t)
		now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
		pwHash, _ := HashPassword("SecretPass123!")

		if _, errUpd := store.UpdateSettings(ctx, UpdateSettingsInput{
			RegistrationMode: ptrStr(RegModeInviteOnly),
		}, now); errUpd != nil {
			t.Fatalf("UpdateSettings: %v", errUpd)
		}

		admin, errAdmin := store.RegisterUser(ctx, RegisterInput{
			Username:       "admin1",
			Email:          "admin1@example.com",
			BootstrapAdmin: true,
		}, pwHash, 5, 0, now)
		if errAdmin != nil {
			t.Fatalf("register admin: %v", errAdmin)
		}

		inv, errInv := store.CreateInvite(ctx, InviteCode{
			ID:        "inv-1",
			Code:      "SM-ABCD-EFGH",
			CreatedBy: admin.ID,
			MaxUses:   1,
			CreatedAt: now,
		})
		if errInv != nil {
			t.Fatalf("CreateInvite: %v", errInv)
		}

		const workers = 6
		var wg sync.WaitGroup
		var okCount atomic.Int32
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				_, errReg := store.RegisterUser(ctx, RegisterInput{
					Username:   fmt.Sprintf("invitee_%d", idx),
					Email:      fmt.Sprintf("invitee_%d@example.com", idx),
					InviteCode: inv.Code,
				}, pwHash, 5, 0, now)
				if errReg == nil {
					okCount.Add(1)
				}
			}(i)
		}
		wg.Wait()

		if okCount.Load() != 1 {
			t.Fatalf("expected exactly 1 registration with max_uses=1 invite, got %d", okCount.Load())
		}
	})

	t.Run("approval_required and last-admin protection and session revocation", func(t *testing.T) {
		store := newStore(t)
		now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
		pwHash, _ := HashPassword("SecretPass123!")

		if _, errUpd := store.UpdateSettings(ctx, UpdateSettingsInput{
			RegistrationMode: ptrStr(RegModeApprovalRequired),
		}, now); errUpd != nil {
			t.Fatalf("UpdateSettings: %v", errUpd)
		}

		admin, errAdmin := store.RegisterUser(ctx, RegisterInput{
			Username:       "rootadmin",
			Email:          "root@example.com",
			BootstrapAdmin: true,
		}, pwHash, 5, 0, now)
		if errAdmin != nil {
			t.Fatalf("register admin: %v", errAdmin)
		}

		// Cannot demote, suspend, or delete last active admin
		if _, errDemote := store.UpdateUser(ctx, admin.ID, UpdateUserInput{Role: ptrStr(RoleMember)}, now); !errors.Is(errDemote, ErrLastAdmin) {
			t.Fatalf("expected ErrLastAdmin on demote, got %v", errDemote)
		}
		if _, errSusp := store.UpdateUser(ctx, admin.ID, UpdateUserInput{Status: ptrStr(UserStatusSuspended)}, now); !errors.Is(errSusp, ErrLastAdmin) {
			t.Fatalf("expected ErrLastAdmin on suspend, got %v", errSusp)
		}
		if errDel := store.DeleteUser(ctx, admin.ID); !errors.Is(errDel, ErrLastAdmin) {
			t.Fatalf("expected ErrLastAdmin on delete, got %v", errDel)
		}

		// Second user is pending
		member, errMem := store.RegisterUser(ctx, RegisterInput{
			Username: "pendinguser",
			Email:    "pending@example.com",
		}, pwHash, 5, 0, now)
		if errMem != nil {
			t.Fatalf("register member: %v", errMem)
		}
		if member.Status != UserStatusPending {
			t.Fatalf("expected pending status, got %q", member.Status)
		}

		// Activate member, create two sessions, update password keeping sess1 -> sess2 revoked
		if _, errAct := store.UpdateUser(ctx, member.ID, UpdateUserInput{Status: ptrStr(UserStatusActive)}, now); errAct != nil {
			t.Fatalf("activate member: %v", errAct)
		}
		_, h1, _ := GenerateSessionToken()
		_, h2, _ := GenerateSessionToken()
		if errS1 := store.CreateSession(ctx, Session{ID: "s1", UserID: member.ID, TokenHash: h1, ExpiresAt: now.Add(time.Hour), CreatedAt: now}); errS1 != nil {
			t.Fatalf("CreateSession s1: %v", errS1)
		}
		if errS2 := store.CreateSession(ctx, Session{ID: "s2", UserID: member.ID, TokenHash: h2, ExpiresAt: now.Add(time.Hour), CreatedAt: now}); errS2 != nil {
			t.Fatalf("CreateSession s2: %v", errS2)
		}
		if errPW := store.UpdatePassword(ctx, member.ID, pwHash, "s1", now); errPW != nil {
			t.Fatalf("UpdatePassword: %v", errPW)
		}
		if _, _, errGet1 := store.GetSessionByTokenHash(ctx, h1, now); errGet1 != nil {
			t.Fatalf("expected kept session s1 to remain valid, got %v", errGet1)
		}
		if _, _, errGet2 := store.GetSessionByTokenHash(ctx, h2, now); !errors.Is(errGet2, ErrNotFound) {
			t.Fatalf("expected other session s2 to be revoked, got %v", errGet2)
		}

		// Suspending member revokes remaining session s1
		if _, errSuspMem := store.UpdateUser(ctx, member.ID, UpdateUserInput{Status: ptrStr(UserStatusSuspended)}, now); errSuspMem != nil {
			t.Fatalf("suspend member: %v", errSuspMem)
		}
		if _, _, errGet1After := store.GetSessionByTokenHash(ctx, h1, now); !errors.Is(errGet1After, ErrNotFound) {
			t.Fatalf("expected s1 revoked on suspend, got %v", errGet1After)
		}
	})

	t.Run("CreateToken max_tokens race and RotateToken preserves ID and counters", func(t *testing.T) {
		store := newStore(t)
		loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
		now := time.Date(2026, 12, 14, 10, 0, 0, 0, loc) // Monday in Asia/Ho_Chi_Minh
		pwHash, _ := HashPassword("SecretPass123!")

		user, errUser := store.RegisterUser(ctx, RegisterInput{
			Username: "tokowner",
			Email:    "tok@example.com",
		}, pwHash, 2, 0, now)
		if errUser != nil {
			t.Fatalf("RegisterUser: %v", errUser)
		}

		var wg sync.WaitGroup
		var createdCount atomic.Int32
		var firstTokID string
		var idMu sync.Mutex
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				_, h, p, _ := GenerateAPIToken()
				tok, errTok := store.CreateToken(ctx, APIToken{
					ID:          NewTokenID(),
					UserID:      user.ID,
					Name:        fmt.Sprintf("tok-%d", idx),
					TokenHash:   h,
					TokenPrefix: p,
					CreatedAt:   now,
					UpdatedAt:   now,
				})
				if errTok == nil {
					createdCount.Add(1)
					idMu.Lock()
					if firstTokID == "" {
						firstTokID = tok.ID
					}
					idMu.Unlock()
				}
			}(i)
		}
		wg.Wait()
		if createdCount.Load() != 2 {
			t.Fatalf("expected max_tokens=2 to allow exactly 2 tokens, got %d", createdCount.Load())
		}

		// Record usage (including duplicate request_id) across midnight/week/month boundaries
		// 2026-12-13 (Sunday, prev ISO week) vs 2026-12-14 (Monday, current ISO week)
		// 2026-11-30 (prev month)
		events := []UsageEvent{
			{RequestID: "req-prev-month", TokenID: firstTokID, UserID: user.ID, Model: "gpt-4o", TotalTokens: 100, RequestedAt: now.AddDate(0, 0, -14), LocalDate: "2026-11-30"},
			{RequestID: "req-prev-week", TokenID: firstTokID, UserID: user.ID, Model: "gpt-4o", TotalTokens: 200, RequestedAt: now.AddDate(0, 0, -1), LocalDate: "2026-12-13"},
			{RequestID: "req-today", TokenID: firstTokID, UserID: user.ID, Model: "gpt-4o", TotalTokens: 300, RequestedAt: now, LocalDate: "2026-12-14"},
		}
		for _, ev := range events {
			ins, errRec := store.RecordUsage(ctx, ev)
			if errRec != nil || !ins {
				t.Fatalf("RecordUsage(%s): ins=%v err=%v", ev.RequestID, ins, errRec)
			}
		}
		// Duplicate request_id must be ignored
		insDup, errDup := store.RecordUsage(ctx, events[2])
		if errDup != nil || insDup {
			t.Fatalf("expected duplicate request_id to be deduplicated, ins=%v err=%v", insDup, errDup)
		}

		// Rotate token in place
		_, newHash, newPrefix, _ := GenerateAPIToken()
		rotated, errRot := store.RotateToken(ctx, firstTokID, newHash, newPrefix, now.Add(time.Minute))
		if errRot != nil {
			t.Fatalf("RotateToken: %v", errRot)
		}
		if rotated.ID != firstTokID || rotated.TokenHash != newHash || rotated.TokenPrefix != newPrefix {
			t.Fatalf("RotateToken did not preserve ID or update hash/prefix")
		}

		todayDate, weekStart, monthStart := PortalDates(now, loc)
		lookup, errLook := store.LookupTokenForAuth(ctx, newHash, todayDate, weekStart, monthStart)
		if errLook != nil {
			t.Fatalf("LookupTokenForAuth: %v", errLook)
		}
		if lookup.TokenDaily.TotalTokens != 300 {
			t.Fatalf("TokenDaily.TotalTokens = %d, want 300", lookup.TokenDaily.TotalTokens)
		}
		if lookup.TokenWeekly.TotalTokens != 300 {
			t.Fatalf("TokenWeekly.TotalTokens = %d, want 300 (Sunday excluded on Monday)", lookup.TokenWeekly.TotalTokens)
		}
		if lookup.TokenMonthly.TotalTokens != 500 {
			t.Fatalf("TokenMonthly.TotalTokens = %d, want 500 (Nov excluded)", lookup.TokenMonthly.TotalTokens)
		}

		// Delete firstTokID and create a second token; user daily/weekly/monthly totals must be preserved
		if errDel := store.DeleteToken(ctx, firstTokID); errDel != nil {
			t.Fatalf("DeleteToken: %v", errDel)
		}
		_, h2, p2, _ := GenerateAPIToken()
		tok2, errTok2 := store.CreateToken(ctx, APIToken{
			ID: NewTokenID(), UserID: user.ID, Name: "tok-after-del", TokenHash: h2, TokenPrefix: p2, CreatedAt: now, UpdatedAt: now,
		})
		if errTok2 != nil {
			t.Fatalf("CreateToken after delete: %v", errTok2)
		}
		lookup2, errLook2 := store.LookupTokenForAuth(ctx, tok2.TokenHash, todayDate, weekStart, monthStart)
		if errLook2 != nil {
			t.Fatalf("LookupTokenForAuth after delete: %v", errLook2)
		}
		if lookup2.UserDaily.TotalTokens != 300 || lookup2.UserWeekly.TotalTokens != 300 || lookup2.UserMonthly.TotalTokens != 500 {
			t.Fatalf("user usage totals lost after DeleteToken: daily=%d weekly=%d monthly=%d",
				lookup2.UserDaily.TotalTokens, lookup2.UserWeekly.TotalTokens, lookup2.UserMonthly.TotalTokens)
		}
	})
}

func runStoreExtrasSuite(t *testing.T, store Store) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

	user, errUser := store.RegisterUser(ctx, RegisterInput{Username: "restricted", Email: "r@example.com"}, "hash", 5, 0, now)
	if errUser != nil {
		t.Fatalf("RegisterUser: %v", errUser)
	}
	if user.Role != RoleMember {
		t.Fatalf("first open registration role = %q, want member", user.Role)
	}
	if _, errUpd := store.UpdateUser(ctx, user.ID, UpdateUserInput{AllowedModels: &[]string{"gpt-*"}}, now); errUpd != nil {
		t.Fatalf("UpdateUser: %v", errUpd)
	}
	_, hash, prefix, _ := GenerateAPIToken()
	if _, errTok := store.CreateToken(ctx, APIToken{ID: NewTokenID(), UserID: user.ID, Name: "t", TokenHash: hash, TokenPrefix: prefix, CreatedAt: now, UpdatedAt: now}); errTok != nil {
		t.Fatalf("CreateToken: %v", errTok)
	}
	lookup, errLookup := store.LookupTokenForAuth(ctx, hash, "2026-12-15", "2026-12-14", "2026-12-01")
	if errLookup != nil {
		t.Fatalf("LookupTokenForAuth: %v", errLookup)
	}
	if got := lookup.User.AllowedModels; len(got) != 1 || got[0] != "gpt-*" {
		t.Fatalf("lookup user AllowedModels = %v, want [gpt-*]", got)
	}

	for i, action := range []string{"older", "newer"} {
		if errAdd := store.AddAuditLog(ctx, AuditLogEntry{ID: action, Action: action, CreatedAt: now.Add(time.Duration(i) * time.Minute)}); errAdd != nil {
			t.Fatalf("AddAuditLog: %v", errAdd)
		}
	}
	entries, total, errList := store.ListAuditLogs(ctx, 1, 0)
	if errList != nil || total != 2 || len(entries) != 1 || entries[0].Action != "newer" {
		t.Fatalf("ListAuditLogs = %+v total=%d err=%v", entries, total, errList)
	}
}

func TestMemoryStoreExtras(t *testing.T) {
	runStoreExtrasSuite(t, NewMemoryStore(RegModeOpen, 5))
}

func TestMemoryStoreSuite(t *testing.T) {
	runStoreSuite(t, func(t *testing.T) Store {
		return NewMemoryStore(RegModeOpen, 5)
	})
}

func ptrStr(s string) *string { return &s }
