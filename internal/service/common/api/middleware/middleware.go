/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/google/uuid"
	oapimiddleware "github.com/oapi-codegen/nethttp-middleware"
	hwmgrcontroller "github.com/openshift-kni/oran-o2ims/internal/hardwaremanager/controller"
	"github.com/openshift-kni/oran-o2ims/internal/logging"
)

type Middleware = func(http.Handler) http.Handler

// ChainHandlers applies each middleware in order to the base router.
func ChainHandlers(base http.Handler, wrappers ...Middleware) http.Handler {
	h := base
	for _, wrap := range wrappers {
		h = wrap(h)
	}
	return h
}

type durationLogger struct {
	http.ResponseWriter
	statusCode int
}

func (d *durationLogger) WriteHeader(statusCode int) {
	d.statusCode = statusCode
	d.ResponseWriter.WriteHeader(statusCode)
}

// LogDuration log time taken to complete a request.
// TODO: This is just get started with middleware but should be replaced with something that's more suitable for production i.e OpenTelemetry
// https://github.com/open-telemetry/opentelemetry-go-contrib/blob/main/examples/prometheus/main.go
func LogDuration() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			startTime := time.Now()
			ctx := r.Context()
			ctx = logging.AppendCtx(ctx, slog.String("method", r.Method))
			ctx = logging.AppendCtx(ctx, slog.String("url", r.URL.Path))
			r = r.WithContext(ctx)

			d := durationLogger{
				ResponseWriter: w,
			}
			next.ServeHTTP(&d, r)
			slog.DebugContext(r.Context(), "Request completed", slog.Int("status", d.statusCode), slog.String("duration", time.Since(startTime).String()))
		})
	}
}

// UUIDValidator ensures a valid UUID in request bodies
type UUIDValidator struct{}

// Validate checks if a string is a valid UUID
func (v UUIDValidator) Validate(value string) error {
	if _, err := uuid.Parse(value); err != nil {
		return err // nolint: wrapcheck
	}
	return nil
}

// A request body must contain exactly one JSON value. Decode alone accepts
// streams and would let a handler act on just the first value.
func decodeJSONBody(body io.Reader, _ http.Header, _ *openapi3.SchemaRef, _ openapi3filter.EncodingFn) (any, error) {
	decoder := json.NewDecoder(body)
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, &openapi3filter.ParseError{Kind: openapi3filter.KindInvalidFormat, Cause: err}
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, &openapi3filter.ParseError{Kind: openapi3filter.KindInvalidFormat, Reason: "unexpected data after JSON value"}
	}
	return value, nil
}

// kin-openapi shares these registrations across all service routers.
var registerValidators = sync.OnceFunc(func() {
	openapi3filter.RegisterBodyDecoder("application/json", decodeJSONBody)
	openapi3filter.RegisterBodyDecoder("application/merge-patch+json", decodeJSONBody)
	openapi3.DefineStringFormatValidator("uuid", UUIDValidator{})
})

// OpenAPIValidation validates incoming requests against the service's OpenAPI specification.
func OpenAPIValidation(swagger *openapi3.T) Middleware {
	// Clear out the servers array in the swagger spec, that skips validating
	// that server names match. We don't know how this thing will be run.
	swagger.Servers = nil

	registerValidators()

	return oapimiddleware.OapiRequestValidatorWithOptions(swagger, &oapimiddleware.Options{
		Options: openapi3filter.Options{
			AuthenticationFunc: openapi3filter.NoopAuthenticationFunc, // No auth needed even when we have something in spec
		},
		ErrorHandlerWithOpts: getOranErrHandler(),
	})
}

// TrailingSlashStripper allow API calls with trailing "/"
func TrailingSlashStripper() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				r.URL.Path = strings.TrimSuffix(r.URL.Path, "/")
			}
			next.ServeHTTP(w, r)
		})
	}
}

// VersionHeader returns middleware that sets the Version response header on every
// response whose path belongs to the given API. apiBasePath is the versioned
// prefix (e.g. "/O2ims_infrastructureMonitoring/v2") and discoveryPath is the
// unversioned api_versions path. The middleware runs before TrailingSlashStripper,
// so the discovery path is matched with and without a trailing slash.
func VersionHeader(version, apiBasePath, discoveryPath string) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := r.URL.Path
			if p == discoveryPath || p == discoveryPath+"/" ||
				p == apiBasePath || strings.HasPrefix(p, apiBasePath+"/") {
				w.Header().Set("Version", version)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// ProblemDetails writes an error message using the appropriate header for an ORAN error response
func ProblemDetails(w http.ResponseWriter, body string, code int) {
	w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	w.WriteHeader(code)
	out, _ := json.Marshal(hwmgrcontroller.ProblemDetails{
		Detail: body,
		Status: code,
	})
	_, err := fmt.Fprintln(w, string(out))
	if err != nil {
		panic(err)
	}
}

// getOranErrHandler override default validation error to allow for O-RAN specific error
func getOranErrHandler() oapimiddleware.ErrorHandlerWithOpts {
	return func(_ context.Context, err error, w http.ResponseWriter, r *http.Request, opts oapimiddleware.ErrorHandlerOpts) {
		slog.WarnContext(r.Context(), "OpenAPI validation failed",
			slog.Any("error", err),
			slog.Int("status", opts.StatusCode),
		)
		ProblemDetails(w, err.Error(), opts.StatusCode)
	}
}

// GetOranReqErrFunc override default validation errors to allow for O-RAN specific struct
func GetOranReqErrFunc() func(w http.ResponseWriter, r *http.Request, err error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		slog.WarnContext(r.Context(), "OpenAPI request validation failed",
			slog.Any("error", err),
			slog.Int("status", http.StatusBadRequest),
		)
		msg := err.Error()
		if strings.HasPrefix(msg, "Invalid format for parameter ") {
			if idx := strings.Index(msg, ":"); idx != -1 {
				msg = msg[:idx]
			}
		}
		ProblemDetails(w, msg, http.StatusBadRequest)
	}
}

// GetOranRespErrFunc override default internal server error to allow for O-RAN specific struct
func GetOranRespErrFunc() func(w http.ResponseWriter, r *http.Request, err error) {
	return func(w http.ResponseWriter, r *http.Request, err error) {
		ProblemDetails(w, err.Error(), http.StatusInternalServerError)
	}
}
