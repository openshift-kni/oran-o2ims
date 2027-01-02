/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package provisioning

import (
	"fmt"
	"net/http"

	"github.com/openshift-kni/oran-o2ims/internal/constants"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/api/middleware"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/clients/k8s"
	commonserver "github.com/openshift-kni/oran-o2ims/internal/service/common/server"
	"github.com/openshift-kni/oran-o2ims/internal/service/provisioning/api"
	"github.com/openshift-kni/oran-o2ims/internal/service/provisioning/api/generated"
)

// Serve start provisioning server
func Serve(config *api.ProvisioningServerConfig) error {
	swagger, err := generated.GetSwagger()
	if err != nil {
		return fmt.Errorf("failed to get swagger: %w", err)
	}

	// Get client for hub
	hubClient, err := k8s.NewClientForHub()
	if err != nil {
		return fmt.Errorf("error creating client for hub: %w", err)
	}

	server := api.ProvisioningServer{
		HubClient: hubClient,
	}
	strictHandler := generated.NewStrictHandlerWithOptions(&server, nil,
		generated.StrictHTTPServerOptions{
			RequestErrorHandlerFunc:  middleware.GetOranReqErrFunc(),
			ResponseErrorHandlerFunc: middleware.GetOranRespErrFunc(),
		},
	)

	err = commonserver.Serve(commonserver.Config{
		ServiceName: "provisioning-server",
		Swagger:     swagger,
		Version:     api.CurrentVersion,
		BaseURL:     constants.O2IMSProvisioningBaseURL,
		APIPath:     constants.O2IMSProvisioningAPIPath,
		Common:      &config.CommonServerConfig,
		Register: func(baseRouter *http.ServeMux, mws []middleware.Middleware) {
			generated.HandlerWithOptions(strictHandler, generated.StdHTTPServerOptions{
				BaseRouter:       baseRouter,
				Middlewares:      commonserver.HandlerFuncs[generated.MiddlewareFunc](mws),
				ErrorHandlerFunc: middleware.GetOranReqErrFunc(),
			})
		},
	})
	if err != nil {
		return fmt.Errorf("provisioning server: %w", err)
	}
	return nil
}
