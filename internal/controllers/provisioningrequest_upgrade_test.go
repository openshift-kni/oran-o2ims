/*
SPDX-FileCopyrightText: Red Hat

SPDX-License-Identifier: Apache-2.0
*/

package controllers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	provisioningv1alpha1 "github.com/openshift-kni/oran-o2ims/api/provisioning/v1alpha1"
	"github.com/openshift-kni/oran-o2ims/internal/constants"
	"github.com/openshift-kni/oran-o2ims/internal/controllers/utils"
	"github.com/openshift-kni/oran-o2ims/internal/spokeclient"
	typederrors "github.com/openshift-kni/oran-o2ims/internal/typed-errors"
	configv1 "github.com/openshift/api/config/v1"
	mcfgv1 "github.com/openshift/api/machineconfiguration/v1"
	siteconfig "github.com/stolostron/siteconfig/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	addonv1alpha1 "open-cluster-management.io/api/addon/v1alpha1"
	clusterv1 "open-cluster-management.io/api/cluster/v1"
	workv1 "open-cluster-management.io/api/work/v1"
	msav1beta1 "open-cluster-management.io/managed-serviceaccount/apis/authentication/v1beta1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

// testUpgradeSchema is the common upgrade parameter schema used across upgrade tests.
var testUpgradeSchema = runtime.RawExtension{
	Raw: []byte(`{
		"type":"object",
		"properties":{
			"upgradeParameters":{
				"type":"object",
				"properties":{
					"imageBasedGroupUpgrade":{
						"type":"object",
						"properties":{
							"ibuSpec":{
								"type":"object",
								"properties":{
									"seedImageRef":{
										"type":"object",
										"properties":{
											"image":{"type":"string"},
											"version":{"type":"string"}
										}
									},
									"oadpContent":{
										"type":"array",
										"items":{
											"type":"object",
											"properties":{
												"name":{"type":"string"},
												"namespace":{"type":"string"}
											}
										}
									}
								}
							},
							"plan":{
								"type":"array",
								"items":{
									"type":"object",
									"properties":{
										"actions":{
											"type":"array",
											"items":{"type":"string"}
										},
										"rolloutStrategy":{
											"type":"object",
											"properties":{
												"maxConcurrency":{"type":"integer"},
												"timeout":{"type":"integer"}
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}`),
}

// lastUpgradedVersionOf returns the last upgraded version recorded in the
// ProvisioningRequest status, or an empty string if there is none.
func lastUpgradedVersionOf(pr *provisioningv1alpha1.ProvisioningRequest) string {
	clusterDetails := pr.Status.Extensions.ClusterDetails
	if clusterDetails == nil || clusterDetails.ClusterUpgradeStatus == nil {
		return ""
	}
	return clusterDetails.ClusterUpgradeStatus.LastUpgradedVersion
}

// toMap unmarshals JSON bytes to map[string]any for test comparisons.
func toMap(jsonBytes []byte) map[string]any {
	var m map[string]any
	ExpectWithOffset(1, json.Unmarshal(jsonBytes, &m)).To(Succeed())
	return m
}

var _ = Describe("mergeAndValidateUpgradeData", func() {
	var (
		task            *provisioningRequestReconcilerTask
		clusterTemplate *provisioningv1alpha1.ClusterTemplate
	)

	upgradeDefaults := runtime.RawExtension{
		Raw: []byte(`{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"image","version":"4.17.0"},"oadpContent":[{"name":"test","namespace":"test"}]},"plan":[{"actions":["Prep"]},{"actions":["AbortOnFailure"],"rolloutStrategy":{"maxConcurrency":1,"timeout":5}},{"actions":["Upgrade"]},{"actions":["AbortOnFailure"],"rolloutStrategy":{"maxConcurrency":1,"timeout":5}},{"actions":["FinalizeUpgrade"]}]}}`),
	}

	BeforeEach(func() {
		pr := &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "merge-test-pr", Namespace: "test-ns"},
			Spec: provisioningv1alpha1.ProvisioningRequestSpec{
				TemplateName:    "test-ns~test-template",
				TemplateVersion: "v1.0.0",
				TemplateParameters: runtime.RawExtension{
					Raw: []byte(`{"clusterInstanceParameters":{"clusterName":"test"}}`),
				},
			},
		}
		clusterTemplate = &provisioningv1alpha1.ClusterTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "test-template.v1.0.0", Namespace: "test-ns"},
			Spec: provisioningv1alpha1.ClusterTemplateSpec{
				Release: "4.17.0",
				TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
					UpgradeDefaults: upgradeDefaults,
				},
				TemplateParameterSchema: testUpgradeSchema,
			},
		}
		task = &provisioningRequestReconcilerTask{
			object: pr,
			logger: slog.New(slog.DiscardHandler),
		}
	})

	It("should return defaults when no upgradeParameters in PR", func() {
		result, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		expected := toMap(upgradeDefaults.Raw)
		Expect(result).To(Equal(expected))
	})

	It("merges a seedImage-only PR override with protected template defaults", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{"seedImage":"quay.io/example/default:4.22","seedAuthSecretRef":{"name":"push-auth"},"liveISO":{"releaseImage":"quay.io/ocp/release:4.22","installationDisk":"/dev/sda","uploadSecretRef":{"name":"upload"},"urlBase":"https://iso.example.test/images/"}}}`)
		clusterTemplate.Spec.TemplateParameterSchema.Raw = []byte(`{"type":"object","properties":{"upgradeParameters":{"type":"object","properties":{"seedGeneration":{"type":"object","additionalProperties":false,"properties":{"seedImage":{"type":"string"}}}}}}}`)
		task.object.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"seedGeneration":{"seedImage":"quay.io/example/override:4.22"}}}`)
		merged, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		seed := merged[utils.UpgradeDefaultsSeedGenerationKey].(map[string]any)
		Expect(seed["seedImage"]).To(Equal("quay.io/example/override:4.22"))
		Expect(seed["seedAuthSecretRef"]).To(Equal(map[string]any{"name": "push-auth"}))
		Expect(seed["liveISO"]).To(HaveKey("releaseImage"))
	})

	It("merges PR seed image and Secret reference with template timeout defaults", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{"seedGenerationTimeout":"3h"}}`)
		clusterTemplate.Spec.TemplateParameterSchema.Raw = []byte(`{"type":"object","required":["upgradeParameters"],"properties":{"upgradeParameters":{"type":"object","additionalProperties":false,"required":["seedGeneration"],"properties":{"seedGeneration":{"type":"object","additionalProperties":false,"required":["seedImage","seedAuthSecretRef"],"properties":{"seedImage":{"type":"string","minLength":1},"seedAuthSecretRef":{"type":"object","additionalProperties":false,"required":["name"],"properties":{"name":{"type":"string","minLength":1}}}}}}}}}`)
		task.object.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"seedGeneration":{"seedImage":"quay.io/example/override:4.22","seedAuthSecretRef":{"name":"pr-push-auth"}}}}`)
		merged, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		seed := merged[utils.UpgradeDefaultsSeedGenerationKey].(map[string]any)
		Expect(seed["seedImage"]).To(Equal("quay.io/example/override:4.22"))
		Expect(seed["seedAuthSecretRef"]).To(Equal(map[string]any{"name": "pr-push-auth"}))
		Expect(seed[utils.SeedGenerationTimeoutConfigKey]).To(Equal("3h"))
	})

	It("merges a PR seed generation timeout over the template default", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{"seedImage":"quay.io/example/default:4.22","seedAuthSecretRef":{"name":"push-auth"},"seedGenerationTimeout":"3h"}}`)
		clusterTemplate.Spec.TemplateParameterSchema.Raw = []byte(`{"type":"object","properties":{"upgradeParameters":{"type":"object","additionalProperties":false,"properties":{"seedGeneration":{"type":"object","additionalProperties":false,"properties":{"seedGenerationTimeout":{"type":"string"}}}}}}}`)
		task.object.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"seedGeneration":{"seedGenerationTimeout":"2h"}}}`)
		merged, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		seed := merged[utils.UpgradeDefaultsSeedGenerationKey].(map[string]any)
		Expect(seed[utils.SeedGenerationTimeoutConfigKey]).To(Equal("2h"))
	})

	It("rejects clusterUpgradeTimeout in merged seed generation data", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{"seedImage":"quay.io/example/default:4.22","seedAuthSecretRef":{"name":"push-auth"}},"clusterUpgradeTimeout":"3h"}`)
		clusterTemplate.Spec.TemplateParameterSchema.Raw = []byte(`{"type":"object","properties":{"upgradeParameters":{"type":"object","additionalProperties":false,"properties":{"seedGeneration":{"type":"object","additionalProperties":false}}}}}`)
		_, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).To(MatchError(ContainSubstring("clusterUpgradeTimeout")))
	})

	It("rejects seedGenerationTimeout at the upgrade level", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{"seedImage":"quay.io/example/default:4.22","seedAuthSecretRef":{"name":"push-auth"}},"seedGenerationTimeout":"3h"}`)
		clusterTemplate.Spec.TemplateParameterSchema.Raw = []byte(`{"type":"object","properties":{"upgradeParameters":{"type":"object","additionalProperties":false,"properties":{"seedGeneration":{"type":"object","additionalProperties":false}}}}}`)
		_, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).To(MatchError(ContainSubstring("seedGenerationTimeout")))
	})

	It("rejects an incomplete merged seed configuration", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{"seedImage":"quay.io/example/default:4.22"}}`)
		clusterTemplate.Spec.TemplateParameterSchema.Raw = []byte(`{"type":"object","properties":{"upgradeParameters":{"type":"object","properties":{"seedGeneration":{"type":"object","additionalProperties":false}}}}}`)
		_, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("seedAuthSecretRef"))
	})

	It("should merge PR overrides on top of defaults including plan with rolloutStrategy", func() {
		task.object.Spec.TemplateParameters = runtime.RawExtension{
			Raw: []byte(`{"upgradeParameters":{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"new-image"}},"plan":[{"actions":["Prep"],"rolloutStrategy":{"maxConcurrency":1,"timeout":15}},{"actions":["AbortOnFailure"]},{"actions":["Upgrade"],"rolloutStrategy":{"maxConcurrency":1,"timeout":60}},{"actions":["AbortOnFailure"]}]}}}`),
		}
		result, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		expected := toMap([]byte(`{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"new-image","version":"4.17.0"},"oadpContent":[{"name":"test","namespace":"test"}]},"plan":[{"actions":["Prep"],"rolloutStrategy":{"maxConcurrency":1,"timeout":15}},{"actions":["AbortOnFailure"],"rolloutStrategy":{"maxConcurrency":1,"timeout":5}},{"actions":["Upgrade"],"rolloutStrategy":{"maxConcurrency":1,"timeout":60}},{"actions":["AbortOnFailure"],"rolloutStrategy":{"maxConcurrency":1,"timeout":5}},{"actions":["FinalizeUpgrade"]}]}}`))
		Expect(result).To(Equal(expected))
	})

	It("should use PR input when defaults are empty object", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{Raw: []byte(`{}`)}
		task.object.Spec.TemplateParameters = runtime.RawExtension{
			Raw: []byte(`{"upgradeParameters":{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"pr-image","version":"4.17.0"}},"plan":[{"actions":["Prep"]}]}}}`),
		}
		result, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		expected := toMap([]byte(`{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"pr-image","version":"4.17.0"}},"plan":[{"actions":["Prep"]}]}}`))
		Expect(result).To(Equal(expected))
	})

	It("should use PR input when defaults are not set", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{}
		task.object.Spec.TemplateParameters = runtime.RawExtension{
			Raw: []byte(`{"upgradeParameters":{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"pr-image","version":"4.17.0"}},"plan":[{"actions":["Prep"]}]}}}`),
		}
		result, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		expected := toMap([]byte(`{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"pr-image","version":"4.17.0"}},"plan":[{"actions":["Prep"]}]}}`))
		Expect(result).To(Equal(expected))
	})

	It("should merge when some values are in defaults and others in PR", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"version":"4.17.0"}}}}`),
		}
		task.object.Spec.TemplateParameters = runtime.RawExtension{
			Raw: []byte(`{"upgradeParameters":{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"pr-image"}},"plan":[{"actions":["Prep"]},{"actions":["Upgrade"]}]}}}`),
		}
		result, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		expected := toMap([]byte(`{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"version":"4.17.0","image":"pr-image"}},"plan":[{"actions":["Prep"]},{"actions":["Upgrade"]}]}}`))
		Expect(result).To(Equal(expected))
	})

	It("should return error when upgradeParameters schema does not exist", func() {
		clusterTemplate.Spec.TemplateParameterSchema = runtime.RawExtension{
			Raw: []byte(`{"type":"object","properties":{"otherParam":{"type":"string"}}}`),
		}
		_, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("failed to extract upgradeParameters schema"))
	})

	It("should return empty map when imageBasedGroupUpgrade is missing from both defaults and PR", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{Raw: []byte(`{}`)}
		result, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(result).To(BeEmpty())
	})

	It("should return error when merged value does not match the schema", func() {
		task.object.Spec.TemplateParameters = runtime.RawExtension{
			Raw: []byte(`{"upgradeParameters":{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":123}}}}}`),
		}
		_, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("do not match the schema"))
	})

	It("should return error when upgradeParameters is not a map", func() {
		task.object.Spec.TemplateParameters = runtime.RawExtension{
			Raw: []byte(`{"upgradeParameters":"not-an-object"}`),
		}
		_, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("upgradeParameters is not a map"))
	})

	It("should return error when templateParameters is malformed JSON", func() {
		task.object.Spec.TemplateParameters = runtime.RawExtension{
			Raw: []byte(`{invalid`),
		}
		_, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("failed to unmarshal templateParameters"))
	})

	It("should return error when upgradeDefaults is not a map", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`[]`),
		}
		_, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("upgradeDefaults is not a map"))
	})
})

var _ = Describe("activeUpgradeDuration", func() {
	It("should exclude completed and current authorization waits", func() {
		startedAt := metav1.NewTime(time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC))
		suspendedAt := metav1.NewTime(time.Date(2026, 9, 24, 11, 30, 0, 0, time.UTC))
		status := &provisioningv1alpha1.ClusterUpgradeStatus{
			StartedAt:                    &startedAt,
			AccumulatedSuspendedDuration: &metav1.Duration{Duration: 30 * time.Minute},
			TimeoutSuspendedAt:           &suspendedAt,
		}

		now := time.Date(2026, 9, 24, 13, 0, 0, 0, time.UTC)
		Expect(activeUpgradeDuration(status, now)).To(Equal(time.Hour))
	})

	It("should continue counting after authorization resumes", func() {
		startedAt := metav1.NewTime(time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC))
		status := &provisioningv1alpha1.ClusterUpgradeStatus{
			StartedAt:                    &startedAt,
			AccumulatedSuspendedDuration: &metav1.Duration{Duration: 30 * time.Minute},
		}

		now := time.Date(2026, 9, 24, 11, 50, 0, 0, time.UTC)
		Expect(activeUpgradeDuration(status, now)).To(Equal(80 * time.Minute))
	})

	It("should count the full duration before any authorization wait", func() {
		startedAt := metav1.NewTime(time.Date(2026, 9, 24, 10, 0, 0, 0, time.UTC))
		status := &provisioningv1alpha1.ClusterUpgradeStatus{StartedAt: &startedAt}

		now := time.Date(2026, 9, 24, 11, 0, 0, 0, time.UTC)
		Expect(activeUpgradeDuration(status, now)).To(Equal(time.Hour))
	})

	It("should omit an accumulated wait until one has occurred", func() {
		status := &provisioningv1alpha1.ClusterUpgradeStatus{}
		raw, err := json.Marshal(status)
		Expect(err).ToNot(HaveOccurred())
		Expect(string(raw)).ToNot(ContainSubstring(`"accumulatedSuspendedDuration"`))
	})
})

