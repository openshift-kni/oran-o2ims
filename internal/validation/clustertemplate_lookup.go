/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package validation

import (
	"context"
	"errors"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// ReadClusterTemplate reads the exact reference into the caller's template and
// preserves its namespace in ordinary errors and Kubernetes admission status.
// The caller supplies the resource type to keep validation independent of APIs.
func ReadClusterTemplate(ctx context.Context, c client.Reader, reference types.NamespacedName, template client.Object) error {
	if err := c.Get(ctx, reference, template); err != nil {
		qualified := fmt.Errorf("failed to get ClusterTemplate %s: %w", reference, err)
		var apiStatus apierrors.APIStatus
		if errors.As(err, &apiStatus) {
			status := apiStatus.Status()
			status = *status.DeepCopy()
			status.Message = qualified.Error()
			return &clusterTemplateAPIError{cause: err, status: status}
		}
		return qualified
	}
	return nil
}

type clusterTemplateAPIError struct {
	cause  error
	status metav1.Status
}

func (e *clusterTemplateAPIError) Error() string         { return e.status.Message }
func (e *clusterTemplateAPIError) Unwrap() error         { return e.cause }
func (e *clusterTemplateAPIError) Status() metav1.Status { return *e.status.DeepCopy() }
