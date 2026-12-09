/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

/*
Assisted-by: Cursor/claude-4-sonnet
*/

/*
Test Cases in this file:

1. "Resource server deployment is updated after edit"
   - Creates an Inventory resource with test image
   - Verifies that when a deployment's spec is manually modified, the reconciler
     restores the original values during the next reconciliation cycle
   - Tests the reconciler's ability to maintain desired state and handle drift

2. "Check for presence of all servers"
   - Creates an Inventory resource and verifies all required server deployments are created
   - Checks for the existence of all inventory microservices:
     * Resource server
     * Cluster server
     * Alarms server
     * Artifacts server
     * Provisioning server
   - Validates complete inventory service deployment

3. "NetworkPolicy scopes: API servers allow ingress-controller, database does not"
   - Verifies API server and hardware manager NetworkPolicies allow ingress-controller,
     monitoring, and same-namespace traffic
   - Verifies alarms-server additionally allows alertmanager ingress
   - Verifies database NetworkPolicy blocks ingress-controller and monitoring but
     allows same-namespace traffic

4. "Postgres ConfigMap contains TLS profile settings and deployment has tls-profile-hash"
   - Verifies base ConfigMap (no TLS profile set) has only static PG18 TLS controls
   - Re-reconciles with a mixed cipher list (Intermediate-style) and verifies:
     * ssl_min_protocol_version is mapped from the cluster profile
     * ssl_ciphers contains only TLS 1.2 ciphers (TLS 1.3 filtered out)
     * ssl_tls13_ciphers excludes CCM and ssl_groups enables ML-KEM
   - Re-reconciles with Modern profile (TLS 1.3 only, no TLS 1.2 ciphers) and verifies:
     * ssl_min_protocol_version = TLSv1.3
     * ssl_ciphers is omitted (no TLS 1.2 ciphers in Modern)
     * ssl_tls13_ciphers and ssl_groups remain present
   - Verifies the postgres-server Deployment has the tls-profile-hash annotation
*/

package controllers

import (
	"context"
	"errors"
	"os"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	openshiftv1 "github.com/openshift/api/config/v1"
	openshiftoperatorv1 "github.com/openshift/api/operator/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	inventoryv1alpha1 "github.com/openshift-kni/oran-o2ims/api/inventory/v1alpha1"
	"github.com/openshift-kni/oran-o2ims/internal/constants"
	ctlrutils "github.com/openshift-kni/oran-o2ims/internal/controllers/utils"
	"github.com/openshift-kni/oran-o2ims/test/fakeclient"
	//+kubebuilder:scaffold:imports
)

// These tests use Ginkgo (BDD-style Go testing framework). Refer to
// http://onsi.github.io/ginkgo/ to learn more about Ginkgo.

var serverTestImage = "controller-manager:test"

func makePod(namespace, serverName string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      serverName,
			Namespace: namespace,
			Labels: map[string]string{
				"app": serverName,
			},
		},
		Status: corev1.PodStatus{
			Conditions: []corev1.PodCondition{
				{
					Type:   corev1.PodReady,
					Status: corev1.ConditionTrue,
				},
			},
		},
	}
}

func makeDeployment(name string, available corev1.ConditionStatus) *appsv1.Deployment {
	reason := "MinimumReplicasAvailable"
	message := "Deployment has minimum availability."
	if available != corev1.ConditionTrue {
		reason = "MinimumReplicasUnavailable"
		message = "Deployment does not have minimum availability."
	}
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: ctlrutils.InventoryNamespace,
		},
		Status: appsv1.DeploymentStatus{
			Conditions: []appsv1.DeploymentCondition{
				{
					Type:    appsv1.DeploymentAvailable,
					Status:  available,
					Reason:  reason,
					Message: message,
				},
			},
		},
	}
}