var _ = Describe("prepareCVSpec", func() {
	var (
		task            *provisioningRequestReconcilerTask
		clusterTemplate *provisioningv1alpha1.ClusterTemplate
	)

	BeforeEach(func() {
		pr := &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "cv-spec-test-pr"},
			Spec: provisioningv1alpha1.ProvisioningRequestSpec{
				TemplateParameters: runtime.RawExtension{Raw: []byte(`{}`)},
			},
			Status: provisioningv1alpha1.ProvisioningRequestStatus{
				Extensions: provisioningv1alpha1.Extensions{
					ClusterDetails: &provisioningv1alpha1.ClusterDetails{
						Name:                 "test-cluster",
						ClusterUpgradeStatus: &provisioningv1alpha1.ClusterUpgradeStatus{},
					},
				},
			},
		}
		clusterTemplate = &provisioningv1alpha1.ClusterTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "test-template.v1.0.0", Namespace: "test-ns"},
			Spec: provisioningv1alpha1.ClusterTemplateSpec{
				Release: "4.22.0",
				TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
					UpgradeDefaults: runtime.RawExtension{
						Raw: []byte(`{"clusterVersion": {"cvSpec": {"desiredUpdate": {}}}}`),
					},
				},
				TemplateParameterSchema: runtime.RawExtension{
					Raw: []byte(`{"properties":{"upgradeParameters":{"type":"object"}}}`),
				},
			},
		}
		testCI := &siteconfig.ClusterInstance{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "test-cluster",
				Namespace: "test-cluster",
			},
			Spec: siteconfig.ClusterInstanceSpec{
				CPUArchitecture: siteconfig.CPUArchitectureX86_64,
			},
		}
		c := fake.NewClientBuilder().WithScheme(scheme).
			WithStatusSubresource(pr).
			WithObjects(testCI, pr).
			Build()
		persistedPR := &provisioningv1alpha1.ProvisioningRequest{}
		Expect(c.Get(context.Background(), types.NamespacedName{Name: pr.Name}, persistedPR)).To(Succeed())
		task = &provisioningRequestReconcilerTask{
			client: c,
			object: persistedPR,
			logger: slog.New(slog.DiscardHandler),
		}
	})

	prepareAction := func(version string) *utils.CVUpgradeAction {
		return &utils.CVUpgradeAction{UpgradeToVersion: version}
	}
	spokeCV := func() *configv1.ClusterVersion {
		return &configv1.ClusterVersion{ObjectMeta: metav1.ObjectMeta{Name: "version"}}
	}

	It("should return cvSpec with version, channel, image, and force from upgrade defaults", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"clusterVersion": {"cvSpec": {"channel": "stable-4.22", "upstream": "https://custom.graph", "desiredUpdate": {"version": "4.22.0", "image": "quay.io/ocp:4.22.0", "force": true}}}}`),
		}
		cvSpec, err := task.prepareCVSpec(context.Background(), clusterTemplate, spokeCV(), prepareAction("4.22.0"))
		Expect(err).ToNot(HaveOccurred())
		Expect(cvSpec.DesiredUpdate).ToNot(BeNil())
		Expect(cvSpec.DesiredUpdate.Version).To(Equal("4.22.0"))
		Expect(cvSpec.DesiredUpdate.Image).To(Equal("quay.io/ocp:4.22.0"))
		Expect(cvSpec.DesiredUpdate.Force).To(BeTrue())
		Expect(cvSpec.Channel).To(Equal("stable-4.22"))
		Expect(string(cvSpec.Upstream)).To(Equal("https://custom.graph"))
		// Verify the workerPoolUpgrade strategy is set to OpenShiftDefault by default for non-EUS upgrade if not configured.
		Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade.Strategy).To(
			Equal(constants.WorkerPoolUpgradeStrategyOpenShiftDefault))
	})

	DescribeTable("should prepare a ClusterVersion spec without optional cvSpec",
		func(defaults, parameters string, strategy string) {
			clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(defaults)
			task.object.Spec.TemplateParameters.Raw = []byte(parameters)

			cvSpec, err := task.prepareCVSpec(
				context.Background(), clusterTemplate, spokeCV(), prepareAction("4.22.0"))
			Expect(err).ToNot(HaveOccurred())
			Expect(cvSpec.DesiredUpdate).ToNot(BeNil())
			Expect(cvSpec.DesiredUpdate.Version).To(Equal(clusterTemplate.Spec.Release))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade.Strategy).To(
				Equal(strategy))
		},
		Entry("timeout only in defaults",
			`{"clusterVersion":{"clusterUpgradeTimeout":"2h"}}`, `{}`,
			constants.WorkerPoolUpgradeStrategyOpenShiftDefault),
		Entry("worker pool only in parameters",
			`{}`, `{"upgradeParameters":{"clusterVersion":{"workerPoolUpgrade":{"strategy":"Serial"}}}}`,
			constants.WorkerPoolUpgradeStrategySerial),
	)

	It("should persist workerPoolUpgrade from the merged configuration", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"clusterVersion": {"cvSpec": {}, "workerPoolUpgrade": {"strategy": "Serial"}}}`),
		}
		task.object.Spec.TemplateParameters = runtime.RawExtension{
			Raw: []byte(`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"poolsWithControlPlane": ["worker-a"]}}}}`),
		}
		_, err := task.prepareCVSpec(
			context.Background(), clusterTemplate, spokeCV(), prepareAction("4.22.0"))
		Expect(err).ToNot(HaveOccurred())
		workerPoolUpgrade := task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade
		Expect(workerPoolUpgrade.Strategy).To(Equal(constants.WorkerPoolUpgradeStrategySerial))
		Expect(workerPoolUpgrade.PoolsWithControlPlane).To(Equal([]string{"worker-a"}))
	})

	It("should refresh workerPoolUpgrade status from the current merged configuration", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"clusterVersion": {"cvSpec": {}, "workerPoolUpgrade": {"strategy": "Parallel", "poolsWithControlPlane": ["worker-a"]}}}`),
		}
		task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus =
			&provisioningv1alpha1.ClusterUpgradeStatus{
				WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
					Strategy:              constants.WorkerPoolUpgradeStrategySerial,
					PoolsWithControlPlane: []string{"worker-canary"},
				},
			}

		_, err := task.prepareCVSpec(
			context.Background(), clusterTemplate, spokeCV(), prepareAction("4.22.0"))
		Expect(err).ToNot(HaveOccurred())
		workerPoolUpgrade := task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade
		Expect(workerPoolUpgrade.Strategy).To(Equal(constants.WorkerPoolUpgradeStrategyParallel))
		Expect(workerPoolUpgrade.PoolsWithControlPlane).To(Equal([]string{"worker-a"}))
	})

	It("should return InputError when workerPoolUpgrade.strategy is unsupported", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"clusterVersion": {"workerPoolUpgrade": {"strategy": "Unsupported"}}}`),
		}
		_, err := task.prepareCVSpec(
			context.Background(), clusterTemplate, spokeCV(), prepareAction("4.22.0"))
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("unsupported clusterVersion.workerPoolUpgrade.strategy"))
	})

	It("should return InputError when clusterVersion key is missing", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"imageBasedGroupUpgrade":{}}`),
		}
		_, err := task.prepareCVSpec(context.Background(), clusterTemplate, spokeCV(), prepareAction("4.22.0"))
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("not found in merged upgrade data"))
	})

	It("should return InputError when desiredUpdate version mismatches target", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"clusterVersion": {"cvSpec": {"desiredUpdate": {"version": "4.21.0"}}}}`),
		}
		_, err := task.prepareCVSpec(context.Background(), clusterTemplate, spokeCV(), prepareAction("4.22.0"))
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("does not match the ClusterTemplate spec.release"))
	})

	It("should return InputError when target version is not valid semver", func() {
		_, err := task.prepareCVSpec(context.Background(), clusterTemplate, spokeCV(), prepareAction("invalid-version"))
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("invalid target version"))
	})

	It("should use configured intermediateVersion for EUS intermediate upgrade", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"clusterVersion": {"intermediateVersion": "4.21.3", "cvSpec": {"channel": "eus-4.22", "desiredUpdate": {"version": "4.22.0"}}}}`),
		}
		task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
			StartVersion: "4.20.0",
		}
		action := &utils.CVUpgradeAction{IsEUS: true, UpgradeToVersion: ""}
		cvSpec, err := task.prepareCVSpec(context.Background(), clusterTemplate, spokeCV(), action)
		Expect(err).ToNot(HaveOccurred())
		Expect(cvSpec.DesiredUpdate.Version).To(Equal("4.21.3"))
		Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.IntermediateVersion).To(Equal("4.21.3"))
		// Verify the workerPoolUpgrade strategy is set to Parallel by default if not set in the template or PR.
		Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade.Strategy).To(
			Equal(constants.WorkerPoolUpgradeStrategyParallel))
		persistedPR := &provisioningv1alpha1.ProvisioningRequest{}
		Expect(task.client.Get(context.Background(), types.NamespacedName{Name: task.object.Name}, persistedPR)).To(Succeed())
		Expect(persistedPR.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.IntermediateVersion).To(Equal("4.21.3"))
	})

	It("should clear desiredUpdate.image on EUS intermediate hop", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"clusterVersion": {"intermediateVersion": "4.21.3", "cvSpec": {"channel": "eus-4.22", "desiredUpdate": {"version": "4.22.0", "image": "quay.io/ocp:4.22.0"}}}}`),
		}
		task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
			StartVersion:        "4.20.0",
			IntermediateVersion: "4.21.3",
		}
		action := &utils.CVUpgradeAction{IsEUS: true, UpgradeToVersion: "4.21.3"}
		cvSpec, err := task.prepareCVSpec(context.Background(), clusterTemplate, spokeCV(), action)
		Expect(err).ToNot(HaveOccurred())
		Expect(cvSpec.DesiredUpdate.Version).To(Equal("4.21.3"))
		Expect(cvSpec.DesiredUpdate.Image).To(BeEmpty())
	})

	It("should derive the EUS target plan from merged input even during pre-start", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"clusterVersion": {"intermediateVersion": "4.21.3", "workerPoolUpgrade": {"strategy": "Custom", "stages": [{"name": "changed", "pools": ["worker-a"]}]}, "cvSpec": {"desiredUpdate": {"version": "4.22.0"}}}}`),
		}
		task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus =
			&provisioningv1alpha1.ClusterUpgradeStatus{
				StartVersion: "4.20.0", IntermediateVersion: "4.21.3",
				WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
					Strategy: constants.WorkerPoolUpgradeStrategyCustom,
					Stages: []provisioningv1alpha1.WorkerPoolUpgradeStage{
						{Name: "original", Pools: []string{"worker-a"}},
					},
				},
			}
		task.object.Status.Conditions = []metav1.Condition{{
			Type:               string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted),
			Status:             metav1.ConditionFalse,
			Reason:             string(provisioningv1alpha1.CRconditionReasons.InProgress),
			LastTransitionTime: metav1.Now(),
		}}
		action := &utils.CVUpgradeAction{IsEUS: true, UpgradeToVersion: "4.22.0"}

		_, err := task.prepareCVSpec(context.Background(), clusterTemplate, spokeCV(), action)
		Expect(err).ToNot(HaveOccurred())
		Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
			WorkerPoolUpgrade.Stages[0].Name).To(Equal("changed"))
	})

	It("should auto-select intermediateVersion from Cincinnati when intermediateVersion is not set", func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			Expect(r.URL.Query().Get("channel")).To(Equal("eus-4.22"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodes": []map[string]string{
					{"version": "4.20.0"},
					{"version": "4.21.1"},
					{"version": "4.21.5"},
					{"version": "4.22.0"},
				},
				"edges": [][]int{{0, 1}, {0, 2}, {1, 3}, {2, 3}},
			})
		}))
		defer srv.Close()

		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: fmt.Appendf(nil, `{"clusterVersion":{"cvSpec":{"channel":"eus-4.22","upstream":%q,"desiredUpdate":{"version":"4.22.0"}}}}`, srv.URL),
		}
		task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
			StartVersion: "4.20.0",
		}

		action := &utils.CVUpgradeAction{IsEUS: true, UpgradeToVersion: ""}
		cvSpec, err := task.prepareCVSpec(context.Background(), clusterTemplate, spokeCV(), action)
		Expect(err).ToNot(HaveOccurred())
		Expect(cvSpec.DesiredUpdate.Version).To(Equal("4.21.5"))
		Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.IntermediateVersion).To(Equal("4.21.5"))
	})

})

var _ = Describe("resolveEUSIntermediateVersion", func() {
	var task *provisioningRequestReconcilerTask

	BeforeEach(func() {
		testCI := &siteconfig.ClusterInstance{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "test-cluster",
				Namespace: "test-cluster",
			},
			Spec: siteconfig.ClusterInstanceSpec{
				CPUArchitecture: siteconfig.CPUArchitectureX86_64,
			},
		}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(testCI).Build()
		pr := &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "resolve-test-pr"},
			Status: provisioningv1alpha1.ProvisioningRequestStatus{
				Extensions: provisioningv1alpha1.Extensions{
					ClusterDetails: &provisioningv1alpha1.ClusterDetails{Name: "test-cluster"},
				},
			},
		}
		task = &provisioningRequestReconcilerTask{
			client: c,
			object: pr,
			logger: slog.New(slog.DiscardHandler),
		}
	})

	It("should select the latest valid intermediate version", func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodes": []map[string]string{
					{"version": "4.20.0"},
					{"version": "4.21.1"},
					{"version": "4.21.5"},
					{"version": "4.22.0"},
				},
				"edges": [][]int{{0, 1}, {0, 2}, {1, 3}, {2, 3}},
			})
		}))
		defer srv.Close()

		cv := &configv1.ClusterVersion{ObjectMeta: metav1.ObjectMeta{Name: "version"}}
		cvSpec := &configv1.ClusterVersionSpec{
			Channel:  "eus-4.22",
			Upstream: configv1.URL(srv.URL),
		}
		selected, err := task.resolveEUSIntermediateVersion(
			context.Background(), "4.20.0", "4.22.0", cv, cvSpec)
		Expect(err).ToNot(HaveOccurred())
		Expect(selected).To(Equal("4.21.5"))
	})

	It("should return error when Cincinnati is unavailable", func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer srv.Close()

		cv := &configv1.ClusterVersion{ObjectMeta: metav1.ObjectMeta{Name: "version"}}
		cvSpec := &configv1.ClusterVersionSpec{
			Channel:  "eus-4.22",
			Upstream: configv1.URL(srv.URL),
		}
		_, err := task.resolveEUSIntermediateVersion(
			context.Background(), "4.20.0", "4.22.0", cv, cvSpec)
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeFalse())
		Expect(err.Error()).To(ContainSubstring("unable to auto-select intermediateVersion"))
	})

	It("should return InputError when channel is empty", func() {
		cv := &configv1.ClusterVersion{ObjectMeta: metav1.ObjectMeta{Name: "version"}}
		cvSpec := &configv1.ClusterVersionSpec{}
		_, err := task.resolveEUSIntermediateVersion(
			context.Background(), "4.20.0", "4.22.0", cv, cvSpec)
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("channel is required"))
	})

	It("should return InputError when upstream is not an absolute HTTP URL", func() {
		cv := &configv1.ClusterVersion{ObjectMeta: metav1.ObjectMeta{Name: "version"}}
		cvSpec := &configv1.ClusterVersionSpec{
			Channel:  "eus-4.22",
			Upstream: "graph",
		}
		_, err := task.resolveEUSIntermediateVersion(
			context.Background(), "4.20.0", "4.22.0", cv, cvSpec)
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("must be an absolute HTTP or HTTPS URL"))
	})

	It("should return error when no valid intermediate path exists", func() {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodes": []map[string]string{
					{"version": "4.20.0"},
					{"version": "4.22.0"},
				},
				"edges": [][]int{},
			})
		}))
		defer srv.Close()

		cv := &configv1.ClusterVersion{ObjectMeta: metav1.ObjectMeta{Name: "version"}}
		cvSpec := &configv1.ClusterVersionSpec{
			Channel:  "eus-4.22",
			Upstream: configv1.URL(srv.URL),
		}
		_, err := task.resolveEUSIntermediateVersion(
			context.Background(), "4.20.0", "4.22.0", cv, cvSpec)
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("unable to select intermediate version"))
	})
})

var _ = Describe("getClusterArchitecture", func() {
	var task *provisioningRequestReconcilerTask

	BeforeEach(func() {
		testCI := &siteconfig.ClusterInstance{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "arch-cluster",
				Namespace: "arch-cluster",
			},
			Spec: siteconfig.ClusterInstanceSpec{
				CPUArchitecture: siteconfig.CPUArchitectureX86_64,
			},
		}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(testCI).Build()
		pr := &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "arch-test-pr"},
			Status: provisioningv1alpha1.ProvisioningRequestStatus{
				Extensions: provisioningv1alpha1.Extensions{
					ClusterDetails: &provisioningv1alpha1.ClusterDetails{Name: "arch-cluster"},
				},
			},
		}
		task = &provisioningRequestReconcilerTask{
			client: c,
			object: pr,
			logger: slog.New(slog.DiscardHandler),
		}
	})

	It("should return architecture from CV desiredUpdate when set", func() {
		cv := &configv1.ClusterVersion{
			ObjectMeta: metav1.ObjectMeta{Name: "version"},
			Spec: configv1.ClusterVersionSpec{
				DesiredUpdate: &configv1.Update{
					Architecture: configv1.ClusterVersionArchitectureMulti,
				},
			},
		}
		arch, err := task.getClusterArchitecture(context.Background(), cv)
		Expect(err).ToNot(HaveOccurred())
		Expect(arch).To(Equal("multi"))
	})

	It("should return amd64 for x86_64 ClusterInstance", func() {
		cv := &configv1.ClusterVersion{ObjectMeta: metav1.ObjectMeta{Name: "version"}}
		arch, err := task.getClusterArchitecture(context.Background(), cv)
		Expect(err).ToNot(HaveOccurred())
		Expect(arch).To(Equal("amd64"))
	})

	It("should return arm64 for aarch64 ClusterInstance", func() {
		testCI := &siteconfig.ClusterInstance{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "arch-cluster",
				Namespace: "arch-cluster",
			},
			Spec: siteconfig.ClusterInstanceSpec{
				CPUArchitecture: siteconfig.CPUArchitectureAarch64,
			},
		}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(testCI).Build()
		task.client = c
		cv := &configv1.ClusterVersion{ObjectMeta: metav1.ObjectMeta{Name: "version"}}
		arch, err := task.getClusterArchitecture(context.Background(), cv)
		Expect(err).ToNot(HaveOccurred())
		Expect(arch).To(Equal("arm64"))
	})

	It("should return multi for multi-arch ClusterInstance", func() {
		testCI := &siteconfig.ClusterInstance{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "arch-cluster",
				Namespace: "arch-cluster",
			},
			Spec: siteconfig.ClusterInstanceSpec{
				CPUArchitecture: siteconfig.CPUArchitectureMulti,
			},
		}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(testCI).Build()
		task.client = c
		cv := &configv1.ClusterVersion{ObjectMeta: metav1.ObjectMeta{Name: "version"}}
		arch, err := task.getClusterArchitecture(context.Background(), cv)
		Expect(err).ToNot(HaveOccurred())
		Expect(arch).To(Equal("multi"))
	})

	It("should default to amd64 for unknown architecture", func() {
		testCI := &siteconfig.ClusterInstance{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "arch-cluster",
				Namespace: "arch-cluster",
			},
			Spec: siteconfig.ClusterInstanceSpec{
				CPUArchitecture: "ppc64le",
			},
		}
		c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(testCI).Build()
		task.client = c
		cv := &configv1.ClusterVersion{ObjectMeta: metav1.ObjectMeta{Name: "version"}}
		arch, err := task.getClusterArchitecture(context.Background(), cv)
		Expect(err).ToNot(HaveOccurred())
		Expect(arch).To(Equal("amd64"))
	})

	It("should prefer CV desiredUpdate.architecture over ClusterInstance", func() {
		cv := &configv1.ClusterVersion{
			ObjectMeta: metav1.ObjectMeta{Name: "version"},
			Spec: configv1.ClusterVersionSpec{
				DesiredUpdate: &configv1.Update{
					Architecture: "arm64",
				},
			},
		}
		arch, err := task.getClusterArchitecture(context.Background(), cv)
		Expect(err).ToNot(HaveOccurred())
		Expect(arch).To(Equal("arm64"))
	})
})

var _ = Describe("prepareIBGU", func() {
	var (
		ctx             context.Context
		task            *provisioningRequestReconcilerTask
		clusterTemplate *provisioningv1alpha1.ClusterTemplate
		c               client.Client
	)

	upgradeDefaults := runtime.RawExtension{
		Raw: []byte(`{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"image","version":"4.17.0"},"oadpContent":[{"name":"test","namespace":"test"}]},"plan":[{"actions":["Prep"]},{"actions":["Upgrade"]},{"actions":["FinalizeUpgrade"]}]}}`),
	}

	BeforeEach(func() {
		ctx = context.Background()
		ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "prepare-cluster"}}
		pr := &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "prepare-cluster", Namespace: "test-ns"},
			Spec: provisioningv1alpha1.ProvisioningRequestSpec{
				TemplateName:    "test-ns~test-template",
				TemplateVersion: "v1.0.0",
				TemplateParameters: runtime.RawExtension{
					Raw: []byte(`{"clusterInstanceParameters":{"clusterName":"prepare-cluster"}}`),
				},
			},
		}
		clusterTemplate = &provisioningv1alpha1.ClusterTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "test-template.v1.0.0", Namespace: "test-ns"},
			Spec: provisioningv1alpha1.ClusterTemplateSpec{
				Release: "4.17.0",
				TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
					UpgradeDefaults: upgradeDefaults,
				},
				TemplateParameterSchema: testUpgradeSchema,
			},
		}
		c = fake.NewClientBuilder().WithScheme(scheme).WithObjects(
			pr, clusterTemplate, ns,
		).WithStatusSubresource(&provisioningv1alpha1.ProvisioningRequest{}).Build()
		task = &provisioningRequestReconcilerTask{
			client:   c,
			object:   pr,
			logger:   slog.New(slog.DiscardHandler),
			timeouts: &timeouts{clusterUpgrade: utils.DefaultClusterUpgradeTimeout},
		}
	})

	It("should build a valid IBGU from defaults", func() {
		ibguCR, err := task.prepareIBGU(ctx, clusterTemplate, "prepare-cluster")
		Expect(err).ToNot(HaveOccurred())
		Expect(ibguCR).ToNot(BeNil())
		Expect(ibguCR.Spec.IBUSpec.SeedImageRef.Version).To(Equal("4.17.0"))
		Expect(ibguCR.Spec.IBUSpec.SeedImageRef.Image).To(Equal("image"))
		Expect(ibguCR.Spec.IBUSpec.OADPContent).To(HaveLen(1))
		Expect(ibguCR.Spec.Plan).To(HaveLen(3))
		Expect(ibguCR.Spec.ClusterLabelSelectors).To(HaveLen(1))
		Expect(ibguCR.Spec.ClusterLabelSelectors[0].MatchLabels["name"]).To(Equal("prepare-cluster"))
	})

	It("should reject an effective IBGU plan without an Upgrade action", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"image","version":"4.17.0"},"oadpContent":[{"name":"test","namespace":"test"}]},"plan":[{"actions":["Prep"]}]}}`)
		_, err := task.prepareIBGU(ctx, clusterTemplate, "prepare-cluster")
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("plan must include Prep followed by Upgrade"))
	})

	It("should reject an effective IBGU plan without a Prep action", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"image","version":"4.17.0"},"oadpContent":[{"name":"test","namespace":"test"}]},"plan":[{"actions":["Upgrade"]}]}}`)
		_, err := task.prepareIBGU(ctx, clusterTemplate, "prepare-cluster")
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("plan must include Prep followed by Upgrade"))
	})

	It("should reject an effective IBGU plan with Upgrade before Prep", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"image":"image","version":"4.17.0"},"oadpContent":[{"name":"test","namespace":"test"}]},"plan":[{"actions":["Upgrade"]},{"actions":["Prep"]}]}}`)
		_, err := task.prepareIBGU(ctx, clusterTemplate, "prepare-cluster")
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("plan must include Prep followed by Upgrade"))
	})

	It("should reject an override that removes the Upgrade action from the effective plan", func() {
		task.object.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"imageBasedGroupUpgrade":{"plan":[{"actions":["Prep"]},{"actions":["AbortOnFailure"]}]}}}`)
		_, err := task.prepareIBGU(ctx, clusterTemplate, "prepare-cluster")
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("plan must include Prep followed by Upgrade"))
	})

	It("should return InputError when version mismatches", func() {
		task.object.Spec.TemplateParameters = runtime.RawExtension{
			Raw: []byte(`{"upgradeParameters":{"imageBasedGroupUpgrade":{"ibuSpec":{"seedImageRef":{"version":"4.18.0"}}}}}`),
		}
		_, err := task.prepareIBGU(ctx, clusterTemplate, "prepare-cluster")
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
		Expect(err.Error()).To(ContainSubstring("does not match the ClusterTemplate spec.release"))
	})

	It("should return InputError when IBGU key is missing from both defaults and PR", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"wrongKey":{}}`),
		}
		_, err := task.prepareIBGU(ctx, clusterTemplate, "prepare-cluster")
		Expect(err).To(HaveOccurred())
		Expect(typederrors.IsInputError(err)).To(BeTrue())
	})
})

