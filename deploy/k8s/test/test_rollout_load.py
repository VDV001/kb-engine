import unittest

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

    def test_positive_rollout_rejects_an_error_and_lack_of_traffic(self):
        self.assertIsNone(phase_problem("rolling", summarize([("ok", 5)] * 5, 1)))
        self.assertIsNotNone(phase_problem("rolling", summarize([("ok", 5)] * 4 + [("http_error", 7)], 1)))
        self.assertIsNotNone(phase_problem("rolling", summarize([], 1)))

    def test_replacement_rejects_a_single_sample_in_the_observed_window(self):
        self.assertIsNotNone(phase_problem("replacement", summarize([("ok", 5)], 0.2)))
        self.assertIsNone(phase_problem("replacement", summarize([("ok", 5)] * 3, 0.6)))

    def test_unavailable_window_must_contain_its_own_client_failures(self):
        # Healthy responses while endpoints are gone are a failed control,
        # even when a wider negative phase had unrelated client errors.
        self.assertIsNotNone(phase_problem("negative_without_endpoints", summarize([("ok", 5)] * 5, 1)))
        self.assertIsNone(phase_problem("negative_without_endpoints", summarize([("timeout", 1000)] * 5, 1)))

    def test_negative_control_requires_service_failure_not_generator_overload(self):
        healthy = [("ok", 5)] * 5
        self.assertIsNotNone(phase_problem("negative", summarize(healthy, 1)))
        self.assertIsNotNone(phase_problem("negative", summarize(healthy + [("generator_drop", None)], 1)))
        self.assertIsNone(phase_problem("negative", summarize([("ok", 5)] * 3 + [("transport_error", 3), ("timeout", 1000)], 1)))


if __name__ == "__main__":
    unittest.main()
