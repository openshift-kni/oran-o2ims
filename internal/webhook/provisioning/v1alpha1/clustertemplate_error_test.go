/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package v1alpha1

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	. "github.com/onsi/gomega"
	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	admissionv1 "k8s.io/api/admission/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func TestClusterTemplateAdmissionErrorsIncludeNamespace(t *testing.T) {
	const namespace, name = "sno-ran-du-v4-20-15", "sno-ran-du.v4-20-15-1"
	resource := schema.GroupResource{Group: provisioningv1alpha1.GroupVersion.Group, Resource: "clustertemplates"}
	for _, tc := range []struct {
		name   string
		err    error
		reason metav1.StatusReason
		code   int32
	}{
		{name: "not found", err: apierrors.NewNotFound(resource, name), reason: metav1.StatusReasonBadRequest, code: http.StatusBadRequest},
		{name: "forbidden", err: apierrors.NewForbidden(resource, name, fmt.Errorf("access denied")), reason: metav1.StatusReasonForbidden, code: http.StatusForbidden},
	} {
		for _, operation := range []admissionv1.Operation{admissionv1.Create, admissionv1.Update} {
			t.Run(tc.name+"/"+string(operation), func(t *testing.T) {
				g := NewWithT(t)
				scheme := runtime.NewScheme()
				g.Expect(provisioningv1alpha1.AddToScheme(scheme)).To(Succeed())
				c := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
					Get: func(_ context.Context, _ client.WithWatch, key client.ObjectKey, _ client.Object, _ ...client.GetOption) error {
						g.Expect(key).To(Equal(client.ObjectKey{Namespace: namespace, Name: name}))
						return tc.err
					},
				}).Build()
				pr := &provisioningv1alpha1.ProvisioningRequest{
					TypeMeta:   metav1.TypeMeta{APIVersion: provisioningv1alpha1.GroupVersion.String(), Kind: "ProvisioningRequest"},
					ObjectMeta: metav1.ObjectMeta{Name: "123e4567-e89b-12d3-a456-426614174000"},
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{
						TemplateName: namespace + "~sno-ran-du", TemplateVersion: "v4-20-15-1",
						TemplateParameters: runtime.RawExtension{Raw: []byte(`{}`)},
					},
				}
				raw, err := json.Marshal(pr)
				g.Expect(err).ToNot(HaveOccurred())
				hook := admission.WithValidator[*provisioningv1alpha1.ProvisioningRequest](scheme, &provisioningRequestValidator{Client: c})
				response := hook.Handle(context.Background(), admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
					Operation: operation, Object: runtime.RawExtension{Raw: raw}, OldObject: runtime.RawExtension{Raw: raw},
				}})
				g.Expect(response.Allowed).To(BeFalse())
				g.Expect(response.Result).ToNot(BeNil())
				g.Expect(response.Result.Reason).To(Equal(tc.reason))
				g.Expect(response.Result.Code).To(Equal(tc.code))
				g.Expect(response.Result.Message).To(ContainSubstring(namespace + "/" + name))
				if tc.reason == metav1.StatusReasonBadRequest {
					g.Expect(response.Result.Details).To(BeNil())
				} else {
					g.Expect(response.Result.Details).ToNot(BeNil())
					g.Expect(response.Result.Details.Name).To(Equal(name))
				}
			})
		}
	}
}

func TestClusterTemplateSchemaErrorIncludesNamespace(t *testing.T) {
	g := NewWithT(t)
	scheme := runtime.NewScheme()
	g.Expect(provisioningv1alpha1.AddToScheme(scheme)).To(Succeed())
	ct := &provisioningv1alpha1.ClusterTemplate{
		ObjectMeta: metav1.ObjectMeta{Namespace: "templates", Name: "sno-ran-du.v1"},
		Spec: provisioningv1alpha1.ClusterTemplateSpec{
			TemplateParameterSchema: runtime.RawExtension{Raw: []byte(`{"type":"object"}`)},
		},
		Status: provisioningv1alpha1.ClusterTemplateStatus{Conditions: []metav1.Condition{{
			Type: string(provisioningv1alpha1.CTconditionTypes.Validated), Status: metav1.ConditionTrue,
		}}},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(ct).Build()
	validator := &provisioningRequestValidator{Client: c}
	pr := &provisioningv1alpha1.ProvisioningRequest{
		ObjectMeta: metav1.ObjectMeta{Name: "123e4567-e89b-12d3-a456-426614174000"},
		Spec: provisioningv1alpha1.ProvisioningRequestSpec{
			TemplateName: "templates~sno-ran-du", TemplateVersion: "v1",
			TemplateParameters: runtime.RawExtension{Raw: []byte(`{}`)},
		},
	}
	_, err := validator.ValidateCreate(context.Background(), pr)
	g.Expect(err).To(HaveOccurred())
	g.Expect(err.Error()).To(ContainSubstring("templates/sno-ran-du.v1"))
}
