/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package cluster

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
	"github.com/openshift-kni/oran-o2ims/internal/service/cluster/api"
	"github.com/openshift-kni/oran-o2ims/internal/service/cluster/api/generated"
	"github.com/openshift-kni/oran-o2ims/internal/service/cluster/collector"
	"github.com/openshift-kni/oran-o2ims/internal/service/cluster/db/repo"
	svcclusterutils "github.com/openshift-kni/oran-o2ims/internal/service/cluster/utils"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/api/middleware"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/db"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/notifier"
	repo2 "github.com/openshift-kni/oran-o2ims/internal/service/common/repo"
	commonserver "github.com/openshift-kni/oran-o2ims/internal/service/common/server"
)

// Cluster server config values
const (
	username = "clusters"
	database = "clusters"
)

// Serve start cluster server
func Serve(config *api.ClusterServerConfig) error {
	swagger, err := generated.GetSwagger()
	if err != nil {
		return fmt.Errorf("failed to get swagger: %w", err)
	}

	var (
		pool             *pgxpool.Pool
		clusterNotifier  *notifier.Notifier
		clusterCollector *collector.Collector
		strictHandler    generated.ServerInterface
	)

	err = commonserver.Serve(commonserver.Config{
		ServiceName: "cluster-server",
		Swagger:     swagger,
		Version:     svcclusterutils.CurrentVersion,
		BaseURL:     constants.O2IMSClusterBaseURL,
		APIPath:     constants.O2IMSClusterAPIPath,
		Common:      &config.CommonServerConfig,
		Setup: func(ctx context.Context) error {
			password, exists := os.LookupEnv(ctlrutils.ClustersPasswordEnvName)
			if !exists {
				return fmt.Errorf("missing %s environment variable", ctlrutils.ClustersPasswordEnvName)
			}

			var err error
			pool, err = db.NewPgxPool(ctx, db.GetPgConfig(username, password, database))
			if err != nil {
				return fmt.Errorf("failed to connected to DB: %w", err)
			}

			commonRepository := &repo2.CommonRepository{Db: pool}
			repository := &repo.ClusterRepository{CommonRepository: *commonRepository}

			cloudID, err := uuid.Parse(config.CloudID)
			if err != nil {
				return fmt.Errorf("failed to parse cloud NotificationID '%s': %w", config.CloudID, err)
			}

			oauthConfig, err := config.CommonServerConfig.CreateOAuthConfig(ctx)
			if err != nil {
				return fmt.Errorf("failed to create oauth client configuration: %w", err)
			}

			k8sDataSource, err := collector.NewK8SDataSource(cloudID, config.Extensions)
			if err != nil {
				return fmt.Errorf("failed to create Kubernetes data source: %w", err)
			}
			alarmsDataSource, err := collector.NewAlarmsDataSource()
			if err != nil {
				return fmt.Errorf("failed to create Alarms data source: %w", err)
			}

			notificationsProvider := repo2.NewNotificationStorageProvider(commonRepository)
			subscriptionsProvider := repo2.NewSubscriptionStorageProvider(commonRepository, collector.NewNotificationTransformer())
			clientFactory := notifier.NewClientFactory(oauthConfig)
			clusterNotifier = notifier.NewNotifier(subscriptionsProvider, notificationsProvider, clientFactory)

			clusterCollector = collector.NewCollector(pool, repository, clusterNotifier,
				[]collector.DataSource{k8sDataSource, alarmsDataSource})

			server := api.ClusterServer{
				Config:                   config,
				Repo:                     repository,
				SubscriptionEventHandler: clusterNotifier,
			}
			server.InitAlarmDictCache()

			strictHandler = generated.NewStrictHandlerWithOptions(&server, nil,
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
				"cluster notifier":  clusterNotifier.Run,
				"cluster collector": clusterCollector.Run,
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
		return fmt.Errorf("cluster server: %w", err)
	}
	return nil
}
