/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package controllers

import (
	"context"
	"fmt"
	"log/slog"
	"testing"

	. "github.com/onsi/gomega"
	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	typederrors "github.com/openshift-kni/oran-o2ims/internal/typed-errors"
	"github.com/openshift-kni/oran-o2ims/test/fakeclient"
	siteconfig "github.com/stolostron/siteconfig/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	policiesv1 "open-cluster-management.io/governance-policy-propagator/api/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func TestProvisioningRequestRequiresTemplateNamespace(t *testing.T) {
	for _, name := range []string{"template", "~template", "templates~", "templates~other~template"} {
		t.Run(name, func(t *testing.T) {
			g := NewWithT(t)
			task := &provisioningRequestReconcilerTask{
				object: &provisioningv1alpha1.ProvisioningRequest{
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{TemplateName: name, TemplateVersion: "v1"},
				},
			}
			// No client is needed: malformed references must fail before any API access.
			err := task.validateProvisioningRequestCR(context.Background())
			g.Expect(err).To(HaveOccurred())
			g.Expect(typederrors.IsInputError(err)).To(BeTrue())
			g.Expect(err.Error()).To(ContainSubstring("spec.templateName must use the required namespace~name format"))
		})
	}
}

func TestClusterTemplateWatchMatchesNamespace(t *testing.T) {
	g := NewWithT(t)
	var objects []client.Object
	for name, reference := range map[string]string{
		"selected": "tenant-a~template", "other-tenant": "tenant-b~template", "invalid": "template",
	} {
		objects = append(objects, &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec:       provisioningv1alpha1.ProvisioningRequestSpec{TemplateName: reference, TemplateVersion: "v1"},
		})
	}
	objects = append(objects, &provisioningv1alpha1.ProvisioningRequest{
		ObjectMeta: metav1.ObjectMeta{Name: "other-version"},
		Spec:       provisioningv1alpha1.ProvisioningRequestSpec{TemplateName: "tenant-a~template", TemplateVersion: "v2"},
	})
	r := &ProvisioningRequestReconciler{Client: fakeclient.GetFakeClientFromObjects(objects...), Logger: slog.Default()}
	ct := &provisioningv1alpha1.ClusterTemplate{ObjectMeta: metav1.ObjectMeta{Name: "template.v1", Namespace: "tenant-a"}}
	g.Expect(r.enqueueProvisioningRequestForClusterTemplate(context.Background(), ct)).To(Equal(
		[]reconcile.Request{{NamespacedName: types.NamespacedName{Name: "selected"}}}))
}

func TestPolicyWatchUsesTemplateNamespace(t *testing.T) {
	for _, tc := range []struct {
		name, reference, policy string
		want                    []reconcile.Request
	}{
		{name: "selected namespace", reference: "tenant-a~template", policy: "ztp-tenant-a.policy",
			want: []reconcile.Request{{NamespacedName: types.NamespacedName{Name: "request"}}}},
		{name: "different namespace", reference: "tenant-a~template", policy: "ztp-tenant-b.policy"},
		{name: "malformed reference", reference: "template", policy: "ztp-tenant-a.policy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{Name: "request"},
				Spec:       provisioningv1alpha1.ProvisioningRequestSpec{TemplateName: tc.reference, TemplateVersion: "v1"},
			}
			ci := &siteconfig.ClusterInstance{ObjectMeta: metav1.ObjectMeta{
				Name: "cluster", Namespace: "cluster",
				Labels: map[string]string{provisioningv1alpha1.ProvisioningRequestNameLabel: pr.Name},
			}}
			c := interceptor.NewClient(fakeclient.GetFakeClientFromObjects(pr, ci), interceptor.Funcs{
				List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
					t.Error("policy mapping must not list ClusterTemplates")
					return fmt.Errorf("unexpected list")
				},
			})
			r := &ProvisioningRequestReconciler{Client: c, Logger: slog.Default()}
			policy := &policiesv1.Policy{ObjectMeta: metav1.ObjectMeta{Name: tc.policy, Namespace: ci.Namespace}}
			g.Expect(r.enqueueProvisioningRequestForPolicy(context.Background(), policy)).To(Equal(tc.want))
		})
	}
}