var _ = Describe("parseUpgradeConfig", func() {
	var (
		ct *provisioningv1alpha1.ClusterTemplate
		pr *provisioningv1alpha1.ProvisioningRequest
	)

	BeforeEach(func() {
		ct = &provisioningv1alpha1.ClusterTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "test-ct"},
			Spec:       provisioningv1alpha1.ClusterTemplateSpec{Release: "4.22.0"},
		}
		pr = &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "test-pr"},
			Spec: provisioningv1alpha1.ProvisioningRequestSpec{
				TemplateParameters: runtime.RawExtension{Raw: []byte(`{}`)},
			},
		}
	})

	Context("upgrade type detection", func() {
		It("should detect seed generation from CT defaults without PR overrides", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"seedGeneration":{"seedImage":"quay.io/example/seed:4.22"}}`),
			}
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.UpgradeType).To(Equal(utils.UpgradeDefaultsSeedGenerationKey))
		})

		It("should detect seed generation from PR input", func() {
			pr.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"seedGeneration":{"seedImage":"quay.io/example/seed:4.22"}}}`)
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.UpgradeType).To(Equal(utils.UpgradeDefaultsSeedGenerationKey))
		})

		It("should reject seed generation combined with an upgrade type", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{}}`)
			pr.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"imageBasedGroupUpgrade":{}}}`)
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("only one upgrade type is allowed"))
		})
		It("should detect clusterVersion from CT defaults when PR has no upgrade params", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion": {"cvSpec": {"desiredUpdate": {"version": "4.22.0"}}}}`),
			}
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.UpgradeType).To(Equal(utils.UpgradeDefaultsClusterVersionKey))
		})

		It("should defer target version validation until ClusterVersion preparation", func() {
			pr.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{"upgradeParameters":{"clusterVersion":{"cvSpec":{"desiredUpdate":{"version":"4.21.0"}}}}}`),
			}
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.UpgradeType).To(Equal(utils.UpgradeDefaultsClusterVersionKey))
		})

		It("should detect imageBasedGroupUpgrade from CT defaults when PR has no upgrade params", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"imageBasedGroupUpgrade":{"ibuSpec":{}}}`),
			}
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.UpgradeType).To(Equal(utils.UpgradeDefaultsIBGUKey))
			Expect(cfg.Timeout).To(BeZero())
		})

		It("should detect clusterVersion from PR params when CT defaults is empty", func() {
			pr.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{"upgradeParameters": {"clusterVersion": {"cvSpec": {"desiredUpdate": {"version": "4.22.0"}}}}}`),
			}
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.UpgradeType).To(Equal(utils.UpgradeDefaultsClusterVersionKey))
		})

		It("should detect imageBasedGroupUpgrade from PR params when CT defaults is empty", func() {
			pr.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{"upgradeParameters":{"imageBasedGroupUpgrade":{"ibuSpec":{}}}}`),
			}
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.UpgradeType).To(Equal(utils.UpgradeDefaultsIBGUKey))
		})

		It("should return error when both types are in CT defaults", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion":{},"imageBasedGroupUpgrade":{}}`),
			}
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("only one upgrade type is allowed"))
		})

		It("should return error when both types are in PR params", func() {
			pr.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{"upgradeParameters":{"clusterVersion":{},"imageBasedGroupUpgrade":{}}}`),
			}
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("only one upgrade type is allowed"))
		})

		It("should return error when clusterVersion in CT defaults and imageBasedGroupUpgrade in PR params", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion":{}}`),
			}
			pr.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{"upgradeParameters":{"imageBasedGroupUpgrade":{}}}`),
			}
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("only one upgrade type is allowed"))
		})

		It("should return clusterVersion when both CT defaults and PR params have clusterVersion", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion": {"cvSpec": {"channel": "stable-4.22"}}}`),
			}
			pr.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{"upgradeParameters": {"clusterVersion": {"cvSpec": {"desiredUpdate": {"version": "4.22.0"}}}}}`),
			}
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.UpgradeType).To(Equal(utils.UpgradeDefaultsClusterVersionKey))
		})

		It("should return error when no upgrade configuration is provided", func() {
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("no upgrade configuration found"))
		})

		It("should return error when upgradeDefaults is not valid JSON", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{invalid`),
			}
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to parse upgradeDefaults"))
		})

		It("should return error when templateParameters is not valid JSON", func() {
			pr.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{invalid`),
			}
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to parse templateParameters"))
		})

		It("should return error when upgradeParameters is not a map", func() {
			pr.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{"upgradeParameters":"not-a-map"}`),
			}
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("is not a map"))
		})
	})

	Context("timeout extraction", func() {
		It("should return seed generation timeout from CT defaults", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{"seedGenerationTimeout":"3h"}}`)
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.Timeout).To(Equal(3 * time.Hour))
		})

		It("should prefer PR seed generation timeout over CT defaults", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{"seedGenerationTimeout":"3h"}}`)
			pr.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"seedGeneration":{"seedGenerationTimeout":"2h"}}}`)
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.Timeout).To(Equal(2 * time.Hour))
		})

		It("should reject an invalid seed generation timeout", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{}}`)
			pr.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"seedGeneration":{"seedGenerationTimeout":"0s"}}}`)
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(MatchError(ContainSubstring("invalid seedGenerationTimeout")))
		})

		It("should reject clusterUpgradeTimeout for seed generation", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"seedGeneration":{}}`)
			pr.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"clusterUpgradeTimeout":"3h"}}`)
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(MatchError(ContainSubstring("clusterUpgradeTimeout is not valid")))
		})

		It("should reject seedGenerationTimeout for cluster upgrades", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"clusterVersion":{}}`)
			pr.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"seedGenerationTimeout":"3h"}}`)
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(MatchError(ContainSubstring("seedGenerationTimeout is not valid")))
		})

		It("should reject a top-level clusterUpgradeTimeout in PR parameters", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"clusterVersion":{}}`)
			pr.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"clusterUpgradeTimeout":"3h"}}`)
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(MatchError(ContainSubstring("clusterUpgradeTimeout must be nested under clusterVersion in upgradeParameters")))
		})

		It("should reject a top-level clusterUpgradeTimeout in CT defaults", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults.Raw = []byte(`{"clusterVersion":{},"clusterUpgradeTimeout":"3h"}`)
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(MatchError(ContainSubstring("clusterUpgradeTimeout must be nested under clusterVersion in upgradeDefaults")))
		})

		It("should return zero timeout when no timeout is set", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion":{}}`),
			}
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.Timeout).To(BeZero())
		})

		It("should return custom timeout from PR params", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion":{}}`),
			}
			pr.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{"upgradeParameters": {"clusterVersion": {"clusterUpgradeTimeout": "120m"}}}`),
			}
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.Timeout).To(Equal(120 * time.Minute))
		})

		It("should return error for invalid duration in PR params", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion":{}}`),
			}
			pr.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{"upgradeParameters": {"clusterVersion": {"clusterUpgradeTimeout": "invalid"}}}`),
			}
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("invalid clusterUpgradeTimeout"))
		})

		It("should fall back to CT defaults when PR has no timeout", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion": {"clusterUpgradeTimeout": "90m"}}`),
			}
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.Timeout).To(Equal(90 * time.Minute))
		})

		It("should prefer PR timeout over CT defaults", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion": {"clusterUpgradeTimeout": "90m"}}`),
			}
			pr.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{"upgradeParameters": {"clusterVersion": {"clusterUpgradeTimeout": "120m"}}}`),
			}
			cfg, err := parseUpgradeConfig(ct, pr)
			Expect(err).ToNot(HaveOccurred())
			Expect(cfg.Timeout).To(Equal(120 * time.Minute))
		})

		It("should return error when CT default timeout is invalid and PR has no timeout", func() {
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion": {"clusterUpgradeTimeout": "not-a-duration"}}`),
			}
			_, err := parseUpgradeConfig(ct, pr)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("invalid clusterUpgradeTimeout"))
		})

	})

})

