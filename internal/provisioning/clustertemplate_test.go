/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package provisioning

import (
	"context"
	"fmt"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

var s = scheme.Scheme

func TestProvisioningSuite(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Provisioning Suite")
}

var _ = BeforeSuite(func() {
	s.AddKnownTypes(provisioningv1alpha1.GroupVersion,
		&provisioningv1alpha1.ProvisioningRequest{},
		&provisioningv1alpha1.ClusterTemplate{},
		&provisioningv1alpha1.ClusterTemplateList{})
})

var _ = Describe("GetClusterTemplateRef", func() {
	const (
		tName       = "clustertemplate-a"
		tVersion    = "v1.0.0"
		ctNamespace = "clustertemplate-a-v4-16"
	)
	var (
		fakeClient client.Client
		pr         *provisioningv1alpha1.ProvisioningRequest
		ct         *provisioningv1alpha1.ClusterTemplate
		gets       []client.ObjectKey
	)

	BeforeEach(func() {
		gets = nil
		pr = &provisioningv1alpha1.ProvisioningRequest{
			Spec: provisioningv1alpha1.ProvisioningRequestSpec{
				TemplateName:    ctNamespace + "~" + tName,
				TemplateVersion: tVersion,
			},
		}
		ct = &provisioningv1alpha1.ClusterTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: tName + "." + tVersion, Namespace: ctNamespace},
			Spec: provisioningv1alpha1.ClusterTemplateSpec{
				Name: tName, Version: tVersion,
				TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
					ClusterInstanceDefaults: "clusterinstance-defaults-v1",
					PolicyTemplateDefaults:  "policytemplate-defaults-v1",
				},
			},
			Status: provisioningv1alpha1.ClusterTemplateStatus{
				Conditions: []metav1.Condition{{
					Type: string(provisioningv1alpha1.CTconditionTypes.Validated), Status: metav1.ConditionTrue,
				}},
			},
		}
		fakeClient = fake.NewClientBuilder().WithScheme(s).WithObjects(ct).
			WithInterceptorFuncs(interceptor.Funcs{
				Get: func(ctx context.Context, c client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
					gets = append(gets, key)
					return c.Get(ctx, key, obj, opts...)
				},
				List: func(context.Context, client.WithWatch, client.ObjectList, ...client.ListOption) error {
					return fmt.Errorf("unexpected list during ClusterTemplate lookup")
				},
			}).Build()
	})

	It("gets the exact namespaced resource without listing ClusterTemplates", func() {
		other := ct.DeepCopy()
		other.Namespace = "other-templates"
		other.ResourceVersion = ""
		other.Spec.TemplateDefaults.ClusterInstanceDefaults = "unrelated-defaults"
		Expect(fakeClient.Create(context.Background(), other)).To(Succeed())

		got, err := GetClusterTemplateRef(context.Background(), fakeClient, pr)
		Expect(err).ToNot(HaveOccurred())
		Expect(got.Namespace).To(Equal(ctNamespace))
		Expect(got.Name).To(Equal(ct.Name))
		Expect(got.Spec).To(Equal(ct.Spec))
		Expect(gets).To(Equal([]client.ObjectKey{{Namespace: ctNamespace, Name: tName + "." + tVersion}}))
	})

	It("rejects the reference when the template exists only in another namespace", func() {
		pr.Spec.TemplateName = "different-templates~" + tName
		got, err := GetClusterTemplateRef(context.Background(), fakeClient, pr)
		Expect(err).To(HaveOccurred())
		Expect(apierrors.IsBadRequest(err)).To(BeTrue())
		Expect(apierrors.IsNotFound(err)).To(BeFalse())
		Expect(err.Error()).To(ContainSubstring("different-templates/" + ct.Name))
		Expect(got).To(BeNil())
	})

	It("looks up the requested version only", func() {
		pr.Spec.TemplateVersion = "v2"
		got, err := GetClusterTemplateRef(context.Background(), fakeClient, pr)
		Expect(err).To(HaveOccurred())
		Expect(apierrors.IsBadRequest(err)).To(BeTrue())
		Expect(apierrors.IsNotFound(err)).To(BeFalse())
		Expect(got).To(BeNil())
	})

	DescribeTable("requires the selected ClusterTemplate to be validated",
		func(conditions []metav1.Condition) {
			ct.Status.Conditions = conditions
			other := ct.DeepCopy()
			other.Namespace = "other-templates"
			other.Status.Conditions = []metav1.Condition{{
				Type: string(provisioningv1alpha1.CTconditionTypes.Validated), Status: metav1.ConditionTrue,
			}}
			fakeClient = fake.NewClientBuilder().WithScheme(s).WithObjects(ct, other).Build()
			got, err := GetClusterTemplateRef(context.Background(), fakeClient, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(ctNamespace + "/" + ct.Name + " has not passed validation"))
			Expect(got).To(BeNil())
		},
		Entry("missing condition", nil),
		Entry("validation failed", []metav1.Condition{{Type: "ClusterTemplateValidated", Status: metav1.ConditionFalse}}),
		Entry("validation unknown", []metav1.Condition{{Type: "ClusterTemplateValidated", Status: metav1.ConditionUnknown}}),
	)

	It("rejects a malformed reference before accessing the API", func() {
		pr.Spec.TemplateName = "clustertemplate-a"
		got, err := GetClusterTemplateRef(context.Background(), fakeClient, pr)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("spec.templateName must use the required namespace~name format"))
		Expect(got).To(BeNil())
		Expect(gets).To(BeEmpty())
	})

	It("preserves API lookup errors and identifies the requested resource", func() {
		fakeClient = fake.NewClientBuilder().WithScheme(s).WithInterceptorFuncs(interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				return apierrors.NewForbidden(schema.GroupResource{Group: provisioningv1alpha1.GroupVersion.Group, Resource: "clustertemplates"}, ct.Name, fmt.Errorf("access denied"))
			},
		}).Build()
		got, err := GetClusterTemplateRef(context.Background(), fakeClient, pr)
		Expect(err).To(HaveOccurred())
		Expect(apierrors.IsForbidden(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring(ctNamespace + "/" + ct.Name))
		Expect(got).To(BeNil())
	})
})

// TestGetExactClusterTemplate covers the artifact lookup adapter independently of
// provisioning validation, including the absence of a cross-namespace fallback.
func TestGetExactClusterTemplate(t *testing.T) {
	g := NewWithT(t)
	scheme := runtime.NewScheme()
	g.Expect(provisioningv1alpha1.AddToScheme(scheme)).To(Succeed())
	template := &provisioningv1alpha1.ClusterTemplate{
		ObjectMeta: metav1.ObjectMeta{Name: "template.v1", Namespace: "templates"},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(template).Build()
	for _, namespace := range []string{"templates", "other-templates"} {
		t.Run(namespace, func(t *testing.T) {
			g := NewWithT(t)
			key := client.ObjectKey{Namespace: namespace, Name: template.Name}
			got, err := GetClusterTemplate(context.Background(), c, key)
			if namespace == template.Namespace {
				g.Expect(err).ToNot(HaveOccurred())
				g.Expect(client.ObjectKeyFromObject(got)).To(Equal(key))
			} else {
				g.Expect(apierrors.IsNotFound(err)).To(BeTrue())
				g.Expect(err.Error()).To(ContainSubstring(key.String()))
				g.Expect(got).To(BeNil())
			}
		})
	}
}
