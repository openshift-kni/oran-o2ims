/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package alarms

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/openshift-kni/oran-o2ims/internal/constants"
	ctlrutils "github.com/openshift-kni/oran-o2ims/internal/controllers/utils"
	"github.com/openshift-kni/oran-o2ims/internal/service/alarms/api"
	"github.com/openshift-kni/oran-o2ims/internal/service/alarms/api/generated"
	"github.com/openshift-kni/oran-o2ims/internal/service/alarms/internal/alertmanager"
	"github.com/openshift-kni/oran-o2ims/internal/service/alarms/internal/db/repo"
	"github.com/openshift-kni/oran-o2ims/internal/service/alarms/internal/infrastructure"
	"github.com/openshift-kni/oran-o2ims/internal/service/alarms/internal/listener"
	"github.com/openshift-kni/oran-o2ims/internal/service/alarms/internal/notifier_provider"
	"github.com/openshift-kni/oran-o2ims/internal/service/alarms/internal/serviceconfig"
	common "github.com/openshift-kni/oran-o2ims/internal/service/common/api"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/api/middleware"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/clients/k8s"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/db"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/notifier"
	commonserver "github.com/openshift-kni/oran-o2ims/internal/service/common/server"
)

// Alarm server config values
const (
	username = "alarms"
	database = "alarms"
)

func wrapAlarmHandler(inner http.Handler) http.Handler {
	return commonserver.WrapHandler(inner, api.CurrentVersion, constants.O2IMSMonitoringBaseURL, constants.O2IMSMonitoringAPIPath)
}

