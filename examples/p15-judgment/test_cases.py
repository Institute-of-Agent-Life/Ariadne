"""Synthetic counterexamples. Each registered case gets its own unittest result."""
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))


def wrong(x):
    if type(x) is bool:
        return not x
    if isinstance(x, list):
        return x[:-1] if x else ["unexpected"]
    if isinstance(x, dict):
        return dict(list(x.items())[:-1]) if x else {"unexpected": True}
    if type(x) is int:
        return x + 1
    if x is None:
        return 0
    return x + "!"


class Scenarios(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.tmp.cleanup)
        cls.root = Path(cls.tmp.name)
        for f in ROOT.glob("[a-z]*.json"):
            shutil.copyfile(f, cls.root/f.name)
        for name in ("check","common","policy","panel","twin","premises","replay"):
            shutil.copyfile(ROOT/(name+".py"),cls.root/(name+".py"))
        cls.answer = json.loads((cls.root/"expected.json").read_bytes())
        cls.run_check(cls, None)

    def run_check(self, target):
        run = subprocess.run([sys.executable, "-I", self.root/"check.py", "--root", self.root],
                             capture_output=True, text=True)
        if not target:
            if run.returncode:
                raise AssertionError(run.stderr)
            return
        self.assertEqual(run.returncode, 1, run.stderr)
        self.assertIn("observed.json "+target, run.stderr)
        self.assertNotIn("Traceback", run.stderr)


def case_method(item, test):
    def scenario(self):
        field = item["input"]
        answer = self.answer
        for part in field.split("."):
            answer = answer[int(part)] if isinstance(answer, list) else answer[part]
        self.assertEqual(answer, item["expect"], item["id"])
        false_claim = item.get("inject", wrong(answer))
        self.assertNotEqual(false_claim, answer)
        observed = {"synthetic": True, "field": field, "value": false_claim}
        (self.root/"observed.json").write_text(json.dumps(observed))
        self.run_check(field)
    scenario.__name__ = test["name"]
    scenario.__doc__ = item["id"]+" "+test["assertion"]
    return scenario


def register():
    for row in json.loads((ROOT/"acceptance/scope.json").read_bytes()).values():
        if row["scope"] == "in_round":
            for item in row.get("cases", [row]):
                for test in item["tests"]:
                    if test["type"] == "fixture":
                        if hasattr(Scenarios, test["name"]):
                            raise ValueError(item["id"]+" duplicate fixture")
                        setattr(Scenarios, test["name"], case_method(item, test))


register()
if __name__ == "__main__":
    import report
    report.run()
