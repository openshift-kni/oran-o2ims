/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package collector

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	inventoryv1alpha1 "github.com/openshift-kni/oran-o2ims/api/inventory/v1alpha1"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/async"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/db"
	"github.com/openshift-kni/oran-o2ims/internal/service/resources/db/models"
)

const oCloudSiteReflectorName = "ocloudsite-reflector"

// OCloudSiteDataSource defines a data source that watches OCloudSite CRs from Kubernetes
// and publishes changes via async events.
type OCloudSiteDataSource struct {
	dataSourceID      uuid.UUID
	cloudID           uuid.UUID
	hubClient         client.WithWatch
	namespace         string
	generationID      atomic.Int32
	AsyncChangeEvents chan<- *async.AsyncChangeEvent
}

// NewOCloudSiteDataSource creates a new instance of an OCloudSiteDataSource.
func NewOCloudSiteDataSource(cloudID uuid.UUID, hubClient client.WithWatch, namespace string) (*OCloudSiteDataSource, error) {
	if hubClient == nil {
		return nil, fmt.Errorf("hubClient is required")
	}
	if namespace == "" {
		return nil, fmt.Errorf("namespace is required")
	}

	return &OCloudSiteDataSource{
		cloudID:   cloudID,
		hubClient: hubClient,
		namespace: namespace,
	}, nil
}

// Name returns the name of this data source
func (d *OCloudSiteDataSource) Name() string {
	return "OCloudSite"
}

// GetID returns the data source ID for this data source
func (d *OCloudSiteDataSource) GetID() uuid.UUID {
	return d.dataSourceID
}

// Init initializes the data source with its configuration data
func (d *OCloudSiteDataSource) Init(dataSourceID uuid.UUID, generationID int, asyncEventChannel chan<- *async.AsyncChangeEvent) {
	d.dataSourceID = dataSourceID
	d.generationID.Store(int32(generationID)) //nolint:gosec // generationID is a small counter, overflow impossible
	d.AsyncChangeEvents = asyncEventChannel
}

// SetGenerationID sets the current generation id for this data source
func (d *OCloudSiteDataSource) SetGenerationID(value int) {
	d.generationID.Store(int32(value)) //nolint:gosec // generationID is a small counter, overflow impossible
}

// GetGenerationID retrieves the current generation id for this data source
func (d *OCloudSiteDataSource) GetGenerationID() int {
	return int(d.generationID.Load())
}

// IncrGenerationID increments the current generation id for this data source
func (d *OCloudSiteDataSource) IncrGenerationID() int {
	return int(d.generationID.Add(1))
}

// Watch starts a watcher for OCloudSite CRs.
// The watch is dispatched to a go routine. If the context is canceled, the watcher is stopped.
func (d *OCloudSiteDataSource) Watch(ctx context.Context) error {
	// Create a channel to signal stop events to the Reflector
	stopCh := make(chan struct{})
	go func() {
		<-ctx.Done()
		slog.InfoContext(ctx, "context canceled; stopping ocloudsite reflector")
		close(stopCh)
	}()

	// Create a Reflector to watch OCloudSite objects
	lister := d.listWatch()

	// Start the Reflector
	store := async.NewReflectorStore(&inventoryv1alpha1.OCloudSite{})
	reflector := cache.NewNamedReflector(oCloudSiteReflectorName, lister, &inventoryv1alpha1.OCloudSite{}, store, time.Duration(0))
	slog.InfoContext(ctx, "starting ocloudsite reflector")
	go reflector.Run(stopCh)

	// Start monitoring the store to process incoming events
	slog.InfoContext(ctx, "starting to receive from ocloudsite reflector store")
	go store.Receive(ctx, d)

	return nil
}

func (d *OCloudSiteDataSource) listWatch() *cache.ListWatch {
	return &cache.ListWatch{
		ListWithContextFunc: func(ctx context.Context, options metav1.ListOptions) (runtime.Object, error) {
			var oCloudSiteList inventoryv1alpha1.OCloudSiteList
			err := d.hubClient.List(ctx, &oCloudSiteList, &client.ListOptions{Namespace: d.namespace, Raw: &options})
			if err != nil {
				return nil, fmt.Errorf("error listing ocloudsites: %w", err)
			}
			return &oCloudSiteList, nil
		},
		WatchFuncWithContext: func(ctx context.Context, options metav1.ListOptions) (watch.Interface, error) {
			var oCloudSiteList inventoryv1alpha1.OCloudSiteList
			w, err := d.hubClient.Watch(ctx, &oCloudSiteList, &client.ListOptions{Namespace: d.namespace, Raw: &options})
			if err != nil {
				return nil, fmt.Errorf("error watching ocloudsites: %w", err)
			}
			return w, nil
		},
		DisableChunking: false,
	}
}

