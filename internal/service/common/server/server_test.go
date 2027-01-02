/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package server_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/openshift-kni/oran-o2ims/internal/service/common/api/middleware"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/metrics"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/server"
	svcutils "github.com/openshift-kni/oran-o2ims/internal/service/common/utils"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// generatedMiddlewareFunc mirrors the MiddlewareFunc type oapi-codegen emits in
// each service's generated package.
type generatedMiddlewareFunc func(http.Handler) http.Handler

var _ = Describe("Serve config validation", func() {
	validConfig := func() server.Config {
		return server.Config{
			ServiceName: "test-server",
			Swagger:     &openapi3.T{},
			Common:      &svcutils.CommonServerConfig{},
			Register:    func(*http.ServeMux, []middleware.Middleware) {},
		}
	}

	DescribeTable("rejects a config with a missing required field",
		func(mutate func(*server.Config), want string) {
			cfg := validConfig()
			mutate(&cfg)
			err := server.Serve(cfg)
			Expect(err).To(MatchError(ContainSubstring(want)))
		},
		Entry("service name", func(c *server.Config) { c.ServiceName = "" }, "missing ServiceName"),
		Entry("swagger", func(c *server.Config) { c.Swagger = nil }, "missing Swagger"),
		Entry("common config", func(c *server.Config) { c.Common = nil }, "missing Common config"),
		Entry("register function", func(c *server.Config) { c.Register = nil }, "missing Register function"),
	)
})

var _ = Describe("WrapHandler", func() {
	const (
		version = "1.2.3"
		baseURL = "/O2ims_test/v1"
		apiPath = "/O2ims_test"
	)

	var (
		gotPath string
		handler http.Handler
	)

	BeforeEach(func() {
		gotPath = ""
		inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotPath = r.URL.Path
			w.WriteHeader(http.StatusOK)
		})
		handler = server.WrapHandler(inner, version, baseURL, apiPath)
	})

	serve := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}

	It("sets the Version header on API paths", func() {
		Expect(serve(baseURL + "/things").Header().Get("Version")).To(Equal(version))
	})

	It("sets the Version header on the api_versions discovery path, with or without a trailing slash", func() {
		Expect(serve(apiPath + "/api_versions").Header().Get("Version")).To(Equal(version))
		Expect(serve(apiPath + "/api_versions/").Header().Get("Version")).To(Equal(version))
	})

	It("does not set the Version header outside the API", func() {
		Expect(serve("/metrics").Header().Get("Version")).To(BeEmpty())
	})

	It("strips a trailing slash before the inner handler runs", func() {
		serve(baseURL + "/things/")
		Expect(gotPath).To(Equal(baseURL + "/things"))
	})
})

var _ = Describe("HandlerFuncs", func() {
	It("converts every middleware and keeps their order", func() {
		var calls []string
		tag := func(name string) middleware.Middleware {
			return func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls = append(calls, name)
					next.ServeHTTP(w, r)
				})
			}
		}

		out := server.HandlerFuncs[generatedMiddlewareFunc]([]middleware.Middleware{tag("a"), tag("b"), tag("c")})
		Expect(out).To(HaveLen(3))

		var h http.Handler = http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
		for i := len(out) - 1; i >= 0; i-- {
			h = out[i](h)
		}
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		Expect(calls).To(Equal([]string{"a", "b", "c"}))
	})

	It("returns an empty slice for no middlewares", func() {
		Expect(server.HandlerFuncs[generatedMiddlewareFunc](nil)).To(BeEmpty())
	})
})

// minimalSwagger returns the smallest OpenAPI document that passes Serve's
// validation.
func minimalSwagger() *openapi3.T {
	return &openapi3.T{
		OpenAPI: "3.0.3",
		Info:    &openapi3.Info{Title: "test", Version: "1.0.0"},
		Paths:   openapi3.NewPaths(),
	}
}

