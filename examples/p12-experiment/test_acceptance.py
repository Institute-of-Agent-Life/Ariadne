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


def pending(scope):
    items = {}
    for key, plan in scope.items():
        row = dict(scope=plan["scope"],synthetic="pending",evidence=[])
        if plan["scope"]=="deferred":
            row.update(synthetic="n/a",reason="本輪沒有任何聯絡被試或付款的接口，只產生材料與檢查清單")
        items[key] = row
    return dict(final=False,items=items)


class Acceptance(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.repo = Path(tmp.name)
        self.root = self.repo / "examples/p12-experiment"
        self.acc = shutil.copytree(ROOT/"acceptance", self.root/"acceptance",
                                   ignore=shutil.ignore_patterns("._*"))
        self.check = module(self.acc/"check.py")
        self.results = self.repo/"results"
        self.results.mkdir()
        self.scope = json.loads((self.acc/"scope.json").read_bytes())
        self.ledger = pending(self.scope)
        self.items = self.ledger['items']
        self.run_gate(results=False)
        self.key = "R12.11/materials"
        self.tests = self.scope[self.key]["tests"]
        self.probes = list(self.check.PROBES.values())

    def run_gate(self, error=None, results=True, final=False):
        save(self.acc/"p12.json", self.ledger)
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
        self.streams(self.probes+self.tests)
        self.run_gate()
        for t in self.tests:
            for case,mutations in [("missing",[]),("fail",[dict(t,status="failed")]),
                                   ("skip",[dict(t,status="skipped")]),
                                   ("duplicate",[t,dict(t,status="failed")]),("only probes",None)]:
                with self.subTest(test=t["id"],case=case):
                    self.streams(self.probes+([i for i in self.tests if i!=t]+mutations if mutations is not None else []))
                    message = self.run_gate(self.key)
                    if mutations is not None:
                        self.assertIn(t["name"],message)
        self.streams(self.probes+self.tests)
        self.run_gate()

    def test_scope(self):
        for case in ("fixture","missing e2e","probe","shared","missing key","scope change"):
            with self.subTest(case=case):
                scope = copy.deepcopy(self.scope)
                tests = scope[self.key]["tests"]
                if case=="fixture":
                    tests[:] = [dict(t,type="fixture") for t in tests]
                elif case=="missing e2e":
                    tests.pop()
                elif case=="probe":
                    tests[0].update(self.check.PROBES["go"])
                elif case=="shared":
                    tests[0].update(scope["R11.02"]["tests"][0],assertion="")
                elif case=="missing key":
                    del scope[self.key]
                else:
                    scope[self.key]["scope"]="deferred"
                save(self.acc/"scope.json",scope)
                self.run_gate(self.key,False)
        shutil.copyfile(ROOT/"acceptance/scope.json",self.acc/"scope.json")
        self.run_gate(results=False)

    def test_final_and_real(self):
        self.run_gate("final",False,True)
        self.ledger["final"] = True
        self.run_gate("final",False)
        self.ledger["final"] = False
        real = self.items["real-experiment"]
        real["synthetic"] = "pass"
        self.run_gate("real-experiment",False)
        real["synthetic"] = "pending"
        self.run_gate(results=False)

    def test_collector(self):
        # Exercise actual discovery, including an absent file and an uncollectable method.
        table = json.loads((self.acc/"fixture.json").read_bytes())
        target = next(e for e in table if e["file"].endswith("test_rules.py"))
        report = self.results/"python.json"
        for case in ("absent","renamed","restored"):
            with self.subTest(case=case):
                save(report,[dict(e,status="passed") for e in table if e["file"]!=target["file"]])
                if case!="absent":
                    for f in list(ROOT.glob("*.py"))+list(ROOT.glob("*.json"))+list(ROOT.glob("*.csv")):
                        if not f.name.startswith("."):
                            shutil.copyfile(f,self.root/f.name)
                    path = self.repo/target["file"]
                    if case=="renamed":
                        path.write_text(path.read_text().replace("def "+target["name"],"def absent"))
                    subprocess.run([sys.executable,"-I",REPO/"ci/checks.py","--unittest",target["file"],report],
                                   cwd=self.repo,capture_output=True,check=True)
                p = subprocess.run([sys.executable,"-I",self.acc/"check.py","--fixture",report],
                                   capture_output=True,text=True)
                self.assertEqual(p.returncode,int(case!="restored"),p.stderr)
                if case!="restored":
                    self.assertIn(target["name"],p.stderr)

    def test_discovery(self):
        # Before discovery a missing file can also break imports in other tests.
        table = json.loads((self.acc/"fixture.json").read_bytes())
        target = next(e for e in table if e["file"].endswith("test_rules.py"))
        for file in set(e["file"] for e in table):
            shutil.copyfile(REPO/file,self.repo/file)
        source = self.repo/target["file"]
        original = source.read_text()
        source.unlink()
        for state in ("missing","rename","restore"):
            if state=="rename":
                source.write_text(original.replace("def "+target["name"],"def absent"))
            if state=="restore":
                source.write_text(original)
            p = subprocess.run([sys.executable,"-I",self.acc/"check.py","--suite"],text=True,capture_output=True)
            self.assertEqual(p.returncode,int(state!="restore"),p.stderr)
            if state!="restore":
                self.assertIn(target["name"],p.stderr)
                self.assertIn(target["file"],p.stderr)

    def test_mandatory(self):
        file = self.results/"python.json"
        entries = json.loads((self.acc/"fixture.json").read_bytes())
        good = [dict(e,status="passed") for e in entries]
        def gate(rows,ok):
            save(file,rows)
            p = subprocess.run([sys.executable,"-I",self.acc/"check.py","--fixture",file],
                               text=True,capture_output=True)
            self.assertEqual(p.returncode,0 if ok else 1,p.stderr)
            if not ok:
                self.assertIn(entries[0]["name"],p.stderr)
        gate(good,True)
        for broken in ([],good[1:],good+[good[0]],[dict(good[0],status="skipped")]+good[1:],
                       [r for r in good if r["file"]!=good[0]["file"]]):
            gate(broken,False)
        gate(good,True)


if __name__ == "__main__":
    sys.path.insert(0,str(ROOT))
    import timing
    timing.main()
