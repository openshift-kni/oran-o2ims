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

// AlarmRootCmd represents the root command for working alarms server
var AlarmRootCmd = servercmd.NewRootCommand(
	constants.AlarmsServerCmd,
	"All things needed for alarms server",
	"Alarm server",
)

func GetAlarmRootCmd() *cobra.Command {
	return AlarmRootCmd
}
