/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package v1alpha1

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	. "github.com/onsi/gomega"
	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	"github.com/openshift-kni/oran-o2ims/internal/constants"
	commonapi "github.com/openshift-kni/oran-o2ims/internal/service/common/api/generated"
	provisioningapi "github.com/openshift-kni/oran-o2ims/internal/service/provisioning/api"
	"github.com/openshift-kni/oran-o2ims/internal/service/provisioning/api/generated"
	admissionv1 "k8s.io/api/admission/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func TestProvisioningAPIMissingTemplateErrors(t *testing.T) {
	for _, tc := range []struct {
		name           string
		method         string
		requestExists  bool
		expectedStatus int
	}{
		{name: "create with missing template", method: http.MethodPost, expectedStatus: http.StatusBadRequest},
		{name: "update with missing template", method: http.MethodPut, requestExists: true, expectedStatus: http.StatusBadRequest},
		{name: "update missing request", method: http.MethodPut, expectedStatus: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			ctx := context.Background()
			scheme := runtime.NewScheme()
			g.Expect(provisioningv1alpha1.AddToScheme(scheme)).To(Succeed())
			requestID := uuid.New()
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{Name: requestID.String()},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					Name: "test", TemplateName: "templates~sno-ran-du", TemplateVersion: "v1",
					TemplateParameters: runtime.RawExtension{Raw: []byte(`{}`)},
				},
			}
			templateClient := fake.NewClientBuilder().WithScheme(scheme).Build()
			hook := admission.WithValidator[*provisioningv1alpha1.ProvisioningRequest](scheme,
				&provisioningRequestValidator{Client: templateClient})
			admissionCalled := false
			validate := func(operation admissionv1.Operation, obj client.Object) error {
				admissionCalled = true
				raw, err := json.Marshal(obj)
				g.Expect(err).ToNot(HaveOccurred())
				oldRaw, err := json.Marshal(pr)
				g.Expect(err).ToNot(HaveOccurred())
				response := hook.Handle(ctx, admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
					Operation: operation, Object: runtime.RawExtension{Raw: raw}, OldObject: runtime.RawExtension{Raw: oldRaw},
				}})
				g.Expect(response.Allowed).To(BeFalse())
				// Reconstruct the API error from the admission status, as an API server client would see it.
				return apierrors.FromObject(response.Result)
			}
			builder := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
				Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
					return validate(admissionv1.Create, obj)
				},
				Update: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.UpdateOption) error {
					return validate(admissionv1.Update, obj)
				},
			})
			if tc.requestExists {
				builder = builder.WithObjects(pr)
			}
			server := &provisioningapi.ProvisioningServer{HubClient: builder.Build()}
			handler := generated.Handler(generated.NewStrictHandler(server, nil))
			body, err := json.Marshal(generated.ProvisioningRequestData{
				ProvisioningRequestId: requestID, Name: pr.Spec.Name,
				TemplateName: pr.Spec.TemplateName, TemplateVersion: pr.Spec.TemplateVersion,
				TemplateParameters: map[string]interface{}{},
			})
			g.Expect(err).ToNot(HaveOccurred())
			path := constants.O2IMSProvisioningBaseURL + "/provisioningRequests"
			if tc.method == http.MethodPut {
				path += "/" + requestID.String()
			}
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(tc.method, path, bytes.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			handler.ServeHTTP(recorder, request)
			g.Expect(recorder.Code).To(Equal(tc.expectedStatus), recorder.Body.String())
			var problem commonapi.ProblemDetails
			g.Expect(json.Unmarshal(recorder.Body.Bytes(), &problem)).To(Succeed())
			g.Expect(problem.Status).To(Equal(tc.expectedStatus))
			if tc.expectedStatus == http.StatusBadRequest {
				g.Expect(admissionCalled).To(BeTrue())
				g.Expect(problem.Detail).To(ContainSubstring("templates/sno-ran-du.v1"))
			} else {
				g.Expect(admissionCalled).To(BeFalse())
				g.Expect(problem.Detail).To(Equal("requested ProvisioningRequest not found"))
			}
		})
	}
}
