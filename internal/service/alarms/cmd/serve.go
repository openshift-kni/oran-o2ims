/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package cmd

import (
	"github.com/spf13/cobra"

	"github.com/openshift-kni/oran-o2ims/internal/cmd/server"
	"github.com/openshift-kni/oran-o2ims/internal/constants"
	"github.com/openshift-kni/oran-o2ims/internal/service/alarms"
	"github.com/openshift-kni/oran-o2ims/internal/service/alarms/api"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/servercmd"
)

var config api.AlarmsServerConfig

func init() {
	serveCmd, err := servercmd.NewServeCommand(servercmd.ServeOptions{
		ServiceName: "alarms",
		Config:      &config.CommonServerConfig,
		Serve:       func() error { return alarms.Serve(&config) },
		ExtraFlags: func(cmd *cobra.Command) error {
			cmd.Flags().StringVar(
				&config.GlobalCloudID,
				server.GlobalCloudIDFlagName,
				constants.DefaultOCloudID,
				"The global O-Cloud identifier.",
			)
			return nil
		},
	})
	if err != nil {
		panic(err)
	}
	AlarmRootCmd.AddCommand(serveCmd)
}