var _ = Describe("handleUpgrade", func() {
	var (
		ctx         context.Context
		task        *provisioningRequestReconcilerTask
		c           client.Client
		ct          *provisioningv1alpha1.ClusterTemplate
		pr          *provisioningv1alpha1.ProvisioningRequest
		clusterName string
	)

	BeforeEach(func() {
		ctx = context.Background()
		clusterName = "test-cluster"

		spokeclient.ClearCache()

		ct = &provisioningv1alpha1.ClusterTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "test-template.v1.0.0", Namespace: "test-ns"},
			Spec: provisioningv1alpha1.ClusterTemplateSpec{
				Release: "4.17.0",
				TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
					UpgradeDefaults: runtime.RawExtension{Raw: []byte(`{}`)},
				},
				TemplateParameterSchema: testUpgradeSchema,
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
		pr = &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "test-pr"},
			Spec: provisioningv1alpha1.ProvisioningRequestSpec{
				TemplateName:       "test-ns~test-template",
				TemplateVersion:    "v1.0.0",
				TemplateParameters: runtime.RawExtension{Raw: []byte(`{}`)},
			},
		}
	})

	AfterEach(func() {
		spokeclient.ClearCache()
	})

	setupClient := func(objs ...client.Object) {
		c = fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(objs...).
			WithStatusSubresource(pr).
			Build()
		task = &provisioningRequestReconcilerTask{
			client:   c,
			object:   pr,
			logger:   slog.New(slog.DiscardHandler),
			timeouts: &timeouts{clusterUpgrade: utils.DefaultClusterUpgradeTimeout},
		}
	}

	It("should set PreconditionChecksFailed when no recognized upgrade configuration is found", func() {
		setupClient(ct, pr)

		result, proceed, err := task.handleUpgrade(ctx, clusterName, ct)
		Expect(err).ToNot(HaveOccurred())
		Expect(proceed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeZero())

		upgradeCond := meta.FindStatusCondition(task.object.Status.Conditions,
			string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))
		Expect(upgradeCond).ToNot(BeNil())
		Expect(upgradeCond.Reason).To(Equal(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed)))
		Expect(upgradeCond.Message).To(ContainSubstring("no upgrade configuration found"))
		Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
			Equal(provisioningv1alpha1.StateFailed))
	})

	It("should start seed generation when its config reaches upgrade handling", func() {
		ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"seedGeneration":{"seedImage":"quay.io/example/seed:4.22","seedAuthSecretRef":{"name":"push-auth"}}}`),
		}
		pr.Status.Extensions.ClusterDetails = &provisioningv1alpha1.ClusterDetails{}
		setupClient(ct, pr)

		result, proceed, err := task.handleUpgrade(ctx, clusterName, ct)
		Expect(err).ToNot(HaveOccurred())
		Expect(proceed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))

		seedCondition := meta.FindStatusCondition(task.object.Status.Conditions,
			string(provisioningv1alpha1.PRconditionTypes.SeedGenerationCompleted))
		Expect(seedCondition).ToNot(BeNil())
		Expect(seedCondition.Status).To(Equal(metav1.ConditionFalse))
		Expect(seedCondition.Reason).To(Equal(string(provisioningv1alpha1.CRconditionReasons.Validating)))
		Expect(task.object.Status.Extensions.ClusterDetails.SeedGenerationStatus.StartedAt).ToNot(BeNil())

		persisted := &provisioningv1alpha1.ProvisioningRequest{}
		Expect(c.Get(ctx, client.ObjectKeyFromObject(pr), persisted)).To(Succeed())
		Expect(persisted.Status.Extensions.ClusterDetails.SeedGenerationStatus.StartedAt).ToNot(BeNil())
	})

	It("should dispatch to handleClusterVersionUpgrade for clusterVersion type", func() {
		ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
			Raw: []byte(`{"clusterVersion": {"cvSpec": {"desiredUpdate": {"version": "4.17.0"}}}}`),
		}
		setupClient(
			ct, pr,
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: clusterName}},
			&clusterv1.ManagedCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name:   clusterName,
					Labels: map[string]string{"openshiftVersion": "4.16.0"},
				},
			},
			&addonv1alpha1.ManagedClusterAddOn{
				ObjectMeta: metav1.ObjectMeta{
					Name: "managed-serviceaccount", Namespace: clusterName,
				},
			},
		)

		result, proceed, err := task.handleUpgrade(ctx, clusterName, ct)
		Expect(err).ToNot(HaveOccurred())
		Expect(proceed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
	})
})

var _ = Describe("handleClusterVersionUpgrade", func() {
	var (
		ctx         context.Context
		task        *provisioningRequestReconcilerTask
		c           client.Client
		pr          *provisioningv1alpha1.ProvisioningRequest
		clusterName string
		ct          *provisioningv1alpha1.ClusterTemplate
	)

	// Reusable CV conditions.
	var (
		progressingTrue = configv1.ClusterOperatorStatusCondition{
			Type: configv1.OperatorProgressing, Status: configv1.ConditionTrue,
			Message: "Working towards 4.22.0: 485 of 904 done (53% complete)",
		}
		upgradeableFalse = configv1.ClusterOperatorStatusCondition{
			Type: configv1.OperatorUpgradeable, Status: configv1.ConditionFalse,
			Message: "Cluster should not be upgraded between minor versions for multiple reasons",
		}
		failingTrue = configv1.ClusterOperatorStatusCondition{
			Type: utils.CVConditionFailing, Status: configv1.ConditionTrue,
			Message: "Unable to update: multiple errors occurred",
		}
		invalidTrue = configv1.ClusterOperatorStatusCondition{
			Type: utils.CVConditionInvalid, Status: configv1.ConditionTrue,
			Message: "spec.desiredUpdate.version: Invalid value",
		}
		releaseAcceptedFalse = configv1.ClusterOperatorStatusCondition{
			Type: utils.CVConditionReleaseAccepted, Status: configv1.ConditionFalse,
			Message: "Release verification failed",
		}
		retrievedUpdatesTrue = configv1.ClusterOperatorStatusCondition{
			Type: configv1.RetrievedUpdates, Status: configv1.ConditionTrue,
		}
		retrievedUpdatesFalse = configv1.ClusterOperatorStatusCondition{
			Type: configv1.RetrievedUpdates, Status: configv1.ConditionFalse,
			Message: "Unable to retrieve available updates",
		}
	)

	newBaseCV := func() *configv1.ClusterVersion {
		return &configv1.ClusterVersion{
			ObjectMeta: metav1.ObjectMeta{Name: "version", Generation: 1},
			Status: configv1.ClusterVersionStatus{
				ObservedGeneration: 1,
			},
		}
	}

	BeforeEach(func() {
		ctx = context.Background()
		clusterName = "test-cluster"
		spokeclient.ClearCache()

		ct = &provisioningv1alpha1.ClusterTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "test-template.v1.0.0", Namespace: "test-ns"},
			Spec: provisioningv1alpha1.ClusterTemplateSpec{
				Release: "4.22.0",
				TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
					UpgradeDefaults: runtime.RawExtension{
						Raw: []byte(`{"clusterVersion": {"intermediateVersion": "4.21.0", "cvSpec": {"desiredUpdate": {}}}}`),
					},
				},
				TemplateParameterSchema: runtime.RawExtension{
					Raw: []byte(`{"properties":{"upgradeParameters":{"type":"object"}}}`),
				},
			},
		}
		pr = &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "test-pr"},
			Spec: provisioningv1alpha1.ProvisioningRequestSpec{
				TemplateParameters: runtime.RawExtension{Raw: []byte(`{}`)},
			},
			Status: provisioningv1alpha1.ProvisioningRequestStatus{
				Extensions: provisioningv1alpha1.Extensions{
					ClusterDetails: &provisioningv1alpha1.ClusterDetails{
						Name: clusterName,
					},
				},
			},
		}
	})

	var spokeClient client.Client

	// buildSpoke creates a mock spoke client with a ClusterVersion and optional extra objects.
	buildSpoke := func(cv *configv1.ClusterVersion, extraObjs ...client.Object) {
		objs := append([]client.Object{cv}, extraObjs...)
		spokeClient = fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(objs...).Build()
		spokeclient.SetTestSpokeClientCreator(func(apiServerURL, token string, caCert []byte, spokeScheme *runtime.Scheme) (client.Client, error) {
			return spokeClient, nil
		})
	}

	// setupWithSpokeReady creates a hub client with all resources needed for
	// the spoke client to be ready.
	setupWithSpokeReady := func(extraObjs ...client.Object) {
		rbacWork, err := spokeclient.BuildRBACManifestWork("test-pr-upgrade-rbac", clusterName,
			"test-pr-upgrade", "open-cluster-management-agent-addon", upgradeRBACRules)
		Expect(err).ToNot(HaveOccurred())
		rbacWork.Generation = 1
		rbacWork.Status.Conditions = []metav1.Condition{
			{Type: workv1.WorkApplied, Status: metav1.ConditionTrue, ObservedGeneration: 1},
			{Type: workv1.WorkAvailable, Status: metav1.ConditionTrue, ObservedGeneration: 1},
		}
		objs := []client.Object{
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: clusterName}},
			&siteconfig.ClusterInstance{
				ObjectMeta: metav1.ObjectMeta{Name: clusterName, Namespace: clusterName},
				Spec:       siteconfig.ClusterInstanceSpec{CPUArchitecture: siteconfig.CPUArchitectureX86_64},
			},
			&addonv1alpha1.ManagedClusterAddOn{
				ObjectMeta: metav1.ObjectMeta{
					Name: "managed-serviceaccount", Namespace: clusterName,
				},
			},
			&msav1beta1.ManagedServiceAccount{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-pr-upgrade", Namespace: clusterName,
				},
				Status: msav1beta1.ManagedServiceAccountStatus{
					TokenSecretRef: &msav1beta1.SecretRef{Name: "test-pr-upgrade-token"},
				},
			},
			&corev1.Secret{
				ObjectMeta: metav1.ObjectMeta{
					Name: "test-pr-upgrade-token", Namespace: clusterName,
					ResourceVersion: "100",
				},
				Data: map[string][]byte{"token": []byte("t"), "ca.crt": []byte("c")},
			},
			rbacWork,
			&clusterv1.ManagedCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name:   clusterName,
					Labels: map[string]string{"openshiftVersion": "4.21.0"},
				},
				Spec: clusterv1.ManagedClusterSpec{
					ManagedClusterClientConfigs: []clusterv1.ClientConfig{
						{URL: "https://api.test-cluster.example.com:6443"},
					},
				},
			},
			pr,
		}
		objs = append(objs, extraObjs...)

		c = fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(objs...).
			WithStatusSubresource(pr).
			Build()
		task = &provisioningRequestReconcilerTask{
			client:   c,
			object:   pr,
			logger:   slog.New(slog.DiscardHandler),
			timeouts: &timeouts{clusterUpgrade: utils.DefaultClusterUpgradeTimeout},
		}
	}

	// setupClientWithoutSpokeReady creates a hub client without spoke resources.
	setupClientWithoutSpokeReady := func(objs ...client.Object) {
		allObjs := append([]client.Object{
			&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: clusterName}},
			&clusterv1.ManagedCluster{
				ObjectMeta: metav1.ObjectMeta{
					Name:   clusterName,
					Labels: map[string]string{"openshiftVersion": "4.21.0"},
				},
			},
			pr,
		}, objs...)
		c = fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(allObjs...).
			WithStatusSubresource(pr).
			Build()
		task = &provisioningRequestReconcilerTask{
			client:   c,
			object:   pr,
			logger:   slog.New(slog.DiscardHandler),
			timeouts: &timeouts{clusterUpgrade: utils.DefaultClusterUpgradeTimeout},
		}
	}

	assertSpokeResourcesCleaned := func() {
		msa := &msav1beta1.ManagedServiceAccount{}
		err := c.Get(ctx, types.NamespacedName{Name: "test-pr-upgrade", Namespace: clusterName}, msa)
		Expect(k8serrors.IsNotFound(err)).To(BeTrue())

		mw := &workv1.ManifestWork{}
		err = c.Get(ctx, types.NamespacedName{Name: "test-pr-upgrade-rbac", Namespace: clusterName}, mw)
		Expect(k8serrors.IsNotFound(err)).To(BeTrue())
	}
	// Everything except LastUpgradedVersion, which outlives the upgrade, is cleared on completion.
	assertUpgradeStatusCleared := func() {
		cleared := &provisioningv1alpha1.ClusterUpgradeStatus{LastUpgradedVersion: "4.22.0"}
		ExpectWithOffset(1, task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).To(Equal(cleared))
		persistedPR := &provisioningv1alpha1.ProvisioningRequest{}
		ExpectWithOffset(1, c.Get(ctx, types.NamespacedName{Name: pr.Name}, persistedPR)).To(Succeed())
		ExpectWithOffset(1, persistedPR.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).To(Equal(cleared))
	}

	assertUpgradeCondition := func(reason string, msgSubstring string) {
		condition := meta.FindStatusCondition(task.object.Status.Conditions,
			string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))
		Expect(condition).ToNot(BeNil())
		Expect(condition.Reason).To(Equal(reason))
		expectedStatus := metav1.ConditionFalse
		if reason == string(provisioningv1alpha1.CRconditionReasons.Completed) {
			expectedStatus = metav1.ConditionTrue
		}
		Expect(condition.Status).To(Equal(expectedStatus))
		if msgSubstring != "" {
			Expect(condition.Message).To(ContainSubstring(msgSubstring))
		}
	}

	// setEUSStartVersion pre-sets ClusterUpgradeStatus with StartVersion=4.20.0
	// and IntermediateVersion=4.21.0 so initUpgradeStatus skips the ManagedCluster
	// read and ResolveCVUpgradeAction can drive the EUS state machine.
	setEUSStartVersion := func() {
		task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
			StartVersion:        "4.20.0",
			IntermediateVersion: "4.21.0",
		}
	}
	setWorkerPoolUpgradeDefaults := func(strategy string, poolsWithControlPlane ...string) {
		workerPoolUpgrade := map[string]any{"strategy": strategy}
		if len(poolsWithControlPlane) > 0 {
			workerPoolUpgrade["poolsWithControlPlane"] = poolsWithControlPlane
		}
		raw, err := json.Marshal(map[string]any{
			"clusterVersion": map[string]any{
				"cvSpec":              map[string]any{"desiredUpdate": map[string]any{}},
				"intermediateVersion": "4.21.0",
				"workerPoolUpgrade":   workerPoolUpgrade,
			},
		})
		ExpectWithOffset(1, err).ToNot(HaveOccurred())
		ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{Raw: raw}
	}

	newUpdatedMCP := func(name string) *mcfgv1.MachineConfigPool {
		return &mcfgv1.MachineConfigPool{
			ObjectMeta: metav1.ObjectMeta{Name: name, Generation: 1},
			Status: mcfgv1.MachineConfigPoolStatus{
				ObservedGeneration: 1,
				Conditions: []mcfgv1.MachineConfigPoolCondition{
					{Type: mcfgv1.MachineConfigPoolUpdated, Status: corev1.ConditionTrue},
				},
			},
		}
	}

	// assertMCPPaused checks whether the named MCP on the spoke has spec.paused set as expected.
	assertMCPPaused := func(mcpName string, expectedPaused bool) {
		mcp := &mcfgv1.MachineConfigPool{}
		ExpectWithOffset(1, spokeClient.Get(ctx, types.NamespacedName{Name: mcpName}, mcp)).To(Succeed())
		ExpectWithOffset(1, mcp.Spec.Paused).To(Equal(expectedPaused))
	}
	markMCPUpdated := func(mcpName string) {
		mcp := &mcfgv1.MachineConfigPool{}
		ExpectWithOffset(1, spokeClient.Get(ctx, types.NamespacedName{Name: mcpName}, mcp)).To(Succeed())
		mcp.Status.Conditions = []mcfgv1.MachineConfigPoolCondition{
			{Type: mcfgv1.MachineConfigPoolUpdated, Status: corev1.ConditionTrue},
		}
		mcp.Status.ObservedGeneration = mcp.Generation
		ExpectWithOffset(1, spokeClient.Update(ctx, mcp)).To(Succeed())
	}

	// --- Resource Preparation ---

	Context("resource preparation", func() {
		It("should set PreconditionChecksFailed when openshiftVersion label is missing", func() {
			allObjs := []client.Object{
				&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: clusterName}},
				&clusterv1.ManagedCluster{
					ObjectMeta: metav1.ObjectMeta{Name: clusterName},
				},
				pr,
			}
			c = fake.NewClientBuilder().WithScheme(scheme).
				WithObjects(allObjs...).
				WithStatusSubresource(pr).
				Build()
			task = &provisioningRequestReconcilerTask{
				client:   c,
				object:   pr,
				logger:   slog.New(slog.DiscardHandler),
				timeouts: &timeouts{clusterUpgrade: utils.DefaultClusterUpgradeTimeout},
			}

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"openshiftVersion label not found")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
		})

		It("should set PreconditionChecksFailed when openshiftVersion label cannot be parsed", func() {
			setupClientWithoutSpokeReady()
			mc := &clusterv1.ManagedCluster{}
			Expect(c.Get(ctx, types.NamespacedName{Name: clusterName}, mc)).To(Succeed())
			mc.Labels["openshiftVersion"] = "not-a-version"
			Expect(c.Update(ctx, mc)).To(Succeed())

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"failed to parse openshiftVersion label")
		})

		DescribeTable("should start from the later of the openshiftVersion label and the last upgraded version",
			func(label, lastUpgraded, wantStartVersion string) {
				setupClientWithoutSpokeReady()
				mc := &clusterv1.ManagedCluster{}
				Expect(c.Get(ctx, types.NamespacedName{Name: clusterName}, mc)).To(Succeed())
				mc.Labels["openshiftVersion"] = label
				Expect(c.Update(ctx, mc)).To(Succeed())
				task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus =
					&provisioningv1alpha1.ClusterUpgradeStatus{LastUpgradedVersion: lastUpgraded}

				Expect(task.initUpgradeStatus(ctx, clusterName)).To(Succeed())
				Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartVersion).To(
					Equal(wantStartVersion))
			},
			Entry("label lags behind the last upgraded version", "4.20.0", "4.21.0", "4.21.0"),
			Entry("label has caught up with the last upgraded version", "4.22.0", "4.21.0", "4.22.0"),
			Entry("no last upgraded version is recorded", "4.20.0", "", "4.20.0"),
		)

		It("should set PreconditionChecksFailed when managed-serviceaccount addon is missing", func() {
			setupClientWithoutSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"managed-serviceaccount addon is not available")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt).To(BeNil())
		})

		It("should set Pending and requeue when spoke client not ready", func() {
			setupClientWithoutSpokeReady(
				&addonv1alpha1.ManagedClusterAddOn{
					ObjectMeta: metav1.ObjectMeta{
						Name: "managed-serviceaccount", Namespace: clusterName,
					},
				},
			)

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Pending),
				"Preparing upgrade resources")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
		})

		It("should time out when spoke client not ready and timeout exceeded", func() {
			setupClientWithoutSpokeReady(
				&addonv1alpha1.ManagedClusterAddOn{
					ObjectMeta: metav1.ObjectMeta{
						Name: "managed-serviceaccount", Namespace: clusterName,
					},
				},
			)

			pastTime := metav1.NewTime(time.Now().Add(-5 * time.Hour))
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{StartedAt: &pastTime}

			result, _, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.TimedOut),
				"Upgrade timed out")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt).ToNot(BeNil())
		})

	})

	// --- observedGeneration mismatch protection ---

	Context("observedGeneration mismatch", func() {
		It("should requeue when observedGeneration does not match generation", func() {
			cv := newBaseCV()
			cv.Generation = 5
			cv.Status.ObservedGeneration = 4
			buildSpoke(cv)
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		})

		It("should time out when observedGeneration mismatch persists beyond timeout", func() {
			cv := newBaseCV()
			cv.Generation = 5
			cv.Status.ObservedGeneration = 4
			buildSpoke(cv)
			setupWithSpokeReady()

			pastTime := metav1.NewTime(time.Now().Add(-5 * time.Hour))
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{StartedAt: &pastTime}

			result, _, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.TimedOut),
				"Upgrade timed out")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt).ToNot(BeNil())
			assertSpokeResourcesCleaned()
		})
	})

	// --- Pre-Start (The target version is not available in the ClusterVersion's history) ---

	Context("pre-start", func() {
		It("should set PreconditionChecksFailed when upgrade data is invalid", func() {
			cv := newBaseCV()
			buildSpoke(cv)

			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{invalid`),
			}
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed), "")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt).To(BeNil())
		})

		It("should set PreconditionChecksFailed when MCPs are paused", func() {
			cv := newBaseCV()
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			buildSpoke(cv,
				&mcfgv1.MachineConfigPool{
					ObjectMeta: metav1.ObjectMeta{Name: "master"},
				},
				&mcfgv1.MachineConfigPool{
					ObjectMeta: metav1.ObjectMeta{Name: "worker"},
					Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
				},
			)
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"MachineConfigPools are paused")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt).To(BeNil())
		})

		It("should set PreconditionChecksFailed when desiredUpdate version mismatches target", func() {
			cv := newBaseCV()
			buildSpoke(cv)

			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion": {"cvSpec": {"desiredUpdate": {"version": "4.21.0"}}}}`),
			}
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"does not match the ClusterTemplate spec.release")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt).To(BeNil())
		})

		It("should set Pending when Upgradeable=False for minor upgrade", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.21.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{
				upgradeableFalse, retrievedUpdatesTrue,
			}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			buildSpoke(cv)

			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion": {"cvSpec": {"desiredUpdate": {"version": "4.22.0"}}}}`),
			}
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Pending),
				"Cluster should not be upgraded")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
		})

		It("should bypass Upgradeable check when force=true for minor upgrade", func() {
			cv := newBaseCV()
			// Current version is 4.21.0, target version is 4.22.0.
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.21.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{
				upgradeableFalse, retrievedUpdatesTrue,
			}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			buildSpoke(cv)

			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion": {"cvSpec": {"desiredUpdate": {"version": "4.22.0", "force": true}}}}`),
			}
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				"Upgrade to desired version 4.22.0 triggered. Waiting for upgrade to start")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
		})

		It("should bypass Upgradeable check for z-stream upgrade", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.22.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{
				upgradeableFalse, retrievedUpdatesTrue,
			}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.3"}}
			buildSpoke(cv)

			ct.Spec.Release = "4.22.3"
			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion": {"cvSpec": {"desiredUpdate": {"version": "4.22.3"}}}}`),
			}
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				"Upgrade to desired version 4.22.3 triggered. Waiting for upgrade to start")
		})

		It("should set Pending when channel/upstream patched", func() {
			cv := newBaseCV()
			cv.Spec.Channel = "stable-4.21"
			buildSpoke(cv)

			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion": {"cvSpec": {"channel": "stable-4.22", "desiredUpdate": {}}}}`),
			}
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Pending),
				"Channel/upstream updated")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
		})

		It("should set Pending when RetrievedUpdates is not True", func() {
			cv := newBaseCV()
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesFalse}
			buildSpoke(cv)
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Pending),
				"Unable to retrieve available updates")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
		})

		It("should set PreconditionChecksFailed when target not in availableUpdates and no image", func() {
			cv := newBaseCV()
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			buildSpoke(cv)
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"not available for upgrade")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt).To(BeNil())
		})

		It("should set InProgress when desiredUpdate changed", func() {
			cv := newBaseCV()
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			buildSpoke(cv)
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				"Upgrade to desired version 4.22.0 triggered. Waiting for upgrade to start")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
		})

		It("should set PreconditionChecksFailed when Invalid=True after trigger", func() {
			cv := newBaseCV()
			cv.Spec.DesiredUpdate = &configv1.Update{Version: "4.22.0"}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{
				retrievedUpdatesTrue, invalidTrue,
			}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			buildSpoke(cv, newUpdatedMCP("worker-a"))
			setupWithSpokeReady()
			setWorkerPoolUpgradeDefaults(constants.WorkerPoolUpgradeStrategyOpenShiftDefault)

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"Invalid value")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt).To(BeNil())
			assertMCPPaused("worker-a", false)
		})

		It("should retry worker restoration before reporting a terminal pre-start failure", func() {
			cv := newBaseCV()
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			worker := newUpdatedMCP("worker-a")
			worker.Spec.Paused = true

			setupWithSpokeReady()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus =
				&provisioningv1alpha1.ClusterUpgradeStatus{
					StartVersion: "4.21.0",
					WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
						Strategy:          constants.WorkerPoolUpgradeStrategySerial,
						PauseStateManaged: true,
					},
				}
			setWorkerPoolUpgradeDefaults(constants.WorkerPoolUpgradeStrategySerial)
			spokeClient = fake.NewClientBuilder().WithScheme(scheme).
				WithObjects(cv, worker).
				WithInterceptorFuncs(interceptor.Funcs{
					Patch: func(_ context.Context, _ client.WithWatch, obj client.Object,
						_ client.Patch, _ ...client.PatchOption,
					) error {
						if _, ok := obj.(*mcfgv1.MachineConfigPool); ok {
							return fmt.Errorf("temporary MCP patch failure")
						}
						return nil
					},
				}).Build()
			spokeclient.SetTestSpokeClientCreator(func(
				apiServerURL, token string, caCert []byte, spokeScheme *runtime.Scheme,
			) (client.Client, error) {
				return spokeClient, nil
			})

			_, proceed, err := task.handleClusterVersionUpgrade(
				ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).To(MatchError(ContainSubstring("temporary MCP patch failure")))
			Expect(proceed).To(BeFalse())
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
				WorkerPoolUpgrade.PauseStateManaged).To(BeTrue())
			Expect(meta.FindStatusCondition(task.object.Status.Conditions,
				string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))).To(BeNil())
		})

		It("[EUS] should set PreconditionChecksFailed and unpause workers when the intermediate upgrade is invalid", func() {
			cv := newBaseCV()
			cv.Spec.DesiredUpdate = &configv1.Update{Version: "4.21.0"}
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{
				retrievedUpdatesTrue, invalidTrue,
			}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.21.0"}}
			worker := newUpdatedMCP("worker")
			worker.Spec.Paused = true
			buildSpoke(cv, worker)
			setupWithSpokeReady()
			setEUSStartVersion()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName,
				&utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"Invalid value")
			assertMCPPaused("worker", false)
		})

		It("[EUS] should set PreconditionChecksFailed and keep workers paused when the target upgrade is invalid", func() {
			cv := newBaseCV()
			cv.Spec.DesiredUpdate = &configv1.Update{Version: "4.22.0"}
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.21.0", State: configv1.CompletedUpdate},
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{
				retrievedUpdatesTrue, invalidTrue,
			}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			worker := newUpdatedMCP("worker")
			worker.Spec.Paused = true
			buildSpoke(cv, worker)
			setupWithSpokeReady()
			setEUSStartVersion()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName,
				&utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"Invalid value")
			assertMCPPaused("worker", true)
		})

		It("should set Pending when ReleaseAccepted=False after trigger", func() {
			cv := newBaseCV()
			cv.Spec.DesiredUpdate = &configv1.Update{
				Version: "4.22.0",
				Image:   "quay.io/openshift-release/ocp-release:4.22.0",
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{
				retrievedUpdatesTrue, releaseAcceptedFalse,
			}
			buildSpoke(cv)

			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: []byte(`{"clusterVersion": {"cvSpec": {"desiredUpdate": {"version": "4.22.0", "image": "quay.io/openshift-release/ocp-release:4.22.0"}}}}`),
			}
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Pending),
				"Release verification failed")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
		})

		It("should set Unknown with Failing message when Failing=True after trigger", func() {
			cv := newBaseCV()
			cv.Spec.DesiredUpdate = &configv1.Update{Version: "4.22.0"}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{
				retrievedUpdatesTrue, failingTrue,
			}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			buildSpoke(cv)
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Unknown),
				"multiple errors occurred")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
		})

		It("should set Unknown 'upgrade not started yet' when no Failing condition after trigger", func() {
			cv := newBaseCV()
			cv.Spec.DesiredUpdate = &configv1.Update{Version: "4.22.0"}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			buildSpoke(cv)
			setupWithSpokeReady()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Unknown),
				"upgrade not started yet")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
		})

		It("should time out during pre-start phase", func() {
			cv := newBaseCV()
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			buildSpoke(cv)
			setupWithSpokeReady()

			pastTime := metav1.NewTime(time.Now().Add(-5 * time.Hour))
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{StartedAt: &pastTime}

			result, _, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.TimedOut),
				"Upgrade timed out")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt).ToNot(BeNil())
			assertSpokeResourcesCleaned()
		})

		It("[EUS] should reject a pre-existing paused worker without unpausing it", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			pausedWorkerMCP := newUpdatedMCP("worker")
			pausedWorkerMCP.Spec.Paused = true
			buildSpoke(cv, pausedWorkerMCP)
			setupWithSpokeReady()
			setEUSStartVersion()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName,
				&utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"MachineConfigPools are paused")
			assertMCPPaused("worker", true)
		})

		It("[EUS] should set PreconditionChecksFailed when MCPs not updated", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.21.0"}}
			buildSpoke(cv,
				&mcfgv1.MachineConfigPool{
					ObjectMeta: metav1.ObjectMeta{Name: "worker"},
					Status: mcfgv1.MachineConfigPoolStatus{
						Conditions: []mcfgv1.MachineConfigPoolCondition{
							{Type: mcfgv1.MachineConfigPoolUpdated, Status: corev1.ConditionFalse},
						},
					},
				},
			)
			setupWithSpokeReady()
			setEUSStartVersion()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName,
				&utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"MachineConfigPools not updated")
		})

		It("[EUS] should pause worker MCPs and trigger intermediate version configured in ClusterTemplate", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.21.0"}}
			masterMCP := &mcfgv1.MachineConfigPool{
				ObjectMeta: metav1.ObjectMeta{Name: "master", Generation: 1},
				Status: mcfgv1.MachineConfigPoolStatus{
					ObservedGeneration: 1,
					Conditions: []mcfgv1.MachineConfigPoolCondition{
						{Type: mcfgv1.MachineConfigPoolUpdated, Status: corev1.ConditionTrue},
					},
				},
			}
			buildSpoke(cv, masterMCP, newUpdatedMCP("worker"))
			setupWithSpokeReady()
			setEUSStartVersion()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName,
				&utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				"Upgrade to intermediate version 4.21.0 triggered")
			assertMCPPaused("worker", true)
			assertMCPPaused("master", false)
		})

		It("[EUS] should auto-select intermediateVersion via Cincinnati when intermediateVersion is not configured", func() {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				Expect(r.URL.Query().Get("channel")).To(Equal("eus-4.22"))
				_ = json.NewEncoder(w).Encode(map[string]any{
					"nodes": []map[string]string{
						{"version": "4.20.0"},
						{"version": "4.21.7"},
						{"version": "4.22.0"},
					},
					"edges": [][]int{{0, 1}, {1, 2}},
				})
			}))
			defer srv.Close()

			ct.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{
				Raw: fmt.Appendf(nil,
					`{"clusterVersion":{"cvSpec":{"channel":"eus-4.22","upstream":%q,"desiredUpdate":{"version":"4.22.0"}}}}`,
					srv.URL),
			}
			cv := newBaseCV()
			cv.Spec.Channel = "eus-4.22"
			cv.Spec.Upstream = configv1.URL(srv.URL)
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.21.7"}}
			buildSpoke(cv, newUpdatedMCP("worker"))
			setupWithSpokeReady()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
				StartVersion: "4.20.0",
			}

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				"Upgrade to intermediate version 4.21.7 triggered")
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.IntermediateVersion).
				To(Equal("4.21.7"))
		})

		It("[EUS] intermediate completed should trigger target version", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.21.0", State: configv1.CompletedUpdate},
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			buildSpoke(cv)
			setupWithSpokeReady()
			setEUSStartVersion()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName,
				&utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				"Upgrade to desired version 4.22.0 triggered")
		})

		It("[EUS] should set PreconditionChecksFailed when target not in availableUpdates after intermediate completed", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.21.0", State: configv1.CompletedUpdate},
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			buildSpoke(cv)
			setupWithSpokeReady()
			setEUSStartVersion()

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName,
				&utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"not available for upgrade")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
		})
	})

	Context("Pre-start workerPoolUpgrade", func() {
		It("should set PreconditionChecksFailed when OpenShiftDefault strategy is used for EUS", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			buildSpoke(cv)
			setupWithSpokeReady()
			setEUSStartVersion()
			setWorkerPoolUpgradeDefaults(constants.WorkerPoolUpgradeStrategyOpenShiftDefault)

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"workerPoolUpgrade.strategy OpenShiftDefault is not applicable to EUS")
		})

		It("should set PreconditionChecksFailed when poolsWithControlPlane is used for EUS", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			buildSpoke(cv)
			setupWithSpokeReady()
			setEUSStartVersion()
			setWorkerPoolUpgradeDefaults(constants.WorkerPoolUpgradeStrategyParallel, "worker-canary")

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"workerPoolUpgrade.poolsWithControlPlane is not supported for EUS upgrades")
		})

		It("should restore paused workers when updated parameters are invalid after a transient trigger failure", func() {
			cv := newBaseCV()
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			worker := newUpdatedMCP("worker-a")
			patchAttempts := 0
			spokeClient = fake.NewClientBuilder().WithScheme(scheme).
				WithObjects(cv, worker).
				WithInterceptorFuncs(interceptor.Funcs{
					Patch: func(ctx context.Context, c client.WithWatch, obj client.Object,
						patch client.Patch, opts ...client.PatchOption,
					) error {
						if _, ok := obj.(*configv1.ClusterVersion); ok && patchAttempts == 0 {
							patchAttempts++
							return fmt.Errorf("temporary ClusterVersion patch failure")
						}
						return c.Patch(ctx, obj, patch, opts...)
					},
				}).Build()
			spokeclient.SetTestSpokeClientCreator(func(
				apiServerURL, token string, caCert []byte, spokeScheme *runtime.Scheme,
			) (client.Client, error) {
				return spokeClient, nil
			})
			setupWithSpokeReady()
			setWorkerPoolUpgradeDefaults(constants.WorkerPoolUpgradeStrategySerial)

			_, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).To(MatchError(ContainSubstring("temporary ClusterVersion patch failure")))
			Expect(proceed).To(BeFalse())
			// Verify that the worker MCP has been paused.
			assertMCPPaused("worker-a", true)
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
				WorkerPoolUpgrade.PauseStateManaged).To(BeTrue())

			persistedPR := &provisioningv1alpha1.ProvisioningRequest{}
			Expect(c.Get(ctx, types.NamespacedName{Name: pr.Name}, persistedPR)).To(Succeed())
			Expect(persistedPR.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade.Strategy).
				To(Equal(constants.WorkerPoolUpgradeStrategySerial))

			// Simulate the user updating the ProvisioningRequest before the
			// ClusterVersion upgrade starts. The retry must restore the pools
			// paused by the controller and then report the terminal input error.
			task.object.Spec.TemplateParameters = runtime.RawExtension{
				Raw: []byte(`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"strategy": "Unsupported"}}}}`),
			}

			result, proceed, err := task.handleClusterVersionUpgrade(
				ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())
			assertUpgradeCondition(
				string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"unsupported clusterVersion.workerPoolUpgrade.strategy")
			assertMCPPaused("worker-a", false)
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
				WorkerPoolUpgrade.PauseStateManaged).To(BeFalse())
		})

		It("should reject a pre-existing paused MCP before triggering the upgrade", func() {
			cv := newBaseCV()
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			worker := newUpdatedMCP("worker-a")
			worker.Spec.Paused = true
			buildSpoke(cv, worker)
			setupWithSpokeReady()
			setWorkerPoolUpgradeDefaults(constants.WorkerPoolUpgradeStrategySerial)

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"MachineConfigPools are paused")
			assertMCPPaused("worker-a", true)
		})

		It("should set PreconditionChecksFailed for unknown poolsWithControlPlane names", func() {
			cv := newBaseCV()
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			buildSpoke(cv, newUpdatedMCP("worker-a"))
			setupWithSpokeReady()
			setWorkerPoolUpgradeDefaults(constants.WorkerPoolUpgradeStrategySerial, "missing")

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"unknown MachineConfigPool")
			workerPoolUpgrade := task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade
			Expect(workerPoolUpgrade).ToNot(BeNil())
			Expect(workerPoolUpgrade.Strategy).To(Equal(constants.WorkerPoolUpgradeStrategySerial))
			Expect(workerPoolUpgrade.PoolsWithControlPlane).To(Equal([]string{"missing"}))
		})

		It("should not repeat initial MCP state checks after the ClusterVersion trigger", func() {
			cv := newBaseCV()
			cv.Spec.DesiredUpdate = &configv1.Update{Version: "4.22.0"}
			// Target version is not in the history yet, so handleCVUpgradePreStart is called again.
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
			worker := newUpdatedMCP("worker-a")
			worker.Spec.Paused = true
			buildSpoke(cv, worker)
			setupWithSpokeReady()
			setWorkerPoolUpgradeDefaults(constants.WorkerPoolUpgradeStrategySerial)

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			// It should not fail the MCP state checks.
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))
			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Unknown),
				"upgrade not started yet")
			assertMCPPaused("worker-a", true)
		})

		It("should not pause workers before graph preconditions pass", func() {
			cv := newBaseCV()
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			buildSpoke(cv, newUpdatedMCP("worker-a"))
			setupWithSpokeReady()
			setWorkerPoolUpgradeDefaults(constants.WorkerPoolUpgradeStrategySerial)

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"not available for upgrade")
			assertMCPPaused("worker-a", false)
			workerPoolUpgrade := task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade
			Expect(workerPoolUpgrade).ToNot(BeNil())
			Expect(workerPoolUpgrade.Strategy).To(Equal(constants.WorkerPoolUpgradeStrategySerial))
			Expect(workerPoolUpgrade.PoolsWithControlPlane).To(BeEmpty())
		})

		It("should restore controller-paused workers when a graph precondition fails during a retry", func() {
			cv := newBaseCV()
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
			worker := newUpdatedMCP("worker-a")
			worker.Spec.Paused = true
			buildSpoke(cv, worker)
			setupWithSpokeReady()
			setWorkerPoolUpgradeDefaults(constants.WorkerPoolUpgradeStrategySerial)
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus =
				&provisioningv1alpha1.ClusterUpgradeStatus{
					StartVersion: "4.21.0",
					WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
						Strategy:          constants.WorkerPoolUpgradeStrategySerial,
						PauseStateManaged: true,
					},
				}

			result, proceed, err := task.handleClusterVersionUpgrade(
				ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed),
				"not available for upgrade")
			assertMCPPaused("worker-a", false)
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
				WorkerPoolUpgrade.PauseStateManaged).To(BeFalse())
		})

		DescribeTable("should persist the strategy, keep poolsWithControlPlane unpaused, and pause remaining pools",
			func(strategy string) {
				cv := newBaseCV()
				cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{retrievedUpdatesTrue}
				cv.Status.AvailableUpdates = []configv1.Release{{Version: "4.22.0"}}
				buildSpoke(cv, newUpdatedMCP("worker-canary"), newUpdatedMCP("worker-a"), newUpdatedMCP("worker-b"))
				setupWithSpokeReady()
				setWorkerPoolUpgradeDefaults(strategy, "worker-canary")

				result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
				Expect(err).ToNot(HaveOccurred())
				Expect(proceed).To(BeFalse())
				Expect(result.RequeueAfter).To(BeNumerically(">", 0))

				assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
					"Upgrade to desired version 4.22.0 triggered")
				assertMCPPaused("worker-canary", false)
				assertMCPPaused("worker-a", true)
				assertMCPPaused("worker-b", true)
				workerPoolUpgrade := task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade
				Expect(workerPoolUpgrade.Strategy).To(Equal(strategy))
				Expect(workerPoolUpgrade.PoolsWithControlPlane).To(Equal([]string{"worker-canary"}))

				persistedPR := &provisioningv1alpha1.ProvisioningRequest{}
				Expect(c.Get(ctx, types.NamespacedName{Name: pr.Name}, persistedPR)).To(Succeed())
				persistedWorkerPoolUpgrade := persistedPR.Status.Extensions.ClusterDetails.
					ClusterUpgradeStatus.WorkerPoolUpgrade
				Expect(persistedWorkerPoolUpgrade.Strategy).To(Equal(strategy))
				Expect(persistedWorkerPoolUpgrade.PoolsWithControlPlane).To(
					Equal([]string{"worker-canary"}))
			},
			Entry("with Serial strategy", constants.WorkerPoolUpgradeStrategySerial),
			Entry("with Parallel strategy", constants.WorkerPoolUpgradeStrategyParallel),
		)
	})

	// --- In-Progress (The target version is available in the ClusterVersion's history, not completed) ---

	Context("in-progress", func() {
		It("should set InProgress with Progressing message and reset startAt", func() {
			startedTime := metav1.NewTime(time.Now().Add(-10 * time.Minute))
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.22.0", State: configv1.PartialUpdate, StartedTime: startedTime},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{progressingTrue}
			buildSpoke(cv)
			setupWithSpokeReady()
			now := metav1.Now()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
				StartedAt: &now, StartVersion: "4.21.0",
			}

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				"485 of 904 done")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt.Time).To(
				BeTemporally("~", startedTime.Time, time.Second))
		})

		It("should report Unknown with a stalled message when Progressing=False and no Failing", func() {
			now := metav1.Now()
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.22.0", State: configv1.PartialUpdate, StartedTime: now},
			}
			buildSpoke(cv)
			setupWithSpokeReady()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus =
				&provisioningv1alpha1.ClusterUpgradeStatus{StartedAt: &now}

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Unknown),
				"CVO stalled")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
		})

		It("should report Unknown with the Failing message when Progressing=False and Failing=True", func() {
			now := metav1.Now()
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.22.0", State: configv1.PartialUpdate, StartedTime: now},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{failingTrue}
			buildSpoke(cv)
			setupWithSpokeReady()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{StartedAt: &now}

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Unknown),
				"multiple errors occurred")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
		})

		It("should time out when upgrade exceeds timeout and preserve diagnostics", func() {
			pastTime := metav1.NewTime(time.Now().Add(-5 * time.Hour))
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.22.0", State: configv1.PartialUpdate, StartedTime: pastTime},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{progressingTrue}
			buildSpoke(cv)
			setupWithSpokeReady()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
				StartedAt: &pastTime, StartVersion: "4.21.0",
			}

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.TimedOut),
				"Upgrade timed out")
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt).ToNot(BeNil())
			assertSpokeResourcesCleaned()
		})

		It("[EUS] should report upgrading to intermediate version", func() {
			now := metav1.Now()
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.21.0", State: configv1.PartialUpdate, StartedTime: now},
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{progressingTrue}
			buildSpoke(cv)
			setupWithSpokeReady()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
				StartedAt: &now, StartVersion: "4.20.0",
				IntermediateVersion: "4.21.0",
			}

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				"Upgrading to intermediate version 4.21.0")
		})

		It("[EUS] should time out and leave worker MCPs paused", func() {
			pastTime := metav1.NewTime(time.Now().Add(-9 * time.Hour))
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.21.0", State: configv1.PartialUpdate, StartedTime: pastTime},
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{progressingTrue}
			workerMCP := &mcfgv1.MachineConfigPool{
				ObjectMeta: metav1.ObjectMeta{Name: "worker"},
				Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
			}
			buildSpoke(cv, workerMCP)
			setupWithSpokeReady()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
				StartedAt: &pastTime, StartVersion: "4.20.0",
				IntermediateVersion: "4.21.0",
			}

			result, _, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName,
				&utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(result.RequeueAfter).To(BeZero())

			Expect(task.timeouts.clusterUpgrade).To(Equal(utils.DefaultClusterEUSUpgradeTimeout))
			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.TimedOut),
				"Upgrade timed out")
			assertMCPPaused("worker", true)
		})

		It("[EUS] should use custom timeout over 8h default", func() {
			now := metav1.Now()
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.21.0", State: configv1.PartialUpdate, StartedTime: now},
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			cv.Status.Conditions = []configv1.ClusterOperatorStatusCondition{progressingTrue}
			buildSpoke(cv)
			setupWithSpokeReady()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
				StartedAt: &now, StartVersion: "4.20.0",
				IntermediateVersion: "4.21.0",
			}

			_, _, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName,
				&utils.UpgradeConfig{Timeout: 2 * time.Hour})
			Expect(err).ToNot(HaveOccurred())
			Expect(task.timeouts.clusterUpgrade).To(Equal(2 * time.Hour))
		})
	})

	// --- Completed ---

	Context("completed", func() {
		DescribeTable("should persist completion before cleaning up spoke access", func(transient bool) {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{{Version: "4.22.0", State: configv1.CompletedUpdate}}
			buildSpoke(cv)
			setupWithSpokeReady()
			now := metav1.Now()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
				StartedAt: &now,
				WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
					Strategy: constants.WorkerPoolUpgradeStrategyOpenShiftDefault,
				},
			}
			workDeleteAttempts := 0
			task.client = interceptor.NewClient(c.(client.WithWatch), interceptor.Funcs{
				Delete: func(ctx context.Context, underlying client.WithWatch, obj client.Object, opts ...client.DeleteOption) error {
					if _, ok := obj.(*workv1.ManifestWork); ok {
						workDeleteAttempts++
						persisted := &provisioningv1alpha1.ProvisioningRequest{}
						Expect(c.Get(ctx, client.ObjectKeyFromObject(pr), persisted)).To(Succeed())
						Expect(utils.IsClusterUpgradeCompleted(persisted)).To(BeTrue())
						Expect(lastUpgradedVersionOf(persisted)).To(Equal("4.22.0"))
						if transient && workDeleteAttempts == 1 {
							return k8serrors.NewServiceUnavailable("temporary spoke cleanup failure")
						}
						if !transient {
							return fmt.Errorf("permanent spoke cleanup failure")
						}
					}
					return underlying.Delete(ctx, obj, opts...)
				},
			})

			_, _, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			if transient {
				Expect(err).ToNot(HaveOccurred())
				Expect(workDeleteAttempts).To(Equal(2))
				assertSpokeResourcesCleaned()
			} else {
				Expect(err).To(MatchError(ContainSubstring("permanent spoke cleanup failure")))
				Expect(workDeleteAttempts).To(Equal(1))
				Expect(c.Get(ctx, types.NamespacedName{Name: "test-pr-upgrade-rbac", Namespace: clusterName}, &workv1.ManifestWork{})).To(Succeed())
			}
			persisted := &provisioningv1alpha1.ProvisioningRequest{}
			Expect(c.Get(ctx, client.ObjectKeyFromObject(pr), persisted)).To(Succeed())
			Expect(utils.IsClusterUpgradeCompleted(persisted)).To(BeTrue())
		},
			Entry("retries a transient failure after partially deleting resources", true),
			Entry("returns a permanent failure without retrying", false),
		)

		It("should set Completed, cleanup, proceed=true, and clear upgrade status", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.22.0", State: configv1.CompletedUpdate},
			}
			buildSpoke(cv)
			setupWithSpokeReady()
			now := metav1.Now()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
				StartedAt: &now,
				WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
					Strategy: constants.WorkerPoolUpgradeStrategyOpenShiftDefault,
				},
			}

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeTrue())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Completed),
				"Upgrade to version 4.22.0 completed")
			assertUpgradeStatusCleared()
			assertSpokeResourcesCleaned()
		})

		It("should not record the upgraded version when the openshiftVersion label already reports it", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.22.0", State: configv1.CompletedUpdate},
			}
			buildSpoke(cv)
			setupWithSpokeReady()
			// The label reached the target while the worker pools were still rolling out, so no
			// later label change would clear a record written now.
			mc := &clusterv1.ManagedCluster{}
			Expect(c.Get(ctx, types.NamespacedName{Name: clusterName}, mc)).To(Succeed())
			mc.Labels["openshiftVersion"] = "4.22.0"
			Expect(c.Update(ctx, mc)).To(Succeed())
			now := metav1.Now()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
				StartedAt: &now,
				WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
					Strategy: constants.WorkerPoolUpgradeStrategyOpenShiftDefault,
				},
			}

			_, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeTrue())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Completed),
				"Upgrade to version 4.22.0 completed")
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).To(BeNil())
			persisted := &provisioningv1alpha1.ProvisioningRequest{}
			Expect(c.Get(ctx, types.NamespacedName{Name: pr.Name}, persisted)).To(Succeed())
			Expect(persisted.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).To(BeNil())
		})

		It("[EUS] should wait for MCPs and complete after they finish updating", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.22.0", State: configv1.CompletedUpdate},
				{Version: "4.21.0", State: configv1.CompletedUpdate},
				{Version: "4.20.0", State: configv1.CompletedUpdate},
			}
			workerMCP := &mcfgv1.MachineConfigPool{
				ObjectMeta: metav1.ObjectMeta{Name: "worker"},
				Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
			}
			buildSpoke(cv, workerMCP)
			setupWithSpokeReady()
			now := metav1.Now()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{
				StartedAt: &now, StartVersion: "4.20.0",
				IntermediateVersion: "4.21.0",
				WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
					Strategy: constants.WorkerPoolUpgradeStrategyParallel,
				},
			}

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName,
				&utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				"Parallel worker-pool rollout: waiting for pools [worker] to finish updating")
			assertMCPPaused("worker", false)

			markMCPUpdated("worker")
			result, proceed, err = task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeTrue())
			Expect(result.RequeueAfter).To(BeZero())

			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Completed),
				"Upgrade to version 4.22.0 completed")
			assertUpgradeStatusCleared()
			assertSpokeResourcesCleaned()
		})

		DescribeTable("should reconcile multiple worker pools and complete the upgrade",
			func(strategy string, firstWaitingFor string, workerBInitiallyPaused bool) {
				cv := newBaseCV()
				cv.Status.History = []configv1.UpdateHistory{
					{Version: "4.22.0", State: configv1.CompletedUpdate},
				}
				workerA := &mcfgv1.MachineConfigPool{
					ObjectMeta: metav1.ObjectMeta{Name: "worker-a"},
					Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
				}
				workerB := &mcfgv1.MachineConfigPool{
					ObjectMeta: metav1.ObjectMeta{Name: "worker-b"},
					Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
				}
				buildSpoke(cv, workerB, workerA)
				setupWithSpokeReady()
				now := metav1.Now()
				task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus =
					&provisioningv1alpha1.ClusterUpgradeStatus{
						StartedAt:    &now,
						StartVersion: "4.21.0",
						WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
							Strategy: strategy,
						},
					}

				result, proceed, err := task.handleClusterVersionUpgrade(
					ctx, ct, clusterName, &utils.UpgradeConfig{})
				Expect(err).ToNot(HaveOccurred())
				Expect(proceed).To(BeFalse())
				Expect(result.RequeueAfter).To(BeNumerically(">", 0))
				assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
					firstWaitingFor)
				assertMCPPaused("worker-a", false)
				assertMCPPaused("worker-b", workerBInitiallyPaused)

				markMCPUpdated("worker-a")
				result, proceed, err = task.handleClusterVersionUpgrade(
					ctx, ct, clusterName, &utils.UpgradeConfig{})
				Expect(err).ToNot(HaveOccurred())
				Expect(proceed).To(BeFalse())
				Expect(result.RequeueAfter).To(BeNumerically(">", 0))
				assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
					strategy+" worker-pool rollout: updated pools [worker-a]; "+
						"waiting for pools [worker-b] to finish updating")
				assertMCPPaused("worker-b", false)

				markMCPUpdated("worker-b")
				result, proceed, err = task.handleClusterVersionUpgrade(
					ctx, ct, clusterName, &utils.UpgradeConfig{})
				Expect(err).ToNot(HaveOccurred())
				Expect(proceed).To(BeTrue())
				Expect(result.RequeueAfter).To(BeZero())
				assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Completed),
					"Upgrade to version 4.22.0 completed")
				assertUpgradeStatusCleared()
				assertSpokeResourcesCleaned()
			},
			Entry("with Serial strategy", constants.WorkerPoolUpgradeStrategySerial,
				"Serial worker-pool rollout: waiting for pools [worker-a] to finish updating", true),
			Entry("with Parallel strategy", constants.WorkerPoolUpgradeStrategyParallel,
				"Parallel worker-pool rollout: waiting for pools [worker-a, worker-b] to finish updating", false),
		)

		It("should wait for Custom stage authorization before completing the upgrade", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.22.0", State: configv1.CompletedUpdate},
			}
			workerA := &mcfgv1.MachineConfigPool{
				ObjectMeta: metav1.ObjectMeta{Name: "worker-a", Generation: 1},
				Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
			}
			workerB := &mcfgv1.MachineConfigPool{
				ObjectMeta: metav1.ObjectMeta{Name: "worker-b", Generation: 1},
				Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
			}
			buildSpoke(cv, workerA, workerB)
			setupWithSpokeReady()
			now := metav1.Now()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus =
				&provisioningv1alpha1.ClusterUpgradeStatus{
					StartedAt: &now, StartVersion: "4.21.0",
					WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
						Strategy: constants.WorkerPoolUpgradeStrategyCustom,
						Stages: []provisioningv1alpha1.WorkerPoolUpgradeStage{
							{Name: "canary", Pools: []string{"worker-a"},
								State: provisioningv1alpha1.WorkerPoolUpgradeStageStateAwaitingAuthorization},
							{Name: "rest", Pools: []string{"worker-b"},
								State: provisioningv1alpha1.WorkerPoolUpgradeStageStateAwaitingAuthorization},
						},
					},
				}

			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(Equal(15 * time.Minute))
			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.AwaitingStageAuthorization),
				`ClusterVersion upgrade completed. Custom worker-pool rollout: awaiting authorization for stage "canary" `+
					`(pools [worker-a]). Set clusterVersion.workerPoolUpgrade.upgradeThrough to "canary" or a later stage to continue`)
			assertMCPPaused("worker-a", true)
			assertMCPPaused("worker-b", true)

			task.object.Spec.TemplateParameters.Raw = []byte(
				`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "canary"}}}}`)
			Expect(c.Update(ctx, task.object)).To(Succeed())
			result, proceed, err = task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(Equal(time.Minute))
			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				`ClusterVersion upgrade completed. Custom worker-pool rollout: stage "canary" in progress; `+
					`waiting for pools [worker-a] to finish updating`)
			assertMCPPaused("worker-a", false)
			assertMCPPaused("worker-b", true)

			markMCPUpdated("worker-a")
			result, proceed, err = task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(Equal(15 * time.Minute))
			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.AwaitingStageAuthorization),
				`ClusterVersion upgrade completed. Custom worker-pool rollout: stage "canary" completed; `+
					`awaiting authorization for stage "rest" (pools [worker-b]). `+
					`Set clusterVersion.workerPoolUpgrade.upgradeThrough to "rest" to continue`)
			assertMCPPaused("worker-b", true)

			task.object.Spec.TemplateParameters.Raw = []byte(
				`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "rest"}}}}`)
			Expect(c.Update(ctx, task.object)).To(Succeed())
			result, proceed, err = task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))
			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				`ClusterVersion upgrade completed. Custom worker-pool rollout: stage "rest" in progress; `+
					`updated pools [worker-a]; waiting for pools [worker-b] to finish updating`)
			assertMCPPaused("worker-b", false)

			markMCPUpdated("worker-b")
			result, proceed, err = task.handleClusterVersionUpgrade(ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeTrue())
			Expect(result.RequeueAfter).To(BeZero())
			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.Completed),
				"Upgrade to version 4.22.0 completed")
			assertUpgradeStatusCleared()
			assertSpokeResourcesCleaned()
		})

		It("should exclude Custom authorization waits but time out an active stage", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.22.0", State: configv1.CompletedUpdate},
			}
			workerA := &mcfgv1.MachineConfigPool{
				ObjectMeta: metav1.ObjectMeta{Name: "worker-a", Generation: 1},
				Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
			}
			workerB := &mcfgv1.MachineConfigPool{
				ObjectMeta: metav1.ObjectMeta{Name: "worker-b", Generation: 1},
				Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
			}
			buildSpoke(cv, workerA, workerB)
			setupWithSpokeReady()
			startedAt := metav1.NewTime(time.Now().Add(-10 * time.Minute))
			suspendedAt := metav1.NewTime(time.Now().Add(-8 * time.Minute))
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus =
				&provisioningv1alpha1.ClusterUpgradeStatus{
					StartedAt: &startedAt, StartVersion: "4.21.0", TimeoutSuspendedAt: &suspendedAt,
					WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
						Strategy: constants.WorkerPoolUpgradeStrategyCustom,
						Stages: []provisioningv1alpha1.WorkerPoolUpgradeStage{
							{Name: "canary", Pools: []string{"worker-a"},
								State: provisioningv1alpha1.WorkerPoolUpgradeStageStateAwaitingAuthorization},
							{Name: "rest", Pools: []string{"worker-b"},
								State: provisioningv1alpha1.WorkerPoolUpgradeStageStateAwaitingAuthorization},
						},
					},
				}
			upgradeCfg := &utils.UpgradeConfig{Timeout: 5 * time.Minute}

			// Ten minutes have elapsed, but only two count toward the timeout.
			result, proceed, err := task.handleClusterVersionUpgrade(ctx, ct, clusterName, upgradeCfg)
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))
			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.AwaitingStageAuthorization),
				`ClusterVersion upgrade completed. Custom worker-pool rollout: awaiting authorization for stage "canary" `+
					`(pools [worker-a]). Set clusterVersion.workerPoolUpgrade.upgradeThrough to "canary" or a later stage to continue`)

			task.object.Spec.TemplateParameters.Raw = []byte(
				`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "canary"}}}}`)
			Expect(c.Update(ctx, task.object)).To(Succeed())
			result, proceed, err = task.handleClusterVersionUpgrade(ctx, ct, clusterName, upgradeCfg)
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))
			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.InProgress),
				`ClusterVersion upgrade completed. Custom worker-pool rollout: stage "canary" in progress; `+
					`waiting for pools [worker-a] to finish updating`)
			upgradeStatus := task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus
			Expect(upgradeStatus.TimeoutSuspendedAt).To(BeNil())
			Expect(upgradeStatus.AccumulatedSuspendedDuration.Duration).To(BeNumerically(">", 8*time.Minute))
			assertMCPPaused("worker-a", false)
			assertMCPPaused("worker-b", true)

			// Simulate further active time without sleeping; the earlier wait remains excluded.
			timedOutStart := metav1.NewTime(time.Now().Add(-15 * time.Minute))
			upgradeStatus.StartedAt = &timedOutStart
			result, proceed, err = task.handleClusterVersionUpgrade(ctx, ct, clusterName, upgradeCfg)
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())
			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.TimedOut), "Upgrade timed out")
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).ToNot(BeNil())
			assertMCPPaused("worker-b", true)
			assertSpokeResourcesCleaned()
		})

		It("should time out a Serial rollout without unpausing later worker pools", func() {
			cv := newBaseCV()
			cv.Status.History = []configv1.UpdateHistory{
				{Version: "4.22.0", State: configv1.CompletedUpdate},
			}
			workerC := &mcfgv1.MachineConfigPool{
				ObjectMeta: metav1.ObjectMeta{Name: "worker-c"},
			}
			workerD := &mcfgv1.MachineConfigPool{
				ObjectMeta: metav1.ObjectMeta{Name: "worker-d"},
				Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
			}
			buildSpoke(cv, workerD, newUpdatedMCP("worker-b"), workerC, newUpdatedMCP("worker-a"))
			setupWithSpokeReady()
			pastTime := metav1.NewTime(time.Now().Add(-utils.DefaultClusterUpgradeTimeout - time.Minute))
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus =
				&provisioningv1alpha1.ClusterUpgradeStatus{
					StartedAt:    &pastTime,
					StartVersion: "4.21.0",
					WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
						Strategy: constants.WorkerPoolUpgradeStrategySerial,
					},
				}

			result, proceed, err := task.handleClusterVersionUpgrade(
				ctx, ct, clusterName, &utils.UpgradeConfig{})
			Expect(err).ToNot(HaveOccurred())
			Expect(proceed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeZero())
			assertUpgradeCondition(string(provisioningv1alpha1.CRconditionReasons.TimedOut),
				"Upgrade timed out")
			assertMCPPaused("worker-a", false)
			assertMCPPaused("worker-b", false)
			assertMCPPaused("worker-c", false)
			assertMCPPaused("worker-d", true)
			upgradeStatus := task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus
			Expect(upgradeStatus).ToNot(BeNil())
			Expect(upgradeStatus.StartedAt).ToNot(BeNil())
			Expect(upgradeStatus.WorkerPoolUpgrade.Strategy).To(
				Equal(constants.WorkerPoolUpgradeStrategySerial))
			assertSpokeResourcesCleaned()
		})
	})
})

