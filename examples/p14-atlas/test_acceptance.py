"""Synthetic result streams and real unittest collector integration."""
import copy
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent
REPO = ROOT.parents[1]


def module(path):
    spec = importlib.util.spec_from_file_location(path.stem, path)
    obj = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(obj)
    return obj


def save(path, obj):
    path.write_text(json.dumps(obj, ensure_ascii=False))




class Acceptance(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.repo = Path(tmp.name)
        self.root = self.repo / "examples/p14-atlas"
        self.acc = shutil.copytree(ROOT/"acceptance", self.root/"acceptance",
                                   ignore=shutil.ignore_patterns("._*"))
        self.check = module(self.acc/"check.py")
        self.results = self.repo/"results"
        self.results.mkdir()
        self.scope = json.loads((self.acc/"scope.json").read_bytes())
        self.ledger = self.check.load(self.acc/"p14.json")
        self.items = self.ledger['items']
        self.run_gate(results=False)
        self.key = "R04.14"
        self.tests = self.scope[self.key]["tests"]
        self.probes = list(self.check.PROBES.values())

    def run_gate(self, error=None, results=True, final=False):
        save(self.acc/"p14.json", self.ledger)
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

    def all_rows(self):
        return self.probes + [dict(t,kind="python") for t in self.check.mandatory()] + [
            t for t in self.tests if t["type"] != "fixture"]

    def test_results(self):
        self.mark()
        rows = self.all_rows()
        self.streams(rows)
        self.run_gate()
        t = rows[-1]
        for broken in (rows[:-1],rows[:-1]+[dict(t,status="failed")],
                       rows[:-1]+[dict(t,status="skipped")],rows+[dict(t,status="failed")],
                       self.probes):
            self.streams(broken)
            self.assertIn(t["name"] if broken != self.probes else self.tests[0]["name"],
                          self.run_gate(self.key))
        self.streams(rows)
        self.run_gate()

    def test_scope(self):
        for label, change in [
                ("core", lambda a:a.__setitem__("tests",a["tests"][:1])),
                ("e2e", lambda a:a["tests"].pop()),
                ("probe", lambda a:a["tests"][1].update(self.check.PROBES["go"])),
                ("assertion", lambda a:a["tests"][1].update(assertion="", name=self.scope["R06.15"]["tests"][1]["name"]))]:
            copy_scope = copy.deepcopy(self.scope)
            change(copy_scope[self.key])
            with self.assertRaisesRegex(ValueError,label):
                self.check.validate_scope(copy_scope)
        for key,row in self.items.items():
            if row["scope"]=="deferred":
                row["synthetic"]="pass"
                self.run_gate(key,False)
                row["synthetic"]="n/a"
        self.run_gate("final",False,True)

    def test_cases(self):
        self.key = "D/six-borrow-kinds"
        cases = self.scope[self.key]["cases"]
        self.tests = [t for c in cases for t in c["tests"]]
        self.mark()
        for repeated in (True,False):
            copy_scope = copy.deepcopy(self.scope)
            cs = copy_scope[self.key]["cases"]
            if repeated:
                cs[1]["tests"][0] = cs[0]["tests"][0]
            else:
                cs.pop(1)
            with self.assertRaisesRegex(ValueError,"#2"):
                self.check.validate_scope(copy_scope)
        unique = list({self.check.identity(t):t for t in self.all_rows()}.values())
        self.streams(unique)
        path = self.results/"playwright.json"
        doc = self.check.load(path)
        test = doc["suites"][0]["specs"][-1]["tests"][0]
        tags = [dict(type="case", description=self.key+"#"+str(i)) for i in range(1,19)]
        for annotations in (tags[:1]+tags[2:],tags+[tags[1]],tags):
            test["annotations"]=annotations
            save(path,doc)
            self.run_gate(None if annotations==tags else self.key+"#2")
        for status in ("failed","skipped"):
            self.streams([dict(t,status=status) if t==cases[1]["tests"][1] else t for t in unique])
            save(path,doc)
            self.run_gate(self.key+"#2")

    def test_collector(self):
        gate = self.check
        rows = [dict(t,status="passed") for t in gate.mandatory()]
        first = rows[0]
        for broken in ([],rows[1:],rows+[first],rows[1:]+[dict(first,status="skipped")]):
            with self.assertRaisesRegex(ValueError,first["name"]):
                gate.fixtures(broken)
        gate.fixtures(rows)
        file = self.repo/first["file"]
        file.parent.mkdir(parents=True,exist_ok=True)
        output = self.results/"python.json"
        code = "import unittest\nclass %s(unittest.TestCase):\n    def %s(self): pass\n" % (
            first["class"],first["name"])
        (file.parent/"foreign.py").write_text(code)
        for source in (None,code.replace("test_","hidden_"),
                       "import sys\nsys.path.insert(0,%r)\nfrom foreign import *\n" % str(file.parent)):
            save(output,[t for t in rows if t["file"]!=first["file"]])
            if source:
                file.write_text(source)
                subprocess.run([sys.executable,"-I",REPO/"ci/checks.py","--unittest",
                                first["file"],output],cwd=self.repo,check=True,capture_output=True)
            with self.assertRaisesRegex(ValueError,first["name"]):
                gate.fixtures(gate.load(output))


if __name__=="__main__":
    sys.path.insert(0,str(Path(__file__).resolve().parent))
    import harness
    harness.main()
