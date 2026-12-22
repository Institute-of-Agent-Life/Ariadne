"""Enumerate the synthetic T03 label assignments independently of Ariadne."""

from fractions import Fraction
from itertools import product
import json
from pathlib import Path
import unittest


def allowed(assignment, constraint):
    kind = constraint["kind"]
    first = assignment[constraint["item"]]
    if kind == "fixed":
        return first == constraint["value"]
    second = assignment[constraint["other"]]
    if kind == "equal":
        return first == second
    if kind == "exclusive":
        return not (first and second)
    raise ValueError(kind)


def percentage(group, assignment):
    count = group["positive"] + sum(assignment[k] for k in group["unknown"])
    return Fraction(100 * count, group["denominator"])


class Bounds(unittest.TestCase):
    def test_t03(self):
        data = json.loads(Path(__file__).with_name("t03.json").read_text(encoding="utf-8"))
        self.assertTrue(data["synthetic"])
        self.assertEqual(data["schema"], "ariadne.bounds/v1")
        a, b = data["groups"]
        self.assertEqual([(g["denominator"], g["positive"], len(g["unknown"])) for g in (a, b)],
                         [(10, 4, 4), (10, 2, 4)])
        keys = a["unknown"] + b["unknown"]
        self.assertEqual(len(set(keys)), 8)
        expected = {
            "independent": (256, 219, 28, 9, -20, 60),
            "fixed-a": (128, 120, 7, 1, -10, 60),
            "fixed-b": (64, 42, 15, 7, -20, 40),
            "paired": (16, 16, 0, 0, 20, 20),
            "exclusive": (192, 156, 27, 9, -20, 50),
        }
        self.assertCountEqual([c["id"] for c in data["cases"]], list(expected))
        for case in data["cases"]:
            with self.subTest(case=case["id"]):
                gaps = []
                for bits in product((0, 1), repeat=len(keys)):
                    assignment = dict(zip(keys, bits))
                    if all(allowed(assignment, c) for c in case["constraints"]):
                        gaps.append(percentage(a, assignment) - percentage(b, assignment))
                result = (len(gaps), sum(x > 0 for x in gaps), gaps.count(0),
                          sum(x < 0 for x in gaps), min(gaps), max(gaps))
                self.assertEqual(result, expected[case["id"]])
                fields = ("legal", "a_more", "tie", "b_more", "min_pp", "max_pp")
                self.assertEqual(dict(zip(fields, result)), case["expected"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
