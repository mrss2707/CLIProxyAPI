package accessportal

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"time"

	"github.com/MoeForge/moego/ojson"
	"github.com/klauspost/compress/zstd"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v8/sdk/access"
	log "github.com/sirupsen/logrus"
)

const (
	maxRawAuthBodyBytes     int64 = 64 << 20
	maxDecodedAuthBodyBytes int64 = 32 << 20
	maxAuthZstdWindowBytes        = 8 << 20
	maxAuthContentCodings         = 2
)

var errDecodedBodyTooLarge = errors.New("decoded request body too large")

// Provider implements sdk/access.Provider for access portal sk-sm-... tokens.
type Provider struct {
	store   Store
	trusted *TrustedProxyMatcher
	limiter *RateLimiter
	loc     *time.Location
	nowFunc func() time.Time
}

// NewProvider constructs an access portal sdk/access.Provider.
func NewProvider(store Store, trusted *TrustedProxyMatcher, limiter *RateLimiter, loc *time.Location, nowFunc func() time.Time) *Provider {
	if loc == nil {
		loc = time.UTC
	}
	if limiter == nil {
		limiter = NewRateLimiter(nowFunc)
	}
	if nowFunc == nil {
		nowFunc = time.Now
	}
	return &Provider{
		store:   store,
		trusted: trusted,
		limiter: limiter,
		loc:     loc,
		nowFunc: nowFunc,
	}
}

// Identifier returns the provider identifier ("access-portal").
func (p *Provider) Identifier() string {
	return ProviderIdentifier
}

// Authenticate validates sk-sm-... credentials, status, IP allowlist, token/user quotas,
// allowed_models, and RPM limits. Non-sk-sm credentials return NotHandled so inline keys still work.
func (p *Provider) Authenticate(ctx context.Context, r *http.Request) (*sdkaccess.Result, *sdkaccess.AuthError) {
	if p == nil || p.store == nil || r == nil {
		return nil, sdkaccess.NewNotHandledError()
	}

	candidates, hasAnyCredential := extractCredentialCandidates(r)
	if !hasAnyCredential {
		return nil, sdkaccess.NewNoCredentialsError()
	}

	var portalToken, source string
	for _, cand := range candidates {
		if strings.HasPrefix(cand.value, TokenPrefix) {
			portalToken = cand.value
			source = cand.source
			break
		}
	}
	if portalToken == "" {
		return nil, sdkaccess.NewNotHandledError()
	}

	now := p.nowFunc().UTC()
	todayDate, weekStartDate, monthStartDate := PortalDates(now, p.loc)
	lookup, errLookup := p.store.LookupTokenForAuth(ctx, HashToken(portalToken), todayDate, weekStartDate, monthStartDate)
	if errors.Is(errLookup, ErrNotFound) {
		return nil, sdkaccess.NewInvalidCredentialError()
	}
	if errLookup != nil {
		return nil, sdkaccess.NewInternalAuthError("access portal authentication lookup failed", errLookup)
	}

	user := lookup.User
	token := lookup.Token

	switch user.Status {
	case UserStatusSuspended:
		return nil, sdkaccess.NewDeniedError("account is suspended", http.StatusForbidden)
	case UserStatusPending:
		return nil, sdkaccess.NewDeniedError("account is pending approval", http.StatusForbidden)
	case UserStatusActive:
	default:
		return nil, sdkaccess.NewDeniedError("account is not active", http.StatusForbidden)
	}

	if token.RevokedAt != nil {
		return nil, sdkaccess.NewDeniedError("API token has been revoked", http.StatusUnauthorized)
	}
	if token.Disabled {
		return nil, sdkaccess.NewDeniedError("API token is disabled", http.StatusForbidden)
	}
	if token.ExpiresAt != nil && !now.Before(*token.ExpiresAt) {
		return nil, sdkaccess.NewDeniedError("API token has expired", http.StatusUnauthorized)
	}

	if len(token.AllowedIPs) > 0 {
		clientIP := ResolveClientIP(r, p.trusted)
		if !MatchIPAllowlist(clientIP, token.AllowedIPs) {
			return nil, sdkaccess.NewDeniedError("IP address not allowed", http.StatusForbidden)
		}
	}

	if authErr := checkQuotaLimits(lookup); authErr != nil {
		return nil, authErr
	}

	if (len(token.AllowedModels) > 0 || len(user.AllowedModels) > 0) && !isExemptFromModelCheck(r) {
		// These sockets name the model per message, after authentication, so a restriction cannot be enforced.
		if isPerMessageModelRoute(r) {
			return nil, sdkaccess.NewDeniedError("model restrictions require HTTP requests on this endpoint", http.StatusForbidden)
		}
		model, authErr := extractRequestModel(r)
		if authErr != nil {
			return nil, authErr
		}
		if !isModelAllowed(model, token.AllowedModels) || !isModelAllowed(model, user.AllowedModels) {
			return nil, sdkaccess.NewDeniedError("model not allowed", http.StatusForbidden)
		}
	}

	if token.RPMLimit > 0 {
		allowed, _, _ := p.limiter.Allow(token.ID, token.RPMLimit)
		if !allowed {
			return nil, sdkaccess.NewDeniedError("rate limit exceeded", http.StatusTooManyRequests)
		}
	}

	if errTouch := p.store.TouchTokenLastUsed(ctx, token.ID, now); errTouch != nil {
		log.WithError(errTouch).WithField("token_id", token.ID).Warn("accessportal: failed to update token last_used_at")
	}

	return &sdkaccess.Result{
		Provider:  ProviderIdentifier,
		Principal: token.ID,
		Metadata: map[string]string{
			"source":     source,
			"user_id":    user.ID,
			"username":   user.Username,
			"token_id":   token.ID,
			"token_name": token.Name,
		},
	}, nil
}

