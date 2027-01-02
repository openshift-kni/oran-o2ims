/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/openshift-kni/oran-o2ims/internal/cmd/server"
	"github.com/openshift-kni/oran-o2ims/internal/service/cluster"
	"github.com/openshift-kni/oran-o2ims/internal/service/cluster/api"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/servercmd"
)

var config api.ClusterServerConfig

func init() {
	serveCmd, err := servercmd.NewServeCommand(servercmd.ServeOptions{
		ServiceName: "cluster",
		Config:      &config.CommonServerConfig,
		Serve:       func() error { return cluster.Serve(&config) },
		ExtraFlags: func(cmd *cobra.Command) error {
			cmd.Flags().StringVar(
				&config.CloudID,
				server.CloudIDFlagName,
				"",
				"The local O-Cloud identifier.",
			)
			cmd.Flags().StringArrayVar(
				&config.Extensions,
				server.ExtensionsFlagName,
				[]string{},
				"Extensions to add to resources and resource pools.",
			)
			return nil
		},
	})
	if err != nil {
		panic(fmt.Errorf("failed to build serve command: %w", err))
	}
	clusterRootCmd.AddCommand(serveCmd)
}
