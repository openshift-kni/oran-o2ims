/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package v1alpha1

import (
	"context"

	"github.com/openshift-kni/oran-o2ims/internal/validation"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	hwmgmtv1alpha1 "github.com/openshift-kni/oran-o2ims/api/hardwaremanagement/v1alpha1"
	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const testTemplate = `{
	"properties": {
	  "nodeClusterName": {
		"type": "string"
	  },
	  "oCloudSiteId": {
		"type": "string"
	  },
	  "policyTemplateParameters": {
		"description": "policyTemplateParameters.",
		"properties": {
		  "sriov-network-vlan-1": {
			"type": "string"
		  },
		  "install-plan-approval": {
			"type": "string",
			"default": "Automatic"
		  }
		}
	  },
	  "clusterInstanceParameters": {
		"description": "clusterInstanceParameters.",
		"properties": {
		  "additionalNTPSources": {
			"description": "AdditionalNTPSources.",
			"items": {
			  "type": "string"
			},
			"type": "array"
		  }
		}
	  },
	  "hwMgmtParameters": {
		"description": "hwMgmtParameters allows overriding hardware management defaults.",
		"type": "object",
		"properties": {
		  "hardwareProvisioningTimeout": {
			"type": "string"
		  },
		  "nodeGroupData": {
			"type": "array",
			"items": {
			  "type": "object",
			  "required": ["name"],
			  "properties": {
				"name": {"type": "string"},
				"role": {"type": "string"},
				"hwProfile": {"type": "string"},
				"resourcePoolId": {"type": "string"},
				"resourceSelector": {"type": "object", "additionalProperties": {"type": "string"}}
			  }
			}
		  }
		}
	  }
	},
	"required": [
	  "nodeClusterName",
	  "oCloudSiteId",
	  "policyTemplateParameters",
	  "clusterInstanceParameters"
	],
	"type": "object"
  }`

var _ = Describe("ProvisioningRequestValidator", func() {
	var (
		ctx        context.Context
		validator  *provisioningRequestValidator
		oldPr      *provisioningv1alpha1.ProvisioningRequest
		newPr      *provisioningv1alpha1.ProvisioningRequest
		fakeClient client.Client
	)

	BeforeEach(func() {
		ctx = context.TODO()
		fakeClient = fake.NewClientBuilder().WithScheme(s).
			WithStatusSubresource(
				&provisioningv1alpha1.ClusterTemplate{},
				&provisioningv1alpha1.ProvisioningRequest{},
			).Build()

		validator = &provisioningRequestValidator{
			Client: fakeClient,
		}

		oldPr = &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{
				Name: "123e4567-e89b-12d3-a456-426614174000",
			},
			Spec: provisioningv1alpha1.ProvisioningRequestSpec{
				Name:            "cluster-1",
				TemplateName:    "default~clustertemplate-a",
				TemplateVersion: "v1.0.1",
				TemplateParameters: runtime.RawExtension{Raw: []byte(`{
					"oCloudSiteId": "local-123",
					"nodeClusterName": "exampleCluster",
					"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
					"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
					}`)},
			},
		}

		// Copy the old PR to serve as a base for new PR
		newPr = oldPr.DeepCopy()
	})

	DescribeTable("requires a namespaced ClusterTemplate reference on create and update",
		func(reference string) {
			newPr.Spec.TemplateName = reference
			_, err := validator.ValidateCreate(ctx, newPr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("spec.templateName must use the required namespace~name format"))

			_, err = validator.ValidateUpdate(ctx, oldPr, newPr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("spec.templateName must use the required namespace~name format"))
		},
		Entry("missing namespace and separator", "clustertemplate-a"),
		Entry("empty namespace", "~clustertemplate-a"),
		Entry("empty template base name", "default~"),
		Entry("multiple separators", "default~clustertemplate~a"),
		Entry("invalid namespace", "invalid.namespace~clustertemplate-a"),
	)

	Describe("seed generation", func() {
		BeforeEach(func() {
			ct := &provisioningv1alpha1.ClusterTemplate{
				ObjectMeta: metav1.ObjectMeta{Name: "seed-template.v1", Namespace: "default"},
				Spec: provisioningv1alpha1.ClusterTemplateSpec{
					Name: "seed-template", Version: "v1",
					TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
						UpgradeDefaults: runtime.RawExtension{Raw: []byte(`{"seedGeneration":{"seedImage":"quay.io/example/seed:4.22","seedAuthSecretRef":{"name":"push-auth"}}}`)},
					},
					TemplateParameterSchema: runtime.RawExtension{Raw: []byte(testTemplate)},
				},
				Status: provisioningv1alpha1.ClusterTemplateStatus{Conditions: []metav1.Condition{{
					Type: string(provisioningv1alpha1.CTconditionTypes.Validated), Status: metav1.ConditionTrue,
				}}},
			}
			Expect(fakeClient.Create(ctx, ct)).To(Succeed())
			newPr.Spec.TemplateName = "default~seed-template"
			newPr.Spec.TemplateVersion = "v1"
		})

		It("accepts creation when seed generation comes from template defaults", func() {
			_, err := validator.ValidateCreate(ctx, newPr)
			Expect(err).ToNot(HaveOccurred())
		})

		It("validates against the template in the requested namespace", func() {
			other := &provisioningv1alpha1.ClusterTemplate{}
			Expect(fakeClient.Get(ctx, client.ObjectKey{Name: "seed-template.v1", Namespace: "default"}, other)).To(Succeed())
			other.Namespace = "another-tenant"
			other.ResourceVersion = ""
			other.Spec.TemplateParameterSchema.Raw = []byte(`{"type":"object","properties":{"otherTenantInput":{"type":"string"}},"required":["otherTenantInput"]}`)
			Expect(fakeClient.Create(ctx, other)).To(Succeed())

			_, err := validator.ValidateCreate(ctx, newPr)
			Expect(err).ToNot(HaveOccurred())
		})

		It("accepts ISO generation from template defaults", func() {
			ct := &provisioningv1alpha1.ClusterTemplate{}
			Expect(fakeClient.Get(ctx, client.ObjectKey{Name: "seed-template.v1", Namespace: "default"}, ct)).To(Succeed())
			ct.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{"seedImage":"quay.io/example/seed:4.22","seedAuthSecretRef":{"name":"push-auth"},"liveISO":{"releaseImage":"quay.io/ocp/release:4.22","installationDisk":"/dev/sda","uploadSecretRef":{"name":"upload"},"urlBase":"https://iso.example.test/images/"}}}`)
			Expect(fakeClient.Update(ctx, ct)).To(Succeed())
			_, err := validator.ValidateCreate(ctx, newPr)
			Expect(err).ToNot(HaveOccurred())
		})

		It("accepts a seed image override in request parameters", func() {
			newPr.Spec.TemplateParameters.Raw = []byte(`{
				"nodeClusterName":"exampleCluster",
				"oCloudSiteId":"local-123",
				"clusterInstanceParameters":{"additionalNTPSources":["1.1.1.1"]},
				"policyTemplateParameters":{"sriov-network-vlan-1":"140"},
				"upgradeParameters":{"seedGeneration":{"seedImage":"quay.io/example/seed:override"}}
			}`)

			_, err := validator.ValidateCreate(ctx, newPr)
			Expect(err).ToNot(HaveOccurred())
		})

		It("accepts an update selecting a seed generation template before the run starts", func() {
			_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
			Expect(err).ToNot(HaveOccurred())
		})
	})

	Describe("ValidateUpdate", func() {
		const (
			testClusterTemplateB = "clustertemplate-b"
			testVersionB         = "v1.0.2"
		)

		BeforeEach(func() {
			// Create a new ClusterTemplate
			newCt := &provisioningv1alpha1.ClusterTemplate{
				ObjectMeta: metav1.ObjectMeta{
					Name:      testClusterTemplateB + "." + testVersionB,
					Namespace: "default",
				},
				Spec: provisioningv1alpha1.ClusterTemplateSpec{
					Name:       testClusterTemplateB,
					Version:    testVersionB,
					TemplateID: "57b39bda-ac56-4143-9b10-d1a71517d04f",
					TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
						ClusterInstanceDefaults: "clusterinstance-defaults-v1",
						PolicyTemplateDefaults:  "policytemplate-defaults-v1",
					},
					TemplateParameterSchema: runtime.RawExtension{Raw: []byte(testTemplate)},
				},
				Status: provisioningv1alpha1.ClusterTemplateStatus{
					Conditions: []metav1.Condition{
						{
							Type:   string(provisioningv1alpha1.CTconditionTypes.Validated),
							Status: metav1.ConditionTrue,
						},
					},
				},
			}
			Expect(fakeClient.Create(ctx, newCt)).To(Succeed())
		})

		Context("when spec.templateName or spec.templateVersion is changed", func() {
			BeforeEach(func() {
				newPr.Spec.TemplateName = "default~" + testClusterTemplateB
				newPr.Spec.TemplateVersion = testVersionB
			})

			It("should allow the change when the ProvisioningRequest is fulfilled", func() {
				newPr.Status.ProvisioningStatus.ProvisioningPhase = provisioningv1alpha1.StateFulfilled
				_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
				Expect(err).ToNot(HaveOccurred())
			})

			It("should allow the change when the ProvisioningRequest is failed", func() {
				newPr.Status.ProvisioningStatus.ProvisioningPhase = provisioningv1alpha1.StateFailed
				_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
				Expect(err).ToNot(HaveOccurred())
			})
		})

		Context("ClusterInstance Immutable Fields Validation", func() {
			BeforeEach(func() {
				// Create a ClusterTemplate with schema for validation
				testSchema := `{
				"properties": {
					"nodeClusterName": {
						"type": "string"
					},
					"oCloudSiteId": {
						"type": "string"
					},
					"policyTemplateParameters": {
						"type": "object",
						"properties": {
							"sriov-network-vlan-1": {
								"type": "string"
							}
						}
					},
					"clusterInstanceParameters": {
						"type": "object",
						"properties": {
							"clusterName": {
								"type": "string"
							},
							"baseDomain": {
								"type": "string"
							},
							"nodeGroups": {
								"type": "array",
								"items": {
									"type": "object",
									"properties": {
										"name": {
											"type": "string"
										},
										"nodes": {
											"type": "array",
											"items": {
												"type": "object",
												"properties": {
													"hostName": {
														"type": "string"
													}
												}
											}
										}
									}
								}
							},
							"extraAnnotations": {
								"type": "object"
							},
							"extraLabels": {
								"type": "object"
							}
						}
					}
				},
				"required": [
					"nodeClusterName",
					"oCloudSiteId"
				],
				"type": "object"
			}`

				ct := &provisioningv1alpha1.ClusterTemplate{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "clustertemplate-a.v1.0.1",
						Namespace: "default",
					},
					Spec: provisioningv1alpha1.ClusterTemplateSpec{
						Name:       "clustertemplate-a",
						Version:    "v1.0.1",
						TemplateID: "test-template-id",
						TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
							ClusterInstanceDefaults: "defaults-v1",
							PolicyTemplateDefaults:  "policy-defaults-v1",
						},
						TemplateParameterSchema: runtime.RawExtension{Raw: []byte(testSchema)},
					},
					Status: provisioningv1alpha1.ClusterTemplateStatus{
						Conditions: []metav1.Condition{
							{
								Type:   string(provisioningv1alpha1.CTconditionTypes.Validated),
								Status: metav1.ConditionTrue,
							},
						},
					},
				}
				Expect(fakeClient.Create(ctx, ct)).To(Succeed())

				// Base ProvisioningRequest with ClusterInstance parameters
				oldPr = &provisioningv1alpha1.ProvisioningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "123e4567-e89b-12d3-a456-426614174000",
					},
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{
						Name:            "cluster-1",
						TemplateName:    "default~clustertemplate-a",
						TemplateVersion: "v1.0.1",
						TemplateParameters: runtime.RawExtension{Raw: []byte(`{
					"oCloudSiteId": "local-123",
					"nodeClusterName": "exampleCluster",
					"clusterInstanceParameters": {
						"clusterName": "test-cluster",
						"baseDomain": "example.com",
						"nodeGroups": [
							{
								"name": "master",
								"nodes": [
									{
										"hostName": "node1.example.com"
									}
								]
							}
						],
						"extraAnnotations": {
							"ManagedCluster": {
								"key1": "value1"
							}
						},
						"extraLabels": {
							"ManagedCluster": {
								"label1": "labelvalue1"
							}
						}
					},
					"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
				}`)},
					},
				}

				newPr = oldPr.DeepCopy()
			})

			Context("When ClusterProvisioned condition is InProgress", func() {
				BeforeEach(func() {
					newPr.Status.Conditions = []metav1.Condition{
						{
							Type:   string(provisioningv1alpha1.PRconditionTypes.ClusterProvisioned),
							Status: metav1.ConditionFalse,
							Reason: string(provisioningv1alpha1.CRconditionReasons.InProgress),
						},
					}
				})

				It("should reject ANY field changes during installation", func() {
					// Try to change baseDomain (immutable field)
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "newdomain.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					},
					"extraLabels": {
						"ManagedCluster": {
							"label1": "labelvalue1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("disallowed during cluster installation"))
					Expect(err.Error()).To(ContainSubstring("baseDomain"))
				})

				It("should reject extraAnnotations changes during installation", func() {
					// Try to change extraAnnotations (normally allowed after completion)
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "changed-value"
						}
					},
					"extraLabels": {
						"ManagedCluster": {
							"label1": "labelvalue1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("disallowed during cluster installation"))
				})

				It("should reject node scaling (adding nodes) during installation", func() {
					// Start with master + empty worker group
					oldPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": []
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					},
					"extraLabels": {
						"ManagedCluster": {
							"label1": "labelvalue1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					// Try to add a worker node
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": [
								{
									"hostName": "node2.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					},
					"extraLabels": {
						"ManagedCluster": {
							"label1": "labelvalue1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("disallowed during cluster installation"))
					Expect(err.Error()).To(ContainSubstring("nodeGroups.1.nodes.0"))
				})

				It("should reject node scaling (removing nodes) during installation", func() {
					// Start with master + worker node in oldPr
					oldPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": [
								{
									"hostName": "node2.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					// Try to remove the worker node
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": []
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("disallowed during cluster installation"))
				})
			})

			Context("When ClusterProvisioned condition is Completed", func() {
				BeforeEach(func() {
					newPr.Status.Conditions = []metav1.Condition{
						{
							Type:   string(provisioningv1alpha1.PRconditionTypes.ClusterProvisioned),
							Status: metav1.ConditionTrue,
							Reason: string(provisioningv1alpha1.CRconditionReasons.Completed),
						},
					}
				})

				It("should allow extraAnnotations changes after completion", func() {
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "changed-value",
							"key2": "new-value"
						}
					},
					"extraLabels": {
						"ManagedCluster": {
							"label1": "labelvalue1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).ToNot(HaveOccurred())
				})

				It("should allow extraLabels changes after completion", func() {
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					},
					"extraLabels": {
						"ManagedCluster": {
							"label1": "changed-label",
							"label2": "new-label"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).ToNot(HaveOccurred())
				})

				It("should allow node scaling (adding nodes) after completion", func() {
					// Start with master + empty worker group
					oldPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": []
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					},
					"extraLabels": {
						"ManagedCluster": {
							"label1": "labelvalue1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					// Add a worker node
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": [
								{
									"hostName": "node2.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					},
					"extraLabels": {
						"ManagedCluster": {
							"label1": "labelvalue1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).ToNot(HaveOccurred())
				})

				It("should allow node scaling (removing nodes) after completion", func() {
					// Start with master + worker node
					oldPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": [
								{
									"hostName": "node2.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					// Remove the worker node
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": []
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).ToNot(HaveOccurred())
				})

				It("should allow node scaling (adding an entire nodeGroup) after completion", func() {
					oldPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": [
								{
									"hostName": "node2.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).ToNot(HaveOccurred())
				})

				It("should allow node scaling (removing an entire nodeGroup) after completion", func() {
					oldPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": [
								{
									"hostName": "node2.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).ToNot(HaveOccurred())
				})

				It("should reject immutable field changes after completion", func() {
					// Try to change baseDomain (immutable)
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "newdomain.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					},
					"extraLabels": {
						"ManagedCluster": {
							"label1": "labelvalue1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("only"))
					Expect(err.Error()).To(ContainSubstring("extraAnnotations"))
					Expect(err.Error()).To(ContainSubstring("extraLabels"))
					Expect(err.Error()).To(ContainSubstring("are allowed"))
					Expect(err.Error()).To(ContainSubstring("baseDomain"))
				})

				It("should allow combined changes (annotations + labels + node scaling)", func() {
					// Start with master + empty worker group
					oldPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": []
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "value1"
						}
					},
					"extraLabels": {
						"ManagedCluster": {
							"label1": "labelvalue1"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": [
								{
									"hostName": "node2.example.com"
								}
							]
						}
					],
					"extraAnnotations": {
						"ManagedCluster": {
							"key1": "changed-value"
						}
					},
					"extraLabels": {
						"ManagedCluster": {
							"label1": "changed-label"
						}
					}
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).ToNot(HaveOccurred())
				})

				It("should reject node scaling while upgrade is in progress", func() {
					// Old PR has master + worker (MNO, not SNO)
					oldPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": [
								{
									"hostName": "node2.example.com"
								}
							]
						}
					]
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					newPr.Status.Conditions = append(newPr.Status.Conditions, metav1.Condition{
						Type:   string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted),
						Status: metav1.ConditionFalse,
						Reason: string(provisioningv1alpha1.CRconditionReasons.InProgress),
					})

					// Add a second worker node
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "test-cluster",
					"baseDomain": "example.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "node1.example.com"
								}
							]
						},
						{
							"name": "worker",
							"nodes": [
								{
									"hostName": "node2.example.com"
								},
								{
									"hostName": "node3.example.com"
								}
							]
						}
					]
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).To(HaveOccurred())
					Expect(err.Error()).To(ContainSubstring("not supported while a cluster upgrade is in progress or incomplete"))
				})
			})

			Context("When ClusterProvisioned condition is Unknown or Failed", func() {
				It("should allow all changes when condition is Unknown", func() {
					newPr.Status.Conditions = []metav1.Condition{
						{
							Type:   string(provisioningv1alpha1.PRconditionTypes.ClusterProvisioned),
							Status: metav1.ConditionUnknown,
							Reason: string(provisioningv1alpha1.CRconditionReasons.Unknown),
						},
					}

					// Change anything
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "new-cluster-name",
					"baseDomain": "newdomain.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "newnode.example.com"
								}
							]
						}
					]
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "999"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).ToNot(HaveOccurred())
				})

				It("should allow all changes when condition is Failed", func() {
					newPr.Status.Conditions = []metav1.Condition{
						{
							Type:   string(provisioningv1alpha1.PRconditionTypes.ClusterProvisioned),
							Status: metav1.ConditionFalse,
							Reason: string(provisioningv1alpha1.CRconditionReasons.Failed),
						},
					}

					// Change anything for recovery
					newPr.Spec.TemplateParameters.Raw = []byte(`{
				"oCloudSiteId": "local-123",
				"nodeClusterName": "exampleCluster",
				"clusterInstanceParameters": {
					"clusterName": "new-cluster-name",
					"baseDomain": "newdomain.com",
					"nodeGroups": [
						{
							"name": "master",
							"nodes": [
								{
									"hostName": "newnode.example.com"
								}
							]
						}
					]
				},
				"policyTemplateParameters": {"sriov-network-vlan-1": "999"}
			}`)

					_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
					Expect(err).ToNot(HaveOccurred())
				})
			})
		})

		Context("When HardwareProvisioned condition is TimedOut or Failed", func() {
			BeforeEach(func() {
				// Create ClusterTemplate for validation
				ct := &provisioningv1alpha1.ClusterTemplate{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "clustertemplate-a.v1.0.1",
						Namespace: "default",
					},
					Spec: provisioningv1alpha1.ClusterTemplateSpec{
						Name:       "clustertemplate-a",
						Version:    "v1.0.1",
						TemplateID: "test-template-id",
						TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
							ClusterInstanceDefaults: "defaults-v1",
							PolicyTemplateDefaults:  "policy-defaults-v1",
						},
						TemplateParameterSchema: runtime.RawExtension{Raw: []byte(testTemplate)},
					},
					Status: provisioningv1alpha1.ClusterTemplateStatus{
						Conditions: []metav1.Condition{
							{
								Type:   string(provisioningv1alpha1.CTconditionTypes.Validated),
								Status: metav1.ConditionTrue,
							},
						},
					},
				}
				Expect(fakeClient.Create(ctx, ct)).To(Succeed())

				// Create ClusterTemplate-b that will be used by tests
				newCt := &provisioningv1alpha1.ClusterTemplate{
					ObjectMeta: metav1.ObjectMeta{
						Name:      testClusterTemplateB + "." + testVersionB,
						Namespace: "default",
					},
					Spec: provisioningv1alpha1.ClusterTemplateSpec{
						Name:       testClusterTemplateB,
						Version:    testVersionB,
						TemplateID: "test-template-id-b",
						TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
							ClusterInstanceDefaults: "defaults-v1",
							PolicyTemplateDefaults:  "policy-defaults-v1",
						},
						TemplateParameterSchema: runtime.RawExtension{Raw: []byte(testTemplate)},
					},
					Status: provisioningv1alpha1.ClusterTemplateStatus{
						Conditions: []metav1.Condition{
							{
								Type:   string(provisioningv1alpha1.CTconditionTypes.Validated),
								Status: metav1.ConditionTrue,
							},
						},
					},
				}
				// Create only if it doesn't exist (to avoid conflicts between tests)
				existing := &provisioningv1alpha1.ClusterTemplate{}
				if err := fakeClient.Get(ctx, client.ObjectKeyFromObject(newCt), existing); err != nil {
					Expect(fakeClient.Create(ctx, newCt)).To(Succeed())
				}

				// Set HardwareProvisioned condition to TimedOut
				newPr.Status.Conditions = []metav1.Condition{
					{
						Type:   string(provisioningv1alpha1.PRconditionTypes.HardwareProvisioned),
						Status: metav1.ConditionFalse,
						Reason: string(provisioningv1alpha1.CRconditionReasons.TimedOut),
					},
				}
			})

			It("should reject spec changes when hardware provisioning has timed out", func() {
				// clustertemplate-b is already created in BeforeEach
				// Try to change TemplateName (a hardware provisioning-related field)
				newPr.Spec.TemplateName = "default~" + testClusterTemplateB
				newPr.Spec.TemplateVersion = testVersionB

				_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("hardware provisioning has timed out or failed"))
				Expect(err.Error()).To(ContainSubstring("Spec changes are not allowed"))
				Expect(err.Error()).To(ContainSubstring("delete and recreate"))
			})

			It("should reject TemplateParameters changes when hardware provisioning has timed out", func() {
				// Try to change TemplateParameters
				newPr.Spec.TemplateParameters.Raw = []byte(`{
					"oCloudSiteId": "local-123",
					"nodeClusterName": "exampleCluster",
					"clusterInstanceParameters": {"additionalNTPSources": ["2.2.2.2"]},
					"policyTemplateParameters": {"sriov-network-vlan-1": "200"}
				}`)

				_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("hardware provisioning has timed out or failed"))
				Expect(err.Error()).To(ContainSubstring("Spec changes are not allowed"))
			})

			It("should allow non-spec changes when hardware provisioning has timed out", func() {
				// Only change metadata (like labels/annotations) - should be allowed
				newPr.Labels = map[string]string{"new-label": "new-value"}
				newPr.Annotations = map[string]string{"new-annotation": "new-value"}

				_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
				Expect(err).ToNot(HaveOccurred())
			})

			It("should reject spec changes when hardware provisioning has failed", func() {
				// Set HardwareProvisioned condition to Failed
				newPr.Status.Conditions = []metav1.Condition{
					{
						Type:   string(provisioningv1alpha1.PRconditionTypes.HardwareProvisioned),
						Status: metav1.ConditionFalse,
						Reason: string(provisioningv1alpha1.CRconditionReasons.Failed),
					},
				}

				// clustertemplate-b is already created in BeforeEach
				// Try to change TemplateName and TemplateVersion
				newPr.Spec.TemplateName = "default~" + testClusterTemplateB
				newPr.Spec.TemplateVersion = testVersionB

				_, err := validator.ValidateUpdate(ctx, oldPr, newPr)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("hardware provisioning has timed out or failed"))
			})
		})
	})

	Describe("ValidateCreate - HwProfile Validation", func() {
		Context("when HwMgmtDefaults is empty in ClusterTemplate", func() {
			It("should skip hwProfile validation", func() {
				ct := &provisioningv1alpha1.ClusterTemplate{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "clustertemplate-a.v1.0.1",
						Namespace: "default",
					},
					Spec: provisioningv1alpha1.ClusterTemplateSpec{
						Name:       "clustertemplate-a",
						Version:    "v1.0.1",
						TemplateID: "test-template-id",
						TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
							ClusterInstanceDefaults: "defaults-v1",
							PolicyTemplateDefaults:  "policy-defaults-v1",
							HwMgmtDefaults:          provisioningv1alpha1.HwMgmtDefaults{},
						},
						TemplateParameterSchema: runtime.RawExtension{Raw: []byte(testTemplate)},
					},
					Status: provisioningv1alpha1.ClusterTemplateStatus{
						Conditions: []metav1.Condition{
							{
								Type:   string(provisioningv1alpha1.CTconditionTypes.Validated),
								Status: metav1.ConditionTrue,
							},
						},
					},
				}
				Expect(fakeClient.Create(ctx, ct)).To(Succeed())

				pr := &provisioningv1alpha1.ProvisioningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "123e4567-e89b-12d3-a456-426614174000",
					},
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{
						Name:            "cluster-1",
						TemplateName:    "default~clustertemplate-a",
						TemplateVersion: "v1.0.1",
						TemplateParameters: runtime.RawExtension{Raw: []byte(`{
							"oCloudSiteId": "local-123",
							"nodeClusterName": "exampleCluster",
							"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
							"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
						}`)},
					},
				}

				_, err := validator.ValidateCreate(ctx, pr)
				Expect(err).ToNot(HaveOccurred())
			})
		})

		Context("when HwMgmtDefaults has nodeGroupData", func() {
			var ct *provisioningv1alpha1.ClusterTemplate

			BeforeEach(func() {
				ct = &provisioningv1alpha1.ClusterTemplate{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "clustertemplate-hw.v1.0.0",
						Namespace: "default",
					},
					Spec: provisioningv1alpha1.ClusterTemplateSpec{
						Name:       "clustertemplate-hw",
						Version:    "v1.0.0",
						TemplateID: "test-hw-template-id",
						TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
							ClusterInstanceDefaults: "defaults-v1",
							PolicyTemplateDefaults:  "policy-defaults-v1",
							HwMgmtDefaults: provisioningv1alpha1.HwMgmtDefaults{
								NodeGroupData: []hwmgmtv1alpha1.NodeGroupData{
									{Name: "controller", Role: "master"},
								},
							},
						},
						TemplateParameterSchema: runtime.RawExtension{Raw: []byte(testTemplate)},
					},
					Status: provisioningv1alpha1.ClusterTemplateStatus{
						Conditions: []metav1.Condition{
							{
								Type:   string(provisioningv1alpha1.CTconditionTypes.Validated),
								Status: metav1.ConditionTrue,
							},
						},
					},
				}
				Expect(fakeClient.Create(ctx, ct)).To(Succeed())
			})

			It("should reject a PR referencing a non-existent HardwareProfile", func() {
				pr := &provisioningv1alpha1.ProvisioningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "123e4567-e89b-12d3-a456-426614174001",
					},
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{
						Name:            "cluster-hw-1",
						TemplateName:    "default~clustertemplate-hw",
						TemplateVersion: "v1.0.0",
						TemplateParameters: runtime.RawExtension{Raw: []byte(`{
							"oCloudSiteId": "local-123",
							"nodeClusterName": "exampleCluster",
							"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
							"policyTemplateParameters": {"sriov-network-vlan-1": "140"},
							"hwMgmtParameters": {
								"nodeGroupData": [
									{"name": "controller", "hwProfile": "nonexistent-profile"}
								]
							}
						}`)},
					},
				}

				_, err := validator.ValidateCreate(ctx, pr)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("does not exist"))
			})

			It("should accept a PR referencing an existing HardwareProfile", func() {
				hwProfile := &hwmgmtv1alpha1.HardwareProfile{
					ObjectMeta: metav1.ObjectMeta{
						Name:      "valid-profile",
						Namespace: "oran-o2ims",
					},
				}
				Expect(fakeClient.Create(ctx, hwProfile)).To(Succeed())

				pr := &provisioningv1alpha1.ProvisioningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "123e4567-e89b-12d3-a456-426614174002",
					},
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{
						Name:            "cluster-hw-2",
						TemplateName:    "default~clustertemplate-hw",
						TemplateVersion: "v1.0.0",
						TemplateParameters: runtime.RawExtension{Raw: []byte(`{
							"oCloudSiteId": "local-123",
							"nodeClusterName": "exampleCluster",
							"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
							"policyTemplateParameters": {"sriov-network-vlan-1": "140"},
							"hwMgmtParameters": {
								"nodeGroupData": [
									{"name": "controller", "hwProfile": "valid-profile"}
								]
							}
						}`)},
					},
				}

				_, err := validator.ValidateCreate(ctx, pr)
				Expect(err).ToNot(HaveOccurred())
			})

			It("should skip hwProfile validation when PR has no hwMgmtParameters at all", func() {
				pr := &provisioningv1alpha1.ProvisioningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "123e4567-e89b-12d3-a456-426614174004",
					},
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{
						Name:            "cluster-hw-4",
						TemplateName:    "default~clustertemplate-hw",
						TemplateVersion: "v1.0.0",
						TemplateParameters: runtime.RawExtension{Raw: []byte(`{
							"oCloudSiteId": "local-123",
							"nodeClusterName": "exampleCluster",
							"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
							"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
						}`)},
					},
				}

				_, err := validator.ValidateCreate(ctx, pr)
				Expect(err).ToNot(HaveOccurred())
			})

			It("should skip validation when hwMgmtParameters has no nodeGroupData", func() {
				pr := &provisioningv1alpha1.ProvisioningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "123e4567-e89b-12d3-a456-426614174005",
					},
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{
						Name:            "cluster-hw-5",
						TemplateName:    "default~clustertemplate-hw",
						TemplateVersion: "v1.0.0",
						TemplateParameters: runtime.RawExtension{Raw: []byte(`{
							"oCloudSiteId": "local-123",
							"nodeClusterName": "exampleCluster",
							"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
							"policyTemplateParameters": {"sriov-network-vlan-1": "140"},
							"hwMgmtParameters": {
								"hardwareProvisioningTimeout": "120m"
							}
						}`)},
					},
				}

				_, err := validator.ValidateCreate(ctx, pr)
				Expect(err).ToNot(HaveOccurred())
			})

			It("should reject when hwMgmtParameters is not an object", func() {
				pr := &provisioningv1alpha1.ProvisioningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "123e4567-e89b-12d3-a456-426614174007",
					},
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{
						Name:            "cluster-hw-7",
						TemplateName:    "default~clustertemplate-hw",
						TemplateVersion: "v1.0.0",
						TemplateParameters: runtime.RawExtension{Raw: []byte(`{
							"oCloudSiteId": "local-123",
							"nodeClusterName": "exampleCluster",
							"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
							"policyTemplateParameters": {"sriov-network-vlan-1": "140"},
							"hwMgmtParameters": "not-an-object"
						}`)},
					},
				}

				_, err := validator.ValidateCreate(ctx, pr)
				Expect(err).To(HaveOccurred())
				Expect(err.Error()).To(ContainSubstring("Invalid type"))
			})

			It("should skip validation when nodeGroupData is not an array", func() {
				pr := &provisioningv1alpha1.ProvisioningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "123e4567-e89b-12d3-a456-426614174008",
					},
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{
						Name:            "cluster-hw-8",
						TemplateName:    "default~clustertemplate-hw",
						TemplateVersion: "v1.0.0",
						TemplateParameters: runtime.RawExtension{Raw: []byte(`{
							"oCloudSiteId": "local-123",
							"nodeClusterName": "exampleCluster",
							"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
							"policyTemplateParameters": {"sriov-network-vlan-1": "140"},
							"hwMgmtParameters": {
								"nodeGroupData": "not-an-array"
							}
						}`)},
					},
				}

				_, err := validator.ValidateCreate(ctx, pr)
				Expect(err).ToNot(HaveOccurred())
			})

			It("should skip validation when nodeGroupData entry has no hwProfile", func() {
				pr := &provisioningv1alpha1.ProvisioningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "123e4567-e89b-12d3-a456-426614174006",
					},
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{
						Name:            "cluster-hw-6",
						TemplateName:    "default~clustertemplate-hw",
						TemplateVersion: "v1.0.0",
						TemplateParameters: runtime.RawExtension{Raw: []byte(`{
							"oCloudSiteId": "local-123",
							"nodeClusterName": "exampleCluster",
							"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
							"policyTemplateParameters": {"sriov-network-vlan-1": "140"},
							"hwMgmtParameters": {
								"nodeGroupData": [
									{"name": "controller"}
								]
							}
						}`)},
					},
				}

				_, err := validator.ValidateCreate(ctx, pr)
				Expect(err).ToNot(HaveOccurred())
			})

			It("should skip validation when PR has no hwMgmtParameters", func() {
				pr := &provisioningv1alpha1.ProvisioningRequest{
					ObjectMeta: metav1.ObjectMeta{
						Name: "123e4567-e89b-12d3-a456-426614174003",
					},
					Spec: provisioningv1alpha1.ProvisioningRequestSpec{
						Name:            "cluster-hw-3",
						TemplateName:    "default~clustertemplate-hw",
						TemplateVersion: "v1.0.0",
						TemplateParameters: runtime.RawExtension{Raw: []byte(`{
							"oCloudSiteId": "local-123",
							"nodeClusterName": "exampleCluster",
							"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
							"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
						}`)},
					},
				}

				_, err := validator.ValidateCreate(ctx, pr)
				Expect(err).ToNot(HaveOccurred())
			})
		})
	})

	Describe("ValidateTemplateInputMatchesSchema - hwMgmt stripping", func() {
		It("should not reject partial hwMgmtParameters overrides", func() {
			ct := &provisioningv1alpha1.ClusterTemplate{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "ct-hwmgmt-test.v1",
					Namespace: "default",
				},
				Spec: provisioningv1alpha1.ClusterTemplateSpec{
					Name:       "ct-hwmgmt-test",
					Version:    "v1",
					TemplateID: "test-id",
					TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
						ClusterInstanceDefaults: "defaults-v1",
						PolicyTemplateDefaults:  "policy-defaults-v1",
						HwMgmtDefaults: provisioningv1alpha1.HwMgmtDefaults{
							NodeGroupData: []hwmgmtv1alpha1.NodeGroupData{
								{Name: "controller", Role: "master"},
							},
						},
					},
					TemplateParameterSchema: runtime.RawExtension{Raw: []byte(testTemplate)},
				},
				Status: provisioningv1alpha1.ClusterTemplateStatus{
					Conditions: []metav1.Condition{
						{
							Type:   string(provisioningv1alpha1.CTconditionTypes.Validated),
							Status: metav1.ConditionTrue,
						},
					},
				},
			}

			pr := &provisioningv1alpha1.ProvisioningRequest{
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					TemplateParameters: runtime.RawExtension{Raw: []byte(`{
						"nodeClusterName": "test",
						"oCloudSiteId": "site-1",
						"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
						"policyTemplateParameters": {"sriov-network-vlan-1": "140"},
						"hwMgmtParameters": {
							"nodeGroupData": [
								{"name": "controller", "hwProfile": "my-profile"}
							]
						}
					}`)},
				},
			}

			// Should not fail — hwMgmtParameters properties are stripped before schema validation
			err := validation.ValidateTemplateInputMatchesSchema(ct.Name, ct.Spec.TemplateParameterSchema.Raw, pr.Spec.TemplateParameters.Raw)
			Expect(err).ToNot(HaveOccurred())
		})
	})

	Describe("ValidateDelete", func() {
		It("should return a warning about deletion time", func() {
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{
					Name: "123e4567-e89b-12d3-a456-426614174000",
				},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					Name: "cluster-1",
				},
			}
			Expect(fakeClient.Create(ctx, pr)).To(Succeed())

			warnings, err := validator.ValidateDelete(ctx, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(warnings).To(HaveLen(1))
			Expect(warnings[0]).To(ContainSubstring("several minutes"))
		})

		It("should block deletion when hardware configuration is in progress", func() {
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{
					Name: "123e4567-e89b-12d3-a456-426614174001",
				},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					Name: "cluster-2",
				},
			}
			Expect(fakeClient.Create(ctx, pr)).To(Succeed())

			pr.Status.ProvisioningStatus.ProvisioningDetails = HardwareConfigInProgress
			pr.Status.ProvisioningStatus.ProvisioningPhase = provisioningv1alpha1.StateProgressing
			Expect(fakeClient.Status().Update(ctx, pr)).To(Succeed())

			_, err := validator.ValidateDelete(ctx, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("hardware configuration is in progress"))
		})
	})

	Describe("ValidateCreate - Upgrade Parameter Validation", func() {
		const upgradeTemplateSchema = `{
  "properties": {
    "nodeClusterName": {
      "type": "string"
    },
    "oCloudSiteId": {
      "type": "string"
    },
    "policyTemplateParameters": {
      "type": "object",
      "properties": {
        "sriov-network-vlan-1": {
          "type": "string"
        }
      }
    },
    "clusterInstanceParameters": {
      "type": "object",
      "properties": {
        "additionalNTPSources": {
          "type": "array",
          "items": {
            "type": "string"
          }
        }
      }
    },
    "upgradeParameters": {
      "type": "object",
      "properties": {
        "clusterVersion": {
          "type": "object",
          "properties": {
            "clusterUpgradeTimeout": {
              "type": "string"
            },
            "intermediateVersion": {
              "type": "string"
            },
            "cvSpec": {
              "type": "object",
              "properties": {
                "desiredUpdate": {
                  "type": "object",
                  "properties": {
                    "version": {
                      "type": "string"
                    }
                  }
                }
              }
            }
          }
        }
      }
    }
  },
  "required": [
    "nodeClusterName",
    "oCloudSiteId",
    "policyTemplateParameters",
    "clusterInstanceParameters"
  ],
  "type": "object"
}`

		BeforeEach(func() {
			ct := &provisioningv1alpha1.ClusterTemplate{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "clustertemplate-upgrade.v1.0.0",
					Namespace: "default",
				},
				Spec: provisioningv1alpha1.ClusterTemplateSpec{
					Name:       "clustertemplate-upgrade",
					Version:    "v1.0.0",
					Release:    "4.17.0",
					TemplateID: "upgrade-template-id",
					TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
						ClusterInstanceDefaults: "defaults-v1",
						PolicyTemplateDefaults:  "policy-defaults-v1",
					},
					TemplateParameterSchema: runtime.RawExtension{Raw: []byte(upgradeTemplateSchema)},
				},
				Status: provisioningv1alpha1.ClusterTemplateStatus{
					Conditions: []metav1.Condition{
						{
							Type:   string(provisioningv1alpha1.CTconditionTypes.Validated),
							Status: metav1.ConditionTrue,
						},
					},
				},
			}
			Expect(fakeClient.Create(ctx, ct)).To(Succeed())
		})

		It("should reject upgradeParameters where desiredUpdate.version does not match release", func() {
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{
					Name: "123e4567-e89b-12d3-a456-426614174010",
				},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					Name:            "cluster-upgrade-1",
					TemplateName:    "default~clustertemplate-upgrade",
					TemplateVersion: "v1.0.0",
					TemplateParameters: runtime.RawExtension{Raw: []byte(`{
  "oCloudSiteId": "local-123",
  "nodeClusterName": "exampleCluster",
  "clusterInstanceParameters": {
    "additionalNTPSources": [
      "1.1.1.1"
    ]
  },
  "policyTemplateParameters": {
    "sriov-network-vlan-1": "140"
  },
  "upgradeParameters": {
    "clusterVersion": {
      "cvSpec": {
        "desiredUpdate": {
          "version": "4.18.0"
        }
      }
    }
  }
}`)},
				},
			}

			_, err := validator.ValidateCreate(ctx, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("does not match the ClusterTemplate spec.release"))
		})

		It("should reject upgradeParameters with invalid intermediateVersion", func() {
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{
					Name: "123e4567-e89b-12d3-a456-426614174011",
				},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					Name:            "cluster-upgrade-2",
					TemplateName:    "default~clustertemplate-upgrade",
					TemplateVersion: "v1.0.0",
					TemplateParameters: runtime.RawExtension{Raw: []byte(`{
  "oCloudSiteId": "local-123",
  "nodeClusterName": "exampleCluster",
  "clusterInstanceParameters": {
    "additionalNTPSources": [
      "1.1.1.1"
    ]
  },
  "policyTemplateParameters": {
    "sriov-network-vlan-1": "140"
  },
  "upgradeParameters": {
    "clusterVersion": {
      "intermediateVersion": "not-semver"
    }
  }
}`)},
				},
			}

			_, err := validator.ValidateCreate(ctx, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("is not valid semver"))
		})

		It("should reject upgradeParameters with wrong intermediateVersion minor", func() {
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{
					Name: "123e4567-e89b-12d3-a456-426614174012",
				},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					Name:            "cluster-upgrade-3",
					TemplateName:    "default~clustertemplate-upgrade",
					TemplateVersion: "v1.0.0",
					TemplateParameters: runtime.RawExtension{Raw: []byte(`{
  "oCloudSiteId": "local-123",
  "nodeClusterName": "exampleCluster",
  "clusterInstanceParameters": {
    "additionalNTPSources": [
      "1.1.1.1"
    ]
  },
  "policyTemplateParameters": {
    "sriov-network-vlan-1": "140"
  },
  "upgradeParameters": {
    "clusterVersion": {
      "intermediateVersion": "4.15.0"
    }
  }
}`)},
				},
			}

			_, err := validator.ValidateCreate(ctx, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("must be exactly one minor version below"))
		})

		It("should reject upgradeParameters with invalid clusterUpgradeTimeout", func() {
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{
					Name: "123e4567-e89b-12d3-a456-426614174013",
				},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					Name:            "cluster-upgrade-4",
					TemplateName:    "default~clustertemplate-upgrade",
					TemplateVersion: "v1.0.0",
					TemplateParameters: runtime.RawExtension{Raw: []byte(`{
  "oCloudSiteId": "local-123",
  "nodeClusterName": "exampleCluster",
  "clusterInstanceParameters": {
    "additionalNTPSources": [
      "1.1.1.1"
    ]
  },
  "policyTemplateParameters": {
    "sriov-network-vlan-1": "140"
  },
  "upgradeParameters": {
    "clusterVersion": {
      "clusterUpgradeTimeout": "notaduration"
    }
  }
}`)},
				},
			}

			_, err := validator.ValidateCreate(ctx, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("invalid clusterVersion.clusterUpgradeTimeout"))
		})

		It("should accept valid upgradeParameters", func() {
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{
					Name: "123e4567-e89b-12d3-a456-426614174014",
				},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					Name:            "cluster-upgrade-5",
					TemplateName:    "default~clustertemplate-upgrade",
					TemplateVersion: "v1.0.0",
					TemplateParameters: runtime.RawExtension{Raw: []byte(`{
  "oCloudSiteId": "local-123",
  "nodeClusterName": "exampleCluster",
  "clusterInstanceParameters": {
    "additionalNTPSources": [
      "1.1.1.1"
    ]
  },
  "policyTemplateParameters": {
    "sriov-network-vlan-1": "140"
  },
  "upgradeParameters": {
    "clusterVersion": {
      "clusterUpgradeTimeout": "2h30m",
      "intermediateVersion": "4.16.3",
      "cvSpec": {
        "desiredUpdate": {
          "version": "4.17.0"
        }
      }
    }
  }
}`)},
				},
			}

			_, err := validator.ValidateCreate(ctx, pr)
			Expect(err).ToNot(HaveOccurred())
		})

		It("should accept ProvisioningRequests with no upgradeParameters", func() {
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{
					Name: "123e4567-e89b-12d3-a456-426614174015",
				},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					Name:            "cluster-upgrade-6",
					TemplateName:    "default~clustertemplate-upgrade",
					TemplateVersion: "v1.0.0",
					TemplateParameters: runtime.RawExtension{Raw: []byte(`{
						"oCloudSiteId": "local-123",
						"nodeClusterName": "exampleCluster",
						"clusterInstanceParameters": {"additionalNTPSources": ["1.1.1.1"]},
						"policyTemplateParameters": {"sriov-network-vlan-1": "140"}
					}`)},
				},
			}

			_, err := validator.ValidateCreate(ctx, pr)
			Expect(err).ToNot(HaveOccurred())
		})

		It("should accept a partial clusterVersion override with only a timeout", func() {
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{
					Name: "123e4567-e89b-12d3-a456-426614174016",
				},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					Name:            "cluster-upgrade-7",
					TemplateName:    "default~clustertemplate-upgrade",
					TemplateVersion: "v1.0.0",
					TemplateParameters: runtime.RawExtension{Raw: []byte(`{
  "oCloudSiteId": "local-123",
  "nodeClusterName": "exampleCluster",
  "clusterInstanceParameters": {
    "additionalNTPSources": [
      "1.1.1.1"
    ]
  },
  "policyTemplateParameters": {
    "sriov-network-vlan-1": "140"
  },
  "upgradeParameters": {
    "clusterVersion": {
      "clusterUpgradeTimeout": "2h"
    }
  }
}`)},
				},
			}

			_, err := validator.ValidateCreate(ctx, pr)
			Expect(err).ToNot(HaveOccurred())
		})

		It("should reject zero clusterUpgradeTimeout", func() {
			pr := &provisioningv1alpha1.ProvisioningRequest{
				ObjectMeta: metav1.ObjectMeta{
					Name: "123e4567-e89b-12d3-a456-426614174018",
				},
				Spec: provisioningv1alpha1.ProvisioningRequestSpec{
					Name:            "cluster-upgrade-9",
					TemplateName:    "default~clustertemplate-upgrade",
					TemplateVersion: "v1.0.0",
					TemplateParameters: runtime.RawExtension{Raw: []byte(`{
  "oCloudSiteId": "local-123",
  "nodeClusterName": "exampleCluster",
  "clusterInstanceParameters": {
    "additionalNTPSources": [
      "1.1.1.1"
    ]
  },
  "policyTemplateParameters": {
    "sriov-network-vlan-1": "140"
  },
  "upgradeParameters": {
    "clusterVersion": {
      "clusterUpgradeTimeout": "0s"
    }
  }
}`)},
				},
			}

			_, err := validator.ValidateCreate(ctx, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("must be a positive duration"))
		})

	})
})