var _ = Describe("Inventory Controller", func() {
	DescribeTable(
		"Reconciler",
		func(objs []client.Object, request reconcile.Request, validate func(result ctrl.Result, reconciler *Reconciler)) {
			// Declare the Namespace for the O-Cloud Manager resource.
			ns := &corev1.Namespace{
				ObjectMeta: metav1.ObjectMeta{
					Name: constants.DefaultNamespace,
				},
			}

			ingress := &openshiftoperatorv1.IngressController{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "default",
					Namespace: "openshift-ingress-operator"},
				Spec: openshiftoperatorv1.IngressControllerSpec{
					Domain: "apps.example.com"}}

			search := &corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "search-search-api",
					Namespace: "open-cluster-management",
					Labels:    map[string]string{ctlrutils.SearchApiLabelKey: ctlrutils.SearchApiLabelValue},
				},
				Spec: corev1.ServiceSpec{
					Type: corev1.ServiceTypeClusterIP,
					Ports: []corev1.ServicePort{
						{
							Port: 4010,
							Name: "search-api",
						},
					},
				},
			}

			pods := []client.Object{
				makePod(ns.Name, ctlrutils.InventoryDatabaseServerName),
				makePod(ns.Name, ctlrutils.InventoryResourceServerName),
				makePod(ns.Name, ctlrutils.InventoryClusterServerName),
				makePod(ns.Name, ctlrutils.InventoryAlarmServerName),
				makePod(ns.Name, ctlrutils.InventoryArtifactsServerName),
				makePod(ns.Name, ctlrutils.InventoryProvisioningServerName),
				makePod(ns.Name, ctlrutils.HardwareManagerServerName),
			}

			cv := &openshiftv1.ClusterVersion{
				ObjectMeta: metav1.ObjectMeta{
					Name: "version",
				},
			}

			// Set up necessary env variables
			err := os.Setenv(constants.PostgresImageName, "postgres:test")
			Expect(err).ToNot(HaveOccurred())

			// Update the testcase objects to include the Namespace.
			objs = append(objs, ns, ingress, search, cv)
			objs = append(objs, pods...)

			// Get the fake client.
			fakeClient := fakeclient.GetFakeClientFromObjects(objs...)

			// Initialize the O-Cloud Manager reconciler.
			r := &Reconciler{
				Client: fakeClient,
				Logger: logger,
				Image:  serverTestImage,
			}

			// Reconcile.
			result, err := r.Reconcile(context.TODO(), request)
			Expect(err).ToNot(HaveOccurred())

			validate(result, r)
		},
		Entry(
			"does not recreate operand deployments while being deleted",
			[]client.Object{
				&inventoryv1alpha1.Inventory{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "oran-o2ims-sample-1",
						Namespace:         constants.DefaultNamespace,
						CreationTimestamp: metav1.Now(),
						DeletionTimestamp: &metav1.Time{Time: time.Now()},
						Finalizers:        []string{"test-finalizer"},
					},
					Spec: inventoryv1alpha1.InventorySpec{},
				},
			},
			reconcile.Request{
				NamespacedName: types.NamespacedName{
					Namespace: ctlrutils.InventoryNamespace,
					Name:      "oran-o2ims-sample-1",
				},
			},
			func(result ctrl.Result, reconciler *Reconciler) {
				Expect(result).To(Equal(ctrl.Result{}))

				deployments := &appsv1.DeploymentList{}
				err := reconciler.Client.List(
					context.TODO(),
					deployments,
					client.InNamespace(ctlrutils.InventoryNamespace),
				)
				Expect(err).ToNot(HaveOccurred())
				Expect(deployments.Items).To(BeEmpty())
			},
		),
		Entry(
			"Resource server deployment is updated after edit",
			[]client.Object{
				&inventoryv1alpha1.Inventory{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "oran-o2ims-sample-1",
						Namespace:         ctlrutils.InventoryNamespace,
						CreationTimestamp: metav1.Now(),
					},
					Spec: inventoryv1alpha1.InventorySpec{},
				},
			},
			reconcile.Request{
				NamespacedName: types.NamespacedName{
					Namespace: ctlrutils.InventoryNamespace,
					Name:      "oran-o2ims-sample-1",
				},
			},
			func(result ctrl.Result, reconciler *Reconciler) {
				Expect(result).To(Equal(ctrl.Result{RequeueAfter: 5 * time.Minute}))

				// Check that the metadata server deployment exists.
				deployment := &appsv1.Deployment{}
				err := reconciler.Client.Get(
					context.TODO(),
					types.NamespacedName{
						Name:      ctlrutils.InventoryResourceServerName,
						Namespace: ctlrutils.InventoryNamespace,
					},
					deployment)
				Expect(err).ToNot(HaveOccurred())

				// Update one of the deployment's Spec values to something random.
				savedSpecTemplateVolumeSecret := deployment.Spec.Template.Spec.Volumes[0].Secret.SecretName
				savedContainersArgsValue := deployment.Spec.Template.Spec.Containers[0].Args
				deployment.Spec.Template.Spec.Volumes[0].Secret.SecretName = "made-up-name"
				deployment.Spec.Template.Spec.Containers[0].Args = []string{"a", "b"}

				// Run the reconciliation again.
				req := reconcile.Request{
					NamespacedName: types.NamespacedName{
						Namespace: ctlrutils.InventoryNamespace,
						Name:      "oran-o2ims-sample-1",
					},
				}
				_, err = reconciler.Reconcile(context.TODO(), req)
				Expect(err).ToNot(HaveOccurred())

				// Check that the fields edited above were restored to their previous value.
				err = reconciler.Client.Get(
					context.TODO(),
					types.NamespacedName{
						Name:      ctlrutils.InventoryResourceServerName,
						Namespace: ctlrutils.InventoryNamespace,
					},
					deployment)
				Expect(err).ToNot(HaveOccurred())
				Expect(deployment.Spec.Template.Spec.Volumes[0].Secret.SecretName).To(Equal(savedSpecTemplateVolumeSecret))
				Expect(deployment.Spec.Template.Spec.Containers[0].Args).To(Equal(savedContainersArgsValue))
			},
		),
		Entry(
			"Check for presence of all servers",
			[]client.Object{
				&inventoryv1alpha1.Inventory{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "oran-o2ims-sample-1",
						Namespace:         constants.DefaultNamespace,
						CreationTimestamp: metav1.Now(),
					},
					Spec: inventoryv1alpha1.InventorySpec{},
				},
			},
			reconcile.Request{
				NamespacedName: types.NamespacedName{
					Namespace: ctlrutils.InventoryNamespace,
					Name:      "oran-o2ims-sample-1",
				},
			},
			func(result ctrl.Result, reconciler *Reconciler) {
				Expect(result).To(Equal(ctrl.Result{RequeueAfter: 5 * time.Minute}))

				// Check that the resource server exists.
				resourceDeployment := &appsv1.Deployment{}
				err := reconciler.Client.Get(
					context.TODO(),
					types.NamespacedName{
						Name:      ctlrutils.InventoryResourceServerName,
						Namespace: ctlrutils.InventoryNamespace,
					},
					resourceDeployment)
				Expect(err).ToNot(HaveOccurred())

				// Check that the cluster server exists.
				clusterDeployment := &appsv1.Deployment{}
				err = reconciler.Client.Get(
					context.TODO(),
					types.NamespacedName{
						Name:      ctlrutils.InventoryClusterServerName,
						Namespace: ctlrutils.InventoryNamespace,
					},
					clusterDeployment)
				Expect(err).ToNot(HaveOccurred())

				// Check that the alarms server exists.
				alarmsDeployment := &appsv1.Deployment{}
				err = reconciler.Client.Get(
					context.TODO(),
					types.NamespacedName{
						Name:      ctlrutils.InventoryAlarmServerName,
						Namespace: ctlrutils.InventoryNamespace,
					},
					alarmsDeployment)
				Expect(err).ToNot(HaveOccurred())

				// Check that the artifacts server exists.
				artifactsDeployment := &appsv1.Deployment{}
				err = reconciler.Client.Get(
					context.TODO(),
					types.NamespacedName{
						Name:      ctlrutils.InventoryArtifactsServerName,
						Namespace: ctlrutils.InventoryNamespace,
					},
					artifactsDeployment)
				Expect(err).ToNot(HaveOccurred())

				// Check that the provisioning server exists.
				provisioningDeployment := &appsv1.Deployment{}
				err = reconciler.Client.Get(
					context.TODO(),
					types.NamespacedName{
						Name:      ctlrutils.InventoryProvisioningServerName,
						Namespace: ctlrutils.InventoryNamespace,
					},
					provisioningDeployment)
				Expect(err).ToNot(HaveOccurred())
			},
		),
		Entry(
			"NetworkPolicy scopes: API servers allow ingress-controller, database does not",
			[]client.Object{
				&inventoryv1alpha1.Inventory{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "oran-o2ims-sample-1",
						Namespace:         constants.DefaultNamespace,
						CreationTimestamp: metav1.Now(),
					},
					Spec: inventoryv1alpha1.InventorySpec{},
				},
			},
			reconcile.Request{
				NamespacedName: types.NamespacedName{
					Namespace: ctlrutils.InventoryNamespace,
					Name:      "oran-o2ims-sample-1",
				},
			},
			func(result ctrl.Result, reconciler *Reconciler) {
				Expect(result).To(Equal(ctrl.Result{RequeueAfter: 5 * time.Minute}))

				hasIngressControllerRule := func(np *networkingv1.NetworkPolicy) bool {
					for _, rule := range np.Spec.Ingress {
						for _, peer := range rule.From {
							if peer.NamespaceSelector != nil {
								if peer.NamespaceSelector.MatchLabels["network.openshift.io/policy-group"] == "ingress" {
									return true
								}
							}
						}
					}
					return false
				}

				hasSameNamespaceRule := func(np *networkingv1.NetworkPolicy) bool {
					for _, rule := range np.Spec.Ingress {
						for _, peer := range rule.From {
							if peer.PodSelector != nil && peer.NamespaceSelector == nil {
								if len(peer.PodSelector.MatchLabels) == 0 && len(peer.PodSelector.MatchExpressions) == 0 {
									return true
								}
							}
						}
					}
					return false
				}

				hasMonitoringRule := func(np *networkingv1.NetworkPolicy) bool {
					for _, rule := range np.Spec.Ingress {
						for _, peer := range rule.From {
							if peer.NamespaceSelector != nil && peer.PodSelector == nil {
								if peer.NamespaceSelector.MatchLabels["network.openshift.io/policy-group"] == "monitoring" {
									return true
								}
							}
						}
					}
					return false
				}

				hasAlertmanagerRule := func(np *networkingv1.NetworkPolicy) bool {
					for _, rule := range np.Spec.Ingress {
						for _, peer := range rule.From {
							if peer.NamespaceSelector != nil && peer.PodSelector != nil {
								nsMatch := peer.NamespaceSelector.MatchLabels["kubernetes.io/metadata.name"] ==
									ctlrutils.OpenClusterManagementObservabilityNamespace
								podMatch := peer.PodSelector.MatchLabels[ctlrutils.AlertmanagerObjectName] == "observability"
								if nsMatch && podMatch {
									return true
								}
							}
						}
					}
					return false
				}

				// API servers and hardware manager should allow ingress-controller and monitoring traffic.
				for _, serverName := range []string{
					ctlrutils.InventoryResourceServerName,
					ctlrutils.InventoryClusterServerName,
					ctlrutils.InventoryAlarmServerName,
					ctlrutils.InventoryArtifactsServerName,
					ctlrutils.InventoryProvisioningServerName,
					ctlrutils.HardwareManagerServerName,
				} {
					np := &networkingv1.NetworkPolicy{}
					err := reconciler.Client.Get(context.TODO(), types.NamespacedName{
						Name:      serverName,
						Namespace: ctlrutils.InventoryNamespace,
					}, np)
					Expect(err).ToNot(HaveOccurred())
					Expect(hasIngressControllerRule(np)).To(BeTrue(),
						"expected ingress-controller rule on %s NetworkPolicy", serverName)
					Expect(hasMonitoringRule(np)).To(BeTrue(),
						"expected monitoring rule on %s NetworkPolicy", serverName)
					Expect(hasSameNamespaceRule(np)).To(BeTrue(),
						"expected same-namespace rule on %s NetworkPolicy", serverName)
				}

				// Alarm server should additionally allow alertmanager traffic.
				alarmNP := &networkingv1.NetworkPolicy{}
				err := reconciler.Client.Get(context.TODO(), types.NamespacedName{
					Name:      ctlrutils.InventoryAlarmServerName,
					Namespace: ctlrutils.InventoryNamespace,
				}, alarmNP)
				Expect(err).ToNot(HaveOccurred())
				Expect(hasAlertmanagerRule(alarmNP)).To(BeTrue(),
					"expected alertmanager ingress rule on alarm server NetworkPolicy")

				// Database should NOT allow ingress-controller or monitoring traffic but SHOULD allow same-namespace traffic.
				dbNP := &networkingv1.NetworkPolicy{}
				err = reconciler.Client.Get(context.TODO(), types.NamespacedName{
					Name:      ctlrutils.InventoryDatabaseServerName,
					Namespace: ctlrutils.InventoryNamespace,
				}, dbNP)
				Expect(err).ToNot(HaveOccurred())
				Expect(hasIngressControllerRule(dbNP)).To(BeFalse(),
					"database NetworkPolicy should not allow ingress-controller traffic")
				Expect(hasMonitoringRule(dbNP)).To(BeFalse(),
					"database NetworkPolicy should not allow monitoring traffic")
				Expect(hasSameNamespaceRule(dbNP)).To(BeTrue(),
					"database NetworkPolicy should allow same-namespace traffic")
			},
		),
		Entry(
			"Postgres ConfigMap contains TLS profile settings and deployment has tls-profile-hash",
			[]client.Object{
				&inventoryv1alpha1.Inventory{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "oran-o2ims-sample-1",
						Namespace:         constants.DefaultNamespace,
						CreationTimestamp: metav1.Now(),
					},
					Spec: inventoryv1alpha1.InventorySpec{},
				},
			},
			reconcile.Request{
				NamespacedName: types.NamespacedName{
					Namespace: ctlrutils.InventoryNamespace,
					Name:      "oran-o2ims-sample-1",
				},
			},
			func(result ctrl.Result, reconciler *Reconciler) {
				Expect(result).To(Equal(ctrl.Result{RequeueAfter: 5 * time.Minute}))

				pgConfKey := types.NamespacedName{
					Name:      ctlrutils.InventoryDatabaseServerName + "-config",
					Namespace: ctlrutils.InventoryNamespace,
				}
				pgDeployKey := types.NamespacedName{
					Name:      ctlrutils.InventoryDatabaseServerName,
					Namespace: ctlrutils.InventoryNamespace,
				}
				req := reconcile.Request{
					NamespacedName: types.NamespacedName{
						Namespace: ctlrutils.InventoryNamespace,
						Name:      "oran-o2ims-sample-1",
					},
				}

				// --- Phase 1: Base reconcile (no TLS profile set) ---
				// Static PG18 TLS controls are always appended; dynamic settings are not.
				cm := &corev1.ConfigMap{}
				err := reconciler.Client.Get(context.TODO(), pgConfKey, cm)
				Expect(err).ToNot(HaveOccurred())
				Expect(cm.Data).To(HaveKey("postgresql.conf"))
				pgConf := cm.Data["postgresql.conf"]
				Expect(pgConf).ToNot(ContainSubstring("ssl_min_protocol_version"))
				Expect(pgConf).ToNot(ContainSubstring("ssl_ciphers"))
				Expect(pgConf).To(ContainSubstring("ssl_tls13_ciphers"))
				Expect(pgConf).ToNot(ContainSubstring("ssl_groups"),
					"ssl_groups should not be set when TLSGroups is empty")

				// --- Phase 2: Mixed cipher list (Intermediate-style with TLS 1.2 + 1.3 ciphers) ---
				reconciler.TLSMinVersion = "VersionTLS12"
				reconciler.TLSProfileHash = "intermediate-hash"
				reconciler.TLSCiphers = "TLS_AES_128_GCM_SHA256,TLS_AES_256_GCM_SHA384,ECDHE-RSA-AES128-GCM-SHA256,ECDHE-RSA-AES256-GCM-SHA384"
				reconciler.TLSGroups = "X25519MLKEM768,X25519,secp256r1,secp384r1"
				_, err = reconciler.Reconcile(context.TODO(), req)
				Expect(err).ToNot(HaveOccurred())

				err = reconciler.Client.Get(context.TODO(), pgConfKey, cm)
				Expect(err).ToNot(HaveOccurred())
				pgConf = cm.Data["postgresql.conf"]
				Expect(pgConf).To(ContainSubstring("ssl_min_protocol_version = 'TLSv1.2'"))
				Expect(pgConf).To(ContainSubstring(
					"ssl_ciphers = 'ECDHE-RSA-AES128-GCM-SHA256:ECDHE-RSA-AES256-GCM-SHA384'"))
				Expect(pgConf).To(ContainSubstring(
					"ssl_tls13_ciphers = 'TLS_AES_256_GCM_SHA384:TLS_CHACHA20_POLY1305_SHA256:TLS_AES_128_GCM_SHA256'"))
				Expect(pgConf).ToNot(ContainSubstring("TLS_AES_128_CCM_SHA256"))
				Expect(pgConf).To(ContainSubstring(
					"ssl_groups = 'X25519MLKEM768:X25519:prime256v1:secp384r1'"))

				deployment := &appsv1.Deployment{}
				err = reconciler.Client.Get(context.TODO(), pgDeployKey, deployment)
				Expect(err).ToNot(HaveOccurred())
				Expect(deployment.Spec.Template.Annotations).To(
					HaveKeyWithValue("ocloud.openshift.io/tls-profile-hash", "intermediate-hash"))

				// --- Phase 3: Modern profile (TLS 1.3 only — no TLS 1.2 ciphers) ---
				reconciler.TLSMinVersion = "VersionTLS13"
				reconciler.TLSProfileHash = "modern-hash"
				reconciler.TLSCiphers = "TLS_AES_128_GCM_SHA256,TLS_AES_256_GCM_SHA384,TLS_CHACHA20_POLY1305_SHA256"
				reconciler.TLSGroups = "X25519MLKEM768,X25519,secp256r1,secp384r1"
				_, err = reconciler.Reconcile(context.TODO(), req)
				Expect(err).ToNot(HaveOccurred())

				err = reconciler.Client.Get(context.TODO(), pgConfKey, cm)
				Expect(err).ToNot(HaveOccurred())
				pgConf = cm.Data["postgresql.conf"]
				Expect(pgConf).To(ContainSubstring("ssl_min_protocol_version = 'TLSv1.3'"))
				Expect(pgConf).ToNot(ContainSubstring("ssl_ciphers ="),
					"Modern profile has no TLS 1.2 ciphers; ssl_ciphers should not be set")
				Expect(pgConf).To(ContainSubstring("ssl_tls13_ciphers"))
				Expect(pgConf).To(ContainSubstring(
					"ssl_groups = 'X25519MLKEM768:X25519:prime256v1:secp384r1'"))

				err = reconciler.Client.Get(context.TODO(), pgDeployKey, deployment)
				Expect(err).ToNot(HaveOccurred())
				Expect(deployment.Spec.Template.Annotations).To(
					HaveKeyWithValue("ocloud.openshift.io/tls-profile-hash", "modern-hash"),
					"annotation should update on profile change to trigger rolling restart")

				// --- Phase 4: Group-only change (same ciphers, different groups) ---
				reconciler.TLSProfileHash = "modern-groups-changed-hash"
				reconciler.TLSGroups = "X25519,secp256r1"
				_, err = reconciler.Reconcile(context.TODO(), req)
				Expect(err).ToNot(HaveOccurred())

				err = reconciler.Client.Get(context.TODO(), pgConfKey, cm)
				Expect(err).ToNot(HaveOccurred())
				pgConf = cm.Data["postgresql.conf"]
				Expect(pgConf).To(ContainSubstring(
					"ssl_groups = 'X25519:prime256v1'"),
					"ssl_groups should reflect the new group list")
				Expect(pgConf).ToNot(ContainSubstring("X25519MLKEM768"),
					"ML-KEM should not be present after group-only change")

				err = reconciler.Client.Get(context.TODO(), pgDeployKey, deployment)
				Expect(err).ToNot(HaveOccurred())
				Expect(deployment.Spec.Template.Annotations).To(
					HaveKeyWithValue("ocloud.openshift.io/tls-profile-hash", "modern-groups-changed-hash"),
					"annotation should update on group-only change")

				// Verify TLS_PROFILE_GROUPS propagated to a Go service deployment
				svcDeployKey := types.NamespacedName{
					Name:      ctlrutils.InventoryResourceServerName,
					Namespace: ctlrutils.InventoryNamespace,
				}
				svcDeploy := &appsv1.Deployment{}
				err = reconciler.Client.Get(context.TODO(), svcDeployKey, svcDeploy)
				Expect(err).ToNot(HaveOccurred())
				var groupsEnvValue string
				for _, env := range svcDeploy.Spec.Template.Spec.Containers[0].Env {
					if env.Name == ctlrutils.TLSProfileGroupsEnvName {
						groupsEnvValue = env.Value
						break
					}
				}
				Expect(groupsEnvValue).To(Equal("X25519,secp256r1"),
					"TLS_PROFILE_GROUPS should reflect the updated groups on Go service pods")
			},
		),
		Entry(
			"Inventory status is refreshed while a server is not ready",
			[]client.Object{
				&inventoryv1alpha1.Inventory{
					ObjectMeta: metav1.ObjectMeta{
						Name:              "oran-o2ims-sample-1",
						Namespace:         ctlrutils.InventoryNamespace,
						CreationTimestamp: metav1.Now(),
					},
					Spec: inventoryv1alpha1.InventorySpec{},
				},
			},
			reconcile.Request{
				NamespacedName: types.NamespacedName{
					Namespace: ctlrutils.InventoryNamespace,
					Name:      "oran-o2ims-sample-1",
				},
			},
			func(result ctrl.Result, reconciler *Reconciler) {
				Expect(result).To(Equal(ctrl.Result{RequeueAfter: 5 * time.Minute}))

				pod := &corev1.Pod{}
				err := reconciler.Client.Get(context.TODO(), types.NamespacedName{
					Name:      ctlrutils.HardwareManagerServerName,
					Namespace: ctlrutils.InventoryNamespace,
				}, pod)
				Expect(err).ToNot(HaveOccurred())
				for i := range pod.Status.Conditions {
					if pod.Status.Conditions[i].Type == corev1.PodReady {
						pod.Status.Conditions[i].Status = corev1.ConditionFalse
					}
				}
				Expect(reconciler.Client.Status().Update(context.TODO(), pod)).To(Succeed())

				updatedPod := &corev1.Pod{}
				Expect(reconciler.Client.Get(context.TODO(), types.NamespacedName{
					Name:      ctlrutils.HardwareManagerServerName,
					Namespace: ctlrutils.InventoryNamespace,
				}, updatedPod)).To(Succeed())
				podReady := corev1.ConditionTrue
				for _, condition := range updatedPod.Status.Conditions {
					if condition.Type == corev1.PodReady {
						podReady = condition.Status
					}
				}
				Expect(podReady).To(Equal(corev1.ConditionFalse))

				req := reconcile.Request{
					NamespacedName: types.NamespacedName{
						Namespace: ctlrutils.InventoryNamespace,
						Name:      "oran-o2ims-sample-1",
					},
				}
				result, err = reconciler.Reconcile(context.TODO(), req)
				Expect(err).ToNot(HaveOccurred())
				Expect(result).To(Equal(ctrl.Result{RequeueAfter: 30 * time.Second}))

				inv := &inventoryv1alpha1.Inventory{}
				err = reconciler.Client.Get(context.TODO(), types.NamespacedName{
					Name:      "oran-o2ims-sample-1",
					Namespace: ctlrutils.InventoryNamespace,
				}, inv)
				Expect(err).ToNot(HaveOccurred())
				ready := meta.FindStatusCondition(
					inv.Status.Conditions,
					string(ctlrutils.InventoryConditionTypes.Ready))
				Expect(ready).ToNot(BeNil(),
					"InventoryReady must be reported even while a server is unready")
				Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			},
		),
	)
})