type credentialCandidate struct {
	value  string
	source string
}

func extractCredentialCandidates(r *http.Request) ([]credentialCandidate, bool) {
	authHeader := r.Header.Get("Authorization")
	authHeaderAnthropic := r.Header.Get("X-Api-Key")
	authHeaderGoogle := r.Header.Get("X-Goog-Api-Key")
	var queryKey, queryAuthToken string
	if r.URL != nil {
		q := r.URL.Query()
		queryKey = q.Get("key")
		queryAuthToken = q.Get("auth_token")
	}
	if authHeader == "" && authHeaderAnthropic == "" && authHeaderGoogle == "" && queryKey == "" && queryAuthToken == "" {
		return nil, false
	}

	candidates := []credentialCandidate{
		{value: extractBearerToken(authHeader), source: "authorization"},
		{value: strings.TrimSpace(authHeaderAnthropic), source: "x-api-key"},
		{value: strings.TrimSpace(authHeaderGoogle), source: "x-goog-api-key"},
		{value: strings.TrimSpace(queryKey), source: "query-key"},
		{value: strings.TrimSpace(queryAuthToken), source: "query-auth-token"},
	}
	return candidates, true
}

func extractBearerToken(header string) string {
	if header == "" {
		return ""
	}
	parts := strings.SplitN(header, " ", 2)
	if len(parts) != 2 {
		return strings.TrimSpace(header)
	}
	if !strings.EqualFold(parts[0], "bearer") {
		return strings.TrimSpace(header)
	}
	return strings.TrimSpace(parts[1])
}

func checkQuotaLimits(lookup TokenAuthLookup) *sdkaccess.AuthError {
	tok := lookup.Token
	usr := lookup.User

	if tok.DailyTokenLimit > 0 && lookup.TokenDaily.TotalTokens >= tok.DailyTokenLimit {
		return sdkaccess.NewDeniedError("token daily token limit exceeded", http.StatusTooManyRequests)
	}
	if tok.WeeklyTokenLimit > 0 && lookup.TokenWeekly.TotalTokens >= tok.WeeklyTokenLimit {
		return sdkaccess.NewDeniedError("token weekly token limit exceeded", http.StatusTooManyRequests)
	}
	if tok.MonthlyTokenLimit > 0 && lookup.TokenMonthly.TotalTokens >= tok.MonthlyTokenLimit {
		return sdkaccess.NewDeniedError("token monthly token limit exceeded", http.StatusTooManyRequests)
	}
	if usr.DailyTokenLimit > 0 && lookup.UserDaily.TotalTokens >= usr.DailyTokenLimit {
		return sdkaccess.NewDeniedError("user daily token limit exceeded", http.StatusTooManyRequests)
	}
	if usr.WeeklyTokenLimit > 0 && lookup.UserWeekly.TotalTokens >= usr.WeeklyTokenLimit {
		return sdkaccess.NewDeniedError("user weekly token limit exceeded", http.StatusTooManyRequests)
	}
	if usr.MonthlyTokenLimit > 0 && lookup.UserMonthly.TotalTokens >= usr.MonthlyTokenLimit {
		return sdkaccess.NewDeniedError("user monthly token limit exceeded", http.StatusTooManyRequests)
	}
	if tok.DailyRequestLimit > 0 && lookup.TokenDaily.Requests >= tok.DailyRequestLimit {
		return sdkaccess.NewDeniedError("token daily request limit exceeded", http.StatusTooManyRequests)
	}
	return nil
}

