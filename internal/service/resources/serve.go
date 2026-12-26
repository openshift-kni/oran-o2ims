/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package resources

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/openshift-kni/oran-o2ims/internal/constants"
	ctlrutils "github.com/openshift-kni/oran-o2ims/internal/controllers/utils"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/api/middleware"
	k8sclient "github.com/openshift-kni/oran-o2ims/internal/service/common/clients/k8s"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/db"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/notifier"
	repo2 "github.com/openshift-kni/oran-o2ims/internal/service/common/repo"
	commonserver "github.com/openshift-kni/oran-o2ims/internal/service/common/server"
	"github.com/openshift-kni/oran-o2ims/internal/service/resources/api"
	"github.com/openshift-kni/oran-o2ims/internal/service/resources/api/generated"
	"github.com/openshift-kni/oran-o2ims/internal/service/resources/collector"
	"github.com/openshift-kni/oran-o2ims/internal/service/resources/db/repo"
	"github.com/openshift-kni/oran-o2ims/internal/service/resources/listener"
	svcresourceutils "github.com/openshift-kni/oran-o2ims/internal/service/resources/utils"
)

// Resource server config values
const (
	username = "resources"
	database = "resources"
)

// Serve start resource server
func Serve(config *api.ResourceServerConfig) error {
	swagger, err := generated.GetSwagger()
	if err != nil {
		return fmt.Errorf("failed to get swagger: %w", err)
	}

	var (
		pool              *pgxpool.Pool
		repository        *repo.ResourcesRepository
		resourceNotifier  *notifier.Notifier
		resourceCollector *collector.Collector
		resourceServer    *api.ResourceServer
		strictHandler     generated.ServerInterface
	)

	err = commonserver.Serve(commonserver.Config{
		ServiceName: "resource-server",
		Swagger:     swagger,
		Version:     svcresourceutils.CurrentInventoryVersion,
		BaseURL:     constants.O2IMSInventoryBaseURL,
		APIPath:     constants.O2IMSInventoryAPIPath,
		Common:      &config.CommonServerConfig,
		Setup: func(ctx context.Context) error {
			password, exists := os.LookupEnv(ctlrutils.ResourcesPasswordEnvName)
			if !exists {
				return fmt.Errorf("missing %s environment variable", ctlrutils.ResourcesPasswordEnvName)
			}

			var err error
			pool, err = db.NewPgxPool(ctx, db.GetPgConfig(username, password, database))
			if err != nil {
				return fmt.Errorf("failed to connected to DB: %w", err)
			}

			commonRepository := &repo2.CommonRepository{Db: pool}
			repository = &repo.ResourcesRepository{CommonRepository: *commonRepository}

			var globalCloudID uuid.UUID
			if config.GlobalCloudID != constants.DefaultOCloudID {
				value, err := uuid.Parse(config.GlobalCloudID)
				if err != nil {
					return fmt.Errorf("failed to parse global cloud NotificationID '%s': %w", config.GlobalCloudID, err)
				}
				globalCloudID = value
			}

			cloudID, err := uuid.Parse(config.CloudID)
			if err != nil {
				return fmt.Errorf("failed to parse cloud NotificationID '%s': %w", config.CloudID, err)
			}

			oauthConfig, err := config.CommonServerConfig.CreateOAuthConfig(ctx)
			if err != nil {
				return fmt.Errorf("failed to create oauth client configuration: %w", err)
			}

			k8sDataSource, err := collector.NewK8SDataSource(cloudID, globalCloudID)
			if err != nil {
				return fmt.Errorf("failed to create K8S data source: %w", err)
			}

			notificationsProvider := repo2.NewNotificationStorageProvider(commonRepository)
			subscriptionsProvider := repo2.NewSubscriptionStorageProvider(commonRepository, collector.NewNotificationTransformer())
			clientFactory := notifier.NewClientFactory(oauthConfig)
			resourceNotifier = notifier.NewNotifier(subscriptionsProvider, notificationsProvider, clientFactory)

			hubClient, err := k8sclient.NewClientForHub()
			if err != nil {
				return fmt.Errorf("failed to create hub client: %w", err)
			}

			// Create data sources for the operator namespace.
			operatorNamespace := ctlrutils.GetEnvOrDefault(constants.DefaultNamespaceEnvName, constants.DefaultNamespace)
			hardwareDS, err := collector.NewHardwareDataSource(hubClient, operatorNamespace, cloudID, globalCloudID)
			if err != nil {
				return fmt.Errorf("failed to create hardware data source: %w", err)
			}
			locationDS, err := collector.NewLocationDataSource(cloudID, hubClient, operatorNamespace)
			if err != nil {
				return fmt.Errorf("failed to create location data source: %w", err)
			}
			oCloudSiteDS, err := collector.NewOCloudSiteDataSource(cloudID, hubClient, operatorNamespace)
			if err != nil {
				return fmt.Errorf("failed to create ocloud site data source: %w", err)
			}
			resourcePoolDS, err := collector.NewResourcePoolDataSource(cloudID, hubClient, operatorNamespace)
			if err != nil {
				return fmt.Errorf("failed to create resource pool data source: %w", err)
			}

			resourceCollector = collector.NewCollector(pool, repository, resourceNotifier,
				[]collector.DataSource{k8sDataSource, hardwareDS, locationDS, oCloudSiteDS, resourcePoolDS})

			resourceServer = &api.ResourceServer{
				Config: config,
				Repo:   repository,
				Info: generated.OCloudInfo{
					Description:   "OpenShift O-Cloud Manager",
					GlobalCloudId: globalCloudID,
					Name:          "OpenShift O-Cloud Manager",
					OCloudId:      cloudID,
					ServiceUri:    config.ExternalAddress,
					Extensions:    map[string]interface{}{}, // Mandatory per O-RAN v11 spec
				},
				SubscriptionEventHandler: resourceNotifier,
			}
			resourceServer.InitAlarmDictCache()

			strictHandler = generated.NewStrictHandlerWithOptions(resourceServer, nil,
				generated.StrictHTTPServerOptions{
					RequestErrorHandlerFunc:  middleware.GetOranReqErrFunc(),
					ResponseErrorHandlerFunc: middleware.GetOranRespErrFunc(),
				},
			)
			return nil
		},
		Teardown: func() {
			if pool != nil {
				slog.Info("Closing DB connection")
				pool.Close()
			}
		},
		Background: func(ctx context.Context) error {
			return commonserver.RunTasks(ctx, map[string]func(context.Context) error{
				"resource notifier":  resourceNotifier.Run,
				"resource collector": resourceCollector.Run,
				"resource pg listener": func(ctx context.Context) error {
					listener.ListenForResourcePgChannels(ctx, pool, repository, resourceServer.InvalidateAlarmDictCache)
					slog.InfoContext(ctx, "PostgreSQL listener stopped")
					return nil
				},
			})
		},
		Register: func(baseRouter *http.ServeMux, mws []middleware.Middleware) {
			generated.HandlerWithOptions(strictHandler, generated.StdHTTPServerOptions{
				BaseRouter:       baseRouter,
				Middlewares:      commonserver.HandlerFuncs[generated.MiddlewareFunc](mws),
				ErrorHandlerFunc: middleware.GetOranReqErrFunc(),
			})
		},
	})
	if err != nil {
		return fmt.Errorf("resource server: %w", err)
	}
	return nil
}
