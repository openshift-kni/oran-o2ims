# SPDX-FileCopyrightText: Red Hat
# SPDX-License-Identifier: Apache-2.0

"""Regression checks for the sample dictionaries' CPU rate identities."""

import json
from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parent
PREFIX = "node_namespace_pod_container:container_cpu_usage_seconds_total:"
IRATE = PREFIX + "sum_irate"
RATE5M = PREFIX + "sum_rate5m"
AGGREGATE = PREFIX + "sum"


class CpuRateIdentityTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        dictionary = json.loads((ROOT / "node-cluster.json").read_text())
        cls.definitions = {
            definition["measurementName"]: definition
            for definition in dictionary["performanceMeasureDefinitions"]
        }
        mappings = json.loads((ROOT / "prometheus-mappings.json").read_text())
        cls.mappings = {
            mapping["measurementName"]: mapping
            for mapping in mappings["mappings"]
            if mapping["sourceChannel"] == "metrics_list.yaml"
            and mapping["measureObjectClass"] == "NodeCluster"
        }
        coverage = json.loads((ROOT / "coverage.json").read_text())
        cls.coverage = {
            candidate["metricName"]: candidate
            for candidate in coverage["candidates"]
            if candidate["channel"] == "metrics_list.yaml"
        }

    def test_instantaneous_and_five_minute_rates_have_distinct_definitions(self):
        instantaneous = self.definitions[IRATE]
        averaged = self.definitions[RATE5M]
        self.assertNotEqual(
            instantaneous["performanceMeasureDefinitionId"],
            averaged["performanceMeasureDefinitionId"],
        )
        self.assertNotEqual(
            instantaneous["performanceMeasureId"], averaged["performanceMeasureId"]
        )
        self.assertEqual(instantaneous["measurementUnit"], "cores")
        self.assertEqual(averaged["measurementUnit"], "cores")
        self.assertEqual(
            averaged["performanceMeasureDefinitionId"],
            "c829411f-8ef7-580e-b990-6247cb1d5bb9",
        )

    def test_each_candidate_references_its_own_definition(self):
        for name in (IRATE, RATE5M):
            with self.subTest(metric=name):
                candidate = self.coverage[name]
                self.assertEqual(candidate["disposition"], "MAPPED_TO_DRAFT")
                self.assertNotIn("canonicalMetricName", candidate)
                self.assertEqual(len(candidate["definitionReferences"]), 1)
                reference = candidate["definitionReferences"][0]
                self.assertEqual(reference["measurementName"], name)
                self.assertEqual(
                    reference["performanceMeasureDefinitionId"],
                    self.definitions[name]["performanceMeasureDefinitionId"],
                )
                self.assertFalse(candidate["renameInterpretation"]["semanticAlias"])

    def test_each_cpu_mapping_uses_its_own_dictionary_uuid(self):
        for name in (IRATE, RATE5M, AGGREGATE):
            with self.subTest(metric=name):
                self.assertEqual(
                    self.mappings[name]["performanceMeasureDefinitionId"],
                    self.definitions[name]["performanceMeasureDefinitionId"],
                )

    def test_queries_do_not_substitute_one_rate_for_the_other(self):
        for name, other in ((IRATE, RATE5M), (RATE5M, IRATE)):
            with self.subTest(metric=name):
                mapping = self.mappings[name]
                self.assertEqual(mapping["sourceMetrics"], [name])
                self.assertTrue(mapping["promql"].startswith(name + "{"))
                self.assertNotIn(other, mapping["promql"])
                self.assertNotIn(" or ", mapping["promql"])
                self.assertNotRegex(mapping["promql"], r"\b(?:irate|rate|increase)\(")

    def test_ambiguous_forwarded_names_require_source_rule_verification(self):
        for name in (IRATE, RATE5M):
            with self.subTest(metric=name):
                mapping = self.mappings[name]
                requirement = mapping["recordingRuleRequirement"]
                self.assertEqual(
                    requirement["verificationStatus"],
                    "REQUIRED_BEFORE_EVALUATION_OR_PUBLICATION",
                )
                self.assertFalse(requirement["observedMetricNameProvesCalculation"])
                self.assertEqual(
                    requirement["forbiddenCalculation"],
                    "rate(...[5m])" if name == IRATE else "irate()",
                )
                self.assertFalse(requirement["capturedRename"]["semanticAlias"])
                self.assertIn(
                    "sourceRecordingRuleProvenance", mapping["validationRequired"]
                )
                self.assertEqual(
                    mapping["availability"], "REQUIRES_VERIFIED_SOURCE_CALCULATION"
                )
                self.assertTrue(requirement["onUnverified"].startswith("Do not evaluate"))
        instantaneous = self.mappings[IRATE]["recordingRuleRequirement"]
        averaged = self.mappings[RATE5M]["recordingRuleRequirement"]
        self.assertEqual(instantaneous["calculation"], "irate")
        self.assertEqual(instantaneous["sampleBasis"], "LAST_TWO_SOURCE_SAMPLES")
        self.assertEqual(averaged["calculation"], "rate")
        self.assertEqual(averaged["sourceWindow"], "5m")

    def test_renamed_instantaneous_output_requires_verified_binding(self):
        requirement = self.mappings[IRATE]["recordingRuleRequirement"]
        binding = requirement["sourceBinding"]
        candidates = binding["candidates"]
        self.assertEqual(
            {entry["forwardedMetricName"] for entry in candidates}, {IRATE, RATE5M}
        )
        for candidate in candidates:
            with self.subTest(forwarded=candidate["forwardedMetricName"]):
                self.assertEqual(candidate["sourceRecordingMetricName"], IRATE)
                self.assertEqual(candidate["requiredCalculation"], "irate")
                self.assertEqual(
                    candidate["rawSamplesPromql"],
                    candidate["forwardedMetricName"]
                    + "{${scope}${sourceScope}}[${rawSampleWindow}]",
                )
        self.assertEqual(binding["selection"], "EXACTLY_ONE_VERIFIED_BINDING_PER_SERIES_AND_TIMESTAMP")

    def test_five_minute_binding_cannot_accept_instantaneous_calculation(self):
        requirement = self.mappings[RATE5M]["recordingRuleRequirement"]
        candidates = requirement["sourceBinding"]["candidates"]
        self.assertEqual(len(candidates), 1)
        self.assertEqual(candidates[0]["forwardedMetricName"], RATE5M)
        self.assertEqual(candidates[0]["sourceRecordingMetricName"], RATE5M)
        self.assertEqual(candidates[0]["requiredCalculation"], "rate")
        self.assertEqual(candidates[0]["requiredSourceWindow"], "5m")

    def test_provenance_requires_bounded_timestamp_coverage(self):
        for name in (IRATE, RATE5M):
            with self.subTest(metric=name):
                binding = self.mappings[name]["recordingRuleRequirement"]["sourceBinding"]
                self.assertTrue({
                    "cluster", "sourceChannel", "sourceMatchers", "forwardedMetricName",
                    "sourceRuleSha256", "forwardingConfigSha256", "validFrom", "validUntil",
                }.issubset(binding["requiredFields"]))
                self.assertEqual(binding["queryParameters"]["max_source_resolution"], "0")
                validity = binding["validityInterval"]
                self.assertEqual(validity["bounds"], "[validFrom, validUntil)")
                self.assertTrue(validity["requireFiniteEndpoints"])
                self.assertTrue(validity["evaluationTimestampMustBeCovered"])
                self.assertTrue(validity["originalSampleTimestampMustBeCovered"])
                self.assertEqual(validity["onOutsideInterval"], "DATA_UNAVAILABLE")
                self.assertEqual(validity["onMissingHistoricalEvidence"], "DATA_UNAVAILABLE")
                self.assertEqual(validity["onConflictingBindings"], "DATA_UNAVAILABLE")

    def test_cpu_values_and_timestamps_require_the_same_raw_sample_pair(self):
        for name in (IRATE, RATE5M):
            with self.subTest(metric=name):
                binding = self.mappings[name]["recordingRuleRequirement"]["sourceBinding"]
                read = binding["sampleRead"]
                self.assertEqual(read["endpoint"], "/api/v1/query")
                self.assertEqual(read["resultType"], "matrix")
                self.assertEqual(read["queryTemplateField"], "rawSamplesPromql")
                self.assertEqual(read["pairing"], "SAME_RAW_SAMPLE_TUPLE")
                self.assertFalse(read["allowIndependentTimestampQuery"])
                self.assertEqual(read["onUnpairedValue"], "DATA_UNAVAILABLE")
                self.assertEqual(
                    read["onSampleOutsideBinding"], "DATA_UNAVAILABLE"
                )
                for candidate in binding["candidates"]:
                    self.assertNotIn("sampleTimestampPromql", candidate)
                    self.assertNotIn("promql", candidate)
                    self.assertEqual(
                        candidate["rawSamplesPromql"],
                        candidate["forwardedMetricName"]
                        + "{${scope}${sourceScope}}[${rawSampleWindow}]",
                    )

    def test_cpu_projection_requires_instant_series_presence_at_each_evaluation(self):
        for name in (IRATE, RATE5M):
            with self.subTest(metric=name):
                binding = self.mappings[name]["recordingRuleRequirement"]["sourceBinding"]
                presence = binding["sampleRead"]["seriesPresence"]
                self.assertTrue(presence["required"])
                self.assertEqual(presence["endpoint"], "/api/v1/query_range")
                self.assertEqual(presence["queryTemplateField"], "seriesPresencePromql")
                self.assertEqual(presence["resultType"], "matrix")
                self.assertEqual(presence["readOrder"], "AFTER_RAW_SAMPLE_RESPONSE")
                self.assertEqual(presence["evaluationGrid"], "ORIGINAL_JOB_GRID_CLIPPED_TO_BINDING")
                self.assertEqual(presence["seriesKey"], "EXACT_LABEL_SET_EXCLUDING_METRIC_NAME")
                self.assertEqual(presence["requiredValue"], 1)
                self.assertFalse(presence["carryForwardPresence"])
                self.assertEqual(presence["role"], "VETO_ONLY")
                self.assertEqual(presence["onAbsentOrUnmatchedSeries"], "DATA_UNAVAILABLE")
                self.assertEqual(presence["onFailedOrPartialResponse"], "DATA_UNAVAILABLE")
                for candidate in binding["candidates"]:
                    self.assertEqual(
                        candidate["seriesPresencePromql"],
                        "group without (__name__) ("
                        + candidate["forwardedMetricName"]
                        + "{${scope}${sourceScope}})",
                    )

    def test_namespace_aggregate_discloses_switching_calculation(self):
        mapping = self.mappings[AGGREGATE]
        semantics = mapping["recordingRuleSemantics"]
        self.assertEqual(semantics["groupBy"], ["namespace"])
        self.assertEqual(semantics["preferredInput"], IRATE)
        self.assertEqual(semantics["fallbackInput"], RATE5M)
        self.assertTrue(semantics["mayChangeCalculationBetweenEvaluations"])
        self.assertFalse(semantics["semanticAlias"])
        self.assertEqual(len({
            self.definitions[name]["performanceMeasureDefinitionId"]
            for name in (AGGREGATE, IRATE, RATE5M)
        }), 3)
        description = self.definitions[AGGREGATE]["description"]
        self.assertIn("each evaluation", description)
        self.assertIn("namespace", description)
        self.assertIn("instantaneous", description)
        self.assertIn("five-minute", description)

    def test_supplied_rename_is_preserved_as_source_evidence(self):
        snapshot = (ROOT / "allowlists.yaml").read_text()
        self.assertIn(f"{IRATE}: {RATE5M}", snapshot)
        refs = self.coverage[IRATE]["configurationReferences"]
        self.assertIn({"kind": "renameSource", "targetMetric": RATE5M}, refs)


if __name__ == "__main__":
    unittest.main()
