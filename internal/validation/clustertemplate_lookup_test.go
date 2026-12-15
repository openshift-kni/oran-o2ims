/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package validation_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	. "github.com/onsi/gomega"
	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	"github.com/openshift-kni/oran-o2ims/internal/validation"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

func TestClusterTemplateLookupErrorStatus(t *testing.T) {
	key := client.ObjectKey{Namespace: "sno-ran-du-v4-20-15", Name: "sno-ran-du.v4-20-15-1"}
	resource := schema.GroupResource{Group: provisioningv1alpha1.GroupVersion.Group, Resource: "clustertemplates"}
	for _, tc := range []struct {
		name   string
		err    error
		reason metav1.StatusReason
		code   int32
	}{
		{name: "not found", err: apierrors.NewNotFound(resource, key.Name), reason: metav1.StatusReasonNotFound, code: http.StatusNotFound},
		{name: "wrapped not found", err: fmt.Errorf("client context: %w", apierrors.NewNotFound(resource, key.Name)), reason: metav1.StatusReasonNotFound, code: http.StatusNotFound},
		{name: "forbidden", err: apierrors.NewForbidden(resource, key.Name, fmt.Errorf("access denied")), reason: metav1.StatusReasonForbidden, code: http.StatusForbidden},
		{name: "throttled", err: apierrors.NewTooManyRequests("retry later", 5), reason: metav1.StatusReasonTooManyRequests, code: http.StatusTooManyRequests},
		{name: "transport failure", err: fmt.Errorf("transport failure")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			scheme := runtime.NewScheme()
			g.Expect(provisioningv1alpha1.AddToScheme(scheme)).To(Succeed())
			c := fake.NewClientBuilder().WithScheme(scheme).WithInterceptorFuncs(interceptor.Funcs{
				Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
					return tc.err
				},
			}).Build()
			err := validation.ReadClusterTemplate(context.Background(), c, key, &provisioningv1alpha1.ClusterTemplate{})
			g.Expect(err).To(HaveOccurred())
			g.Expect(errors.Is(err, tc.err)).To(BeTrue())
			g.Expect(err.Error()).To(ContainSubstring(key.String()))
			var status apierrors.APIStatus
			if tc.reason == "" {
				g.Expect(errors.As(err, &status)).To(BeFalse())
				return
			}
			g.Expect(errors.As(err, &status)).To(BeTrue())
			result := status.Status()
			g.Expect(result.Message).To(Equal(err.Error()))
			g.Expect(result.Reason).To(Equal(tc.reason))
			g.Expect(result.Code).To(Equal(tc.code))
			var original apierrors.APIStatus
			g.Expect(errors.As(tc.err, &original)).To(BeTrue())
			g.Expect(result.Details).To(Equal(original.Status().Details))
			g.Expect(original.Status().Message).ToNot(ContainSubstring(key.String()))
		})
	}
}
