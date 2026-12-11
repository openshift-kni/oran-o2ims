# SPDX-FileCopyrightText: Red Hat
# SPDX-License-Identifier: Apache-2.0

"""Regression checks for the sample dictionaries' CPU rate identities."""

import json
from pathlib import Path
import struct
import unittest

from cpu_sample_projection import STALE_NAN_BITS, project_cpu_sample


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
            and mapping["measureObjectClass"] == "oran.o2ims.cluster.NodeCluster"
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
                    candidate["sourceSelector"],
                    candidate["forwardedMetricName"]
                    + "{${scope}${sourceScope}}",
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
                self.assertEqual(binding["sampleRead"]["request"]["max_resolution_window"], 0)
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
                self.assertEqual(read["transport"], "THANOS_STORE_API_GRPC")
                self.assertEqual(read["rpc"], "/thanos.Store/Series")
                self.assertEqual(read["selectorTemplateField"], "sourceSelector")
                self.assertEqual(read["request"]["aggregates"], ["RAW"])
                self.assertEqual(read["request"]["partial_response_strategy"], "ABORT")
                self.assertFalse(read["request"]["skip_chunks"])
                self.assertEqual(read["pairing"], "SAME_RAW_SAMPLE_TUPLE")
                self.assertTrue(read["preserveStaleMarkers"])
                self.assertTrue(read["requireCompleteStream"])
                self.assertTrue(read["requireConsistentReadView"])
                self.assertFalse(read["completeStreamAloneProvesCoverage"])
                self.assertEqual(read["onUnverifiedCapability"], "DATA_UNAVAILABLE")
                self.assertFalse(read["allowIndependentTimestampQuery"])
                self.assertEqual(read["onUnpairedValue"], "DATA_UNAVAILABLE")
                self.assertEqual(
                    read["onSampleOutsideBinding"], "DATA_UNAVAILABLE"
                )
                for candidate in binding["candidates"]:
                    self.assertNotIn("sampleTimestampPromql", candidate)
                    self.assertNotIn("rawSamplesPromql", candidate)
                    self.assertNotIn("promql", candidate)
                    self.assertEqual(
                        candidate["sourceSelector"],
                        candidate["forwardedMetricName"]
                        + "{${scope}${sourceScope}}",
                    )
                boundary = read["staleBoundary"]
                self.assertEqual(boundary["interval"], "(sampleTimestamp, evaluationTimestamp]")
                self.assertEqual(boundary["markerBits"], "0x7ff0000000000002")
                self.assertTrue(boundary["decodeBeforeNonFiniteFiltering"])
                self.assertEqual(boundary["evidence"], "SAME_COMPLETE_RAW_READ")
                self.assertEqual(boundary["onBoundary"], "DATA_UNAVAILABLE")
                self.assertEqual(boundary["onIncompleteHistory"], "DATA_UNAVAILABLE")

    def test_cpu_projection_requires_instant_series_presence_at_each_evaluation(self):
        for name in (IRATE, RATE5M):
            with self.subTest(metric=name):
                binding = self.mappings[name]["recordingRuleRequirement"]["sourceBinding"]
                presence = binding["sampleRead"]["seriesPresence"]
                self.assertTrue(presence["required"])
                self.assertEqual(presence["endpoint"], "/api/v1/query_range")
                self.assertEqual(presence["queryTemplateField"], "seriesPresencePromql")
                self.assertEqual(presence["resultType"], "matrix")
                self.assertEqual(presence["readOrder"], "AFTER_COMPLETE_RAW_STREAM")
                self.assertFalse(presence["queryParameters"]["dedup"])
                self.assertEqual(presence["queryParameters"]["max_source_resolution"], "0")
                self.assertEqual(presence["evaluationGrid"], "ORIGINAL_JOB_GRID_CLIPPED_TO_BINDING")
                self.assertEqual(presence["seriesKey"], "EXACT_LABEL_SET_EXCLUDING_METRIC_NAME")
                self.assertEqual(presence["requiredValue"], 1)
                self.assertFalse(presence["carryForwardPresence"])
                self.assertEqual(presence["role"], "VETO_ONLY")
                self.assertFalse(presence["canProveNoStaleBoundary"])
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


class CpuStaleBoundaryProjectionTests(unittest.TestCase):
    @staticmethod
    def sample(timestamp, value):
        bits = int.from_bytes(struct.pack(">d", value), "big")
        return timestamp, bits

    def project(self, events, evaluation=150, **kwargs):
        options = {
            "read_start_ms": 0,
            "read_end_ms": 200,
            "valid_from_ms": 0,
            "valid_until_ms": 200,
            "lookback_ms": 100,
            "history_complete": True,
        }
        options.update(kwargs)
        return project_cpu_sample(events, evaluation, **options)

    def test_stale_then_resume_rejects_old_pair_and_accepts_new_pair(self):
        old = self.sample(90, 0.2)
        new = self.sample(130, 0.8)
        # The later presence response can be 1; the stale boundary still vetoes old.
        events = [old, (100, STALE_NAN_BITS), new]
        self.assertIsNone(self.project(events, evaluation=120))
        self.assertIsNone(self.project(events, evaluation=120, retained_sample=old))
        self.assertIsNone(self.project(events, retained_sample=old))
        self.assertEqual(self.project(events, retained_sample=new), (130, 0.8))
        self.assertEqual(self.project(events), (130, 0.8))

    def test_boundary_at_evaluation_is_stale_but_future_boundary_is_ignored(self):
        sample = self.sample(130, 0.8)
        self.assertIsNone(self.project([sample, (150, STALE_NAN_BITS)]))
        self.assertEqual(self.project([sample, (151, STALE_NAN_BITS)]), (130, 0.8))

    def test_incomplete_or_conflicting_history_is_unavailable(self):
        sample = self.sample(130, 0.8)
        self.assertIsNone(self.project([sample], history_complete=False))
        self.assertIsNone(self.project([sample, self.sample(130, 0.9)]))

    def test_conflict_at_any_timestamp_invalidates_every_tick_in_the_read(self):
        for timestamp in (0, 170, 200):
            events = [
                self.sample(130, 0.8),
                self.sample(timestamp, 0.2),
                self.sample(timestamp, 0.3),
            ]
            for evaluation in (150, 180):
                with self.subTest(conflict=timestamp, evaluation=evaluation):
                    self.assertIsNone(self.project(events, evaluation=evaluation))

    def test_conflicting_chunk_overhang_is_clipped_before_validation(self):
        events = [
            self.sample(-1, 0.2),
            self.sample(-1, 0.3),
            self.sample(130, 0.8),
            self.sample(201, 0.4),
            self.sample(201, 0.5),
        ]
        self.assertEqual(self.project(events), (130, 0.8))

    def test_read_window_must_cover_the_evaluation(self):
        events = [self.sample(130, 0.8)]
        self.assertIsNone(self.project(events, read_start_ms=160))
        self.assertIsNone(self.project(events, read_end_ms=140))
        self.assertIsNone(self.project(events, read_start_ms=200, read_end_ms=0))

    def test_pair_must_be_in_read_fresh_and_within_provenance_interval(self):
        sample = self.sample(130, 0.8)
        self.assertEqual(self.project([sample]), (130, 0.8))
        self.assertIsNone(self.project([sample], retained_sample=self.sample(130, 0.9)))
        self.assertIsNone(self.project([sample], lookback_ms=20))
        self.assertIsNone(self.project([sample], valid_from_ms=140))
        self.assertIsNone(self.project([sample], valid_until_ms=150))


if __name__ == "__main__":
    unittest.main()
