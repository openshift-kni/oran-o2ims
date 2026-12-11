/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package v1alpha1

import (
	"testing"

	hwmgmtv1alpha1 "github.com/openshift-kni/oran-o2ims/api/hardwaremanagement/v1alpha1"
	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func TestHardwareAllocationWebhook(t *testing.T) {
	const (
		namespace       = "operator-system"
		tenantNamespace = "tenant"
		nar             = "nodeallocationrequests"
		node            = "allocatednodes"
		provisioner     = "system:serviceaccount:operator-system:oran-o2ims-controller-manager"
		hardwareManager = "system:serviceaccount:operator-system:oran-o2ims-hardwaremanager-server"
		garbage         = "system:serviceaccount:kube-system:generic-garbage-collector"
		namespaceGC     = "system:serviceaccount:kube-system:namespace-controller"
	)
	validator := hardwareAllocationValidator{
		namespace:           namespace,
		provisioningManager: provisioner,
		hardwareManager:     hardwareManager,
	}

	for _, tc := range []struct {
		name        string
		user        string
		namespace   string
		resource    string
		subresource string
		operation   admissionv1.Operation
		allowed     bool
	}{
		{"provisioner creates request", provisioner, namespace, nar, "", admissionv1.Create, true},
		{"provisioner updates request", provisioner, namespace, nar, "", admissionv1.Update, true},
		{"provisioner deletes request", provisioner, namespace, nar, "", admissionv1.Delete, true},
		{"provisioner cannot create node", provisioner, namespace, node, "", admissionv1.Create, false},
		{"hardware manager updates request", hardwareManager, namespace, nar, "", admissionv1.Update, true},
		{"hardware manager updates request status", hardwareManager, namespace, nar, "status", admissionv1.Update, true},
		{"hardware manager creates node", hardwareManager, namespace, node, "", admissionv1.Create, true},
		{"hardware manager updates node status", hardwareManager, namespace, node, "status", admissionv1.Update, true},
		{"hardware manager deletes node during scale in", hardwareManager, namespace, node, "", admissionv1.Delete, true},
		{"garbage collector deletes child node", garbage, namespace, node, "", admissionv1.Delete, true},
		{"garbage collector updates owner during foreground deletion", garbage, namespace, nar, "", admissionv1.Update, true},
		{"garbage collector cannot create node", garbage, namespace, node, "", admissionv1.Create, false},
		{"garbage collector cannot update status", garbage, namespace, node, "status", admissionv1.Update, false},
		{"namespace controller deletes request", namespaceGC, namespace, nar, "", admissionv1.Delete, true},
		{"namespace controller cannot delete outside the operator namespace", namespaceGC, tenantNamespace, nar, "", admissionv1.Delete, false},
		{"garbage collector cannot delete outside the operator namespace", garbage, tenantNamespace, node, "", admissionv1.Delete, false},
		{"namespace controller cannot update node", namespaceGC, namespace, node, "", admissionv1.Update, false},
		{"same name in a tenant namespace is not the provisioner", "system:serviceaccount:tenant:oran-o2ims-controller-manager", tenantNamespace, nar, "", admissionv1.Create, false},
		{"provisioner cannot create request in a tenant namespace", provisioner, tenantNamespace, nar, "", admissionv1.Create, false},
		{"hardware manager cannot delete node in a tenant namespace", hardwareManager, tenantNamespace, node, "", admissionv1.Delete, false},
		{"user cannot create request", "alice", namespace, nar, "", admissionv1.Create, false},
		{"user cannot update request", "alice", namespace, nar, "", admissionv1.Update, false},
		{"user cannot update node status", "alice", namespace, node, "status", admissionv1.Update, false},
		{"user cannot delete node", "alice", namespace, node, "", admissionv1.Delete, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
				Namespace: tc.namespace,
				Resource: metav1.GroupVersionResource{
					Group:    hwmgmtv1alpha1.GroupVersion.Group,
					Version:  hwmgmtv1alpha1.GroupVersion.Version,
					Resource: tc.resource,
				},
				SubResource: tc.subresource,
				Operation:   tc.operation,
				UserInfo:    authenticationv1.UserInfo{Username: tc.user},
			}}
			if response := validator.Handle(t.Context(), req); response.Allowed != tc.allowed {
				t.Fatalf("allowed = %v, want %v (result: %v)", response.Allowed, tc.allowed, response.Result)
			}
		})
	}
}

func TestHardwareAllocationWebhookAllowsServiceAccountsInInstallNamespace(t *testing.T) {
	const namespace = "custom-install-namespace"
	validator := newHardwareAllocationValidator(namespace)

	for _, tc := range []struct {
		name, user, resource string
		operation            admissionv1.Operation
		allowed              bool
	}{
		{"provisioner creates request", "system:serviceaccount:custom-install-namespace:oran-o2ims-controller-manager",
			"nodeallocationrequests", admissionv1.Create, true},
		{"hardware manager creates node", "system:serviceaccount:custom-install-namespace:oran-o2ims-hardwaremanager-server",
			"allocatednodes", admissionv1.Create, true},
		{"provisioner from the default namespace is denied", "system:serviceaccount:oran-o2ims:oran-o2ims-controller-manager",
			"nodeallocationrequests", admissionv1.Create, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
				Namespace: namespace,
				Resource: metav1.GroupVersionResource{
					Group: hwmgmtv1alpha1.GroupVersion.Group, Version: hwmgmtv1alpha1.GroupVersion.Version, Resource: tc.resource,
				},
				Operation: tc.operation,
				UserInfo:  authenticationv1.UserInfo{Username: tc.user},
			}}
			if response := validator.Handle(t.Context(), req); response.Allowed != tc.allowed {
				t.Fatalf("allowed = %v, want %v (result: %v)", response.Allowed, tc.allowed, response.Result)
			}
		})
	}
}
