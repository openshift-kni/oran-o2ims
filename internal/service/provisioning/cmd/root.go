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

var provisioningRootCmd = servercmd.NewRootCommand(
	constants.ProvisioningServerCmd,
	"All things needed for the provisioning server",
	"Provisioning server",
)

func GetProvisioningRootCmd() *cobra.Command {
	return provisioningRootCmd
}
