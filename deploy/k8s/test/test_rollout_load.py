import json
from types import SimpleNamespace
import unittest
from unittest.mock import patch

import rollout_load as load
from rollout_load import phase_problem, summarize


class RolloutLoadTest(unittest.TestCase):
    def test_summary_counts_requests_and_reports_successful_p95(self):
        result = summarize([
            ("ok", 4),
            ("ok", 6),
            ("ok", 10),
            ("timeout", 1000),
            ("transport_error", 2),
            ("generator_drop", None),
        ], 1)
        self.assertEqual(result["requests"], 5)
        self.assertEqual(result["achieved_rps"], 5)
        self.assertEqual(result["p95_ms"], 10)
        self.assertEqual(result["outcomes"]["timeout"], 1)
        self.assertEqual(result["outcomes"]["generator_drop"], 1)

    def test_rollout_measurement_keeps_timeouts_as_a_result(self):
        measured = summarize([("ok", 5)] * 4 + [("timeout", 1000)], 1)
        self.assertIsNone(phase_problem("rolling", measured))
        self.assertIsNotNone(phase_problem("before", measured))
        self.assertIsNone(phase_problem("after", measured))
        self.assertIsNotNone(phase_problem("after", summarize([("timeout", 1000)] * 5, 1)))
        self.assertIsNotNone(phase_problem("rolling", summarize([("timeout", 1000)] * 5, 1)))
        self.assertIsNotNone(phase_problem("rolling", summarize([], 1)))

    def test_rollout_verdict_retains_observed_failure_timestamps(self):
        verdict = getattr(load, "rollout_verdict", None)
        if verdict is None:
            self.fail("a measured timeout must be kept in the reported verdict")
        events = [(1.1, "ok", 5), (1.5, "timeout", 1000), (3.1, "http_error", 10)]
        got = verdict(events, 1, 3, 0)
        self.assertFalse(got["uninterrupted_in_sample"])
        self.assertEqual(got["failures"], [{"started_s": 1.5, "elapsed_ms": 1000, "outcome": "timeout"}])
        self.assertTrue(verdict(events[:1], 1, 3, 0)["uninterrupted_in_sample"])

    def test_replacement_rejects_a_single_sample_in_the_observed_window(self):
        self.assertIsNotNone(phase_problem("replacement", load.summarize_window([(0.02, "ok", 5)], 0, 0.2)))
        self.assertIsNone(phase_problem("replacement", load.summarize_window([(0.02 + 0.2*i, "ok", 5) for i in range(3)], 0, 0.6)))

    def test_unavailable_window_must_contain_its_own_client_failures(self):
        # Healthy responses while endpoints are gone are a failed control,
        # even when a wider negative phase had unrelated client errors.
        self.assertIsNotNone(phase_problem("negative_without_endpoints", load.summarize_window([(0.02 + 0.2*i, "ok", 5) for i in range(5)], 0, 1)))
        self.assertIsNone(phase_problem("negative_without_endpoints", load.summarize_window([(0.02 + 0.2*i, "timeout", 400) for i in range(5)], 0, 1)))

    def test_ready_pods_stop_replacement_even_when_availability_lags(self):
        state = {
            "observed_generation": 2, "available": 1,
            "pods": [{"uid": "new1", "ready": True}, {"uid": "new2", "ready": True}],
        }
        classify = getattr(load, "replacement_state", lambda *_: "replacing")
        self.assertEqual(classify({"old1", "old2"}, 1, state), "settling")

    def test_requests_completing_after_observed_outage_do_not_prove_it(self):
        window = getattr(load, "summarize_window", None)
        if window is None:
            self.fail("outage evidence must use a completion-bounded window")
        samples = [(0.05, "ok", 10), (0.25, "ok", 10), (0.45, "ok", 10),
                   (0.65, "timeout", 1000), (0.85, "timeout", 1000)]
        result = window(samples, 0, 1)
        self.assertEqual(result["requests"], 5)
        self.assertNotIn("timeout", result["completed_in_window"])
        self.assertIsNotNone(phase_problem("negative_without_endpoints", result))

    def test_endpoint_slice_with_null_endpoints_is_empty(self):
        slices = {"items": [
            {"endpoints": None},
            {"endpoints": [{"conditions": {"ready": False}}]},
        ]}
        with patch.object(load, "kubectl", return_value=SimpleNamespace(stdout=json.dumps(slices))):
            self.assertEqual(load.ready_endpoints("kind-test"), 0)
        slices["items"].append({"endpoints": [{"conditions": {"ready": True}}]})
        with patch.object(load, "kubectl", return_value=SimpleNamespace(stdout=json.dumps(slices))):
            self.assertEqual(load.ready_endpoints("kind-test"), 1)

    def test_negative_control_requires_service_failure_not_generator_overload(self):
        healthy = [("ok", 5)] * 5
        self.assertIsNotNone(phase_problem("negative", summarize(healthy, 1)))
        self.assertIsNotNone(phase_problem("negative", summarize(healthy + [("generator_drop", None)], 1)))
        self.assertIsNone(phase_problem("negative", summarize([("ok", 5)] * 3 + [("transport_error", 3), ("timeout", 1000)], 1)))


if __name__ == "__main__":
    unittest.main()
