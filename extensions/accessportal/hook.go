package accessportal

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/api"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
	sdkaccess "github.com/router-for-me/CLIProxyAPI/v8/sdk/access"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
	log "github.com/sirupsen/logrus"
)

const (
	bootstrapInitTimeout   = 30 * time.Second
	usageDrainCloseTimeout = 10 * time.Second
)

// Bootstrap starts the access portal, registers its auth provider and usage plugin, and appends its
// routes to serverOptions. The returned cleanup is never nil when the error is nil.
//
// Invalid configuration is an error so the server does not start with weaker authentication than intended.
// A database outage is not: config API keys keep working while portal tokens are rejected with 503.
func Bootstrap(ctx context.Context, cfg *config.Config, serverOptions *[]api.ServerOption) (func(), error) {
	var cfgTrustedProxies []string
	if cfg != nil {
		cfgTrustedProxies = cfg.TrustedProxies
	}
	apCfg, errCfg := LoadConfigFromEnv(cfgTrustedProxies)
	if errCfg != nil {
		return nil, errCfg
	}
	if !apCfg.Enabled {
		log.Info("access-portal disabled: ACCESS_PORTAL_DSN is not set")
		return func() {}, nil
	}

	initCtx, cancelInit := context.WithTimeout(ctx, bootstrapInitTimeout)
	defer cancelInit()

	pgStore, errStore := NewPostgresStore(initCtx, apCfg.DSN, apCfg.Schema, apCfg.DefaultRegistrationMode, apCfg.DefaultMaxTokens, apCfg.DefaultDailyLimit)
	if errStore != nil {
		return nil, errStore
	}
	closeStore := func() {
		if errClose := pgStore.Close(); errClose != nil {
			log.WithError(errClose).Warn("access-portal: failed to close postgres store")
		}
	}

	limiter := NewRateLimiter(nil)
	svc, errSvc := NewService(pgStore, apCfg, limiter, nil)
	if errSvc != nil {
		closeStore()
		return nil, errSvc
	}
	portalHTTP, errHTTP := NewPortalHTTP(svc, nil)
	if errHTTP != nil {
		closeStore()
		return nil, errHTTP
	}

	errInit := pgStore.EnsureSchema(initCtx)
	if errInit == nil {
		errInit = svc.BootstrapAdmin(initCtx)
	}
	if errors.Is(errInit, ErrInvalidInput) {
		closeStore()
		return nil, fmt.Errorf("create initial admin: %w", errInit)
	}
	if errInit != nil {
		closeStore()
		log.WithError(errInit).Error("access-portal: database unavailable; portal tokens are rejected until restart")
		sdkaccess.RegisterProvider(ProviderIdentifier, &failClosedProvider{})
		return func() { sdkaccess.UnregisterProvider(ProviderIdentifier) }, nil
	}

	usagePlugin := NewUsagePlugin(pgStore, apCfg.Location, false, nil)
	sdkaccess.RegisterProvider(ProviderIdentifier, NewProvider(pgStore, svc.TrustedProxies(), limiter, apCfg.Location, nil))
	usage.RegisterNamedPlugin(ProviderIdentifier, usagePlugin)

	// Engine configurators run before the server installs its middleware, so portal passwords and
	// session cookies never reach the proxy request logger.
	*serverOptions = append(*serverOptions, api.WithEngineConfigurator(func(engine *gin.Engine) {
		portalHTTP.RegisterRoutes(engine)
	}))

	log.WithFields(log.Fields{
		"schema":   apCfg.Schema,
		"timezone": apCfg.Timezone,
	}).Info("access-portal enabled at /access")

	return func() {
		sdkaccess.UnregisterProvider(ProviderIdentifier)

		drainCtx, cancelDrain := context.WithTimeout(context.Background(), usageDrainCloseTimeout)
		defer cancelDrain()
		if errClosePlugin := usagePlugin.Close(drainCtx); errClosePlugin != nil {
			log.WithError(errClosePlugin).Warn("access-portal: failed to drain usage plugin")
		}
		closeStore()
	}, nil
}

type failClosedProvider struct{}

func (p *failClosedProvider) Identifier() string {
	return ProviderIdentifier
}

func (p *failClosedProvider) Authenticate(_ context.Context, r *http.Request) (*sdkaccess.Result, *sdkaccess.AuthError) {
	if r != nil {
		candidates, hasAny := extractCredentialCandidates(r)
		if hasAny {
			for _, cand := range candidates {
				if strings.HasPrefix(cand.value, TokenPrefix) {
					return nil, sdkaccess.NewDeniedError("Access Portal is temporarily unavailable", http.StatusServiceUnavailable)
				}
			}
		}
	}
	if len(sdkaccess.RegisteredProviders()) <= 1 {
		return nil, sdkaccess.NewDeniedError("Access Portal is temporarily unavailable", http.StatusServiceUnavailable)
	}
	return nil, sdkaccess.NewNotHandledError()
}
