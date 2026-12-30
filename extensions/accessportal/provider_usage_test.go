package accessportal

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v8/sdk/access"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
)

type inlineTestProvider struct {
	key string
}

func (p *inlineTestProvider) Identifier() string { return "config-inline" }

func (p *inlineTestProvider) Authenticate(_ context.Context, r *http.Request) (*sdkaccess.Result, *sdkaccess.AuthError) {
	got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if got == "" {
		return nil, sdkaccess.NewNoCredentialsError()
	}
	if got == p.key {
		return &sdkaccess.Result{Provider: p.Identifier(), Principal: got}, nil
	}
	return nil, sdkaccess.NewInvalidCredentialError()
}

func setupProviderFixture(t *testing.T) (*MemoryStore, *Service, *Provider, User, APIToken, string, *time.Time) {
	t.Helper()
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, loc)
	nowFn := func() time.Time { return now }

	store := NewMemoryStore(RegModeOpen, 5)
	cfg := Config{
		Timezone:       "Asia/Ho_Chi_Minh",
		Location:       loc,
		TrustedProxies: []string{"10.0.0.0/8"},
		SessionTTL:     7 * 24 * time.Hour,
	}
	limiter := NewRateLimiter(nowFn)
	svc, errSvc := NewService(store, cfg, limiter, nowFn)
	if errSvc != nil {
		t.Fatalf("NewService: %v", errSvc)
	}
	user, _, errUser := svc.Register(context.Background(), RegisterInput{
		Username: "alice",
		Email:    "alice@example.com",
		Password: "Password123!",
	})
	if errUser != nil {
		t.Fatalf("Register: %v", errUser)
	}
	tok, raw, errTok := svc.CreateToken(context.Background(), CreateTokenInput{
		UserID: user.ID,
		Name:   "default",
	})
	if errTok != nil {
		t.Fatalf("CreateToken: %v", errTok)
	}
	prov := NewProvider(store, svc.TrustedProxies(), limiter, loc, nowFn)
	return store, svc, prov, user, tok, raw, &now
}

func TestProviderCredentialsAndCoexistence(t *testing.T) {
	_, _, prov, _, tok, raw, _ := setupProviderFixture(t)

	mgr := sdkaccess.NewManager()
	mgr.SetProviders([]sdkaccess.Provider{
		prov,
		&inlineTestProvider{key: "inline-secret-key"},
	})

	// All 5 credential locations
	reqs := []*http.Request{
		func() *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
			r.Header.Set("Authorization", "Bearer "+raw)
			return r
		}(),
		func() *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			r.Header.Set("X-Api-Key", raw)
			return r
		}(),
		func() *http.Request {
			r := httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.5-pro:generateContent", nil)
			r.Header.Set("X-Goog-Api-Key", raw)
			return r
		}(),
		httptest.NewRequest(http.MethodGet, "/v1/models?key="+raw, nil),
		httptest.NewRequest(http.MethodGet, "/v1/realtime?auth_token="+raw, nil),
	}

	for i, r := range reqs {
		res, authErr := mgr.Authenticate(context.Background(), r)
		if authErr != nil {
			t.Fatalf("req[%d] failed: %v", i, authErr)
		}
		if res.Provider != ProviderIdentifier || res.Principal != tok.ID {
			t.Fatalf("req[%d] got (%q, %q), want (%q, %q)", i, res.Provider, res.Principal, ProviderIdentifier, tok.ID)
		}
	}

	// Inline key coexists cleanly
	inlineReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	inlineReq.Header.Set("Authorization", "Bearer inline-secret-key")
	inlineRes, inlineErr := mgr.Authenticate(context.Background(), inlineReq)
	if inlineErr != nil || inlineRes.Provider != "config-inline" {
		t.Fatalf("expected config-inline to handle non-sk-sm key, got res=%v err=%v", inlineRes, inlineErr)
	}

	// Unknown sk-sm- key returns 401
	badReq := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	badReq.Header.Set("Authorization", "Bearer sk-sm-000000000000000000000000000000000000000000000000")
	if _, badErr := mgr.Authenticate(context.Background(), badReq); badErr == nil || badErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unknown sk-sm key, got %v", badErr)
	}
}

