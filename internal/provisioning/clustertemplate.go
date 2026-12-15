/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package provisioning

import (
	"context"

	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	"github.com/openshift-kni/oran-o2ims/internal/validation"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// GetClusterTemplateRef uses the same validation as the release's admission webhook.
func GetClusterTemplateRef(ctx context.Context, c client.Client, r *provisioningv1alpha1.ProvisioningRequest) (*provisioningv1alpha1.ClusterTemplate, error) {
	return r.GetClusterTemplateRef(ctx, c) //nolint:wrapcheck // Forward the admission APIStatus unchanged.
}

// GetClusterTemplate reads an exact template, retaining namespace and API status.
func GetClusterTemplate(ctx context.Context, c client.Client, reference client.ObjectKey) (*provisioningv1alpha1.ClusterTemplate, error) {
	clusterTemplate := &provisioningv1alpha1.ClusterTemplate{}
	if err := validation.ReadClusterTemplate(ctx, c, reference, clusterTemplate); err != nil {
		return nil, err //nolint:wrapcheck // The shared lookup already preserves namespace and APIStatus.
	}
	return clusterTemplate, nil
}
