/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package cmd

import (
	"github.com/openshift-kni/oran-o2ims/internal/service/common/servercmd"
	"github.com/openshift-kni/oran-o2ims/internal/service/provisioning"
	"github.com/openshift-kni/oran-o2ims/internal/service/provisioning/api"
)

var config api.ProvisioningServerConfig

func init() {
	serveCmd, err := servercmd.NewServeCommand(servercmd.ServeOptions{
		ServiceName: "provisioning",
		Config:      &config.CommonServerConfig,
		Serve:       func() error { return provisioning.Serve(&config) },
	})
	if err != nil {
		panic(err)
	}
	provisioningRootCmd.AddCommand(serveCmd)
}
