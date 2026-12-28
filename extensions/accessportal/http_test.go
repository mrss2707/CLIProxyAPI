package accessportal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
)

func setupTestPortal(t *testing.T, trustedProxies []string, cookieSecure string) (*PortalHTTP, *MemoryStore, *time.Time) {
	t.Helper()
	gin.SetMode(gin.TestMode)

	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	loc, errLoc := time.LoadLocation("Asia/Ho_Chi_Minh")
	if errLoc != nil {
		t.Fatalf("load location: %v", errLoc)
	}
	if cookieSecure == "" {
		cookieSecure = CookieSecureAuto
	}

	store := NewMemoryStore(RegModeOpen, 2)
	cfg := Config{
		Enabled:                 true,
		CookieSecure:            cookieSecure,
		TrustedProxies:          trustedProxies,
		Timezone:                "Asia/Ho_Chi_Minh",
		Location:                loc,
		SessionTTL:              24 * time.Hour,
		DefaultRegistrationMode: RegModeOpen,
		DefaultMaxTokens:        2,
	}
	svc, errSvc := NewService(store, cfg, NewRateLimiter(nowFn), nowFn)
	if errSvc != nil {
		t.Fatalf("new service: %v", errSvc)
	}

	distFS := fstest.MapFS{
		"index.html":           &fstest.MapFile{Data: []byte("<!doctype html><html><body>SPA</body></html>")},
		"assets/app-1234.js":   &fstest.MapFile{Data: []byte("console.log('ok');")},
		"assets/style-123.css": &fstest.MapFile{Data: []byte("body{margin:0}")},
	}

	portal, errPortal := NewPortalHTTP(svc, distFS)
	if errPortal != nil {
		t.Fatalf("new portal http: %v", errPortal)
	}
	return portal, store, &now
}

func createTestAdmin(t *testing.T, svc *Service) User {
	t.Helper()
	admin, _, errReg := svc.Register(context.Background(), RegisterInput{
		Username: "admin1", Email: "admin1@example.com", Password: "password123", BootstrapAdmin: true,
	})
	if errReg != nil {
		t.Fatalf("create admin: %v", errReg)
	}
	return admin
}

func doPortalReq(handler http.Handler, method, path string, body any, headers map[string]string, cookies []*http.Cookie, remoteAddr string) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func TestPortalHTTP_SPAServingAndStrict404(t *testing.T) {
	portal, _, _ := setupTestPortal(t, nil, CookieSecureAuto)

	parent := gin.New()
	portal.RegisterRoutes(parent)

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/access"},
		{http.MethodHead, "/access"},
		{http.MethodGet, "/access/"},
		{http.MethodGet, "/access/login"},
		{http.MethodGet, "/access/dashboard/tokens"},
	} {
		rec := doPortalReq(parent, tc.method, tc.path, nil, nil, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s: status = %d, want 200", tc.method, tc.path, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("%s %s: Cache-Control = %q, want no-cache", tc.method, tc.path, got)
		}
	}

	// Asset serving with immutable cache
	recAsset := doPortalReq(parent, http.MethodGet, "/access/assets/app-1234.js", nil, nil, nil, "")
	if recAsset.Code != http.StatusOK {
		t.Fatalf("GET asset: status = %d, want 200", recAsset.Code)
	}
	if !strings.Contains(recAsset.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("asset Cache-Control = %q, want immutable", recAsset.Header().Get("Cache-Control"))
	}

	// Missing asset -> strict plain 404
	recMissingAsset := doPortalReq(parent, http.MethodGet, "/access/assets/missing.js", nil, nil, nil, "")
	if recMissingAsset.Code != http.StatusNotFound {
		t.Fatalf("missing asset: status = %d, want 404", recMissingAsset.Code)
	}
	if strings.Contains(recMissingAsset.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("missing asset should not return JSON, got %q", recMissingAsset.Header().Get("Content-Type"))
	}

	// Unknown API route -> strict JSON 404
	recAPI404 := doPortalReq(parent, http.MethodGet, "/access/api/v1/unknown", nil, nil, nil, "")
	if recAPI404.Code != http.StatusNotFound {
		t.Fatalf("unknown API: status = %d, want 404", recAPI404.Code)
	}
	if !strings.Contains(recAPI404.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("unknown API Content-Type = %q, want application/json", recAPI404.Header().Get("Content-Type"))
	}
}

