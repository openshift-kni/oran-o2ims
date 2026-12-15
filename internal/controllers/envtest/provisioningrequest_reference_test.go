/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package envtest

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

var _ = Describe("ProvisioningRequest ClusterTemplate reference", Label("envtest"), func() {
	DescribeTable("rejects malformed references through the CRD",
		func(reference string) {
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{Name: "invalid-template-reference"},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					TemplateName: reference, TemplateVersion: "v1",
					TemplateParameters: runtime.RawExtension{Raw: []byte(`{}`)},
				},
			}
			err := k8sClient.Create(ctx, pr)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected validation error, got %v", err)
			Expect(err.Error()).To(ContainSubstring("spec.templateName must use the required namespace~name format"))
		},
		Entry("empty reference", ""),
		Entry("missing namespace", "template"),
		Entry("empty namespace", "~template"),
		Entry("empty base name", "templates~"),
		Entry("multiple separators", "templates~other~template"),
	)

	It("accepts a cluster-scoped request and rejects an update that removes the template namespace", func() {
		pr := &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "namespaced-template-reference"},
			Spec: provisioningv1alpha1.ProvisioningRequestSpec{
				TemplateName: "templates~template", TemplateVersion: "v1",
				TemplateParameters: runtime.RawExtension{Raw: []byte(`{}`)},
			},
		}
		Expect(k8sClient.Create(ctx, pr)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, pr)).To(Succeed()) })
		Expect(pr.Namespace).To(BeEmpty())
		pr.Spec.TemplateName = "template"
		err := k8sClient.Update(ctx, pr)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected validation error, got %v", err)
		Expect(err.Error()).To(ContainSubstring("spec.templateName must use the required namespace~name format"))
	})
})
