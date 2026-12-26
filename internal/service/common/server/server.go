/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

// Package server runs the HTTPS bootstrap shared by every O-Cloud Manager
// service: OpenAPI validation, authentication/authorization, metrics,
// response filtering, TLS, and graceful shutdown. Each service supplies its
// generated handler registration and any service-specific setup.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	common "github.com/openshift-kni/oran-o2ims/internal/service/common/api"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/api/middleware"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/auth"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/metrics"
	svcutils "github.com/openshift-kni/oran-o2ims/internal/service/common/utils"

	ctlrutils "github.com/openshift-kni/oran-o2ims/internal/controllers/utils"
)

// Server timeouts shared by every service.
const (
	readTimeout  = 5 * time.Second
	writeTimeout = 10 * time.Second
	idleTimeout  = 120 * time.Second
)

// Config describes one service's server. Only ServiceName, Swagger,
// Version/BaseURL/APIPath, Common and Register are required.
type Config struct {
	// ServiceName is the OAuth service name used for authorization, for
	// example "artifacts-server".
	ServiceName string
	// Swagger is the service's OpenAPI document.
	Swagger *openapi3.T
	// Version, BaseURL and APIPath drive the version response header.
	Version string
	BaseURL string
	APIPath string
	// Common is the service config's embedded common server config.
	Common *svcutils.CommonServerConfig
	// Register installs the service's generated handlers on baseRouter using
	// the given middlewares.
	Register func(baseRouter *http.ServeMux, middlewares []middleware.Middleware)
	// Setup runs before the listener starts. Optional.
	Setup func(ctx context.Context) error
	// Background starts long-running work and must return when ctx is
	// cancelled. A non-nil error is surfaced as a startup failure. Optional.
	Background func(ctx context.Context) error
	// Teardown runs on every return path once Setup has been called, even if
	// Setup failed part-way, so it must tolerate partially initialized state.
	// Optional.
	Teardown func()
	// Shutdown, when set, replaces the default graceful shutdown so a service
	// can drain its own background tasks first. Optional.
	Shutdown func(srv *http.Server) error
	// RecoverPanics logs a panic stack instead of crashing. Optional.
	RecoverPanics bool
}

// Serve validates the OpenAPI document, builds the shared middleware stack, and
// runs the HTTPS server until a shutdown signal or a listener error.
func Serve(cfg Config) error {
	if err := cfg.validate(); err != nil {
		return err
	}

	auth.ServiceName = cfg.ServiceName
	slog.Info("Starting " + cfg.ServiceName)

	if err := cfg.Swagger.Validate(context.Background(),
		openapi3.EnableSchemaDefaultsValidation(), // Validate default values
		openapi3.EnableSchemaFormatValidation(),   // Validate standard formats
		openapi3.EnableSchemaPatternValidation(),  // Validate regex patterns
		openapi3.EnableExamplesValidation(),       // Validate examples
		openapi3.ProhibitExtensionsWithRef(),      // Prevent x- extension fields
	); err != nil {
		return fmt.Errorf("failed validate swagger: %w", err)
	}

	shutdown := make(chan os.Signal, 1)
	signal.Notify(shutdown, os.Interrupt, syscall.SIGTERM)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go func() {
		sig := <-shutdown
		slog.InfoContext(ctx, "Shutdown signal received", slog.Any("signal", sig))
		cancel()
	}()

	if cfg.RecoverPanics {
		defer func() {
			if r := recover(); r != nil {
				slog.ErrorContext(ctx, "something went wrong", slog.String("stacktrace", string(debug.Stack())))
			}
		}()
	}

	if cfg.Teardown != nil {
		defer func() {
			cancel() // stop background work before releasing its resources
			cfg.Teardown()
		}()
	}
	if cfg.Setup != nil {
		if err := cfg.Setup(ctx); err != nil {
			return err
		}
	}

	filterAdapter, err := middleware.NewFilterAdapterFromSwagger(slog.Default(), cfg.Swagger)
	if err != nil {
		return fmt.Errorf("error creating filter filterAdapter: %w", err)
	}

	// Exempt /metrics and any x-allow-default-audience paths from
	// audience-scoped token validation so Prometheus can scrape with its
	// default-audience SA token and default-audience callers still work.
	exempt := append(auth.GetAudienceExemptPaths(cfg.Swagger), cfg.Common.AudienceExemptPaths...)
	exempt = append(exempt, metrics.MetricsPath)
	cfg.Common.AudienceExemptPaths = exempt

	authn, err := auth.GetAuthenticator(ctx, cfg.Common)
	if err != nil {
		return fmt.Errorf("error setting up authenticator middleware: %w", err)
	}
	authz, err := auth.GetAuthorizer()
	if err != nil {
		return fmt.Errorf("error setting up authorizer middleware: %w", err)
	}

	baseRouter := http.NewServeMux()
	metrics.RegisterMetricsHandler(baseRouter, authn, authz)
	cfg.Register(baseRouter, []middleware.Middleware{
		middleware.OpenAPIValidation(cfg.Swagger),
		middleware.ResponseFilter(filterAdapter),
		authz,
		authn,
		middleware.LogDuration(),
	})

	handler := WrapHandler(baseRouter, cfg.Version, cfg.BaseURL, cfg.APIPath)

	serverTLSConfig, err := ctlrutils.GetServerTLSConfig(ctx, cfg.Common.TLS.CertFile, cfg.Common.TLS.KeyFile)
	if err != nil {
		return fmt.Errorf("failed to get server TLS config: %w", err)
	}

	srv := &http.Server{
		Handler:      handler,
		Addr:         cfg.Common.Listener.Address,
		TLSConfig:    serverTLSConfig,
		ReadTimeout:  readTimeout,
		WriteTimeout: writeTimeout,
		IdleTimeout:  idleTimeout,
		ErrorLog: slog.NewLogLogger(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
			AddSource: true,
		}), slog.LevelError),
	}

	backgroundErrors := make(chan error, 1)
	if cfg.Background != nil {
		go func() {
			if err := cfg.Background(ctx); err != nil {
				backgroundErrors <- err
			}
		}()
	}

	serverErrors := make(chan error, 1)
	go func() {
		slog.InfoContext(ctx, fmt.Sprintf("Listening on %s", srv.Addr))
		// Cert/Key files aren't needed here since they've been added to the tls.Config above.
		if err := srv.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErrors <- err
		}
	}()

	shutdownFn := cfg.shutdownFunc()
	select {
	case err := <-serverErrors:
		stopOnError(ctx, cancel, srv, shutdownFn)
		return fmt.Errorf("error starting server: %w", err)
	case err := <-backgroundErrors:
		stopOnError(ctx, cancel, srv, shutdownFn)
		return fmt.Errorf("background task failed: %w", err)
	case <-ctx.Done():
		slog.InfoContext(ctx, "Shutting down server")
		if err := shutdownFn(srv); err != nil {
			return fmt.Errorf("error shutting down server: %w", err)
		}
	}

	return nil
}

