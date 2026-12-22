"""Synthetic four-runner evidence, used only in temporary acceptance copies."""
import copy
import importlib.util
import json
import hashlib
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


class Acceptance(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.repo = Path(tmp.name)
        self.root = self.repo / "examples/p11-coding"
        self.acc = shutil.copytree(ROOT/"acceptance", self.root/"acceptance",
                                   ignore=shutil.ignore_patterns("._*"))
        self.check = module(self.acc/"check.py")
        self.results = self.repo/"results"
        self.results.mkdir()
        self.scope = json.loads((self.acc/"scope.json").read_bytes())
        self.ledger = dict(final=False,items={})
        for key,plan in self.scope.items():
            row=dict(scope=plan["scope"],synthetic="pending",evidence=[])
            if plan["scope"]=="deferred":
                row.update(synthetic="n/a",reason="標準庫沒有解碼器，報告「不支援的編碼」並保留原檔")
            self.ledger["items"][key]=row
        self.items = self.ledger['items']
        self.run_gate(results=False)
        self.key = "R06.01"
        self.tests = self.scope[self.key]["tests"]
        self.probes = list(self.check.PROBES.values())

    def run_gate(self, error=None, results=True, final=False):
        save(self.acc/"p11.json", self.ledger)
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
        save(self.results/"playwright.json", dict(errors=[],stats=dict(unexpected=sum(t["results"][0]["status"]=="failed" for spec in pw for t in spec["tests"])),suites=[dict(specs=pw)]))
        save(self.results/"python.json", py)

    def mark(self):
        self.items[self.key].update(synthetic="pass", evidence=[x["id"] for x in self.tests])


    def playwright_error(self,duplicate):
        self.mark()
        target=next(t for t in self.tests if t["kind"]=="playwright")
        rows=self.probes+[t for t in self.tests if duplicate or t!=target]
        self.streams(rows+[dict(target,status="failed")])
        msg=self.run_gate("R06.01")
        for token in ("desktop/e2e/p11.spec.ts","P11 R06.01 Batch","stats.unexpected"):
            self.assertIn(token,msg)
        self.streams(self.probes+self.tests)
        self.run_gate()

    def test_playwright_failed(self):
        self.playwright_error(False)

    def test_playwright_duplicate_failure(self):
        self.playwright_error(True)

    def test_reject_skipped_package(self):
        self.mark()
        self.streams(self.probes+self.tests)
        path=self.results/"go.json"
        rows=[json.loads(line) for line in path.read_text().splitlines()]
        package=next(t["package"] for t in self.tests if t["kind"]=="go")
        next(r for r in rows if "Test" not in r and r["Package"]==package)["Action"]="skip"
        path.write_text("".join(json.dumps(r)+"\n" for r in rows))
        self.assertIn(package,self.run_gate("skip"))
        self.streams(self.probes+self.tests)
        self.run_gate()

    def test_reject_evidence_object(self):
        self.mark()
        row=self.items[self.key]
        row["evidence"]=dict.fromkeys(row["evidence"],True)
        self.run_gate("R06.01 evidence",results=False)
        self.mark()
        self.run_gate(results=False)

    def test_four_reports(self):
        self.mark()
        self.streams(self.probes+self.tests)
        self.run_gate()
        for t in self.tests:
            others = self.probes+[x for x in self.tests if x!=t]
            for scenario in ([],[dict(t,status="failed")],[dict(t,status="skipped")],
                             [t,dict(t,status="failed")]):
                with self.subTest(name=t["name"],case=scenario):
                    self.streams(others+scenario)
                    msg = self.run_gate(self.key)
                    self.assertIn(t["name"],msg)
        self.streams(self.probes)
        self.assertIn(self.tests[0]["name"],self.run_gate(self.key))
        self.streams(self.probes+self.tests)
        self.run_gate()

    def test_fixed_identities(self):
        for edit in ("fixture","e2e","probe","shared"):
            scope = copy.deepcopy(self.scope)
            tests = scope[self.key]["tests"]
            if edit=="fixture":
                for t in tests:
                    t["type"]="fixture"
            elif edit=="e2e":
                tests.remove(next(t for t in tests if t["type"]=="e2e"))
            elif edit=="probe":
                tests[0].update(self.check.PROBES["go"])
            else:
                tests[0].update(scope["R06.02"]["tests"][0],assertion="")
            with self.assertRaisesRegex(ValueError,self.key):
                self.check.validate_scope(scope)
        self.check.validate_scope(self.scope)

    def test_final_and_real(self):
        self.run_gate("final",results=False,final=True)
        self.ledger["final"]=True
        self.run_gate("final requires",results=False)
        self.ledger["final"]=False
        row=self.items["real-assistant-coding"]
        row.update(synthetic="pass")
        self.run_gate("real-assistant-coding",results=False)
        proof=self.acc/"real"/"fixture.txt"
        proof.parent.mkdir()
        proof.write_text("synthetic acceptance control")
        row["real"]=dict(file="real/fixture.txt",sha256=hashlib.sha256(proof.read_bytes()).hexdigest())
        self.run_gate(results=False)
        proof.write_text("altered synthetic control")
        self.run_gate("real-assistant-coding",results=False)
        row.update(synthetic="pending")
        del row["real"]
        self.run_gate(results=False)

    def test_go_pass_without_run(self):
        self.mark()
        self.streams(self.probes+self.tests)
        path=self.results/"go.json"
        name=self.tests[0]["name"]
        path.write_text("".join(line for line in path.read_text().splitlines(True)
                                if not (name in line and json.loads(line)["Action"]=="run")))
        self.assertIn(name,self.run_gate(self.key))

    def test_shared_assertions(self):
        scope=copy.deepcopy(self.scope)
        t=scope[self.key]["tests"][0]
        other=scope["R06.02"]["tests"][0]
        t.update(other,id=t["id"])
        with self.assertRaisesRegex(ValueError,"assertion"):
            self.check.validate_scope(scope)


if __name__=="__main__":
    sys.path.insert(0,str(ROOT))
    from report import tests
    tests(__file__)