func extractRequestModel(r *http.Request) (string, *sdkaccess.AuthError) {
	path := ""
	if r.URL != nil {
		path = r.URL.Path
	}

	if model := extractModelFromPath(path); model != "" {
		return model, nil
	}

	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") || r.Method == http.MethodGet {
		if r.URL != nil {
			if model := strings.TrimSpace(r.URL.Query().Get("model")); model != "" {
				return model, nil
			}
		}
		if r.Body == nil || r.Body == http.NoBody {
			return "", nil
		}
	}

	if r.Body == nil || r.Body == http.NoBody {
		return "", nil
	}

	rawBody, authErr := readAndRestoreBoundedBody(r, maxRawAuthBodyBytes)
	if authErr != nil {
		return "", authErr
	}
	if len(rawBody) == 0 {
		return "", nil
	}

	payload := rawBody
	if encoding := strings.TrimSpace(r.Header.Get("Content-Encoding")); encoding != "" && !strings.EqualFold(encoding, "identity") {
		if strings.Count(encoding, ",") >= maxAuthContentCodings {
			return "", sdkaccess.NewDeniedError("unsupported content encoding", http.StatusBadRequest)
		}
		decoded, errDecode := decodeBoundedBody(rawBody, encoding, maxDecodedAuthBodyBytes)
		if errors.Is(errDecode, errDecodedBodyTooLarge) {
			return "", sdkaccess.NewRequestEntityTooLargeError(errDecode)
		}
		if errDecode != nil {
			return "", sdkaccess.NewDeniedError("invalid compressed request body", http.StatusBadRequest)
		}
		payload = decoded
	}

	contentType := r.Header.Get("Content-Type")
	mediaType, params, errMime := mime.ParseMediaType(contentType)
	if errMime == nil && strings.EqualFold(mediaType, "multipart/form-data") {
		boundary := params["boundary"]
		if boundary == "" {
			return "", nil
		}
		return extractModelFromMultipart(payload, boundary), nil
	}

	if strings.HasPrefix(path, "/v1beta/interactions") {
		if agent := strings.TrimSpace(ojson.GetBytes(payload, "agent").String()); agent != "" {
			return agent, nil
		}
	}
	trimmedPath := strings.TrimSuffix(path, "/")
	switch trimmedPath {
	case "/v1/realtime/client_secrets", "/v1/realtime/sessions", "/v1/realtime/transcription_sessions":
		if sm := strings.TrimSpace(ojson.GetBytes(payload, "session.model").String()); sm != "" {
			return sm, nil
		}
		if m := strings.TrimSpace(ojson.GetBytes(payload, "model").String()); m != "" {
			return m, nil
		}
		if r.URL != nil {
			return strings.TrimSpace(r.URL.Query().Get("model")), nil
		}
		return "", nil
	case "/v1/live", "/v1/realtime", "/v1/realtime/calls":
		if m := strings.TrimSpace(ojson.GetBytes(payload, "model").String()); m != "" {
			return m, nil
		}
		if r.URL != nil {
			return strings.TrimSpace(r.URL.Query().Get("model")), nil
		}
		return "", nil
	}
	return strings.TrimSpace(ojson.GetBytes(payload, "model").String()), nil
}

func isExemptFromModelCheck(r *http.Request) bool {
	if r == nil || r.URL == nil {
		return false
	}
	p := strings.TrimSuffix(r.URL.Path, "/")
	if r.Method == http.MethodGet {
		switch p {
		case "/v1/models", "/v1beta/models", "/muse-code/models", "/muse-code/config":
			return true
		}
		if strings.HasPrefix(p, "/v1/videos/") ||
			strings.HasPrefix(p, "/openai/v1/videos/") ||
			strings.HasPrefix(p, "/v1/live/") ||
			strings.HasPrefix(p, "/v1/realtime/calls/") {
			return true
		}
	}
	if r.Method == http.MethodPost {
		if p == "/muse-code/browser_open" {
			return true
		}
		if strings.HasPrefix(p, "/v1/realtime/calls/") {
			for _, suffix := range []string{"/hangup", "/accept", "/reject", "/refer"} {
				if strings.HasSuffix(p, suffix) {
					return true
				}
			}
		}
	}
	return false
}

func isPerMessageModelRoute(r *http.Request) bool {
	if r == nil || r.URL == nil || r.Method != http.MethodGet {
		return false
	}
	switch strings.TrimSuffix(r.URL.Path, "/") {
	case "/v1/responses", "/backend-api/codex/responses":
		return true
	}
	return false
}

func extractModelFromPath(path string) string {
	switch {
	case strings.HasPrefix(path, "/v1/models/"):
		rest := strings.TrimPrefix(path, "/v1/models/")
		rest = strings.Trim(rest, "/")
		if idx := strings.Index(rest, ":"); idx >= 0 {
			rest = rest[:idx]
		}
		return strings.TrimSpace(rest)
	case strings.HasPrefix(path, "/v1beta/models/"):
		rest := strings.TrimPrefix(path, "/v1beta/models/")
		rest = strings.Trim(rest, "/")
		if idx := strings.Index(rest, ":"); idx >= 0 {
			rest = rest[:idx]
		}
		return strings.TrimSpace(rest)
	default:
		return ""
	}
}