// Serve start alarms server
func Serve(config *api.AlarmsServerConfig) error {
	swagger, err := generated.GetSwagger()
	if err != nil {
		return fmt.Errorf("failed to get swagger: %w", err)
	}

	var (
		pool          *pgxpool.Pool
		alarmServer   *api.AlarmsServer
		strictHandler generated.ServerInterface
	)

	err = commonserver.Serve(commonserver.Config{
		ServiceName:   "alarms-server",
		Swagger:       swagger,
		Version:       api.CurrentVersion,
		BaseURL:       constants.O2IMSMonitoringBaseURL,
		APIPath:       constants.O2IMSMonitoringAPIPath,
		Common:        &config.CommonServerConfig,
		RecoverPanics: true,
		Setup: func(ctx context.Context) error {
			password, exists := os.LookupEnv(ctlrutils.AlarmsPasswordEnvName)
			if !exists {
				return fmt.Errorf("missing %s environment variable", ctlrutils.AlarmsPasswordEnvName)
			}

			var err error
			pool, err = db.NewPgxPool(ctx, db.GetPgConfig(username, password, database))
			if err != nil {
				return fmt.Errorf("failed to connected to DB: %w", err)
			}
			alarmRepository := &repo.AlarmsRepository{Db: pool}

			// Create a Kubernetes clientset for audience-scoped token requests
			restConfig, err := rest.InClusterConfig()
			if err != nil {
				return fmt.Errorf("failed to get in-cluster config: %w", err)
			}
			clientset, err := kubernetes.NewForConfig(restConfig)
			if err != nil {
				return fmt.Errorf("failed to create kubernetes clientset: %w", err)
			}

			infrastructureClients, err := infrastructure.Init(ctx, clientset)
			if err != nil {
				return fmt.Errorf("error setting up and collecting objects from infrastructure servers: %w", err)
			}

			var globalCloudID uuid.UUID
			if config.GlobalCloudID != constants.DefaultOCloudID {
				globalCloudID, err = uuid.Parse(config.GlobalCloudID)
				if err != nil {
					return fmt.Errorf("failed to parse global cloud id: %w", err)
				}
			}

			alarmServer = &api.AlarmsServer{
				Config:           config,
				GlobalCloudID:    globalCloudID,
				AlarmsRepository: alarmRepository,
				Infrastructure:   infrastructureClients,
			}

			oauthConfig, err := config.CommonServerConfig.CreateOAuthConfig(ctx)
			if err != nil {
				return fmt.Errorf("failed to create oauth client configuration for alarms subscribers: %w", err)
			}

			newNotifier := notifier.NewNotifier(
				notifier_provider.NewSubscriptionStorageProvider(alarmRepository),
				notifier_provider.NewNotificationStorageProvider(alarmRepository, globalCloudID),
				notifier.NewClientFactory(oauthConfig),
			)
			alarmServer.SubscriptionEventHandler = newNotifier

			// Start the notifier and the outbox listener before anything can write
			// alarm events (cleanup, initial alert sync), so the LISTEN is in place
			// and no pg_notify is lost to the 15-minute catch-up loop.
			alarmServer.Wg.Add(1)
			go func() {
				defer alarmServer.Wg.Done()
				slog.InfoContext(ctx, "Starting alarms subs notifier")
				if err := newNotifier.Run(ctx); err != nil {
					slog.ErrorContext(ctx, "notifier error", slog.Any("error", err))
				}
			}()

			alarmServer.Wg.Add(1)
			go func() {
				defer alarmServer.Wg.Done()
				listener.ListenForAlarmsPgChannels(ctx, pool, newNotifier, globalCloudID)
				slog.InfoContext(ctx, "Done listening to alarms pg channels")
			}()

			if err := ConfigAlarmServerCleanup(ctx, alarmServer); err != nil {
				return fmt.Errorf("failed to configure and start alarms events cleanup: %w", err)
			}

			// Configure webhook and init DB with CaaS alerts using AM right before the server starts listening.
			if err := startAlertmanager(ctx, alarmServer, clientset); err != nil {
				return fmt.Errorf("failed to start alertmanager: %w", err)
			}

			strictHandler = generated.NewStrictHandlerWithOptions(alarmServer, nil,
				generated.StrictHTTPServerOptions{
					RequestErrorHandlerFunc:  middleware.GetOranReqErrFunc(),
					ResponseErrorHandlerFunc: middleware.GetOranRespErrFunc(),
				},
			)
			return nil
		},
		Teardown: func() {
			if pool == nil {
				return
			}
			// If there's a panic during server init, pool.Close() may deadlock; wait with a timeout.
			closeComplete := make(chan struct{})
			go func() {
				pool.Close()
				close(closeComplete)
			}()
			select {
			case <-closeComplete:
				slog.Info("Closed DB connection")
			case <-time.After(5 * time.Second):
				slog.Warn("DB connection close timed out")
			}
		},
		Shutdown: func(srv *http.Server) error {
			return gracefulShutdownWithTasks(srv, alarmServer)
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
		return fmt.Errorf("alarms server: %w", err)
	}
	return nil
}

// gracefulShutdownWithTasks Server may have background tasks running when SIGTERM is received. Let them continue.
func gracefulShutdownWithTasks(srv *http.Server, alarmsServer *api.AlarmsServer) error {
	done := make(chan struct{})
	go func() {
		alarmsServer.Wg.Wait()
		close(done)
	}()

	serverErr := common.GracefulShutdown(srv)

	slog.Info("Waiting for alarms server background tasks to finish")
	select {
	case <-done:
		slog.Info("Successfully finished all alarms server background tasks")
		return serverErr //nolint:wrapcheck
	case <-time.After(29 * time.Second): // TODO: Set timeout to match terminationGracePeriodSeconds (default 30s) minus buffer for remaining defers
		if serverErr != nil {
			return fmt.Errorf("shutdown failed and tasks timed out: %w", serverErr)
		}
		return fmt.Errorf("alarms server background tasks timed out")
	}
}

// ConfigAlarmServerCleanup configures and launches the in-process cleanup of
// resolved alarm events. The cleanup runs the retention DELETE directly against
// the database pool the server already holds, replacing the previous Kubernetes
// CronJob so the alarms-server ServiceAccount no longer needs to create CronJobs
// (ORAN-O2IMS-2026-008).
func ConfigAlarmServerCleanup(ctx context.Context, alarmServer *api.AlarmsServer) error {
	// Ensure the Alarm Service Configuration (which holds the retention period)
	// exists in the database.
	serviceConfig, err := alarmServer.AlarmsRepository.CreateServiceConfiguration(ctx, api.DefaultRetentionPeriod)
	if err != nil {
		return fmt.Errorf("failed to create alarm service configuration: %w", err)
	}
	slog.InfoContext(ctx, "Alarm Service configuration created/found", slog.Int("retentionPeriod", serviceConfig.RetentionPeriod), slog.Any("extensions", serviceConfig.Extensions))

	// Run the cleanup in-process against the existing DB pool.
	alarmServer.ServiceConfig = serviceconfig.Config{Repository: alarmServer.AlarmsRepository}

	alarmServer.Wg.Add(1)
	go func() {
		defer alarmServer.Wg.Done()
		alarmServer.ServiceConfig.Start(ctx, serviceconfig.CleanupInterval)
	}()
	slog.InfoContext(ctx, "Successfully started in-process alarms events cleanup")

	return nil
}

// Init everything needed to start using ACM's alertmanager
// Collect the full set of alerts with API, start a background sync and finally open up webhook
func startAlertmanager(ctx context.Context, alarmServer *api.AlarmsServer, clientset kubernetes.Interface) error {
	hubclient, err := k8s.NewClientForHub()
	if err != nil {
		return fmt.Errorf("failed to create k8s client: %w", err)
	}

	// Run the first sync - running it outside also makes sure connectivity is good before server starts listening
	c := alertmanager.NewAlertmanagerClient(hubclient, alarmServer.AlarmsRepository, alarmServer.Infrastructure, clientset, "", "")
	slog.InfoContext(ctx, "Running initial alert sync")
	if err := c.SyncAlerts(ctx); err != nil {
		return fmt.Errorf("failed to run initial alert sync: %w", err)
	}

	// Start alert sync scheduler with a go routine
	alarmServer.Wg.Add(1)
	go func() {
		defer alarmServer.Wg.Done()
		if err := c.RunAlertSyncScheduler(ctx, 1*time.Hour); err != nil {
			if !errors.Is(err, context.Canceled) {
				slog.ErrorContext(ctx, "failed to run alert sync scheduler", slog.Any("error", err))
			}
		}
	}()

	// Configure webhook by programmatically merging with the existing config
	if err := alertmanager.Setup(ctx); err != nil {
		return fmt.Errorf("error configuring alert manager: %w", err)
	}

	slog.InfoContext(ctx, "Successfully did the first sync and configured alertmanager")
	return nil
}