func TestPortalHTTP_AuthCookiesCSRFAndPasswordBounds(t *testing.T) {
	portal, _, _ := setupTestPortal(t, []string{"10.0.0.0/8"}, CookieSecureAuto)

	// Public info before any user exists -> has_users=false
	recInfo := doPortalReq(portal, http.MethodGet, "/access/api/v1/public/info", nil, nil, nil, "")
	if recInfo.Code != http.StatusOK {
		t.Fatalf("public info status = %d, want 200", recInfo.Code)
	}
	var pubBefore struct {
		HasUsers bool   `json:"has_users"`
		Timezone string `json:"timezone"`
	}
	_ = json.Unmarshal(recInfo.Body.Bytes(), &pubBefore)
	if pubBefore.HasUsers {
		t.Fatalf("expected has_users=false before registration")
	}

	// Password too short (<8 bytes) and too long (>72 bytes)
	recShort := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/register", map[string]any{
		"username": "alice", "email": "alice@example.com", "password": "short",
	}, nil, nil, "1.2.3.4:1234")
	if recShort.Code != http.StatusBadRequest {
		t.Fatalf("short password status = %d, want 400", recShort.Code)
	}

	recLong := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/register", map[string]any{
		"username": "alice", "email": "alice@example.com", "password": strings.Repeat("a", 73),
	}, nil, nil, "1.2.3.4:1234")
	if recLong.Code != http.StatusBadRequest {
		t.Fatalf("long password status = %d, want 400", recLong.Code)
	}

	// Register a user (active -> api_token returned)
	recReg := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/register", map[string]any{
		"username": "admin1", "email": "admin1@example.com", "password": "password123",
	}, nil, nil, "1.2.3.4:1234")
	if recReg.Code != http.StatusCreated {
		t.Fatalf("register status = %d, want 201 (%s)", recReg.Code, recReg.Body.String())
	}
	var regResp struct {
		User     User   `json:"user"`
		APIToken string `json:"api_token"`
	}
	_ = json.Unmarshal(recReg.Body.Bytes(), &regResp)
	if !strings.HasPrefix(regResp.APIToken, TokenPrefix) {
		t.Fatalf("expected api_token on active registration, got %q", regResp.APIToken)
	}
	if regResp.User.Role != RoleMember {
		t.Fatalf("first public registration role = %q, want member", regResp.User.Role)
	}

	// Public info after registration -> has_users=true
	recInfoAfter := doPortalReq(portal, http.MethodGet, "/access/api/v1/public/info", nil, nil, nil, "")
	var pubAfter struct {
		HasUsers bool `json:"has_users"`
	}
	_ = json.Unmarshal(recInfoAfter.Body.Bytes(), &pubAfter)
	if !pubAfter.HasUsers {
		t.Fatalf("expected has_users=true after registration")
	}

	// Login from untrusted IP with spoofed X-Forwarded-Proto: https -> Secure must be FALSE
	recLoginUntrusted := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/login", map[string]any{
		"identifier": "admin1", "password": "password123",
	}, map[string]string{"X-Forwarded-Proto": "https"}, nil, "203.0.113.5:4321")
	if recLoginUntrusted.Code != http.StatusOK {
		t.Fatalf("login untrusted status = %d, want 200", recLoginUntrusted.Code)
	}
	cookies := recLoginUntrusted.Result().Cookies()
	if len(cookies) == 0 || cookies[0].Name != "ap_session" {
		t.Fatalf("expected ap_session cookie, got %+v", cookies)
	}
	ck := cookies[0]
	if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Path != "/access" || ck.Secure {
		t.Fatalf("unexpected cookie attributes for untrusted proxy: %+v", ck)
	}

	// Login from trusted proxy with X-Forwarded-Proto: https -> Secure must be TRUE
	recLoginTrusted := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/login", map[string]any{
		"identifier": "admin1", "password": "password123",
	}, map[string]string{"X-Forwarded-Proto": "https"}, nil, "10.1.2.3:4321")
	if recLoginTrusted.Code != http.StatusOK {
		t.Fatalf("login trusted status = %d, want 200", recLoginTrusted.Code)
	}
	trustedCookie := recLoginTrusted.Result().Cookies()[0]
	if !trustedCookie.Secure {
		t.Fatalf("expected Secure=true when behind trusted proxy with X-Forwarded-Proto=https")
	}

	// CSRF check: mutating without X-Access-Portal: 1 fails with 403
	recNoCSRF := doPortalReq(portal, http.MethodPost, "/access/api/v1/tokens", map[string]any{
		"name": "my-tok",
	}, nil, []*http.Cookie{ck}, "")
	if recNoCSRF.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status = %d, want 403", recNoCSRF.Code)
	}
}

