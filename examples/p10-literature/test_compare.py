"""The comparison refuses a core that answers wrongly. The answers are made up here."""
import copy
from pathlib import Path
import sys
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))
import compare
from check import read

WANTED = read(ROOT/"expected.json")
GRAPH = read(ROOT/"graph.json")


def answer(step):
    """A preview as the core gives it, made from what a step expects."""
    want = compare.expected(WANTED["models"], step, GRAPH["focal"])
    elsewhere = compare.ELSEWHERE.get(step)
    equations = [{"outcome": {"node": name}, "terms": [{"term": t, "blocked": []} for t in terms],
                  "blocked": want["blocked"] if elsewhere in (None, name) else []} for name, terms in want["equations"].items()]
    change = lambda kind: [{"kind": kind, "element": {"id": i, "kind": "edge"}} for i in want[kind]]
    return {"changes": [c for kind in ("added", "removed", "pending") for c in change(kind)], "equations": equations,
            "roles": {n: [r for r, held in want["roles"].items() if n in held] for held in want["roles"].values() for n in held},
            "sample": [{"outcome": "resp", "before": want["before"], "after": want["after"],
                        "excluded": [{"key": k} for k in want["excluded"]], "readmitted": want["readmitted"]}],
            "reruns": [{"equation": want["equation"], "state": want["proposal"], "gap": want["gap"],
                        "options": [{"lever": {"value": o}} for o in want["options"]]}], "retime": want["retime"]}


class Core:
    """Keeps the reviews of one claim, and may keep something else than it was told."""

    def __init__(self, claim, tamper=lambda line: None):
        self.lines = [{"seq": 1, "kind": "opened", "target": claim}]
        self.tamper = tamper

    def get(self, path):
        assert path == "library/reviews"
        return {"reviews": copy.deepcopy(self.lines)}

    def post(self, path, base_seq, reason, keep, **line):
        assert path == "library/reviews" and base_seq == len(self.lines) and reason
        line = {"seq": base_seq+1, "kind": "settled", **line, "keep": {"statistics": None, **keep}}
        self.tamper(line)
        self.lines.append(line)


class Comparison(unittest.TestCase):
    def compare(self, step, change=lambda effect: None):
        effect = answer(step)
        change(effect)
        compare.compared(effect, WANTED["models"], step, GRAPH["focal"])

    def test_steps(self):
        for step in (s["id"] for s in GRAPH["steps"]):
            with self.subTest(step):
                self.compare(step)

    def test_blocked_and_ready(self):
        def ready(effect):
            effect["reruns"][0].update(state="ready", options=[{"lever": {"value": "reduced"}}])
        for step in ("cycle", "early", "reverse", *compare.ELSEWHERE):
            with self.subTest(step), self.assertRaises(ValueError):
                self.compare(step, ready)

    def test_options_of_a_blocked_equation(self):
        with self.assertRaises(ValueError):
            self.compare("cycle", lambda effect: effect["reruns"][0].update(options=[{"lever": {"value": "reduced"}}]))

    def test_another_equation_is_blocked(self):
        def elsewhere(effect):
            for e in effect["equations"]:
                e["blocked"] = WANTED["models"]["cycle"]["blocked"] if e["outcome"]["node"] == "intent" else []
        with self.assertRaises(ValueError):
            self.compare("cycle", elsewhere)
        def focal(effect):
            for e in effect["equations"]:
                e["blocked"] = WANTED["models"]["blank"]["blocked"] if e["outcome"]["node"] == "resp" else []
        with self.assertRaises(ValueError):
            self.compare("blank", focal)

    def test_run_of_another_equation(self):
        with self.assertRaises(ValueError):
            self.compare("one", lambda effect: effect["reruns"][0].update(equation="intent"))

    def test_direction(self):
        view = {"theory": {"o": "distinguishes"}, "competing": True, "supported": [], "undecided": True}
        compare.outlook(view, WANTED["story"])
        for wrong in ({"theory": {"o": "shared"}}, {"theory": {"o": "unknown"}}, {"theory": {}}, {"competing": False}, {"supported": ["e0"]}, {"undecided": False}):
            with self.subTest(wrong), self.assertRaises(ValueError):
                compare.outlook(view | wrong, WANTED["story"])

    def test_kept(self):
        support, review = ["coef", "scale", "other"], {"settles": [1], "keep": ["other"]}
        self.assertEqual(compare.reviewed(Core("mixed"), "mixed", support, review), ["other"])
        kept = compare.reviewed(Core("mixed", lambda line: line["keep"].update(passages=[0])), "mixed", support, review)
        self.assertNotEqual(kept, WANTED["literature"]["changes"][0]["kept"])
        for name, tamper in {"state": lambda line: line.update(state="revised"), "review": lambda line: line.update(settles=[2]),
                             "statistic": lambda line: line["keep"].update(statistics=[0])}.items():
            with self.subTest(name), self.assertRaises(ValueError):
                compare.reviewed(Core("mixed", tamper), "mixed", support, review)


if __name__ == "__main__":
    unittest.main()