var _ = Describe("Inventory readiness status", func() {
	const invName = "oran-o2ims-sample-1"

	newTask := func(objs ...client.Object) *reconcilerTask {
		inv := &inventoryv1alpha1.Inventory{
			ObjectMeta: metav1.ObjectMeta{
				Name:      invName,
				Namespace: ctlrutils.InventoryNamespace,
			},
		}
		all := append([]client.Object{inv}, objs...)
		return &reconcilerTask{
			client: fakeclient.GetFakeClientFromObjects(all...),
			logger: logger,
			object: inv,
		}
	}

	allAvailable := func(available func(string) corev1.ConditionStatus) []client.Object {
		objs := []client.Object{}
		for _, name := range inventoryServerNames {
			objs = append(objs, makeDeployment(name, available(name)))
		}
		return objs
	}

	allReady := func() []client.Object {
		return allAvailable(func(string) corev1.ConditionStatus {
			return corev1.ConditionTrue
		})
	}

	// seedReady starts a task from a fully ready Inventory so that tests can
	// verify stale observations are replaced or cleared by the next scan.
	seedReady := func(task *reconcilerTask) {
		for _, name := range inventoryServerNames {
			meta.SetStatusCondition(&task.object.Status.Conditions, metav1.Condition{
				Type:    string(ctlrutils.MapAvailableDeploymentNameConditionType[name]),
				Status:  metav1.ConditionTrue,
				Reason:  "MinimumReplicasAvailable",
				Message: "Deployment has minimum availability.",
			})
		}
		meta.SetStatusCondition(&task.object.Status.Conditions, metav1.Condition{
			Type:    string(ctlrutils.InventoryConditionTypes.Ready),
			Status:  metav1.ConditionTrue,
			Reason:  string(ctlrutils.InventoryConditionReasons.DeploymentsReady),
			Message: "All O-Cloud Manager Deployments are available",
		})
	}

	serverEntries := []any{
		Entry("resource server", ctlrutils.InventoryResourceServerName),
		Entry("cluster server", ctlrutils.InventoryClusterServerName),
		Entry("alarms server", ctlrutils.InventoryAlarmServerName),
		Entry("artifacts server", ctlrutils.InventoryArtifactsServerName),
		Entry("provisioning server", ctlrutils.InventoryProvisioningServerName),
		Entry("database", ctlrutils.InventoryDatabaseServerName),
		Entry("hardware manager", ctlrutils.HardwareManagerServerName),
	}

	describeServersTable := func(description string, body func(string)) {
		args := append([]any{body}, serverEntries...)
		DescribeTable(description, args...)
	}

	It("reports ready when every server deployment is available", func() {
		task := newTask(allReady()...)

		Expect(task.updateInventoryDeploymentStatus(context.TODO())).To(Succeed())

		hw := meta.FindStatusCondition(
			task.object.Status.Conditions,
			string(ctlrutils.InventoryConditionTypes.HardwareManagerServerAvailable))
		Expect(hw).ToNot(BeNil())
		Expect(hw.Status).To(Equal(metav1.ConditionTrue))

		ready := meta.FindStatusCondition(
			task.object.Status.Conditions,
			string(ctlrutils.InventoryConditionTypes.Ready))
		Expect(ready).ToNot(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionTrue))
		Expect(ready.Reason).To(Equal(string(ctlrutils.InventoryConditionReasons.DeploymentsReady)))
	})

	It("reports not ready when the hardware manager is unavailable", func() {
		task := newTask(allAvailable(func(name string) corev1.ConditionStatus {
			if name == ctlrutils.HardwareManagerServerName {
				return corev1.ConditionFalse
			}
			return corev1.ConditionTrue
		})...)

		Expect(task.updateInventoryDeploymentStatus(context.TODO())).To(Succeed())

		hw := meta.FindStatusCondition(
			task.object.Status.Conditions,
			string(ctlrutils.InventoryConditionTypes.HardwareManagerServerAvailable))
		Expect(hw).ToNot(BeNil())
		Expect(hw.Status).To(Equal(metav1.ConditionFalse))

		ready := meta.FindStatusCondition(
			task.object.Status.Conditions,
			string(ctlrutils.InventoryConditionTypes.Ready))
		Expect(ready).ToNot(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))
		Expect(ready.Reason).To(Equal(string(ctlrutils.InventoryConditionReasons.DeploymentsNotReady)))
	})

	describeServersTable("clears a retained Available condition when the Deployment lookup fails",
		func(serverName string) {
			objs := []client.Object{}
			for _, name := range inventoryServerNames {
				if name == serverName {
					continue
				}
				objs = append(objs, makeDeployment(name, corev1.ConditionTrue))
			}
			task := newTask(objs...)
			seedReady(task)

			Expect(task.updateInventoryDeploymentStatus(context.TODO())).To(Succeed())

			Expect(meta.FindStatusCondition(
				task.object.Status.Conditions,
				string(ctlrutils.MapAvailableDeploymentNameConditionType[serverName]))).To(BeNil(),
				"a Deployment lookup failure must not retain an earlier Available condition")

			// The shared Error condition must survive the remaining successful
			// lookups, regardless of where this server appears in the scan.
			errCondition := meta.FindStatusCondition(
				task.object.Status.Conditions,
				string(ctlrutils.InventoryConditionTypes.Error))
			Expect(errCondition).ToNot(BeNil())
			Expect(errCondition.Status).To(Equal(metav1.ConditionTrue))
			Expect(errCondition.Reason).To(Equal(string(ctlrutils.InventoryConditionReasons.DeploymentNotFound)))

			ready := meta.FindStatusCondition(
				task.object.Status.Conditions,
				string(ctlrutils.InventoryConditionTypes.Ready))
			Expect(ready).ToNot(BeNil())
			Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			Expect(ready.Reason).To(Equal(string(ctlrutils.InventoryConditionReasons.DeploymentsNotReady)))
		})

	describeServersTable("clears a retained Available condition when the Deployment has not reported one",
		func(serverName string) {
			objs := []client.Object{}
			for _, name := range inventoryServerNames {
				if name == serverName {
					objs = append(objs, &appsv1.Deployment{
						ObjectMeta: metav1.ObjectMeta{
							Name:      name,
							Namespace: ctlrutils.InventoryNamespace,
						},
					})
					continue
				}
				objs = append(objs, makeDeployment(name, corev1.ConditionTrue))
			}
			task := newTask(objs...)
			seedReady(task)

			Expect(task.updateInventoryDeploymentStatus(context.TODO())).To(Succeed())

			Expect(meta.FindStatusCondition(
				task.object.Status.Conditions,
				string(ctlrutils.MapAvailableDeploymentNameConditionType[serverName]))).To(BeNil(),
				"a Deployment without an Available condition must not retain an earlier Available condition")

			ready := meta.FindStatusCondition(
				task.object.Status.Conditions,
				string(ctlrutils.InventoryConditionTypes.Ready))
			Expect(ready).ToNot(BeNil())
			Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			Expect(ready.Reason).To(Equal(string(ctlrutils.InventoryConditionReasons.DeploymentsNotReady)))
		})

	It("returns no requeue when every server pod is ready", func() {
		pods := []client.Object{}
		for _, name := range inventoryServerNames {
			pods = append(pods, makePod(ctlrutils.InventoryNamespace, name))
		}
		task := newTask(pods...)

		result, err := task.checkForPodReadyStatus(context.TODO())
		Expect(err).ToNot(HaveOccurred())
		Expect(result).To(Equal(ctrl.Result{}))
	})

	describeServersTable("returns a short requeue when a server pod is not ready",
		func(serverName string) {
			pods := []client.Object{}
			for _, name := range inventoryServerNames {
				pod := makePod(ctlrutils.InventoryNamespace, name)
				if name == serverName {
					pod.Status.Conditions[0].Status = corev1.ConditionFalse
				}
				pods = append(pods, pod)
			}
			task := newTask(pods...)

			result, err := task.checkForPodReadyStatus(context.TODO())
			Expect(err).ToNot(HaveOccurred())
			Expect(result).To(Equal(ctrl.Result{RequeueAfter: 30 * time.Second}))
		})

	It("ignores unready pods that are not inventory servers", func() {
		pods := []client.Object{}
		for _, name := range inventoryServerNames {
			pods = append(pods, makePod(ctlrutils.InventoryNamespace, name))
		}

		noAppLabel := &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "no-app-label",
				Namespace: ctlrutils.InventoryNamespace,
			},
			Status: corev1.PodStatus{Conditions: []corev1.PodCondition{
				{Type: corev1.PodReady, Status: corev1.ConditionFalse},
			}},
		}
		otherApp := makePod(ctlrutils.InventoryNamespace, "some-other-server")
		otherApp.Status.Conditions[0].Status = corev1.ConditionFalse
		pods = append(pods, noAppLabel, otherApp)

		task := newTask(pods...)

		result, err := task.checkForPodReadyStatus(context.TODO())
		Expect(err).ToNot(HaveOccurred())
		Expect(result).To(Equal(ctrl.Result{}))
	})

	It("treats a server pod without a PodReady condition as ready", func() {
		pods := []client.Object{}
		for _, name := range inventoryServerNames {
			pod := makePod(ctlrutils.InventoryNamespace, name)
			pod.Status.Conditions = nil
			pods = append(pods, pod)
		}
		task := newTask(pods...)

		result, err := task.checkForPodReadyStatus(context.TODO())
		Expect(err).ToNot(HaveOccurred())
		Expect(result).To(Equal(ctrl.Result{}))
	})

	describeServersTable("reports not ready when a single server is unavailable",
		func(serverName string) {
			task := newTask(allAvailable(func(name string) corev1.ConditionStatus {
				if name == serverName {
					return corev1.ConditionFalse
				}
				return corev1.ConditionTrue
			})...)

			Expect(task.updateInventoryDeploymentStatus(context.TODO())).To(Succeed())

			ready := meta.FindStatusCondition(
				task.object.Status.Conditions,
				string(ctlrutils.InventoryConditionTypes.Ready))
			Expect(ready).ToNot(BeNil())
			Expect(ready.Status).To(Equal(metav1.ConditionFalse))
			Expect(ready.Reason).To(Equal(string(ctlrutils.InventoryConditionReasons.DeploymentsNotReady)))
		})

	It("transitions from not ready to ready", func() {
		task := newTask(allAvailable(func(name string) corev1.ConditionStatus {
			if name == ctlrutils.HardwareManagerServerName {
				return corev1.ConditionFalse
			}
			return corev1.ConditionTrue
		})...)

		Expect(task.updateInventoryDeploymentStatus(context.TODO())).To(Succeed())
		ready := meta.FindStatusCondition(
			task.object.Status.Conditions,
			string(ctlrutils.InventoryConditionTypes.Ready))
		Expect(ready).ToNot(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse))

		deployment := &appsv1.Deployment{}
		Expect(task.client.Get(context.TODO(), types.NamespacedName{
			Name:      ctlrutils.HardwareManagerServerName,
			Namespace: ctlrutils.InventoryNamespace,
		}, deployment)).To(Succeed())
		for i := range deployment.Status.Conditions {
			if deployment.Status.Conditions[i].Type == appsv1.DeploymentAvailable {
				deployment.Status.Conditions[i].Status = corev1.ConditionTrue
			}
		}
		Expect(task.client.Status().Update(context.TODO(), deployment)).To(Succeed())

		Expect(task.updateInventoryDeploymentStatus(context.TODO())).To(Succeed())
		ready = meta.FindStatusCondition(
			task.object.Status.Conditions,
			string(ctlrutils.InventoryConditionTypes.Ready))
		Expect(ready).ToNot(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionTrue))
		Expect(ready.Reason).To(Equal(string(ctlrutils.InventoryConditionReasons.DeploymentsReady)))
	})

	It("does not duplicate conditions when called repeatedly", func() {
		task := newTask(allReady()...)

		Expect(task.updateInventoryDeploymentStatus(context.TODO())).To(Succeed())
		Expect(task.updateInventoryDeploymentStatus(context.TODO())).To(Succeed())

		counts := map[string]int{}
		for _, condition := range task.object.Status.Conditions {
			counts[condition.Type]++
		}
		Expect(counts[string(ctlrutils.InventoryConditionTypes.Ready)]).To(Equal(1))
		for _, name := range inventoryServerNames {
			Expect(counts[string(ctlrutils.MapAvailableDeploymentNameConditionType[name])]).To(Equal(1))
		}
	})

	It("never writes a condition with an empty type", func() {
		task := newTask(allReady()...)

		Expect(task.updateInventoryDeploymentStatus(context.TODO())).To(Succeed())
		for _, condition := range task.object.Status.Conditions {
			Expect(condition.Type).ToNot(BeEmpty())
			Expect(condition.Reason).ToNot(BeEmpty())
		}
	})

	It("leaves unrelated conditions untouched", func() {
		task := newTask(allReady()...)
		meta.SetStatusCondition(&task.object.Status.Conditions, metav1.Condition{
			Type:    string(ctlrutils.InventoryConditionTypes.SmoRegistrationCompleted),
			Status:  metav1.ConditionTrue,
			Reason:  string(ctlrutils.InventoryConditionReasons.SmoRegistrationSuccessful),
			Message: "registered",
		})

		Expect(task.updateInventoryDeploymentStatus(context.TODO())).To(Succeed())

		smo := meta.FindStatusCondition(
			task.object.Status.Conditions,
			string(ctlrutils.InventoryConditionTypes.SmoRegistrationCompleted))
		Expect(smo).ToNot(BeNil())
		Expect(smo.Status).To(Equal(metav1.ConditionTrue))
	})

	It("has a condition mapping for every inventory server", func() {
		seen := map[string]bool{}
		for _, name := range inventoryServerNames {
			Expect(seen[name]).To(BeFalse(), "duplicate server in inventoryServerNames: %s", name)
			seen[name] = true
			Expect(ctlrutils.MapAvailableDeploymentNameConditionType[name]).ToNot(BeEmpty())
			Expect(ctlrutils.MapErrorDeploymentNameConditionType[name]).ToNot(BeEmpty())
		}
	})

	It("records a hardware manager error condition for argument failures", func() {
		task := newTask()

		Expect(task.updateInventoryUsedConfigStatus(
			context.TODO(),
			ctlrutils.HardwareManagerServerName,
			nil,
			ctlrutils.InventoryConditionReasons.ServerArgumentsError,
			errors.New("invalid arguments"),
		)).To(Succeed())

		errCondition := meta.FindStatusCondition(
			task.object.Status.Conditions,
			string(ctlrutils.InventoryConditionTypes.HardwareManagerServerError))
		Expect(errCondition).ToNot(BeNil())
		Expect(errCondition.Status).To(Equal(metav1.ConditionTrue))
		Expect(errCondition.Reason).ToNot(BeEmpty())
	})

	It("persists readiness when reconciliation exits early", func() {
		Expect(os.Setenv(constants.PostgresImageName, "postgres:test")).To(Succeed())
		DeferCleanup(func() { _ = os.Unsetenv(constants.PostgresImageName) })

		ingressHost := "apps.example.com"
		cloudID := "test-cloud-id"

		inv := &inventoryv1alpha1.Inventory{
			ObjectMeta: metav1.ObjectMeta{
				Name:      invName,
				Namespace: ctlrutils.InventoryNamespace,
			},
			Spec: inventoryv1alpha1.InventorySpec{
				CloudID: &cloudID,
				IngressConfig: &inventoryv1alpha1.IngressConfig{
					IngressHost: &ingressHost,
				},
				// An unreachable URL makes SMO registration fail after every
				// Deployment has been set up, which is the early return that
				// previously skipped the readiness refresh.
				SmoConfig: &inventoryv1alpha1.SmoConfig{
					URL:                  "http://127.0.0.1:1",
					RegistrationEndpoint: "/registration",
				},
			},
		}

		objs := []client.Object{
			inv,
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ctlrutils.InventoryNamespace}},
			&corev1.Service{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "search-search-api",
					Namespace: "open-cluster-management",
					Labels:    map[string]string{ctlrutils.SearchApiLabelKey: ctlrutils.SearchApiLabelValue},
				},
				Spec: corev1.ServiceSpec{
					Type: corev1.ServiceTypeClusterIP,
					Ports: []corev1.ServicePort{
						{Port: 4010, Name: "search-api"},
					},
				},
			},
			&openshiftv1.ClusterVersion{ObjectMeta: metav1.ObjectMeta{Name: "version"}},
		}
		for _, name := range inventoryServerNames {
			objs = append(objs, makePod(ctlrutils.InventoryNamespace, name))
		}

		task := &reconcilerTask{
			client: fakeclient.GetFakeClientFromObjects(objs...),
			logger: logger,
			object: inv,
		}
		seedReady(task)

		_, err := task.run(context.TODO())
		Expect(err).To(HaveOccurred())

		// The exit happened after every server Deployment was set up, so the
		// deferred refresh had a complete Deployment set to inspect.
		for _, name := range inventoryServerNames {
			deployment := &appsv1.Deployment{}
			Expect(task.client.Get(context.TODO(), types.NamespacedName{
				Name:      name,
				Namespace: ctlrutils.InventoryNamespace,
			}, deployment)).To(Succeed())
		}

		ready := meta.FindStatusCondition(
			task.object.Status.Conditions,
			string(ctlrutils.InventoryConditionTypes.Ready))
		Expect(ready).ToNot(BeNil())
		Expect(ready.Status).To(Equal(metav1.ConditionFalse),
			"the readiness refresh must run even when reconciliation exits early")
		Expect(ready.Reason).To(Equal(string(ctlrutils.InventoryConditionReasons.DeploymentsNotReady)))

		// The persisted SMO failure must use a reason the CRD accepts, or the
		// whole status update (including InventoryReady) is rejected.
		smo := meta.FindStatusCondition(
			task.object.Status.Conditions,
			string(ctlrutils.InventoryConditionTypes.SmoRegistrationCompleted))
		Expect(smo).ToNot(BeNil())
		Expect(smo.Status).To(Equal(metav1.ConditionFalse))
		Expect(smo.Reason).To(Equal(string(ctlrutils.InventoryConditionReasons.SmoRegistrationFailed)))
		Expect(smo.Message).To(ContainSubstring("http://127.0.0.1:1"))
	})
})
