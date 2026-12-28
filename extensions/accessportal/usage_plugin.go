package accessportal

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	log "github.com/sirupsen/logrus"
)

const (
	defaultUsageQueueSize    = 4096
	defaultUsageDrainTimeout = 10 * time.Second
)

type usageQueueItem struct {
	record  usage.Record
	flushCh chan error
}

// UsagePlugin consumes sdk/cliproxy/usage.Record asynchronously and persists portal usage events.
type UsagePlugin struct {
	store      Store
	closeStore bool
	loc        *time.Location
	nowFunc    func() time.Time

	mu     sync.RWMutex
	closed bool
	ch     chan usageQueueItem
	done   chan struct{}

	tokenUserMu    sync.RWMutex
	tokenUserCache map[string]string
}

// NewUsagePlugin creates and starts the background usage persistence worker.
func NewUsagePlugin(store Store, loc *time.Location, closeStore bool, nowFunc func() time.Time) *UsagePlugin {
	if loc == nil {
		loc = time.UTC
	}
	if nowFunc == nil {
		nowFunc = time.Now
	}
	p := &UsagePlugin{
		store:          store,
		closeStore:     closeStore,
		loc:            loc,
		nowFunc:        nowFunc,
		ch:             make(chan usageQueueItem, defaultUsageQueueSize),
		done:           make(chan struct{}),
		tokenUserCache: make(map[string]string),
	}
	go p.run()
	return p
}

// HandleUsage enqueues a usage record without blocking request execution.
func (p *UsagePlugin) HandleUsage(_ context.Context, record usage.Record) {
	if p == nil || p.store == nil {
		return
	}
	if record.AccessProvider != ProviderIdentifier || record.APIKey == "" {
		return
	}

	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return
	}
	select {
	case p.ch <- usageQueueItem{record: record}:
	default:
		log.WithField("token_id", record.APIKey).Warn("accessportal: usage queue full, dropping usage record")
	}
}

// Flush blocks until all previously queued usage records have been persisted or ctx expires.
func (p *UsagePlugin) Flush(ctx context.Context) error {
	if p == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	flushCh := make(chan error, 1)

	p.mu.RLock()
	if p.closed {
		p.mu.RUnlock()
		select {
		case <-p.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	select {
	case p.ch <- usageQueueItem{flushCh: flushCh}:
		p.mu.RUnlock()
	case <-ctx.Done():
		p.mu.RUnlock()
		return ctx.Err()
	}

	select {
	case errFlush := <-flushCh:
		return errFlush
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close stops accepting new usage records, drains pending records up to ctx (default 10s),
// and optionally closes the underlying store after draining completes.
func (p *UsagePlugin) Close(ctx context.Context) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.ch)
	}
	p.mu.Unlock()

	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), defaultUsageDrainTimeout)
		defer cancel()
	} else if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultUsageDrainTimeout)
		defer cancel()
	}

	var drainErr error
	select {
	case <-p.done:
	case <-ctx.Done():
		drainErr = ctx.Err()
	}

	if p.closeStore && p.store != nil {
		if errClose := p.store.Close(); errClose != nil && drainErr == nil {
			drainErr = errClose
		}
	}
	return drainErr
}

func (p *UsagePlugin) run() {
	defer close(p.done)
	for item := range p.ch {
		if item.flushCh != nil {
			item.flushCh <- nil
			continue
		}
		p.processRecord(context.Background(), item.record)
	}
}

func (p *UsagePlugin) processRecord(ctx context.Context, record usage.Record) {
	userID, errUser := p.resolveUserID(ctx, record.APIKey)
	if errUser != nil {
		log.WithError(errUser).WithField("token_id", record.APIKey).Warn("accessportal: failed to resolve token owner for usage")
		return
	}

	detail := usage.EnsureTokenBreakdownForProvider(record.Detail, record.Provider, record.ExecutorType)
	tb := detail.TokenBreakdown
	requestedAt := record.RequestedAt
	if requestedAt.IsZero() {
		requestedAt = p.nowFunc()
	}
	requestedAt = requestedAt.UTC()
	localDate := requestedAt.In(p.loc).Format("2006-01-02")

	reqID := record.RequestID
	if reqID == "" {
		reqID = uuid.NewString()
	}

	event := UsageEvent{
		RequestID:                reqID,
		TraceID:                  record.TraceID,
		TokenID:                  record.APIKey,
		UserID:                   userID,
		Provider:                 record.Provider,
		ExecutorType:             record.ExecutorType,
		Model:                    record.Model,
		Alias:                    record.Alias,
		Stream:                   record.Stream,
		Failed:                   record.Failed,
		StatusCode:               record.Fail.StatusCode,
		InputTokens:              tb.Input.TotalTokens,
		UncachedInputTokens:      tb.Input.UncachedTokens,
		OutputTokens:             tb.Output.TotalTokens,
		NonReasoningOutputTokens: tb.Output.NonReasoningTokens,
		ReasoningTokens:          tb.Output.ReasoningTokens,
		CachedTokens:             tb.Input.CacheReadTokens + tb.Input.CacheWriteTokens,
		CacheReadTokens:          tb.Input.CacheReadTokens,
		CacheWriteTokens:         tb.Input.CacheWriteTokens,
		CacheCreationTokens:      detail.CacheCreationTokens,
		UnclassifiedTokens:       tb.UnclassifiedTokens,
		TotalTokens:              tb.TotalTokens,
		LatencyMs:                record.Latency.Milliseconds(),
		TTFTMs:                   record.TTFT.Milliseconds(),
		RequestedAt:              requestedAt,
		LocalDate:                localDate,
	}

	if _, errRecord := p.store.RecordUsage(ctx, event); errRecord != nil {
		log.WithError(errRecord).WithFields(log.Fields{
			"request_id": event.RequestID,
			"token_id":   event.TokenID,
		}).Warn("accessportal: failed to record usage event")
	}
}

func (p *UsagePlugin) resolveUserID(ctx context.Context, tokenID string) (string, error) {
	p.tokenUserMu.RLock()
	userID, ok := p.tokenUserCache[tokenID]
	p.tokenUserMu.RUnlock()
	if ok {
		return userID, nil
	}

	tok, errTok := p.store.GetTokenByID(ctx, tokenID)
	if errTok != nil {
		return "", errTok
	}

	p.tokenUserMu.Lock()
	p.tokenUserCache[tokenID] = tok.UserID
	p.tokenUserMu.Unlock()
	return tok.UserID, nil
}
