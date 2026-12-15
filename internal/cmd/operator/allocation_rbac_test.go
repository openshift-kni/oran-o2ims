/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package operator

import (
	"os"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	"sigs.k8s.io/yaml"
)

// TestBundleHardwareAllocationPermissions checks the generated installation
// artifact: unbound namespaced Roles are omitted by operator-sdk when it builds
// the CSV, even when the generated role.yaml contains the intended rules.
func TestBundleHardwareAllocationPermissions(t *testing.T) {
	const (
		controllerService = "controller-manager"
		hardwareService   = "hardwaremanager-server"
		resourceService   = "resource-server"
	)
	type permission struct {
		ServiceAccountName string              `json:"serviceAccountName"`
		Rules              []rbacv1.PolicyRule `json:"rules"`
	}
	var csv struct {
		Spec struct {
			Install struct {
				Spec struct {
					Permissions        []permission `json:"permissions"`
					ClusterPermissions []permission `json:"clusterPermissions"`
				} `json:"spec"`
			} `json:"install"`
		} `json:"spec"`
	}
	data, err := os.ReadFile("../../../bundle/manifests/oran-o2ims.clusterserviceversion.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := yaml.Unmarshal(data, &csv); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		service, resource, verb string
		allowed                 bool
	}{
		{controllerService, "allocatednodes", "list", true},
		{controllerService, "allocatednodes", "update", false},
		{controllerService, "allocatednodes/status", "update", false},
		{controllerService, "nodeallocationrequests", "create", true},
		{controllerService, "nodeallocationrequests", "update", true},
		{controllerService, "nodeallocationrequests", "delete", true},
		{hardwareService, "allocatednodes", "create", true},
		{hardwareService, "allocatednodes", "delete", true},
		{hardwareService, "allocatednodes/status", "update", true},
		{hardwareService, "nodeallocationrequests", "create", false},
		{hardwareService, "nodeallocationrequests", "delete", false},
		{hardwareService, "nodeallocationrequests", "update", true},
		{hardwareService, "nodeallocationrequests/status", "update", true},
		{resourceService, "allocatednodes", "list", true},
		{resourceService, "allocatednodes", "update", false},
		{resourceService, "nodeallocationrequests", "list", false},
	} {
		t.Run(tc.service+"/"+tc.resource+"/"+tc.verb, func(t *testing.T) {
			account := "oran-o2ims-" + tc.service
			var allowed bool
			for _, p := range csv.Spec.Install.Spec.Permissions {
				if p.ServiceAccountName == account && allocationRuleAllows(p.Rules, tc.resource, tc.verb) {
					allowed = true
				}
			}
			if allowed != tc.allowed {
				t.Fatalf("CSV namespace permissions allow %s %s: got %t, want %t", tc.verb, tc.resource, allowed, tc.allowed)
			}
			for _, p := range csv.Spec.Install.Spec.ClusterPermissions {
				if p.ServiceAccountName == account && allocationRuleAllows(p.Rules, tc.resource, tc.verb) {
					t.Fatalf("allocation grant unexpectedly packaged in clusterPermissions for %s", account)
				}
			}
		})
	}
}

func allocationRuleAllows(rules []rbacv1.PolicyRule, resource, verb string) bool {
	contains := func(values []string, value string) bool {
		for _, item := range values {
			if item == value || item == "*" {
				return true
			}
		}
		return false
	}
	for _, rule := range rules {
		if contains(rule.APIGroups, "clcm.openshift.io") && contains(rule.Resources, resource) && contains(rule.Verbs, verb) {
			return true
		}
	}
	return false
}
