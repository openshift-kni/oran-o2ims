/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package servercmd

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/spf13/cobra"
	"k8s.io/klog/v2"

	"github.com/openshift-kni/oran-o2ims/internal/logging"
	svcutils "github.com/openshift-kni/oran-o2ims/internal/service/common/utils"
)

// ServeOptions configures the shared serve command.
type ServeOptions struct {
	// ServiceName names the service in help text and error messages.
	ServiceName string
	// Config is the service config's embedded common server config.
	Config *svcutils.CommonServerConfig
	// Serve starts the server.
	Serve func() error
	// ExtraFlags registers service-specific flags. Optional.
	ExtraFlags func(cmd *cobra.Command) error
}

// NewServeCommand builds the serve subcommand shared by every service. It
// configures structured logging, loads and validates the common configuration,
// then calls Serve.
func NewServeCommand(opts ServeOptions) (*cobra.Command, error) {
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start " + opts.ServiceName + " server",
		Run: func(_ *cobra.Command, _ []string) {
			configureServiceLogger()

			if err := opts.Config.LoadFromEnv(); err != nil {
				slog.Error("failed to load environment variables", slog.Any("error", err))
				os.Exit(1)
			}
			if err := opts.Config.Validate(); err != nil {
				slog.Error("failed to validate common server configuration", slog.Any("error", err))
				os.Exit(1)
			}
			if err := opts.Serve(); err != nil {
				slog.Error("failed to start "+opts.ServiceName+" server", slog.Any("error", err))
				os.Exit(1)
			}
		},
	}

	if err := svcutils.SetCommonServerFlags(cmd, opts.Config); err != nil {
		return nil, fmt.Errorf("could not set common server flags: %w", err)
	}
	if opts.ExtraFlags != nil {
		if err := opts.ExtraFlags(cmd); err != nil {
			return nil, err
		}
	}
	return cmd, nil
}

// configureServiceLogger installs the info-level logger a running service uses.
func configureServiceLogger() {
	baseHandler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	})
	logger := slog.New(logging.NewContextHandler(baseHandler, slog.LevelInfo))
	slog.SetDefault(logger)
	klog.SetSlogLogger(logger)
}
