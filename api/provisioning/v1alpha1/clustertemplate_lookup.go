/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package v1alpha1

import (
	"context"
	"errors"
	"fmt"

	"github.com/openshift-kni/oran-o2ims/internal/validation"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// GetClusterTemplateRef gets the validated ClusterTemplate in the namespace named
// by templateName, using the template base name and templateVersion as its name.
func (r *ProvisioningRequest) GetClusterTemplateRef(ctx context.Context, c client.Client) (*ClusterTemplate, error) {
	reference, err := validation.ParseClusterTemplateReference(r.Spec.TemplateName, r.Spec.TemplateVersion)
	if err != nil {
		return nil, fmt.Errorf("invalid ClusterTemplate reference: %w", err)
	}
	clusterTemplate, err := GetClusterTemplate(ctx, c, reference)
	if err != nil {
		if apierrors.IsNotFound(err) {
			// A missing referenced template is invalid provisioning input.
			return nil, fmt.Errorf("invalid ClusterTemplate reference: %w", apierrors.NewBadRequest(err.Error()))
		}
		return nil, err
	}
	validated := meta.FindStatusCondition(clusterTemplate.Status.Conditions,
		string(CTconditionTypes.Validated))
	if validated == nil || validated.Status != metav1.ConditionTrue {
		return nil, fmt.Errorf("referenced ClusterTemplate %s has not passed validation", reference)
	}
	return clusterTemplate, nil
}

// GetClusterTemplate reads an exact ClusterTemplate and preserves its namespace
// in both ordinary errors and the Kubernetes status returned by admission.
func GetClusterTemplate(ctx context.Context, c client.Client, reference client.ObjectKey) (*ClusterTemplate, error) {
	clusterTemplate := &ClusterTemplate{}
	if err := c.Get(ctx, reference, clusterTemplate); err != nil {
		qualified := fmt.Errorf("failed to get ClusterTemplate %s: %w", reference, err)
		var apiStatus apierrors.APIStatus
		if errors.As(err, &apiStatus) {
			status := apiStatus.Status()
			status = *status.DeepCopy()
			status.Message = qualified.Error()
			return nil, &clusterTemplateAPIError{cause: err, status: status}
		}
		return nil, qualified
	}
	return clusterTemplate, nil
}

// Admission uses APIStatus.Status rather than the surrounding error's text.
// Preserve the qualified message there while retaining the original API error.
type clusterTemplateAPIError struct {
	cause  error
	status metav1.Status
}

func (e *clusterTemplateAPIError) Error() string         { return e.status.Message }
func (e *clusterTemplateAPIError) Unwrap() error         { return e.cause }
func (e *clusterTemplateAPIError) Status() metav1.Status { return *e.status.DeepCopy() }
