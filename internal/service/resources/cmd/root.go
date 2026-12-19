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

var resourcesRootCmd = servercmd.NewRootCommand(
	constants.ResourceServerCmd,
	"All things needed for the resource server",
	"Resource server",
)

func GetResourcesRootCmd() *cobra.Command {
	return resourcesRootCmd
}