var _ = Describe("Serve lifecycle before the listener starts", func() {
	var (
		cfg           server.Config
		setupCalls    int
		teardownCalls int
		setupCtx      context.Context
		ctxErrAtTear  error
	)

	BeforeEach(func() {
		// Force rest.InClusterConfig to fail even when the tests run in a pod,
		// so Serve stops deterministically at the authenticator.
		GinkgoT().Setenv("KUBERNETES_SERVICE_HOST", "")

		setupCalls, teardownCalls = 0, 0
		setupCtx, ctxErrAtTear = nil, nil
		cfg = server.Config{
			ServiceName: "test-server",
			Swagger:     minimalSwagger(),
			Common:      &svcutils.CommonServerConfig{},
			Register:    func(*http.ServeMux, []middleware.Middleware) {},
			Setup: func(ctx context.Context) error {
				setupCalls++
				setupCtx = ctx
				return nil
			},
			Teardown: func() {
				teardownCalls++
				if setupCtx != nil {
					ctxErrAtTear = setupCtx.Err()
				}
			},
		}
	})

	It("rejects an invalid OpenAPI document before running Setup", func() {
		cfg.Swagger = &openapi3.T{}
		Expect(server.Serve(cfg)).To(MatchError(ContainSubstring("failed validate swagger")))
		Expect(setupCalls).To(BeZero())
		Expect(teardownCalls).To(BeZero())
	})

	It("runs Teardown with a cancelled context when Setup fails", func() {
		setupErr := errors.New("boom")
		cfg.Setup = func(ctx context.Context) error {
			setupCalls++
			setupCtx = ctx
			return setupErr
		}
		Expect(server.Serve(cfg)).To(MatchError(setupErr))
		Expect(setupCalls).To(Equal(1))
		Expect(teardownCalls).To(Equal(1))
		Expect(ctxErrAtTear).To(MatchError(context.Canceled))
	})

	It("runs Teardown when startup fails after Setup succeeds", func() {
		err := server.Serve(cfg)
		Expect(err).To(MatchError(ContainSubstring("error setting up authenticator middleware")))
		Expect(setupCalls).To(Equal(1))
		Expect(teardownCalls).To(Equal(1))
		Expect(ctxErrAtTear).To(MatchError(context.Canceled))
	})

	It("adds the OpenAPI and metrics audience exemptions to the configured ones", func() {
		cfg.Common.AudienceExemptPaths = []string{"/custom"}
		Expect(server.Serve(cfg)).To(HaveOccurred())
		Expect(cfg.Common.AudienceExemptPaths).To(ConsistOf("/custom", metrics.MetricsPath))
	})

	It("recovers a panic and still runs Teardown when RecoverPanics is set", func() {
		cfg.RecoverPanics = true
		cfg.Setup = func(context.Context) error { panic("setup exploded") }
		Expect(func() { _ = server.Serve(cfg) }).ToNot(Panic())
		Expect(teardownCalls).To(Equal(1))
	})

	It("propagates a panic, after running Teardown, when RecoverPanics is not set", func() {
		cfg.Setup = func(context.Context) error { panic("setup exploded") }
		Expect(func() { _ = server.Serve(cfg) }).To(PanicWith("setup exploded"))
		Expect(teardownCalls).To(Equal(1))
	})
})

// testServer returns an unstarted server; shutting it down is a no-op drain.
func testServer() *http.Server {
	return &http.Server{ReadHeaderTimeout: time.Second}
}

var _ = Describe("Shutdown hook selection", func() {
	It("uses the configured Shutdown hook when set", func() {
		called := false
		fn := server.ShutdownFunc(server.Config{Shutdown: func(*http.Server) error {
			called = true
			return nil
		}})
		Expect(fn(testServer())).To(Succeed())
		Expect(called).To(BeTrue())
	})

	It("falls back to the default graceful drain when no hook is set", func() {
		Expect(server.ShutdownFunc(server.Config{})).ToNot(BeNil())
		Expect(server.ShutdownFunc(server.Config{})(testServer())).To(Succeed())
	})

	It("cancels background work before running the hook on error exits, and swallows the hook error", func(sctx SpecContext) {
		ctx, cancel := context.WithCancel(sctx)
		var ctxErrInHook error
		Expect(func() {
			server.StopOnError(ctx, cancel, testServer(), func(*http.Server) error {
				ctxErrInHook = ctx.Err()
				return errors.New("drain failed")
			})
		}).ToNot(Panic())
		Expect(ctxErrInHook).To(MatchError(context.Canceled))
	})
})

var _ = Describe("RunTasks", func() {
	It("returns the first task error wrapped with the task name", func() {
		taskErr := errors.New("collector down")
		ctx, cancel := context.WithCancel(context.Background())
		DeferCleanup(cancel)

		err := server.RunTasks(ctx, map[string]func(context.Context) error{
			"collector": func(context.Context) error { return taskErr },
			"notifier": func(ctx context.Context) error {
				<-ctx.Done()
				return nil
			},
		})
		Expect(err).To(MatchError(taskErr))
		Expect(err).To(MatchError(ContainSubstring("collector: ")))
	})

	It("returns nil once the context is cancelled", func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- server.RunTasks(ctx, map[string]func(context.Context) error{
				"notifier": func(ctx context.Context) error {
					<-ctx.Done()
					return nil
				},
			})
		}()
		cancel()
		Eventually(done).Should(Receive(BeNil()))
	})

	It("returns nil on cancellation for tasks that end without error", func() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		Expect(server.RunTasks(ctx, map[string]func(context.Context) error{
			"listener": func(context.Context) error { return nil },
		})).To(Succeed())
	})
})