var _ = Describe("reconcileWorkerPoolRollout", func() {
	var (
		ctx             context.Context
		task            *provisioningRequestReconcilerTask
		spokeClient     client.Client
		clusterTemplate *provisioningv1alpha1.ClusterTemplate
	)

	newWorkerMCP := func(name string, paused, updated bool) *mcfgv1.MachineConfigPool {
		updatedStatus := corev1.ConditionFalse
		if updated {
			updatedStatus = corev1.ConditionTrue
		}
		return &mcfgv1.MachineConfigPool{
			ObjectMeta: metav1.ObjectMeta{Name: name, Generation: 1},
			Spec:       mcfgv1.MachineConfigPoolSpec{Paused: paused},
			Status: mcfgv1.MachineConfigPoolStatus{
				ObservedGeneration: 1,
				Conditions: []mcfgv1.MachineConfigPoolCondition{
					{Type: mcfgv1.MachineConfigPoolUpdated, Status: updatedStatus},
				},
			},
		}
	}

	BeforeEach(func() {
		ctx = context.Background()
		clusterTemplate = &provisioningv1alpha1.ClusterTemplate{}
		pr := &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "test-pr"},
			Status: provisioningv1alpha1.ProvisioningRequestStatus{
				Extensions: provisioningv1alpha1.Extensions{
					ClusterDetails: &provisioningv1alpha1.ClusterDetails{
						ClusterUpgradeStatus: &provisioningv1alpha1.ClusterUpgradeStatus{},
					},
				},
			},
		}
		hubClient := fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(pr).
			WithStatusSubresource(pr).
			Build()
		task = &provisioningRequestReconcilerTask{
			client: hubClient,
			object: pr,
			logger: slog.New(slog.DiscardHandler),
		}
	})

	buildSpoke := func(mcps ...*mcfgv1.MachineConfigPool) {
		objects := make([]client.Object, 0, len(mcps))
		for _, mcp := range mcps {
			objects = append(objects, mcp)
		}
		spokeClient = fake.NewClientBuilder().WithScheme(scheme).WithObjects(objects...).Build()
	}

	setWorkerPoolUpgrade := func(strategy string, poolsWithControlPlane ...string) {
		task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade =
			&provisioningv1alpha1.WorkerPoolUpgradeStatus{
				Strategy:              strategy,
				PoolsWithControlPlane: poolsWithControlPlane,
			}
	}

	assertMCPPaused := func(name string, expected bool) {
		mcp := &mcfgv1.MachineConfigPool{}
		ExpectWithOffset(1, spokeClient.Get(ctx, types.NamespacedName{Name: name}, mcp)).To(Succeed())
		ExpectWithOffset(1, mcp.Spec.Paused).To(Equal(expected))
	}

	assertWaitingFor := func(updatedPools, waitingPools, phase string) {
		condition := meta.FindStatusCondition(task.object.Status.Conditions,
			string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))
		ExpectWithOffset(1, condition).ToNot(BeNil())
		ExpectWithOffset(1, condition.Reason).To(
			Equal(string(provisioningv1alpha1.CRconditionReasons.InProgress)))
		strategy := task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade.Strategy
		expected := fmt.Sprintf("ClusterVersion upgrade completed. %s worker-pool rollout:", strategy)
		if phase != "" {
			expected += " " + phase + ";"
		}
		if updatedPools != "" {
			expected += fmt.Sprintf(" updated pools [%s];", updatedPools)
		}
		expected += fmt.Sprintf(" waiting for pools [%s] to finish updating", waitingPools)
		ExpectWithOffset(1, condition.Message).To(Equal(expected))
	}

	markUpdated := func(name string) {
		mcp := &mcfgv1.MachineConfigPool{}
		ExpectWithOffset(1, spokeClient.Get(ctx, types.NamespacedName{Name: name}, mcp)).To(Succeed())
		mcp.Status.Conditions = []mcfgv1.MachineConfigPoolCondition{
			{Type: mcfgv1.MachineConfigPoolUpdated, Status: corev1.ConditionTrue},
		}
		mcp.Status.ObservedGeneration = mcp.Generation
		ExpectWithOffset(1, spokeClient.Update(ctx, mcp)).To(Succeed())
	}

	It("should return an error when the persisted worker pool configuration is missing", func() {
		buildSpoke()

		_, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).To(MatchError(ContainSubstring("workerPoolUpgrade status is missing")))
		Expect(completed).To(BeFalse())
	})

	It("should reject an unsupported persisted worker pool strategy", func() {
		buildSpoke()
		setWorkerPoolUpgrade("unsupported")

		_, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).To(MatchError(ContainSubstring(`unsupported workerPoolUpgrade strategy "unsupported"`)))
		Expect(completed).To(BeFalse())
	})

	It("should complete immediately for OpenShiftDefault", func() {
		buildSpoke()
		setWorkerPoolUpgrade(constants.WorkerPoolUpgradeStrategyOpenShiftDefault)

		result, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeTrue())
		Expect(result.RequeueAfter).To(BeZero())
	})

	DescribeTable("should start the expected first worker pool wave",
		func(strategy string, poolsWithControlPlane []string, workerBPaused bool, waitingFor string) {
			mcps := []*mcfgv1.MachineConfigPool{
				newWorkerMCP("worker-b", true, false),
				newWorkerMCP("worker-a", true, false),
			}
			for _, pool := range poolsWithControlPlane {
				mcps = append(mcps, newWorkerMCP(pool, false, true))
			}
			buildSpoke(mcps...)
			setWorkerPoolUpgrade(strategy, poolsWithControlPlane...)

			result, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
			Expect(err).ToNot(HaveOccurred())
			Expect(completed).To(BeFalse())
			Expect(result.RequeueAfter).To(BeNumerically(">", 0))
			assertMCPPaused("worker-a", false)
			assertMCPPaused("worker-b", workerBPaused)
			for _, pool := range poolsWithControlPlane {
				assertMCPPaused(pool, false)
			}
			assertWaitingFor(strings.Join(poolsWithControlPlane, ", "), waitingFor, "")
		},
		Entry("for Serial without poolsWithControlPlane",
			constants.WorkerPoolUpgradeStrategySerial, nil, true, "worker-a"),
		Entry("for Serial with poolsWithControlPlane",
			constants.WorkerPoolUpgradeStrategySerial, []string{"worker-canary"}, true, "worker-a"),
		Entry("for Parallel without poolsWithControlPlane",
			constants.WorkerPoolUpgradeStrategyParallel, nil, false, "worker-a, worker-b"),
		Entry("for Parallel with poolsWithControlPlane",
			constants.WorkerPoolUpgradeStrategyParallel, []string{"worker-canary"}, false,
			"worker-a, worker-b"),
	)

	It("should wait for every pool upgrading with the control plane before starting a worker wave", func() {
		buildSpoke(
			newWorkerMCP("worker-canary-a", false, false),
			newWorkerMCP("worker-canary-b", false, false),
			newWorkerMCP("worker-a", true, false),
		)
		setWorkerPoolUpgrade(constants.WorkerPoolUpgradeStrategyParallel,
			"worker-canary-b", "worker-canary-a")

		result, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		assertMCPPaused("worker-a", true)
		assertWaitingFor("", "worker-canary-b, worker-canary-a", "pools upgrading with the control plane")

		markUpdated("worker-canary-b")
		result, completed, err = task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		assertMCPPaused("worker-a", true)
		assertWaitingFor("worker-canary-b", "worker-canary-a", "pools upgrading with the control plane")
	})

	It("should wait for MCO to observe the current generation before advancing a Serial rollout", func() {
		workerA := newWorkerMCP("worker-a", false, true)
		workerA.Generation = 2
		workerA.Status.ObservedGeneration = 1
		buildSpoke(
			workerA,
			newWorkerMCP("worker-b", true, false),
		)
		setWorkerPoolUpgrade(constants.WorkerPoolUpgradeStrategySerial)

		result, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		assertMCPPaused("worker-a", false)
		assertMCPPaused("worker-b", true)
		assertWaitingFor("", "worker-a", "")
	})

	It("should not report a newly unpaused pool as updated from its previous generation", func() {
		buildSpoke(
			newWorkerMCP("worker-a", true, true),
			newWorkerMCP("worker-b", false, false),
		)
		setWorkerPoolUpgrade(constants.WorkerPoolUpgradeStrategyParallel)

		result, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		assertWaitingFor("", "worker-a, worker-b", "")
		assertMCPPaused("worker-a", false)
	})

	It("should advance Serial worker pools alphabetically and complete after every pool is updated", func() {
		buildSpoke(
			newWorkerMCP("worker-b", true, false),
			newWorkerMCP("worker-a", true, false),
		)
		setWorkerPoolUpgrade(constants.WorkerPoolUpgradeStrategySerial)

		result, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		assertMCPPaused("worker-a", false)
		assertMCPPaused("worker-b", true)
		assertWaitingFor("", "worker-a", "")

		markUpdated("worker-a")
		result, completed, err = task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		assertMCPPaused("worker-b", false)
		assertWaitingFor("worker-a", "worker-b", "")

		markUpdated("worker-b")
		result, completed, err = task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeTrue())
		Expect(result.RequeueAfter).To(BeZero())
	})

	It("should reassert an active Custom stage's state without resetting its start time", func() {
		buildSpoke(newWorkerMCP("worker-a", false, false))
		startedAt := metav1.NewTime(time.Now().Add(-time.Minute))
		stage := provisioningv1alpha1.WorkerPoolUpgradeStage{
			Name: "canary", Pools: []string{"worker-a"},
			State:     provisioningv1alpha1.WorkerPoolUpgradeStageStatePending,
			StartedAt: &startedAt,
		}
		task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade =
			&provisioningv1alpha1.WorkerPoolUpgradeStatus{
				Strategy:       constants.WorkerPoolUpgradeStrategyCustom,
				UpgradeThrough: "canary",
				Stages:         []provisioningv1alpha1.WorkerPoolUpgradeStage{stage},
			}
		task.object.Spec.TemplateParameters.Raw = []byte(
			`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "canary"}}}}`)

		result, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		actual := task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade.Stages[0]
		Expect(actual.StartedAt.Time.Unix()).To(Equal(startedAt.Time.Unix()))
		Expect(actual.State).To(Equal(provisioningv1alpha1.WorkerPoolUpgradeStageStateInProgress))
	})

	It("should automatically complete all Custom stages when the last stage is authorized", func() {
		buildSpoke(
			newWorkerMCP("worker-a", true, false),
			newWorkerMCP("worker-b", true, false),
		)
		workerPoolUpgrade := &provisioningv1alpha1.WorkerPoolUpgradeStatus{
			Strategy:       constants.WorkerPoolUpgradeStrategyCustom,
			UpgradeThrough: "rest",
			Stages: []provisioningv1alpha1.WorkerPoolUpgradeStage{
				{Name: "canary", Pools: []string{"worker-a"},
					State: provisioningv1alpha1.WorkerPoolUpgradeStageStatePending},
				{Name: "rest", Pools: []string{"worker-b"},
					State: provisioningv1alpha1.WorkerPoolUpgradeStageStatePending},
			},
		}
		task.object.Spec.TemplateParameters.Raw = []byte(
			`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "rest"}}}}`)
		Expect(task.client.Update(ctx, task.object)).To(Succeed())
		task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade = workerPoolUpgrade

		result, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		assertMCPPaused("worker-a", false)
		assertMCPPaused("worker-b", true)
		assertWaitingFor("", "worker-a", `stage "canary" in progress`)

		markUpdated("worker-a")
		result, completed, err = task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		assertMCPPaused("worker-b", false)
		workerPoolUpgrade = task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade
		Expect(workerPoolUpgrade.Stages[0].State).To(Equal(
			provisioningv1alpha1.WorkerPoolUpgradeStageStateCompleted))
		Expect(workerPoolUpgrade.Stages[0].CompletedAt).ToNot(BeNil())
		Expect(workerPoolUpgrade.Stages[1].State).To(Equal(
			provisioningv1alpha1.WorkerPoolUpgradeStageStateInProgress))
		assertWaitingFor("worker-a", "worker-b", `stage "rest" in progress`)

		// The PR already authorizes the last stage, so no further authorization is needed.
		markUpdated("worker-b")
		result, completed, err = task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeTrue())
		Expect(result.RequeueAfter).To(BeZero())
		workerPoolUpgrade = task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade
		Expect(workerPoolUpgrade.Stages[1].State).To(Equal(
			provisioningv1alpha1.WorkerPoolUpgradeStageStateCompleted))
		Expect(workerPoolUpgrade.Stages[1].CompletedAt).ToNot(BeNil())
	})

	It("should authorize Custom stages in order and resume the timeout between stages", func() {
		buildSpoke(
			newWorkerMCP("worker-with-control-plane", false, true),
			newWorkerMCP("worker-a", true, false),
			newWorkerMCP("worker-b", true, false),
			newWorkerMCP("worker-c", true, false),
		)
		now := metav1.Now()
		upgradeStatus := task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus
		upgradeStatus.StartedAt = &now
		workerPoolUpgrade := &provisioningv1alpha1.WorkerPoolUpgradeStatus{
			Strategy:              constants.WorkerPoolUpgradeStrategyCustom,
			PoolsWithControlPlane: []string{"worker-with-control-plane"},
			Stages: []provisioningv1alpha1.WorkerPoolUpgradeStage{
				{Name: "canary", Pools: []string{"worker-a", "worker-b"},
					State: provisioningv1alpha1.WorkerPoolUpgradeStageStateAwaitingAuthorization},
				{Name: "rest", Pools: []string{"worker-c"},
					State: provisioningv1alpha1.WorkerPoolUpgradeStageStateAwaitingAuthorization},
			},
		}
		upgradeStatus.WorkerPoolUpgrade = workerPoolUpgrade

		// Without a PR cursor, no worker stage starts and the active timeout is suspended.
		result, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		assertMCPPaused("worker-with-control-plane", false)
		assertMCPPaused("worker-a", true)
		assertMCPPaused("worker-b", true)
		assertMCPPaused("worker-c", true)
		condition := meta.FindStatusCondition(task.object.Status.Conditions,
			string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))
		Expect(condition).ToNot(BeNil())
		Expect(condition.Reason).To(Equal(
			string(provisioningv1alpha1.CRconditionReasons.AwaitingStageAuthorization)))
		Expect(condition.Message).To(Equal(
			`ClusterVersion upgrade completed. Custom worker-pool rollout: awaiting authorization for stage "canary" ` +
				`(pools [worker-a, worker-b]). Set clusterVersion.workerPoolUpgrade.upgradeThrough to "canary" or a later stage to continue`))
		upgradeStatus = task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus
		workerPoolUpgrade = upgradeStatus.WorkerPoolUpgrade
		Expect(workerPoolUpgrade.Stages[0].State).To(Equal(
			provisioningv1alpha1.WorkerPoolUpgradeStageStateAwaitingAuthorization))
		Expect(upgradeStatus.StartedAt).ToNot(BeNil())
		Expect(upgradeStatus.TimeoutSuspendedAt).ToNot(BeNil())

		// Authorize the canary via the PR; the user wait must not consume the active timeout.
		task.object.Spec.TemplateParameters.Raw = []byte(
			`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "canary"}}}}`)
		Expect(task.client.Update(ctx, task.object)).To(Succeed())
		upgradeStatus = task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus
		suspendedAt := metav1.NewTime(time.Now().Add(-10 * time.Minute))
		upgradeStatus.TimeoutSuspendedAt = &suspendedAt

		result, completed, err = task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		upgradeStatus = task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus
		workerPoolUpgrade = upgradeStatus.WorkerPoolUpgrade
		Expect(workerPoolUpgrade.UpgradeThrough).To(Equal("canary"))
		persisted := &provisioningv1alpha1.ProvisioningRequest{}
		Expect(task.client.Get(ctx, types.NamespacedName{Name: task.object.Name}, persisted)).To(Succeed())
		Expect(persisted.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
			WorkerPoolUpgrade.Stages[0].State).To(Equal(
			provisioningv1alpha1.WorkerPoolUpgradeStageStateInProgress))
		Expect(upgradeStatus.TimeoutSuspendedAt).To(BeNil())
		Expect(upgradeStatus.AccumulatedSuspendedDuration.Duration).To(BeNumerically(">", 9*time.Minute))
		assertMCPPaused("worker-a", false)
		assertMCPPaused("worker-b", false)
		assertMCPPaused("worker-c", true)
		condition = meta.FindStatusCondition(task.object.Status.Conditions,
			string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))
		Expect(condition).ToNot(BeNil())
		Expect(condition.Reason).To(Equal(string(provisioningv1alpha1.CRconditionReasons.InProgress)))
		Expect(condition.Message).To(ContainSubstring(
			"Custom worker-pool rollout: stage \"canary\" in progress; updated pools [worker-with-control-plane]; " +
				"waiting for pools [worker-a, worker-b] to finish updating"))

		markUpdated("worker-a")
		result, completed, err = task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		condition = meta.FindStatusCondition(task.object.Status.Conditions,
			string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))
		Expect(condition.Message).To(ContainSubstring(
			"stage \"canary\" in progress; updated pools [worker-with-control-plane, worker-a]; " +
				"waiting for pools [worker-b] to finish updating"))

		markUpdated("worker-b")
		result, completed, err = task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		assertMCPPaused("worker-c", true)
		upgradeStatus = task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus
		workerPoolUpgrade = upgradeStatus.WorkerPoolUpgrade
		Expect(workerPoolUpgrade.Stages[0].State).To(Equal(
			provisioningv1alpha1.WorkerPoolUpgradeStageStateCompleted))
		Expect(workerPoolUpgrade.Stages[0].StartedAt).ToNot(BeNil())
		Expect(workerPoolUpgrade.Stages[0].CompletedAt).ToNot(BeNil())
		condition = meta.FindStatusCondition(task.object.Status.Conditions,
			string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))
		Expect(condition.Reason).To(Equal(
			string(provisioningv1alpha1.CRconditionReasons.AwaitingStageAuthorization)))
		Expect(condition.Message).To(Equal(
			`ClusterVersion upgrade completed. Custom worker-pool rollout: stage "canary" completed; ` +
				`awaiting authorization for stage "rest" (pools [worker-c]). ` +
				`Set clusterVersion.workerPoolUpgrade.upgradeThrough to "rest" to continue`))
		Expect(upgradeStatus.TimeoutSuspendedAt).ToNot(BeNil())

		task.object.Spec.TemplateParameters.Raw = []byte(
			`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "rest"}}}}`)
		Expect(task.client.Update(ctx, task.object)).To(Succeed())
		result, completed, err = task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		assertMCPPaused("worker-a", false)
		assertMCPPaused("worker-b", false)
		assertMCPPaused("worker-c", false)
		upgradeStatus = task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus
		Expect(upgradeStatus.TimeoutSuspendedAt).To(BeNil())
		Expect(upgradeStatus.AccumulatedSuspendedDuration.Duration).To(BeNumerically(">", 9*time.Minute))
		condition = meta.FindStatusCondition(task.object.Status.Conditions,
			string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))
		Expect(condition.Message).To(ContainSubstring(
			"Custom worker-pool rollout: stage \"rest\" in progress; " +
				"updated pools [worker-with-control-plane, worker-a, worker-b]; " +
				"waiting for pools [worker-c] to finish updating"))

		markUpdated("worker-c")
		result, completed, err = task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeTrue())
		Expect(result.RequeueAfter).To(BeZero())
		workerPoolUpgrade = task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.WorkerPoolUpgrade
		Expect(workerPoolUpgrade.Stages[1].State).To(Equal(
			provisioningv1alpha1.WorkerPoolUpgradeStageStateCompleted))
	})
})

