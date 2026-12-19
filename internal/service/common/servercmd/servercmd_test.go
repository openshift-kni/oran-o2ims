/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package servercmd_test

import (
	"context"
	"errors"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/openshift-kni/oran-o2ims/internal/service/common/servercmd"
	svcutils "github.com/openshift-kni/oran-o2ims/internal/service/common/utils"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("NewRootCommand", func() {
	It("builds a root command with the given use and short text", func() {
		cmd := servercmd.NewRootCommand("test-server", "All things test", "Test server")
		Expect(cmd.Use).To(Equal("test-server"))
		Expect(cmd.Short).To(Equal("All things test"))
		Expect(cmd.PersistentPreRun).ToNot(BeNil())
		Expect(cmd.Run).ToNot(BeNil())
	})

	It("installs a debug-level default logger before a sub-command runs", func() {
		previous := slog.Default()
		DeferCleanup(func() { slog.SetDefault(previous) })

		cmd := servercmd.NewRootCommand("test-server", "All things test", "Test server")
		cmd.PersistentPreRun(cmd, nil)
		Expect(slog.Default().Enabled(context.Background(), slog.LevelDebug)).To(BeTrue())
	})
})

var _ = Describe("NewServeCommand", func() {
	var cfg svcutils.CommonServerConfig

	BeforeEach(func() {
		cfg = svcutils.CommonServerConfig{}
	})

	It("registers the common server flags and names the service", func() {
		cmd, err := servercmd.NewServeCommand(servercmd.ServeOptions{
			ServiceName: "test",
			Config:      &cfg,
			Serve:       func() error { return nil },
		})
		Expect(err).ToNot(HaveOccurred())
		Expect(cmd.Use).To(Equal("serve"))
		Expect(cmd.Short).To(Equal("Start test server"))
		Expect(cmd.Flags().Lookup(svcutils.ListenerFlagName)).ToNot(BeNil())
		Expect(cmd.Flags().Lookup(svcutils.AudienceFlagName)).ToNot(BeNil())
	})

	It("registers service-specific flags bound to the caller's config", func() {
		var extra string
		cmd, err := servercmd.NewServeCommand(servercmd.ServeOptions{
			ServiceName: "test",
			Config:      &cfg,
			Serve:       func() error { return nil },
			ExtraFlags: func(c *cobra.Command) error {
				c.Flags().StringVar(&extra, "extra-flag", "default", "an extra flag")
				return nil
			},
		})
		Expect(err).ToNot(HaveOccurred())
		Expect(cmd.Flags().Set("extra-flag", "value")).To(Succeed())
		Expect(extra).To(Equal("value"))
		Expect(cmd.Flags().Set(svcutils.ListenerFlagName, "127.0.0.1:9999")).To(Succeed())
		Expect(cfg.Listener.Address).To(Equal("127.0.0.1:9999"))
	})

	It("returns the ExtraFlags error", func() {
		cmd, err := servercmd.NewServeCommand(servercmd.ServeOptions{
			ServiceName: "test",
			Config:      &cfg,
			Serve:       func() error { return nil },
			ExtraFlags:  func(*cobra.Command) error { return errors.New("boom") },
		})
		Expect(err).To(MatchError("boom"))
		Expect(cmd).To(BeNil())
	})
})
