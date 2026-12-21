"""Synthetic result streams and real unittest collector integration."""
import copy
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent


def module(path):
    spec = importlib.util.spec_from_file_location(path.stem, path)
    obj = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(obj)
    return obj


def save(path, obj):
    path.write_text(json.dumps(obj, ensure_ascii=False))


def pending(scope):
    items = {}
    for key, plan in scope.items():
        row = dict(scope=plan["scope"],synthetic="pending",evidence=[])
        if plan["scope"]=="deferred":
            row.update(synthetic="n/a",reason=plan["reason"])
        items[key] = row
    return dict(final=False,items=items)


class Acceptance(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.repo = Path(tmp.name)
        self.root = self.repo / "examples/s01-details"
        self.acc = shutil.copytree(ROOT/"acceptance", self.root/"acceptance",
                                   ignore=shutil.ignore_patterns("._*"))
        self.check = module(self.acc/"check.py")
        self.results = self.repo/"results"
        self.results.mkdir()
        self.scope = json.loads((self.acc/"scope.json").read_bytes())
        self.ledger = pending(self.scope)
        self.items = self.ledger['items']
        self.run_gate(results=False)
        self.key = "R01.09"
        self.tests = self.scope[self.key]["tests"]
        self.probes = list(self.check.PROBES.values())

    def run_gate(self, error=None, results=True, final=False):
        save(self.acc/"s01.json", self.ledger)
        args = [sys.executable, "-I", self.acc/"check.py"]
        if results:
            args.extend(["--results", self.results])
        if final:
            args.append("--final")
        p = subprocess.run(args, text=True, capture_output=True, cwd=self.repo)
        self.assertEqual(p.returncode, int(error is not None), p.stdout+p.stderr)
        if error:
            self.assertIn(error, p.stderr)
        elif not results:
            self.assertIn("未驗證執行結果", p.stdout)
        return p.stderr

    def streams(self, tests):
        go, vit, pw, py = [], [], [], []
        for t in tests:
            state = t.get("status", "passed")
            name = t["name"]
            if t["kind"] == "go":
                go.append(dict(Action="run",Package=t["package"],Test=name))
                go.append(dict(Action={"passed":"pass", "skipped":"skip", "failed":"fail"}[state],
                               Package=t["package"], Test=name))
            elif t["kind"] == "vitest":
                vit.append(dict(status="passed",name=t["file"], assertionResults=[dict(fullName=name, status=state)]))
            elif t["kind"] == "playwright":
                pw.append(dict(file=t["file"].split("desktop/e2e/")[1], title=name,
                               tests=[dict(expectedStatus="passed", results=[dict(status=state)])]))
            else:
                py.append({"file": t["file"], "class": t["class"], "name": name, "status": state})
        go.extend(dict(Action="pass",Package=p) for p in {r["Package"] for r in go})
        (self.results/"go.json").write_text("".join(json.dumps(x)+"\n" for x in go))
        save(self.results/"vitest.json", dict(success=True,testResults=vit))
        save(self.results/"playwright.json", dict(errors=[],stats=dict(unexpected=0),suites=[dict(specs=pw)]))
        save(self.results/"python.json", py)

    def mark(self):
        self.items[self.key].update(synthetic="pass", evidence=[x["id"] for x in self.tests])

    def test_results(self):
        self.mark()
        good = self.probes + self.tests
        self.streams(good)
        self.run_gate()
        for t in self.tests:
            other = [u for u in good if u != t]
            for rows in (other, other + [dict(t,status="skipped")],
                         other + [dict(t,status="failed")], good + [dict(t,status="failed")]):
                with self.subTest(test=t["id"], count=len(rows)):
                    self.streams(rows)
                    self.assertIn(t["name"], self.run_gate(self.key))
        self.streams(self.probes)
        self.assertIn(self.tests[0]["name"], self.run_gate(self.key))

    def test_scope(self):
        for change in ("fixture", "missing", "probe", "shared", "extra", "duplicate"):
            scope = copy.deepcopy(self.scope)
            tests = scope[self.key]["tests"]
            if change == "fixture":
                tests[:] = [dict(t,type="fixture") for t in tests]
            elif change == "missing":
                tests.pop()
            elif change == "probe":
                tests[0].update(self.probes[0])
            elif change == "shared":
                tests[0].update(scope["R01.10"]["tests"][0], assertion="")
            elif change == "extra":
                scope["extra"] = scope[self.key]
            else:
                tests.append(tests[0])
            save(self.acc/"scope.json",scope)
            self.run_gate("extra" if change=="extra" else self.key,results=False)

    def test_final_and_evidence(self):
        self.run_gate("final",results=False,final=True)
        self.items[self.key]["synthetic"] = "pass"
        self.run_gate(self.key,results=False)
        self.mark()
        self.ledger["final"] = True
        self.run_gate("final",results=False)


if __name__ == "__main__":
    unittest.main()