var _ = Describe("refreshCustomStageAuthorization", func() {
	var (
		ctx             context.Context
		task            *provisioningRequestReconcilerTask
		clusterTemplate *provisioningv1alpha1.ClusterTemplate
		status          *provisioningv1alpha1.WorkerPoolUpgradeStatus
	)

	BeforeEach(func() {
		ctx = context.Background()
		status = &provisioningv1alpha1.WorkerPoolUpgradeStatus{
			Strategy: constants.WorkerPoolUpgradeStrategyCustom,
			Stages: []provisioningv1alpha1.WorkerPoolUpgradeStage{
				{Name: "canary", Pools: []string{"worker-a"}},
				{Name: "rest", Pools: []string{"worker-b"}},
			},
		}
		pr := &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "test-pr"},
			Spec: provisioningv1alpha1.ProvisioningRequestSpec{
				TemplateParameters: runtime.RawExtension{Raw: []byte(`{}`)},
			},
			Status: provisioningv1alpha1.ProvisioningRequestStatus{
				Extensions: provisioningv1alpha1.Extensions{
					ClusterDetails: &provisioningv1alpha1.ClusterDetails{
						ClusterUpgradeStatus: &provisioningv1alpha1.ClusterUpgradeStatus{
							WorkerPoolUpgrade: status,
						},
					},
				},
			},
		}
		hubClient := fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(pr).
			WithStatusSubresource(pr).
			Build()
		task = &provisioningRequestReconcilerTask{
			client: hubClient, object: pr, logger: slog.New(slog.DiscardHandler),
		}
		clusterTemplate = &provisioningv1alpha1.ClusterTemplate{
			ObjectMeta: metav1.ObjectMeta{Name: "test-template"},
			Spec: provisioningv1alpha1.ClusterTemplateSpec{
				TemplateDefaults: provisioningv1alpha1.TemplateDefaults{
					UpgradeDefaults: runtime.RawExtension{Raw: []byte(
						`{"clusterVersion": {"workerPoolUpgrade": {"strategy": "Custom", "stages": [{"name": "canary", "pools": ["worker-a"]}, {"name": "rest", "pools": ["worker-b"]}]}}}`)},
				},
				TemplateParameterSchema: runtime.RawExtension{Raw: []byte(
					`{"properties":{"upgradeParameters":{"type":"object"}}}`)},
			},
		}
	})

	It("should persist a forward stage authorization after the ClusterVersion completes", func() {
		suspendedAt := metav1.NewTime(time.Now().Add(-10 * time.Minute))
		upgradeStatus := task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus
		upgradeStatus.TimeoutSuspendedAt = &suspendedAt
		upgradeStatus.AccumulatedSuspendedDuration = &metav1.Duration{Duration: 2 * time.Minute}
		for i := range upgradeStatus.WorkerPoolUpgrade.Stages {
			upgradeStatus.WorkerPoolUpgrade.Stages[i].State =
				provisioningv1alpha1.WorkerPoolUpgradeStageStateAwaitingAuthorization
		}
		task.object.Spec.TemplateParameters = runtime.RawExtension{Raw: []byte(
			`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "rest"}}}}`)}

		err := task.refreshCustomStageAuthorization(ctx, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
			WorkerPoolUpgrade.UpgradeThrough).To(Equal("rest"))
		Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
			TimeoutSuspendedAt).To(BeNil())
		Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
			AccumulatedSuspendedDuration.Duration).To(BeNumerically(">", 11*time.Minute))
		Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
			WorkerPoolUpgrade.Stages[1].State).To(Equal(
			provisioningv1alpha1.WorkerPoolUpgradeStageStatePending))

		persisted := &provisioningv1alpha1.ProvisioningRequest{}
		Expect(task.client.Get(ctx, types.NamespacedName{Name: task.object.Name}, persisted)).To(Succeed())
		Expect(persisted.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
			WorkerPoolUpgrade.UpgradeThrough).To(Equal("rest"))
	})

	It("should ignore a backward upgradeThrough that bypasses admission", func() {
		var logs strings.Builder
		task.logger = slog.New(slog.NewTextHandler(&logs, nil))
		task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.
			WorkerPoolUpgrade.UpgradeThrough = "rest"
		task.object.Spec.TemplateParameters = runtime.RawExtension{Raw: []byte(
			`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "canary"}}}}`)}

		err := task.refreshCustomStageAuthorization(ctx, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(status.UpgradeThrough).To(Equal("rest"))
		Expect(logs.String()).To(ContainSubstring("Ignoring backward Custom stage authorization"))
	})

	It("should ignore an unknown upgradeThrough stage that bypasses admission", func() {
		var logs strings.Builder
		task.logger = slog.New(slog.NewTextHandler(&logs, nil))
		task.object.Spec.TemplateParameters = runtime.RawExtension{Raw: []byte(
			`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "missing"}}}}`)}

		err := task.refreshCustomStageAuthorization(ctx, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(status.UpgradeThrough).To(BeEmpty())
		Expect(logs.String()).To(ContainSubstring("Ignoring Custom stage authorization for unknown stage"))
	})

	It("should not advance from an unknown persisted stage", func() {
		var logs strings.Builder
		task.logger = slog.New(slog.NewTextHandler(&logs, nil))
		status.UpgradeThrough = "missing"
		task.object.Spec.TemplateParameters.Raw = []byte(
			`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "rest"}}}}`)

		err := task.refreshCustomStageAuthorization(ctx, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(status.UpgradeThrough).To(Equal("missing"))
		Expect(logs.String()).To(ContainSubstring("Ignoring Custom stage authorization from unknown persisted stage"))
	})

	It("should leave an authorized paused pool untouched when upgrade input is malformed", func() {
		status.UpgradeThrough = "canary"
		status.Stages[0].State = provisioningv1alpha1.WorkerPoolUpgradeStageStatePending
		task.object.Spec.TemplateParameters.Raw = []byte(`{"upgradeParameters":{"workerPoolUpgrade":`)
		spokeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
			&mcfgv1.MachineConfigPool{
				ObjectMeta: metav1.ObjectMeta{Name: "worker-a", Generation: 1},
				Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
			},
		).Build()

		_, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).To(MatchError(ContainSubstring("failed to parse templateParameters")))
		Expect(completed).To(BeFalse())
		Expect(status.UpgradeThrough).To(Equal("canary"))
		Expect(status.Stages[0].State).To(Equal(provisioningv1alpha1.WorkerPoolUpgradeStageStatePending))
		mcp := &mcfgv1.MachineConfigPool{}
		Expect(spokeClient.Get(ctx, types.NamespacedName{Name: "worker-a"}, mcp)).To(Succeed())
		Expect(mcp.Spec.Paused).To(BeTrue())
	})

	It("should keep rolling out the accepted stage when an unknown authorization bypasses admission", func() {
		status.UpgradeThrough = "canary"
		status.Stages[0].State = provisioningv1alpha1.WorkerPoolUpgradeStageStatePending
		task.object.Spec.TemplateParameters.Raw = []byte(
			`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "missing"}}}}`)
		spokeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(
			&mcfgv1.MachineConfigPool{
				ObjectMeta: metav1.ObjectMeta{Name: "worker-a", Generation: 1},
				Spec:       mcfgv1.MachineConfigPoolSpec{Paused: true},
			},
		).Build()

		result, completed, err := task.reconcileWorkerPoolRollout(ctx, spokeClient, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(completed).To(BeFalse())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		Expect(status.UpgradeThrough).To(Equal("canary"))
		Expect(status.Stages[0].State).To(Equal(provisioningv1alpha1.WorkerPoolUpgradeStageStateInProgress))
		mcp := &mcfgv1.MachineConfigPool{}
		Expect(spokeClient.Get(ctx, types.NamespacedName{Name: "worker-a"}, mcp)).To(Succeed())
		Expect(mcp.Spec.Paused).To(BeFalse())
	})

	It("should use the ClusterTemplate default upgradeThrough value when the PR has no override", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{Raw: []byte(
			`{"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "canary"}}}`)}

		err := task.refreshCustomStageAuthorization(ctx, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(status.UpgradeThrough).To(Equal("canary"))
	})

	It("should honor an explicitly empty PR upgradeThrough value over the ClusterTemplate default", func() {
		clusterTemplate.Spec.TemplateDefaults.UpgradeDefaults = runtime.RawExtension{Raw: []byte(
			`{"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": "rest"}}}`)}
		task.object.Spec.TemplateParameters = runtime.RawExtension{Raw: []byte(
			`{"upgradeParameters": {"clusterVersion": {"workerPoolUpgrade": {"upgradeThrough": ""}}}}`)}

		// A present empty string overrides the default, just like other scalar PR parameters.
		merged, err := task.mergeAndValidateUpgradeData(clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		cvConfig, ok := merged["clusterVersion"].(map[string]any)
		Expect(ok).To(BeTrue())
		workerPoolUpgrade, ok := cvConfig["workerPoolUpgrade"].(map[string]any)
		Expect(ok).To(BeTrue())
		Expect(workerPoolUpgrade["upgradeThrough"]).To(Equal(""))

		err = task.refreshCustomStageAuthorization(ctx, clusterTemplate)
		Expect(err).ToNot(HaveOccurred())
		Expect(status.UpgradeThrough).To(BeEmpty())
	})
})

var _ = Describe("updateUpgradeStatus", func() {
	var (
		ctx  context.Context
		task *provisioningRequestReconcilerTask
		c    client.Client
		pr   *provisioningv1alpha1.ProvisioningRequest
	)

	BeforeEach(func() {
		ctx = context.Background()
		pr = &provisioningv1alpha1.ProvisioningRequest{
			ObjectMeta: metav1.ObjectMeta{Name: "test-pr"},
			Status: provisioningv1alpha1.ProvisioningRequestStatus{
				Extensions: provisioningv1alpha1.Extensions{
					ClusterDetails: &provisioningv1alpha1.ClusterDetails{},
				},
			},
		}
		c = fake.NewClientBuilder().WithScheme(scheme).
			WithObjects(pr).
			WithStatusSubresource(pr).
			Build()
		task = &provisioningRequestReconcilerTask{
			client:   c,
			object:   pr,
			logger:   slog.New(slog.DiscardHandler),
			timeouts: &timeouts{clusterUpgrade: utils.DefaultClusterUpgradeTimeout},
		}
	})

	Context("terminal success", func() {
		It("should set ConditionTrue and clear startAt for Completed", func() {
			now := metav1.Now()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{StartedAt: &now}

			err := task.updateUpgradeStatus(ctx,
				provisioningv1alpha1.CRconditionReasons.Completed, "Upgrade completed")
			Expect(err).ToNot(HaveOccurred())

			condition := meta.FindStatusCondition(task.object.Status.Conditions,
				string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))
			Expect(condition).ToNot(BeNil())
			Expect(condition.Status).To(Equal(metav1.ConditionTrue))
			Expect(condition.Reason).To(Equal(string(provisioningv1alpha1.CRconditionReasons.Completed)))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus).To(BeNil())
		})
	})

	Context("terminal failure", func() {
		It("should clear the pre-start timer but retain EUS retry status for PreconditionChecksFailed", func() {
			now := metav1.Now()
			upgradeStatus := &provisioningv1alpha1.ClusterUpgradeStatus{
				StartedAt:           &now,
				StartVersion:        "4.20.0",
				IntermediateVersion: "4.21.0",
				WorkerPoolUpgrade: &provisioningv1alpha1.WorkerPoolUpgradeStatus{
					Strategy:       constants.WorkerPoolUpgradeStrategyCustom,
					UpgradeThrough: "canary",
					Stages: []provisioningv1alpha1.WorkerPoolUpgradeStage{
						{Name: "canary", State: provisioningv1alpha1.WorkerPoolUpgradeStageStatePending},
					},
				},
			}
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = upgradeStatus

			err := task.updateUpgradeStatus(ctx,
				provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed, "addon missing")
			Expect(err).ToNot(HaveOccurred())

			condition := meta.FindStatusCondition(task.object.Status.Conditions,
				string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))
			Expect(condition).ToNot(BeNil())
			Expect(condition.Status).To(Equal(metav1.ConditionFalse))
			Expect(condition.Reason).To(Equal(string(provisioningv1alpha1.CRconditionReasons.PreconditionChecksFailed)))
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(upgradeStatus.StartedAt).To(BeNil())
			Expect(upgradeStatus.StartVersion).To(Equal("4.20.0"))
			Expect(upgradeStatus.IntermediateVersion).To(Equal("4.21.0"))
			Expect(upgradeStatus.AccumulatedSuspendedDuration).To(BeNil())
			Expect(upgradeStatus.TimeoutSuspendedAt).To(BeNil())
			Expect(upgradeStatus.ClusterVersionCompletedAt).To(BeNil())
			Expect(upgradeStatus.WorkerPoolUpgrade.Stages[0].State).To(Equal(
				provisioningv1alpha1.WorkerPoolUpgradeStageStatePending))
			Expect(upgradeStatus.WorkerPoolUpgrade.Stages[0].StartedAt).To(BeNil())
			Expect(upgradeStatus.WorkerPoolUpgrade.Stages[0].CompletedAt).To(BeNil())

			persisted := &provisioningv1alpha1.ProvisioningRequest{}
			Expect(c.Get(ctx, types.NamespacedName{Name: task.object.Name}, persisted)).To(Succeed())
			Expect(persisted.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartVersion).To(Equal("4.20.0"))
		})

		It("should set Failed state and preserve startAt for TimedOut", func() {
			now := metav1.Now()
			task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus = &provisioningv1alpha1.ClusterUpgradeStatus{StartedAt: &now}

			err := task.updateUpgradeStatus(ctx,
				provisioningv1alpha1.CRconditionReasons.TimedOut, "Upgrade timed out")
			Expect(err).ToNot(HaveOccurred())

			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateFailed))
			Expect(task.object.Status.Extensions.ClusterDetails.ClusterUpgradeStatus.StartedAt).ToNot(BeNil())
		})
	})

	Context("non-terminal", func() {
		It("should set InProgress state for Pending reason", func() {
			err := task.updateUpgradeStatus(ctx,
				provisioningv1alpha1.CRconditionReasons.Pending, "Preparing resources")
			Expect(err).ToNot(HaveOccurred())

			condition := meta.FindStatusCondition(task.object.Status.Conditions,
				string(provisioningv1alpha1.PRconditionTypes.UpgradeCompleted))
			Expect(condition).ToNot(BeNil())
			Expect(condition.Status).To(Equal(metav1.ConditionFalse))
			Expect(condition.Reason).To(Equal(string(provisioningv1alpha1.CRconditionReasons.Pending)))
			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
		})

		It("should set InProgress state for InProgress reason", func() {
			err := task.updateUpgradeStatus(ctx,
				provisioningv1alpha1.CRconditionReasons.InProgress, "Upgrading")
			Expect(err).ToNot(HaveOccurred())

			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
		})

		It("should set InProgress state for Unknown reason", func() {
			err := task.updateUpgradeStatus(ctx,
				provisioningv1alpha1.CRconditionReasons.Unknown, "CVO stalled")
			Expect(err).ToNot(HaveOccurred())

			Expect(task.object.Status.ProvisioningStatus.ProvisioningPhase).To(
				Equal(provisioningv1alpha1.StateProgressing))
		})
	})
})
