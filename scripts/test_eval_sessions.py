"""Offline checks for the paired-session report, using synthetic records."""
import json
from pathlib import Path
import runpy
import unittest

summarize = runpy.run_path(str(Path(__file__).with_name("eval-sessions.py")))["summarize"]


def pair(i, passed=True, files=4):
    for arm, factor in [("baseline", 2), ("cortex", 1)]:
        yield json.dumps(dict(agent="fixture", arm=arm, task=str(i), passed=passed or factor == 2,
                              cx_before_search=factor == 1, calls=4 * factor, seconds=100 * factor,
                              tokens=512 * factor, files_read=files * factor))


class Evaluation(unittest.TestCase):
    def test_small_samples(self):
        report = summarize(pair(1, files=0))["fixture"]
        self.assertNotIn("targets_met", report)
        self.assertIsNone(report["median_savings_percent"]["files_read"])

    def test_failures_count(self):
        rows = [row for i in range(11) for row in pair(i, i != 10)]
        report = summarize(rows)["fixture"]
        self.assertFalse(report["targets_met"]["completion"])
        self.assertTrue(report["targets_met"]["adoption"])
        self.assertEqual(report["both_passed"], 10)
        self.assertEqual(report["median_savings_percent"]["seconds"], 50)

    def test_duplicates_and_unpaired(self):
        rows = list(pair(0))
        for invalid in [rows * 2, rows[:1], []]:
            with self.assertRaises(ValueError):
                summarize(invalid)


if __name__ == "__main__":
    unittest.main()