func TestProviderQuotasAndRestrictions(t *testing.T) {
	store, svc, prov, user, tok, raw, nowPtr := setupProviderFixture(t)
	ctx := context.Background()

	// IP allowlist with TrustedProxies
	if _, errUpd := svc.UpdateToken(ctx, tok.ID, UpdateTokenInput{
		AllowedIPs: &[]string{"198.51.100.0/24"},
	}); errUpd != nil {
		t.Fatalf("UpdateToken: %v", errUpd)
	}

	reqIP := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	reqIP.RemoteAddr = "10.0.0.5:1234"
	reqIP.Header.Set("Authorization", "Bearer "+raw)
	reqIP.Header.Set("X-Forwarded-For", "198.51.100.42, 10.0.0.2")
	if _, errAuth := prov.Authenticate(ctx, reqIP); errAuth != nil {
		t.Fatalf("expected allowed IP via trusted proxy, got %v", errAuth)
	}

	reqBadIP := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	reqBadIP.RemoteAddr = "10.0.0.5:1234"
	reqBadIP.Header.Set("Authorization", "Bearer "+raw)
	reqBadIP.Header.Set("X-Forwarded-For", "203.0.113.9")
	if _, errAuth := prov.Authenticate(ctx, reqBadIP); errAuth == nil || errAuth.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed IP, got %v", errAuth)
	}

	// Clear IP allowlist, test user-aggregate daily limit & token daily/request/RPM limits
	if _, errUpd := svc.UpdateToken(ctx, tok.ID, UpdateTokenInput{
		AllowedIPs:      &[]string{},
		DailyTokenLimit: ptrInt64(500),
	}); errUpd != nil {
		t.Fatalf("UpdateToken: %v", errUpd)
	}

	today, _, _ := PortalDates(*nowPtr, svc.Config().Location)
	if _, errRec := store.RecordUsage(ctx, UsageEvent{
		RequestID:   "r-quota-1",
		TokenID:     tok.ID,
		UserID:      user.ID,
		Model:       "gpt-4o",
		TotalTokens: 500,
		RequestedAt: *nowPtr,
		LocalDate:   today,
	}); errRec != nil {
		t.Fatalf("RecordUsage: %v", errRec)
	}

	reqQuota := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	reqQuota.Header.Set("Authorization", "Bearer "+raw)
	if _, errAuth := prov.Authenticate(ctx, reqQuota); errAuth == nil || errAuth.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on daily token limit, got %v", errAuth)
	}
}

