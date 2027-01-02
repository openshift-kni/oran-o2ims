/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

// Package servercmd builds the cobra commands shared by every O-Cloud Manager
// service, so each service keeps only its flags and its Serve entry point.
package servercmd

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/spf13/cobra"

	"github.com/openshift-kni/oran-o2ims/internal/logging"
)

// NewRootCommand builds a service's root command. logLabel names the service in
// the logger message, for example "Alarm server".
func NewRootCommand(use, short, logLabel string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		PersistentPreRun: func(_ *cobra.Command, _ []string) {
			configureDebugLogger(logLabel)
		},
		Run: func(_ *cobra.Command, _ []string) {
			fmt.Println("Nothing to do. Use sub-commands instead.")
		},
	}
}

// configureDebugLogger installs the debug-level logger used before a
// sub-command takes over.
func configureDebugLogger(logLabel string) {
	baseHandler := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level:     slog.LevelDebug,
		AddSource: true,
	})
	l := slog.New(logging.NewContextHandler(baseHandler, slog.LevelDebug))
	slog.SetDefault(l)
	slog.Info(logLabel + " global logger configured")
}
