# SPDX-FileCopyrightText: Red Hat
# SPDX-License-Identifier: Apache-2.0

"""Regression checks for the draft PromQL template contracts."""

import json
from pathlib import Path
import re
import unittest


ROOT = Path(__file__).resolve().parent
CATALOG = json.loads((ROOT / "prometheus-mappings.json").read_text())
MAPPINGS = CATALOG["mappings"]


class SourceScopeRenderingTests(unittest.TestCase):
    @staticmethod
    def render(mapping, source_matchers):
        # sourceScope is an optional suffix after the required resource scope.
        suffix = "," + ",".join(source_matchers) if source_matchers else ""
        return (
            mapping["promql"]
            .replace("${scope}", 'cluster="example"')
            .replace("${sourceScope}", suffix)
        )

    def test_empty_verified_source_matchers_preserve_fixed_matchers(self):
        mapping = next(
            entry for entry in MAPPINGS
            if entry["measurementName"] == "go_goroutines"
        )
        self.assertEqual(
            self.render(mapping, []),
            'go_goroutines{cluster="example",service="kubernetes"}',
        )

    def test_nonempty_source_matchers_preserve_fixed_matchers(self):
        mapping = next(
            entry for entry in MAPPINGS
            if entry["measurementName"] == "go_goroutines"
        )
        self.assertEqual(
            self.render(mapping, ['source="platform"', 'tenant="example"']),
            'go_goroutines{cluster="example",source="platform",'
            'tenant="example",service="kubernetes"}',
        )

    def test_every_source_template_handles_both_matcher_cases(self):
        for mapping in MAPPINGS:
            if "sourceScopeRequirement" not in mapping:
                continue
            for matchers in ([], ['source="platform"']):
                with self.subTest(metric=mapping["measurementName"], matchers=matchers):
                    query = self.render(mapping, matchers)
                    self.assertNotRegex(query, r",\s*,|,\s*}")
                    self.assertIn('cluster="example"', query)
                    self.assertNotIn("${sourceScope}", query)
                    for matcher in matchers:
                        self.assertIn(matcher, query)

    def test_unresolved_channels_remain_blocked(self):
        for mapping in MAPPINGS:
            if "sourceScopeRequirement" in mapping:
                with self.subTest(metric=mapping["measurementName"]):
                    self.assertEqual(
                        mapping["sourceScopeRequirement"]["onUnresolved"],
                        "Do not execute this query template",
                    )


class CounterWindowTests(unittest.TestCase):
    @staticmethod
    def window_seconds(mapping, forwarding_interval):
        # Interpret the published policy, including its minimum duration.
        expression = mapping["counterWindow"]["effectiveWindow"]
        match = re.fullmatch(
            r"max\((\d+)m, (\d+) \* effective ACM forwarding interval\)",
            expression,
        )
        if match is None:
            raise AssertionError("Unexpected counter window expression: " + expression)
        return max(int(match[1]) * 60, int(match[2]) * forwarding_interval)

    def test_one_missed_forward_retains_two_samples_after_recovery(self):
        # The scheduled sample at 360 is missing. PromQL ranges are (start, end].
        forwarded_samples = (0, 180, 540, 720)
        for mapping in MAPPINGS:
            if "${counterWindow}" not in mapping["promql"]:
                continue
            window = self.window_seconds(mapping, 180)
            for evaluation in (540, 541, 719, 720):
                with self.subTest(metric=mapping["measurementName"], time=evaluation):
                    samples = [
                        sample for sample in forwarded_samples
                        if evaluation - window < sample <= evaluation
                    ]
                    self.assertGreaterEqual(len(samples), 2)

    def test_window_has_five_minute_floor_and_does_not_use_query_step(self):
        counters = [entry for entry in MAPPINGS if "counterWindow" in entry]
        self.assertTrue(counters)
        for mapping in counters:
            with self.subTest(metric=mapping["measurementName"]):
                self.assertEqual(self.window_seconds(mapping, 30), 300)
                self.assertTrue(mapping["counterWindow"]["independentOfQueryStep"])
                self.assertEqual(mapping["counterWindow"]["minimumForwardedSamples"], 2)
                self.assertNotIn("${step}", mapping["promql"])

    def test_hourly_samples_cannot_supply_default_fifteen_minute_rate(self):
        mapping = next(entry for entry in MAPPINGS if "counterWindow" in entry)
        window = self.window_seconds(mapping, 300)
        self.assertEqual(window, 900)
        evaluation = 7200
        hourly_samples = (0, 3600, 7200)
        five_minute_samples = range(0, evaluation + 1, 300)

        def in_window(samples):
            return [
                sample for sample in samples
                if evaluation - window < sample <= evaluation
            ]

        self.assertLess(len(in_window(hourly_samples)), 2)
        self.assertGreaterEqual(len(in_window(five_minute_samples)), 2)
        self.assertEqual(
            CATALOG["resultHandling"]["insufficientCounterSamples"],
            "DATA_UNAVAILABLE",
        )


if __name__ == "__main__":
    unittest.main()