func extractModelFromMultipart(payload []byte, boundary string) string {
	reader := multipart.NewReader(bytes.NewReader(payload), boundary)
	for {
		part, errPart := reader.NextPart()
		if errPart != nil {
			return ""
		}
		if part.FormName() == "model" {
			val, errRead := io.ReadAll(io.LimitReader(part, 1024))
			if errClose := part.Close(); errClose != nil {
				log.WithError(errClose).Debug("accessportal: close multipart part")
			}
			if errRead != nil {
				return ""
			}
			return strings.TrimSpace(string(val))
		}
		if errClose := part.Close(); errClose != nil {
			log.WithError(errClose).Debug("accessportal: close multipart part")
		}
	}
}

func readAndRestoreBoundedBody(r *http.Request, limit int64) ([]byte, *sdkaccess.AuthError) {
	origBody := r.Body
	limited := io.LimitReader(origBody, limit+1)
	body, errReadAll := io.ReadAll(limited)
	if errReadAll != nil {
		r.Body = struct {
			io.Reader
			io.Closer
		}{
			Reader: io.MultiReader(bytes.NewReader(body), origBody),
			Closer: origBody,
		}
		var maxBytesErr *http.MaxBytesError
		if errors.As(errReadAll, &maxBytesErr) {
			return nil, sdkaccess.NewRequestEntityTooLargeError(errReadAll)
		}
		return nil, sdkaccess.NewInternalAuthError("failed to read request body", errReadAll)
	}
	if int64(len(body)) > limit {
		r.Body = struct {
			io.Reader
			io.Closer
		}{
			Reader: io.MultiReader(bytes.NewReader(body), origBody),
			Closer: origBody,
		}
		return nil, sdkaccess.NewRequestEntityTooLargeError(fmt.Errorf("request body exceeds %d bytes", limit))
	}
	if errClose := origBody.Close(); errClose != nil {
		log.WithError(errClose).Debug("accessportal: close original request body")
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return body, nil
}

func decodeBoundedBody(body []byte, encoding string, limit int64) ([]byte, error) {
	parts := strings.Split(encoding, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		switch enc := strings.ToLower(strings.TrimSpace(parts[i])); enc {
		case "", "identity":
		case "zstd":
			decoder, errNew := zstd.NewReader(bytes.NewReader(body), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(maxAuthZstdWindowBytes))
			if errNew != nil {
				return nil, errNew
			}
			out, errRead := io.ReadAll(io.LimitReader(decoder, limit+1))
			decoder.Close()
			if errors.Is(errRead, zstd.ErrWindowSizeExceeded) || errors.Is(errRead, zstd.ErrDecoderSizeExceeded) || int64(len(out)) > limit {
				return nil, errDecodedBodyTooLarge
			}
			if errRead != nil {
				return nil, errRead
			}
			body = out
		case "gzip", "x-gzip":
			gzReader, errNew := gzip.NewReader(bytes.NewReader(body))
			if errNew != nil {
				return nil, errNew
			}
			out, errRead := io.ReadAll(io.LimitReader(gzReader, limit+1))
			if errClose := gzReader.Close(); errClose != nil && errRead == nil {
				errRead = errClose
			}
			if int64(len(out)) > limit {
				return nil, errDecodedBodyTooLarge
			}
			if errRead != nil {
				return nil, errRead
			}
			body = out
		default:
			return nil, fmt.Errorf("unsupported request content encoding: %s", enc)
		}
	}
	return body, nil
}

func normalizeModelPattern(model string) string {
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return ""
	}
	if len(trimmed) >= len("models/") && strings.EqualFold(trimmed[:len("models/")], "models/") {
		trimmed = trimmed[len("models/"):]
	}
	if lastOpen := strings.LastIndex(trimmed, "("); lastOpen != -1 && strings.HasSuffix(trimmed, ")") {
		trimmed = trimmed[:lastOpen]
	}
	return strings.ToLower(strings.TrimSpace(trimmed))
}

func isModelAllowed(rawModel string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	model := normalizeModelPattern(rawModel)
	if model == "" {
		return false
	}
	for _, pattern := range allowed {
		normPattern := normalizeModelPattern(pattern)
		if normPattern == "" {
			continue
		}
		if normPattern == "*" || normPattern == model {
			return true
		}
		if strings.HasSuffix(normPattern, "*") {
			prefix := strings.TrimSuffix(normPattern, "*")
			if strings.HasPrefix(model, prefix) {
				return true
			}
		}
	}
	return false
}
