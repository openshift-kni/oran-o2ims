/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package cmd

import (
	"github.com/openshift-kni/oran-o2ims/internal/service/artifacts"
	"github.com/openshift-kni/oran-o2ims/internal/service/artifacts/api"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/servercmd"
)

var config api.ArtifactsServerConfig

func init() {
	serveCmd, err := servercmd.NewServeCommand(servercmd.ServeOptions{
		ServiceName: "artifacts",
		Config:      &config.CommonServerConfig,
		Serve:       func() error { return artifacts.Serve(&config) },
	})
	if err != nil {
		panic(err)
	}
	artifactsRootCmd.AddCommand(serveCmd)
}