// shutdownFunc returns the configured Shutdown hook, or the default graceful
// HTTP drain when none is set.
func (cfg Config) shutdownFunc() func(*http.Server) error {
	if cfg.Shutdown != nil {
		return cfg.Shutdown
	}
	return common.GracefulShutdown
}

// stopOnError cancels background work and runs the shutdown hook before Serve
// returns an error, so a failing collector or listener does not cut off
// in-flight requests, and services that track their tasks (alarms) wait for
// them before Teardown releases shared resources. The shutdown error is only
// logged so Serve still returns the original error.
func stopOnError(ctx context.Context, cancel context.CancelFunc, srv *http.Server, shutdownFn func(*http.Server) error) {
	cancel()
	if err := shutdownFn(srv); err != nil {
		slog.ErrorContext(ctx, "error shutting down server", slog.Any("error", err))
	}
}

func (cfg Config) validate() error {
	switch {
	case cfg.ServiceName == "":
		return errors.New("server: missing ServiceName")
	case cfg.Swagger == nil:
		return errors.New("server: missing Swagger")
	case cfg.Common == nil:
		return errors.New("server: missing Common config")
	case cfg.Register == nil:
		return errors.New("server: missing Register function")
	}
	return nil
}

// WrapHandler applies the shared outer middleware chain: the JSON error
// responder, trailing-slash stripping, and the version response header.
func WrapHandler(inner http.Handler, version, baseURL, apiPath string) http.Handler {
	return middleware.ChainHandlers(inner,
		middleware.ErrorJsonifier(),
		middleware.TrailingSlashStripper(),
		middleware.VersionHeader(version, baseURL, apiPath+"/api_versions"),
	)
}

// RunTasks runs each named task in its own goroutine for use as a Config
// Background hook. It returns the first task error, wrapped with the task name,
// or nil once ctx is cancelled.
func RunTasks(ctx context.Context, tasks map[string]func(context.Context) error) error {
	errs := make(chan error, len(tasks))
	for name, task := range tasks {
		go func() {
			slog.InfoContext(ctx, "Starting background task", slog.String("task", name))
			if err := task(ctx); err != nil {
				errs <- fmt.Errorf("%s: %w", name, err)
			}
		}()
	}
	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
		return nil
	}
}

// HandlerFuncs converts the shared middleware chain to a generated package's
// MiddlewareFunc slice.
func HandlerFuncs[T ~func(http.Handler) http.Handler](mws []middleware.Middleware) []T {
	out := make([]T, len(mws))
	for i, m := range mws {
		out[i] = m
	}
	return out
}