func TestPortalHTTP_AuthRateLimitSpoofingProtection(t *testing.T) {
	portal, _, _ := setupTestPortal(t, []string{"10.0.0.0/8"}, CookieSecureAuto)

	// Untrusted client spoofing X-Forwarded-For with different IPs each request should still be limited by RemoteAddr.
	for i := 0; i < authRateLimitPerMin; i++ {
		rec := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/login", map[string]any{
			"identifier": "nobody", "password": "password123",
		}, map[string]string{"X-Forwarded-For": "198.51.100." + string(rune('1'+i%9))}, nil, "203.0.113.9:1111")
		if rec.Code == http.StatusTooManyRequests {
			t.Fatalf("unexpected 429 at attempt %d", i)
		}
	}
	recLimited := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/login", map[string]any{
		"identifier": "nobody", "password": "password123",
	}, map[string]string{"X-Forwarded-For": "198.51.100.250"}, nil, "203.0.113.9:1111")
	if recLimited.Code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 after %d attempts from same untrusted RemoteAddr, got %d", authRateLimitPerMin, recLimited.Code)
	}
}

func TestPortalHTTP_TokensUsageExportAndAdminControls(t *testing.T) {
	portal, store, nowPtr := setupTestPortal(t, nil, CookieSecureAuto)
	csrf := map[string]string{"X-Access-Portal": "1"}

	// Create admin & register member
	createTestAdmin(t, portal.svc)
	doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/register", map[string]any{
		"username": "member1", "email": "member1@example.com", "password": "password123",
	}, nil, nil, "127.0.0.2:1000")

	adminLogin := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/login", map[string]any{
		"identifier": "admin1", "password": "password123",
	}, nil, nil, "127.0.0.1:1000")
	adminCookie := adminLogin.Result().Cookies()[0]

	memberLogin1 := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/login", map[string]any{
		"identifier": "member1", "password": "password123",
	}, nil, nil, "127.0.0.2:1000")
	memberCookie1 := memberLogin1.Result().Cookies()[0]

	memberLogin2 := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/login", map[string]any{
		"identifier": "member1", "password": "password123",
	}, nil, nil, "127.0.0.2:1001")
	memberCookie2 := memberLogin2.Result().Cookies()[0]

	// Member cannot access admin endpoints
	recForbidden := doPortalReq(portal, http.MethodGet, "/access/api/v1/admin/overview", nil, nil, []*http.Cookie{memberCookie1}, "")
	if recForbidden.Code != http.StatusForbidden {
		t.Fatalf("member admin overview status = %d, want 403", recForbidden.Code)
	}

	// Member already received 1 default token on registration; create 1 more to reach max_tokens=2
	var createdTokID string
	recTok := doPortalReq(portal, http.MethodPost, "/access/api/v1/tokens", map[string]any{
		"name": "tok", "daily_token_limit": 1000,
	}, csrf, []*http.Cookie{memberCookie1}, "")
	if recTok.Code != http.StatusCreated {
		t.Fatalf("create token status = %d, want 201 (%s)", recTok.Code, recTok.Body.String())
	}
	var resp struct {
		Token    APIToken `json:"token"`
		RawToken string   `json:"raw_token"`
	}
	_ = json.Unmarshal(recTok.Body.Bytes(), &resp)
	if !strings.HasPrefix(resp.RawToken, TokenPrefix) {
		t.Fatalf("expected raw_token prefix %s, got %q", TokenPrefix, resp.RawToken)
	}
	createdTokID = resp.Token.ID

	recMax := doPortalReq(portal, http.MethodPost, "/access/api/v1/tokens", map[string]any{"name": "tok3"}, csrf, []*http.Cookie{memberCookie1}, "")
	if recMax.Code != http.StatusBadRequest {
		t.Fatalf("exceeding max_tokens status = %d, want 400", recMax.Code)
	}

	// Self-service PATCH /tokens/:id forbids limits/allowlists/expiry (403) and allows name/disabled (200)
	recSelfLimit := doPortalReq(portal, http.MethodPatch, "/access/api/v1/tokens/"+createdTokID, map[string]any{
		"daily_token_limit": 9999,
	}, csrf, []*http.Cookie{memberCookie1}, "")
	if recSelfLimit.Code != http.StatusForbidden {
		t.Fatalf("member modifying token limit status = %d, want 403", recSelfLimit.Code)
	}
	recSelfName := doPortalReq(portal, http.MethodPatch, "/access/api/v1/tokens/"+createdTokID, map[string]any{
		"name": "renamed-tok", "disabled": false,
	}, csrf, []*http.Cookie{memberCookie1}, "")
	if recSelfName.Code != http.StatusOK {
		t.Fatalf("member renaming token status = %d, want 200", recSelfName.Code)
	}

	// Negative limit rejected with 400
	recNegLimit := doPortalReq(portal, http.MethodPatch, "/access/api/v1/admin/tokens/"+createdTokID, map[string]any{
		"daily_token_limit": -5,
	}, csrf, []*http.Cookie{adminCookie}, "")
	if recNegLimit.Code != http.StatusBadRequest {
		t.Fatalf("negative token limit status = %d, want 400", recNegLimit.Code)
	}

	// PATCH /me display_name persistence & max 80 chars
	recMePatch := doPortalReq(portal, http.MethodPatch, "/access/api/v1/me", map[string]any{
		"display_name": "  Nguyễn Văn A  ",
	}, csrf, []*http.Cookie{memberCookie1}, "")
	if recMePatch.Code != http.StatusOK {
		t.Fatalf("patch me status = %d, want 200 (%s)", recMePatch.Code, recMePatch.Body.String())
	}
	var meResp struct {
		User User `json:"user"`
	}
	_ = json.Unmarshal(recMePatch.Body.Bytes(), &meResp)
	if meResp.User.DisplayName != "Nguyễn Văn A" {
		t.Fatalf("display_name = %q, want %q", meResp.User.DisplayName, "Nguyễn Văn A")
	}
	recMeTooLong := doPortalReq(portal, http.MethodPatch, "/access/api/v1/me", map[string]any{
		"display_name": strings.Repeat("ă", 81),
	}, csrf, []*http.Cookie{memberCookie1}, "")
	if recMeTooLong.Code != http.StatusBadRequest {
		t.Fatalf("display_name > 80 chars status = %d, want 400", recMeTooLong.Code)
	}

	// Rotate token preserves ID
	recRot := doPortalReq(portal, http.MethodPost, "/access/api/v1/tokens/"+createdTokID+"/rotate", nil, csrf, []*http.Cookie{memberCookie1}, "")
	if recRot.Code != http.StatusOK {
		t.Fatalf("rotate token status = %d, want 200", recRot.Code)
	}

	// Record usage event with formula-injection model name
	tokObj, _ := store.GetTokenByID(context.Background(), createdTokID)
	_, errRec := store.RecordUsage(context.Background(), UsageEvent{
		RequestID:   "req-csv-1",
		TokenID:     tokObj.ID,
		UserID:      tokObj.UserID,
		Provider:    "openai",
		Model:       "=CMD('calc')",
		TotalTokens: 42,
		RequestedAt: *nowPtr,
		LocalDate:   "2026-12-15",
	})
	if errRec != nil {
		t.Fatalf("record usage: %v", errRec)
	}

	// TZ validation on usage/summary and date validation on usage/series
	recBadTZ := doPortalReq(portal, http.MethodGet, "/access/api/v1/usage/summary?tz=Invalid/Zone", nil, nil, []*http.Cookie{memberCookie1}, "")
	if recBadTZ.Code != http.StatusBadRequest {
		t.Fatalf("invalid tz status = %d, want 400", recBadTZ.Code)
	}
	recBadDate := doPortalReq(portal, http.MethodGet, "/access/api/v1/usage/series?from=2026-13-45", nil, nil, []*http.Cookie{memberCookie1}, "")
	if recBadDate.Code != http.StatusBadRequest {
		t.Fatalf("invalid from date status = %d, want 400", recBadDate.Code)
	}

	// Admin usage/series & usage/models
	recAdminSeries := doPortalReq(portal, http.MethodGet, "/access/api/v1/admin/usage/series?user_id="+tokObj.UserID, nil, nil, []*http.Cookie{adminCookie}, "")
	if recAdminSeries.Code != http.StatusOK || !strings.Contains(recAdminSeries.Body.String(), "2026-12-15") {
		t.Fatalf("admin usage series failed: %d %s", recAdminSeries.Code, recAdminSeries.Body.String())
	}
	recAdminModels := doPortalReq(portal, http.MethodGet, "/access/api/v1/admin/usage/models?token_id="+tokObj.ID, nil, nil, []*http.Cookie{adminCookie}, "")
	if recAdminModels.Code != http.StatusOK || !strings.Contains(recAdminModels.Body.String(), "total_tokens") {
		t.Fatalf("admin usage models failed: %d %s", recAdminModels.Code, recAdminModels.Body.String())
	}

	// Pagination clamp on usage/events
	recEvents := doPortalReq(portal, http.MethodGet, "/access/api/v1/usage/events?limit=999", nil, nil, []*http.Cookie{memberCookie1}, "")
	if recEvents.Code != http.StatusOK {
		t.Fatalf("usage events status = %d, want 200", recEvents.Code)
	}
	var eventsResp struct {
		Limit int `json:"limit"`
	}
	_ = json.Unmarshal(recEvents.Body.Bytes(), &eventsResp)
	if eventsResp.Limit != 200 {
		t.Fatalf("pagination limit = %d, want clamped 200", eventsResp.Limit)
	}

	// CSV formula sanitization
	recCSV := doPortalReq(portal, http.MethodGet, "/access/api/v1/usage/export?format=csv", nil, nil, []*http.Cookie{memberCookie1}, "")
	if recCSV.Code != http.StatusOK {
		t.Fatalf("csv export status = %d, want 200", recCSV.Code)
	}
	if !strings.Contains(recCSV.Body.String(), "'=CMD('calc')") {
		t.Fatalf("CSV export did not sanitize formula cell: %s", recCSV.Body.String())
	}

	// Password change revokes other session (memberCookie2), keeps memberCookie1
	recPw := doPortalReq(portal, http.MethodPost, "/access/api/v1/me/password", map[string]any{
		"current_password": "password123", "new_password": "newpassword123",
	}, csrf, []*http.Cookie{memberCookie1}, "")
	if recPw.Code != http.StatusOK {
		t.Fatalf("change password status = %d, want 200", recPw.Code)
	}
	recOtherSess := doPortalReq(portal, http.MethodGet, "/access/api/v1/me", nil, nil, []*http.Cookie{memberCookie2}, "")
	if recOtherSess.Code != http.StatusUnauthorized {
		t.Fatalf("other session after password change status = %d, want 401", recOtherSess.Code)
	}

	// Admin models endpoint reads global registry
	registry.GetGlobalRegistry().RegisterClient("ap-test-model-client", "openai", []*registry.ModelInfo{{ID: "gpt-test-portal", Type: "openai"}})
	defer registry.GetGlobalRegistry().UnregisterClient("ap-test-model-client")
	recModels := doPortalReq(portal, http.MethodGet, "/access/api/v1/admin/models", nil, nil, []*http.Cookie{adminCookie}, "")
	if recModels.Code != http.StatusOK || !strings.Contains(recModels.Body.String(), "gpt-test-portal") {
		t.Fatalf("admin models failed: %d %s", recModels.Code, recModels.Body.String())
	}

	// Last-active-admin protection (409)
	adminUser, _ := store.GetUserByUsernameOrEmail(context.Background(), "admin1")
	recDemote := doPortalReq(portal, http.MethodPatch, "/access/api/v1/admin/users/"+adminUser.ID, map[string]any{
		"role": "member",
	}, csrf, []*http.Cookie{adminCookie}, "")
	if recDemote.Code != http.StatusConflict {
		t.Fatalf("demote last admin status = %d, want 409", recDemote.Code)
	}
	recDelAdmin := doPortalReq(portal, http.MethodDelete, "/access/api/v1/admin/users/"+adminUser.ID, nil, csrf, []*http.Cookie{adminCookie}, "")
	if recDelAdmin.Code != http.StatusConflict {
		t.Fatalf("delete last admin status = %d, want 409", recDelAdmin.Code)
	}

	// Suspending member1 revokes memberCookie1
	recSuspend := doPortalReq(portal, http.MethodPatch, "/access/api/v1/admin/users/"+tokObj.UserID, map[string]any{
		"status": "suspended",
	}, csrf, []*http.Cookie{adminCookie}, "")
	if recSuspend.Code != http.StatusOK {
		t.Fatalf("suspend member status = %d, want 200", recSuspend.Code)
	}
	recSuspendedMe := doPortalReq(portal, http.MethodGet, "/access/api/v1/me", nil, nil, []*http.Cookie{memberCookie1}, "")
	if recSuspendedMe.Code != http.StatusUnauthorized {
		t.Fatalf("suspended user session status = %d, want 401", recSuspendedMe.Code)
	}

	// Admin audit logs populated
	recAudit := doPortalReq(portal, http.MethodGet, "/access/api/v1/admin/audit-logs", nil, nil, []*http.Cookie{adminCookie}, "")
	if recAudit.Code != http.StatusOK || !strings.Contains(recAudit.Body.String(), "admin.user.update") {
		t.Fatalf("audit logs failed: %d %s", recAudit.Code, recAudit.Body.String())
	}

	// Admin settings: invalid timezone -> 400; valid timezone & default_user_max_tokens -> 200 and affects next registered user
	recBadSetTZ := doPortalReq(portal, http.MethodPatch, "/access/api/v1/admin/settings", map[string]any{
		"timezone": "Not/A_Zone",
	}, csrf, []*http.Cookie{adminCookie}, "")
	if recBadSetTZ.Code != http.StatusBadRequest {
		t.Fatalf("invalid settings timezone status = %d, want 400", recBadSetTZ.Code)
	}
	recSetUpd := doPortalReq(portal, http.MethodPatch, "/access/api/v1/admin/settings", map[string]any{
		"default_user_max_tokens": 9,
		"timezone":                "UTC",
		"registration_mode":       RegModeOpen,
	}, csrf, []*http.Cookie{adminCookie}, "")
	if recSetUpd.Code != http.StatusOK {
		t.Fatalf("update settings status = %d, want 200 (%s)", recSetUpd.Code, recSetUpd.Body.String())
	}
	recPubTZ := doPortalReq(portal, http.MethodGet, "/access/api/v1/public/info", nil, nil, nil, "")
	if !strings.Contains(recPubTZ.Body.String(), `"timezone":"UTC"`) {
		t.Fatalf("expected timezone UTC in public/info, got %s", recPubTZ.Body.String())
	}
	recNextUser := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/register", map[string]any{
		"username": "member2", "email": "member2@example.com", "password": "password123",
	}, nil, nil, "127.0.0.3:1000")
	if recNextUser.Code != http.StatusCreated {
		t.Fatalf("register member2 status = %d, want 201", recNextUser.Code)
	}
	var nextReg struct {
		User     User   `json:"user"`
		APIToken string `json:"api_token"`
	}
	_ = json.Unmarshal(recNextUser.Body.Bytes(), &nextReg)
	if nextReg.User.MaxTokens != 9 {
		t.Fatalf("member2.MaxTokens = %d, want 9 from settings", nextReg.User.MaxTokens)
	}
	if !strings.HasPrefix(nextReg.APIToken, TokenPrefix) {
		t.Fatalf("expected api_token for active member2, got %q", nextReg.APIToken)
	}

	// Pending registration (approval_required) must omit api_token
	_ = doPortalReq(portal, http.MethodPatch, "/access/api/v1/admin/settings", map[string]any{
		"registration_mode": RegModeApprovalRequired,
	}, csrf, []*http.Cookie{adminCookie}, "")
	recPending := doPortalReq(portal, http.MethodPost, "/access/api/v1/auth/register", map[string]any{
		"username": "pending1", "email": "pending1@example.com", "password": "password123",
	}, nil, nil, "127.0.0.4:1000")
	if recPending.Code != http.StatusCreated {
		t.Fatalf("register pending1 status = %d, want 201", recPending.Code)
	}
	if strings.Contains(recPending.Body.String(), "api_token") {
		t.Fatalf("expected api_token omitted for pending user, got %s", recPending.Body.String())
	}
}