func TestProviderAllowedModelsAndBodyHandling(t *testing.T) {
	_, svc, prov, _, tok, raw, _ := setupProviderFixture(t)
	ctx := context.Background()

	// When AllowedModels is empty, body must NOT be read
	unreadBody := io.NopCloser(strings.NewReader(`{"model":"anything"}`))
	reqNoFilter := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", unreadBody)
	reqNoFilter.Header.Set("Authorization", "Bearer "+raw)
	if _, errAuth := prov.Authenticate(ctx, reqNoFilter); errAuth != nil {
		t.Fatalf("expected success with empty AllowedModels: %v", errAuth)
	}

	// Set AllowedModels with wildcard + thinking suffix normalization
	if _, errUpd := svc.UpdateToken(ctx, tok.ID, UpdateTokenInput{
		AllowedModels: &[]string{"gpt-4*", "claude-sonnet-4-5", "deep-research-pro-preview-12-2025", "gemini-2.5-pro"},
	}); errUpd != nil {
		t.Fatalf("UpdateToken: %v", errUpd)
	}

	// 1. /v1/decisions, /v1/alpha/search, /muse-code/complete, /v1beta/interactions ("agent"), thinking suffix
	cases := []struct {
		method string
		path   string
		body   string
		wantOK bool
	}{
		{http.MethodPost, "/v1/decisions", `{"model":"GPT-4o"}`, true},
		{http.MethodPost, "/v1/alpha/search", `{"model":"models/claude-sonnet-4-5(16384)"}`, true},
		{http.MethodPost, "/muse-code/complete", `{"model":"gpt-4.1-mini"}`, true},
		{http.MethodPost, "/v1beta/interactions", `{"agent":"deep-research-pro-preview-12-2025"}`, true},
		{http.MethodPost, "/v1/chat/completions", `{"model":"o3-pro"}`, false},
		{http.MethodGet, "/v1/realtime?model=gpt-4o-realtime", "", true},
		{http.MethodGet, "/v1/live?model=gemini-2.5-pro(high)", "", true},
		{http.MethodPost, "/v1beta/models/gemini-2.5-pro:generateContent", "", true},
		{http.MethodGet, "/v1/models", "", true},
		{http.MethodGet, "/v1/responses", "", false}, // model is chosen per socket message
		{http.MethodGet, "/v1/responses?model=gpt-4o", "", false},
		{http.MethodGet, "/v1/responses?model=o3-pro", "", false},
		{http.MethodPost, "/v1/realtime/client_secrets", `{"session":{"model":"gpt-4o-realtime-preview"}}`, true},
		{http.MethodPost, "/v1/realtime/client_secrets", `{"session":{"model":"o3-pro"}}`, false},
	}

	for i, tc := range cases {
		var bodyReader io.Reader
		if tc.body != "" {
			bodyReader = strings.NewReader(tc.body)
		}
		req := httptest.NewRequest(tc.method, tc.path, bodyReader)
		req.Header.Set("Authorization", "Bearer "+raw)
		_, errAuth := prov.Authenticate(ctx, req)
		if tc.wantOK && errAuth != nil {
			t.Fatalf("case %d (%s %s) expected ok, got %v", i, tc.method, tc.path, errAuth)
		}
		if !tc.wantOK && (errAuth == nil || errAuth.StatusCode != http.StatusForbidden) {
			t.Fatalf("case %d (%s %s) expected 403, got %v", i, tc.method, tc.path, errAuth)
		}
		if tc.body != "" {
			restored, _ := io.ReadAll(req.Body)
			if string(restored) != tc.body {
				t.Fatalf("case %d body not restored: got %q, want %q", i, string(restored), tc.body)
			}
		}
	}

	// 2. gzip and zstd bodies must preserve exact compressed bytes in r.Body
	jsonPayload := []byte(`{"model":"gpt-4o"}`)

	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write(jsonPayload)
	_ = gzw.Close()
	reqGZ := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(gzBuf.Bytes()))
	reqGZ.Header.Set("Authorization", "Bearer "+raw)
	reqGZ.Header.Set("Content-Encoding", "gzip")
	if _, errAuth := prov.Authenticate(ctx, reqGZ); errAuth != nil {
		t.Fatalf("gzip auth failed: %v", errAuth)
	}
	restoredGZ, _ := io.ReadAll(reqGZ.Body)
	if !bytes.Equal(restoredGZ, gzBuf.Bytes()) {
		t.Fatal("gzip raw body was not restored intact")
	}

	var zstdBuf bytes.Buffer
	zw, _ := zstd.NewWriter(&zstdBuf)
	_, _ = zw.Write(jsonPayload)
	_ = zw.Close()
	reqZstd := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(zstdBuf.Bytes()))
	reqZstd.Header.Set("Authorization", "Bearer "+raw)
	reqZstd.Header.Set("Content-Encoding", "zstd")
	if _, errAuth := prov.Authenticate(ctx, reqZstd); errAuth != nil {
		t.Fatalf("zstd auth failed: %v", errAuth)
	}
	restoredZstd, _ := io.ReadAll(reqZstd.Body)
	if !bytes.Equal(restoredZstd, zstdBuf.Bytes()) {
		t.Fatal("zstd raw body was not restored intact")
	}

	// 3. multipart/form-data
	var mpBuf bytes.Buffer
	mpWriter := multipart.NewWriter(&mpBuf)
	_ = mpWriter.WriteField("model", "gpt-4o")
	_ = mpWriter.Close()
	reqMP := httptest.NewRequest(http.MethodPost, "/v1/images/edits", bytes.NewReader(mpBuf.Bytes()))
	reqMP.Header.Set("Authorization", "Bearer "+raw)
	reqMP.Header.Set("Content-Type", mpWriter.FormDataContentType())
	if _, errAuth := prov.Authenticate(ctx, reqMP); errAuth != nil {
		t.Fatalf("multipart auth failed: %v", errAuth)
	}

	// 4. MaxBytesError -> 413
	rec := httptest.NewRecorder()
	reqLarge := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"gpt-4o","pad":"`+strings.Repeat("x", 100)+`"}`))
	reqLarge.Header.Set("Authorization", "Bearer "+raw)
	reqLarge.Body = http.MaxBytesReader(rec, reqLarge.Body, 20)
	if _, errLarge := prov.Authenticate(ctx, reqLarge); errLarge == nil || errLarge.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on MaxBytesError, got %v", errLarge)
	}
}

func TestUsagePluginAndTimezoneRollup(t *testing.T) {
	store, _, _, user, tok, _, _ := setupProviderFixture(t)
	loc, _ := time.LoadLocation("Asia/Ho_Chi_Minh")
	ctx := context.Background()

	plugin := NewUsagePlugin(store, loc, true, nil)

	// 2026-12-13 17:30:00 UTC is 2026-12-14 00:30:00 +07:00 (Monday in Asia/Ho_Chi_Minh!)
	ts := time.Date(2026, 12, 13, 17, 30, 0, 0, time.UTC)
	plugin.HandleUsage(ctx, usage.Record{
		RequestID:      "req-tz-1",
		AccessProvider: ProviderIdentifier,
		APIKey:         tok.ID,
		Provider:       "claude",
		Model:          "claude-sonnet-4-5",
		RequestedAt:    ts,
		Detail: usage.Detail{
			InputTokens:  100,
			OutputTokens: 50,
		},
	})

	// Non-portal record must be ignored
	plugin.HandleUsage(ctx, usage.Record{
		RequestID:      "req-ignore",
		AccessProvider: "config-inline",
		APIKey:         "some-key",
		RequestedAt:    ts,
	})

	if errFlush := plugin.Flush(ctx); errFlush != nil {
		t.Fatalf("Flush: %v", errFlush)
	}

	today, week, month, errSum := store.QueryUsageSummary(ctx, UsageFilter{UserID: user.ID}, "2026-12-14", "2026-12-14", "2026-12-01")
	if errSum != nil {
		t.Fatalf("QueryUsageSummary: %v", errSum)
	}
	if today.TotalTokens != 150 || week.TotalTokens != 150 || month.TotalTokens != 150 || today.Requests != 1 {
		t.Fatalf("unexpected usage summary: today=%+v week=%+v month=%+v", today, week, month)
	}
	if today.UncachedInputTokens != 100 || today.NonReasoningOutputTokens != 50 {
		t.Fatalf("unexpected canonical breakdown: today=%+v", today)
	}

	if errClose := plugin.Close(ctx); errClose != nil {
		t.Fatalf("Close: %v", errClose)
	}
	// HandleUsage after Close must be a safe no-op
	plugin.HandleUsage(ctx, usage.Record{
		RequestID:      "req-after-close",
		AccessProvider: ProviderIdentifier,
		APIKey:         tok.ID,
	})
}

func TestFailClosedProvider(t *testing.T) {
	ctx := context.Background()
	failProv := &failClosedProvider{}

	// 1. Only access-portal registered -> all requests fail closed with 503
	sdkaccess.RegisterProvider(ProviderIdentifier, failProv)
	t.Cleanup(func() {
		sdkaccess.UnregisterProvider(ProviderIdentifier)
	})

	reqInline := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	reqInline.Header.Set("Authorization", "Bearer inline-key")
	if _, authErr := failProv.Authenticate(ctx, reqInline); authErr == nil || authErr.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when only access-portal registered, got %v", authErr)
	}

	reqPortal := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	reqPortal.Header.Set("Authorization", "Bearer sk-sm-123456")
	if _, authErr := failProv.Authenticate(ctx, reqPortal); authErr == nil || authErr.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for sk-sm token, got %v", authErr)
	}

	// 2. Another provider (config-inline) also registered -> sk-sm- returns 503, non-sk-sm returns NotHandled
	sdkaccess.RegisterProvider("config-inline", &inlineTestProvider{key: "inline-key"})
	t.Cleanup(func() {
		sdkaccess.UnregisterProvider("config-inline")
	})

	if _, authErr := failProv.Authenticate(ctx, reqPortal); authErr == nil || authErr.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for sk-sm token even with config-inline, got %v", authErr)
	}
	if _, authErr := failProv.Authenticate(ctx, reqInline); !sdkaccess.IsAuthErrorCode(authErr, sdkaccess.AuthErrorCodeNotHandled) {
		t.Fatalf("expected NotHandled for non-sk-sm key when config-inline registered, got %v", authErr)
	}
}

func ptrInt64(v int64) *int64 { return &v }
