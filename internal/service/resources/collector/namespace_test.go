/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package collector

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	. "github.com/onsi/gomega"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	metal3v1alpha1 "github.com/metal3-io/baremetal-operator/apis/metal3.io/v1alpha1"
	inventoryv1alpha1 "github.com/openshift-kni/oran-o2ims/api/inventory/v1alpha1"
	"github.com/openshift-kni/oran-o2ims/internal/service/common/async"
)

type scopedInventorySource interface {
	DataSource
	listWatch() *cache.ListWatch
	HandleAsyncEvent(context.Context, interface{}, async.AsyncEventType) (uuid.UUID, error)
}

func inventoryNamespaceCases() []struct {
	name      string
	prototype client.Object
	newSource func(client.WithWatch, string) (scopedInventorySource, error)
} {
	return []struct {
		name      string
		prototype client.Object
		newSource func(client.WithWatch, string) (scopedInventorySource, error)
	}{
		{"Location", &inventoryv1alpha1.Location{}, func(c client.WithWatch, namespace string) (scopedInventorySource, error) {
			return NewLocationDataSource(uuid.New(), c, namespace)
		}},
		{"OCloudSite", &inventoryv1alpha1.OCloudSite{}, func(c client.WithWatch, namespace string) (scopedInventorySource, error) {
			return NewOCloudSiteDataSource(uuid.New(), c, namespace)
		}},
		{"ResourcePool", &inventoryv1alpha1.ResourcePool{}, func(c client.WithWatch, namespace string) (scopedInventorySource, error) {
			return NewResourcePoolDataSource(uuid.New(), c, namespace)
		}},
	}
}

func TestInventoryListWatchUsesOperatorNamespace(t *testing.T) {
	for _, tc := range inventoryNamespaceCases() {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			const operatorNamespace = "custom-operator"
			local := tc.prototype.DeepCopyObject().(client.Object)
			local.SetName("same-name")
			local.SetNamespace(operatorNamespace)
			foreign := local.DeepCopyObject().(client.Object)
			foreign.SetNamespace("tenant")
			c := fake.NewClientBuilder().WithScheme(newTestScheme()).WithObjects(local, foreign).Build()
			source, err := tc.newSource(c, operatorNamespace)
			g.Expect(err).ToNot(HaveOccurred())
			listWatch := source.listWatch()
			ctx := context.Background()
			list, err := listWatch.ListWithContextFunc(ctx, metav1.ListOptions{})
			g.Expect(err).ToNot(HaveOccurred())
			objects, err := meta.ExtractList(list)
			g.Expect(err).ToNot(HaveOccurred())
			g.Expect(objects).To(HaveLen(1))
			g.Expect(objects[0].(client.Object).GetNamespace()).To(Equal(operatorNamespace))

			stream, err := listWatch.WatchFuncWithContext(ctx, metav1.ListOptions{})
			g.Expect(err).ToNot(HaveOccurred())
			t.Cleanup(stream.Stop)
			local = tc.prototype.DeepCopyObject().(client.Object)
			local.SetName("later")
			local.SetNamespace(operatorNamespace)
			foreign = local.DeepCopyObject().(client.Object)
			foreign.SetNamespace("tenant")

			for _, operation := range []struct {
				name  string
				apply func(client.Object) error
				event watch.EventType
			}{
				{"create", func(obj client.Object) error { return c.Create(ctx, obj) }, watch.Added},
				{"update", func(obj client.Object) error {
					obj.SetLabels(map[string]string{"changed": "true"})
					return c.Update(ctx, obj)
				}, watch.Modified},
				{"delete", func(obj client.Object) error { return c.Delete(ctx, obj) }, watch.Deleted},
			} {
				g.Expect(operation.apply(foreign)).To(Succeed())
				g.Expect(operation.apply(local)).To(Succeed())
				select {
				case event := <-stream.ResultChan():
					g.Expect(event.Type).To(Equal(operation.event), operation.name)
					g.Expect(event.Object.(client.Object).GetNamespace()).To(Equal(operatorNamespace), operation.name)
				case <-time.After(5 * time.Second):
					t.Fatalf("no operator namespace event after %s", operation.name)
				}
			}
		})
	}
}

func TestInventoryIgnoresEventsOutsideOperatorNamespace(t *testing.T) {
	for _, tc := range inventoryNamespaceCases() {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			c := fake.NewClientBuilder().WithScheme(newTestScheme()).Build()
			source, err := tc.newSource(c, "custom-operator")
			g.Expect(err).ToNot(HaveOccurred())
			events := make(chan *async.AsyncChangeEvent, 1)
			source.Init(uuid.New(), 0, events)
			foreign := tc.prototype.DeepCopyObject().(client.Object)
			foreign.SetName("same-name")
			foreign.SetNamespace("tenant")
			foreign.SetUID(types.UID(uuid.NewString()))
			// New, not-Ready objects must not be translated into deletions of
			// trusted records. Actual deletion events must also be ignored.
			for _, event := range []async.AsyncEventType{async.Updated, async.Deleted} {
				id, err := source.HandleAsyncEvent(context.Background(), foreign, event)
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(id).To(Equal(uuid.Nil))
				g.Expect(events).To(BeEmpty())
			}
		})
	}
}

func TestInventorySourcesRequireNamespace(t *testing.T) {
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).Build()
	for _, tc := range inventoryNamespaceCases() {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			_, err := tc.newSource(c, "")
			g.Expect(err).To(MatchError("namespace is required"))
			_, err = tc.newSource(nil, "custom-operator")
			g.Expect(err).To(MatchError("hubClient is required"))
		})
	}
	g := NewWithT(t)
	_, err := NewHardwareDataSource(c, "", uuid.New(), uuid.New())
	g.Expect(err).To(MatchError("namespace is required"))
}

func TestHardwareInventoryUsesOnlyOperatorResourcePools(t *testing.T) {
	g := NewWithT(t)
	const operatorNamespace = "custom-operator"
	pool := newTestResourcePool("same-pool")
	pool.Namespace = operatorNamespace
	foreign := pool.DeepCopy()
	foreign.Namespace = "tenant"
	foreign.UID = "22222222-2222-2222-2222-222222222222"
	foreignOnly := foreign.DeepCopy()
	foreignOnly.Name = "tenant-only"
	foreignOnly.UID = types.UID(uuid.NewString())
	bmh := newTestBMH("host", pool.Name, metal3v1alpha1.StateAvailable)
	hardware := newTestHardwareData(bmh.Name)
	c := fake.NewClientBuilder().WithScheme(newTestScheme()).WithObjects(pool, foreign, foreignOnly, bmh, hardware).Build()
	source, err := NewHardwareDataSource(c, operatorNamespace, uuid.New(), uuid.New())
	g.Expect(err).ToNot(HaveOccurred())
	ds := source.(*HardwareDataSource)
	pools, err := ds.getPoolNameToUID(context.Background())
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(pools).To(Equal(map[string]string{pool.Name: string(pool.UID)}))
	resources, err := ds.BuildResourcesForPool(context.Background(), pool.Name)
	g.Expect(err).ToNot(HaveOccurred())
	g.Expect(resources).To(HaveLen(1))
	g.Expect(resources[0].Resource.ResourcePoolID.String()).To(Equal(string(pool.UID)))
}