// HandleAsyncEvent handles an add/update/delete event received from the Reflector.
func (d *OCloudSiteDataSource) HandleAsyncEvent(ctx context.Context, obj interface{}, eventType async.AsyncEventType) (uuid.UUID, error) {
	slog.DebugContext(ctx, "handleAsyncEvent received for ocloudsite", slog.String("type", eventType.String()), slog.String("object", fmt.Sprintf("%T", obj)))

	switch value := obj.(type) {
	case *inventoryv1alpha1.OCloudSite:
		return d.handleOCloudSiteWatchEvent(ctx, value, eventType)
	default:
		slog.WarnContext(ctx, "Unknown object type in OCloudSiteDataSource", slog.String("type", fmt.Sprintf("%T", obj)))
		return uuid.Nil, fmt.Errorf("unknown type: %T", obj)
	}
}

// HandleSyncComplete handles the end of a sync operation by sending an event to the Collector.
func (d *OCloudSiteDataSource) HandleSyncComplete(ctx context.Context, objectType runtime.Object, keys []uuid.UUID) error {
	var object db.Model
	switch objectType.(type) {
	case *inventoryv1alpha1.OCloudSite:
		object = models.OCloudSite{}
	default:
		slog.WarnContext(ctx, "Unknown object type in HandleSyncComplete", slog.String("type", fmt.Sprintf("%T", objectType)))
		return nil
	}

	select {
	case <-ctx.Done():
		slog.InfoContext(ctx, "context cancelled while writing ocloudsite sync complete event; aborting")
		return fmt.Errorf("context cancelled; aborting")
	case d.AsyncChangeEvents <- &async.AsyncChangeEvent{
		DataSourceID: d.dataSourceID,
		EventType:    async.SyncComplete,
		Object:       object,
		Keys:         keys}:
		return nil
	}
}

// handleOCloudSiteWatchEvent handles an async event received for an OCloudSite CR
func (d *OCloudSiteDataSource) handleOCloudSiteWatchEvent(ctx context.Context, site *inventoryv1alpha1.OCloudSite, eventType async.AsyncEventType) (uuid.UUID, error) {
	if site.Namespace != d.namespace {
		slog.DebugContext(ctx, "Ignoring OCloudSite outside the operator namespace", slog.String("namespace", site.Namespace))
		return uuid.Nil, nil
	}

	slog.DebugContext(ctx, "handleOCloudSiteWatchEvent received", slog.String("name", site.Name), slog.String("type", eventType.String()))

	// If CR is not ready (e.g., validation failed, parent missing), treat as deletion
	// from API perspective. This ensures stale data is removed when CRs become invalid.
	if eventType != async.Deleted && !inventoryv1alpha1.IsResourceReady(site.Status.Conditions) {
		slog.DebugContext(ctx, "OCloudSite not ready, treating as deletion",
			slog.String("name", site.Name),
			slog.String("reason", inventoryv1alpha1.GetReadyReason(site.Status.Conditions)))
		eventType = async.Deleted
	}

	record, err := d.ConvertOCloudSiteToModel(site)
	if err != nil {
		return uuid.Nil, fmt.Errorf("failed to convert OCloudSite CR to model: %w", err)
	}

	select {
	case <-ctx.Done():
		slog.InfoContext(ctx, "context cancelled while writing to async event channel; aborting")
		return uuid.Nil, fmt.Errorf("context cancelled; aborting")
	case d.AsyncChangeEvents <- &async.AsyncChangeEvent{
		DataSourceID: d.dataSourceID,
		EventType:    eventType,
		Object:       record}:
		return record.OCloudSiteID, nil
	}
}

// ConvertOCloudSiteToModel converts an OCloudSite CR to a database model.
// GlobalLocationID uses spec.globalLocationName (string, references parent Location's name).
func (d *OCloudSiteDataSource) ConvertOCloudSiteToModel(site *inventoryv1alpha1.OCloudSite) (models.OCloudSite, error) {
	// Use metadata.uid as the oCloudSiteId (UUID)
	oCloudSiteID, err := uuid.Parse(string(site.UID))
	if err != nil {
		return models.OCloudSite{}, fmt.Errorf("failed to parse OCloudSite UID %q: %w", site.UID, err)
	}

	var extensions map[string]interface{}
	if site.Spec.Extensions != nil {
		extensions = make(map[string]interface{})
		for k, v := range site.Spec.Extensions {
			extensions[k] = v
		}
	}

	return models.OCloudSite{
		OCloudSiteID:     oCloudSiteID,
		GlobalLocationID: site.Spec.GlobalLocationName, // Parent Location
		Name:             site.Name,
		Description:      site.Spec.Description,
		Extensions:       extensions,
		DataSourceID:     d.dataSourceID,
		GenerationID:     int(d.generationID.Load()),
	}, nil
}
