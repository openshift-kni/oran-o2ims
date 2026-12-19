/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/openshift-kni/oran-o2ims/internal/cmd/server"
	"github.com/openshift-kni/oran-o2ims/internal/constants"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/servercmd"
	"github.com/openshift-kni/oran-o2ims/internal/service/resources"
	"github.com/openshift-kni/oran-o2ims/internal/service/resources/api"
)

var config api.ResourceServerConfig

func init() {
	serveCmd, err := servercmd.NewServeCommand(servercmd.ServeOptions{
		ServiceName: "resource",
		Config:      &config.CommonServerConfig,
		Serve:       func() error { return resources.Serve(&config) },
		ExtraFlags:  setResourceServerFlags,
	})
	if err != nil {
		panic(fmt.Errorf("failed to build serve command: %w", err))
	}
	resourcesRootCmd.AddCommand(serveCmd)
}

// setResourceServerFlags registers the resource server's flags.
func setResourceServerFlags(cmd *cobra.Command) error {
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
	cmd.Flags().StringVar(
		&config.ExternalAddress,
		server.ExternalAddressFlagName,
		"",
		"URL used to access the O-Cloud Manager from outside of the cluster.",
	)
	cmd.Flags().StringVar(
		&config.GlobalCloudID,
		server.GlobalCloudIDFlagName,
		constants.DefaultOCloudID,
		"The global O-Cloud identifier.",
	)

	// The O-Cloud ID and External address arguments are mandatory while all other arguments are optional.  The Global
	// O-Cloud ID is special in that it is not strictly mandatory to start the server, but it is mandatory to enable
	// some API endpoints (e.g., subscriptions).
	requiredFlags := []string{server.CloudIDFlagName, server.ExternalAddressFlagName}
	for _, flag := range requiredFlags {
		if err := cmd.MarkFlagRequired(flag); err != nil {
			return fmt.Errorf("failed to mark required flag %s: %w", flag, err)
		}
	}
	return nil
}
