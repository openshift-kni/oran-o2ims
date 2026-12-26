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

var artifactsRootCmd = servercmd.NewRootCommand(
	constants.ArtifactsServerCmd,
	"All things needed for the artifacts server",
	"Artifacts server",
)

func GetArtifactsRootCmd() *cobra.Command {
	return artifactsRootCmd
}
