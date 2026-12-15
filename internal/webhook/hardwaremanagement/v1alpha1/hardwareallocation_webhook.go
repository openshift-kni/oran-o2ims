/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package v1alpha1

import (
	"context"

	"github.com/openshift-kni/oran-o2ims/internal/constants"
	admissionv1 "k8s.io/api/admission/v1"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

const (
	hardwareAllocationWebhookPath = "/validate-clcm-openshift-io-v1alpha1-hardwareallocation"
	statusSubresource             = "status"
)

//+kubebuilder:webhook:path=/validate-clcm-openshift-io-v1alpha1-hardwareallocation,mutating=false,failurePolicy=fail,sideEffects=None,groups=clcm.openshift.io,resources=allocatednodes;allocatednodes/status;nodeallocationrequests;nodeallocationrequests/status,verbs=create;update;delete,versions=v1alpha1,name=hardwareallocation.clcm.openshift.io,admissionReviewVersions=v1

// SetupHardwareAllocationWebhookWithManager registers the write policy for the hardware manager's internal resources.
func SetupHardwareAllocationWebhookWithManager(mgr ctrl.Manager, operatorNamespace string) {
	mgr.GetWebhookServer().Register(hardwareAllocationWebhookPath, &admission.Webhook{
		Handler: newHardwareAllocationValidator(operatorNamespace),
	})
}

// newHardwareAllocationValidator allows the operator's service accounts in the
// namespace where the operator is installed.
func newHardwareAllocationValidator(operatorNamespace string) *hardwareAllocationValidator {
	return &hardwareAllocationValidator{
		namespace:           operatorNamespace,
		provisioningManager: serviceaccount.MakeUsername(operatorNamespace, constants.ResourceNamePrefix+"controller-manager"),
		hardwareManager:     serviceaccount.MakeUsername(operatorNamespace, constants.ResourceNamePrefix+"hardwaremanager-server"),
	}
}

type hardwareAllocationValidator struct {
	namespace           string
	provisioningManager string
	hardwareManager     string
}

func (v *hardwareAllocationValidator) Handle(_ context.Context, req admission.Request) admission.Response {
	if v.allowsWrite(req) {
		return admission.Allowed("")
	}
	return admission.Denied("hardware allocation resources are managed by the operator through ProvisioningRequest")
}

func (v *hardwareAllocationValidator) allowsWrite(req admission.Request) bool {
	if req.Namespace != v.namespace {
		return false
	}

	resource := req.Resource.Resource
	switch req.UserInfo.Username {
	case "system:serviceaccount:kube-system:generic-garbage-collector":
		// Foreground deletion patches owner references or finalizers and deletes dependents.
		return req.SubResource == "" && (req.Operation == admissionv1.Delete || req.Operation == admissionv1.Update)
	case "system:serviceaccount:kube-system:namespace-controller":
		// Allow namespace termination to remove internal resources.
		return req.SubResource == "" && req.Operation == admissionv1.Delete
	case v.provisioningManager:
		return resource == "nodeallocationrequests" && req.SubResource == "" &&
			(req.Operation == admissionv1.Create || req.Operation == admissionv1.Update || req.Operation == admissionv1.Delete)
	case v.hardwareManager:
		switch req.SubResource {
		case statusSubresource:
			return req.Operation == admissionv1.Update
		case "":
			return req.Operation == admissionv1.Update ||
				(resource == "allocatednodes" && (req.Operation == admissionv1.Create || req.Operation == admissionv1.Delete))
		}
	}
	return false
}
