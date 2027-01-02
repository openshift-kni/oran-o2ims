/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package cmd

import (
	"github.com/spf13/cobra"

	"github.com/openshift-kni/oran-o2ims/internal/constants"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/servercmd"
)

var clusterRootCmd = servercmd.NewRootCommand(
	constants.ClusterServerCmd,
	"All things needed for the cluster server",
	"Cluster server",
)

func GetClusterRootCmd() *cobra.Command {
	return clusterRootCmd
}
