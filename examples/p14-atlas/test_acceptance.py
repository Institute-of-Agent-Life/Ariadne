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
        self.acc = self.root/"acceptance"
        self.acc.mkdir(parents=True)
        for name in ("check.py","scope.json","mandatory.json"):
            shutil.copyfile(ROOT/"acceptance"/name,self.acc/name)
        self.check = module(self.acc/"check.py")
        self.results = self.repo/"results"
        self.results.mkdir()
        self.scope = json.loads((self.acc/"scope.json").read_bytes())
        self.ledger = dict(final=False,items={
            k:dict(scope="in_round",synthetic="pending",evidence=[]) if row["scope"]=="in_round" else
            dict(scope="deferred",synthetic="n/a",evidence=[],reason=self.check.REASON)
            for k,row in self.scope.items()})
        self.items = self.ledger['items']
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
        save(self.results/"playwright.json", dict(errors=[],stats=dict(unexpected=sum(
            spec["tests"][0]["results"][0]["status"]=="failed" for spec in pw)),suites=[dict(specs=pw)]))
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
                ("probe", lambda a:next(t for t in a["tests"] if t["type"]=="core").update(self.check.PROBES["go"])),
                ("assertion", lambda a:next(t for t in a["tests"] if t["type"]=="core").update(assertion="", name=next(t for t in self.scope["R06.15"]["tests"] if t["type"]=="core")["name"]))]:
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

    def fixture_problem(self,mode):
        gate=self.check
        rows=[dict(t,status="passed") for t in gate.mandatory()]
        target=self.tests[0]
        i=next(i for i,r in enumerate(rows) if r["name"]==target["name"])
        if mode=="duplicate":
            rows.append(rows[i])
        elif mode=="skip":
            rows[i]["status"]="skipped"
        elif mode=="rename":
            rows[i]["name"]+="Renamed"
        else:
            rows.pop(i)
        with self.assertRaises(ValueError) as exc:
            gate.fixtures(rows)
        self.assertIn(self.key,str(exc.exception))
        self.assertIn(target["name"],str(exc.exception))

    def test_fixture_deleted(self):
        self.fixture_problem("delete")

    def test_fixture_renamed(self):
        self.fixture_problem("rename")

    def test_fixture_skipped(self):
        self.fixture_problem("skip")

    def test_fixture_duplicate(self):
        self.fixture_problem("duplicate")

    def test_fixture_unlisted(self):
        self.tests[0]["name"]="test_absent"
        with self.assertRaisesRegex(ValueError,self.key+".*test_absent"):
            self.check.validate_scope(self.scope)

    def test_failed_shared_annotation_stats(self):
        self.key="D/six-borrow-kinds"
        cases=self.scope[self.key]["cases"]
        self.tests=[t for c in cases for t in c["tests"]]
        self.mark()
        rows=list({self.check.identity(t):t for t in self.all_rows()}.values())
        ui=next(t for t in cases[0]["tests"] if t["type"]=="e2e")
        for failed in (True,False):
            self.streams([dict(t,status="failed") if failed and self.check.identity(t)==self.check.identity(ui) else t for t in rows])
            path=self.results/"playwright.json"
            doc=self.check.load(path)
            spec=next(s for s in doc["suites"][0]["specs"] if s["title"]==ui["name"])
            spec["tests"][0]["annotations"]=[dict(type="case",description=c["id"])
                                              for c in cases[int(failed):]]
            save(path,doc)
            if failed:
                text=self.run_gate(cases[0]["id"])
                for token in (ui["file"],ui["name"],"failed","annotation","stats.unexpected"):
                    self.assertIn(token,text)
            else:
                self.run_gate()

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
            self.streams([dict(t,status=status) if t==next(t for t in cases[1]["tests"] if t["type"]=="core") else t for t in unique])
            save(path,doc)
            self.run_gate(self.key+"#2")

    def progress(self,count,final):
        rows = self.probes+[dict(t,kind="python") for t in self.check.mandatory()]
        keys = [k for k,r in self.scope.items() if r["scope"]=="in_round"]
        self.ledger["final"]=final
        for key in keys[:count]:
            self.key=key
            self.tests=[t for _,g in self.check.groups(key,self.scope[key]) for t in g["tests"]]
            self.mark()
            for t in self.tests:
                if t["type"]!="fixture":
                    rows.append(t)
                path=(self.repo/t["package"].split(self.check.MODULE)[1]/"synthetic_test.go"
                      if t["kind"]=="go" else self.repo/t["file"])
                path.parent.mkdir(parents=True,exist_ok=True)
                path.touch()
        unique=list({self.check.identity(t):t for t in rows}.values())
        self.streams(unique)
        path=self.results/"playwright.json"
        report=self.check.load(path)
        for spec in report["suites"][0]["specs"]:
            spec["tests"][0]["annotations"]=[dict(type="case",description=t["annotation"]) for t in rows
                                              if t["name"]==spec["title"] and "annotation" in t]
        save(path,report)
        if final:
            for phase in ("p10","p11","p12","p13"):
                f=self.repo/"examples"/(phase+"-synthetic")/"acceptance"/(phase+".json")
                f.parent.mkdir(parents=True)
                save(f,dict(final=True))
        self.run_gate(final=final)
        first=self.scope["R04.14"]["tests"][0]
        path=self.results/"python.json"
        prior=self.check.load(path)
        save(path,[r for r in prior if r["name"]!=first["name"]])
        self.assertIn(first["name"],self.run_gate("R04.14"))
        save(path,prior)
        if final:
            f.unlink()
            self.run_gate("p13 final")
            save(f,dict(final=True))
            (self.repo/first["file"]).unlink()
            self.run_gate("missing file")
            (self.repo/first["file"]).touch()
        self.run_gate()

    def test_pending(self):
        self.progress(0,False)

    def test_two_pass(self):
        self.progress(2,False)

    def test_all_pass(self):
        self.progress(143,False)

    def test_final(self):
        self.progress(143,True)

    def test_evidence_object(self):
        self.mark()
        self.items[self.key]["evidence"]=dict.fromkeys(self.items[self.key]["evidence"])
        self.run_gate("evidence",False)

    def failed_ui(self,duplicate):
        self.mark()
        rows=self.all_rows()
        last=rows[-1]
        self.streams((rows if duplicate else rows[:-1])+[dict(last,status="failed")])
        err=self.run_gate(self.key)
        for text in (last["file"],last["name"],"stats.unexpected"):
            self.assertIn(text,err)

    def test_failed_playwright(self):
        self.failed_ui(False)

    def test_duplicate_failed_playwright(self):
        self.failed_ui(True)

    def go_fault(self,mode):
        self.mark()
        rows=self.all_rows()
        self.streams(rows)
        path=self.results/"go.json"
        data=[json.loads(line) for line in path.read_bytes().splitlines()]
        t=next(t for t in self.tests if t["type"]=="core")
        event=next(r for r in data if r.get("Test")==t["name"] and r["Action"]=="pass")
        if mode=="run":
            data.remove(next(r for r in data if r.get("Test")==t["name"] and r["Action"]=="run"))
        elif mode=="duplicate":
            data.insert(data.index(event),event)
        elif mode=="terminal":
            data.remove(event)
        else:
            next(r for r in data if "Test" not in r and r["Package"]==t["package"])["Action"]="skip"
        path.write_text("".join(json.dumps(x)+"\n" for x in data))
        self.assertIn(t["name"],self.run_gate(self.key))

    def test_go_missing_run(self):
        self.go_fault("run")

    def test_go_duplicate_terminal(self):
        self.go_fault("duplicate")

    def test_go_missing_terminal(self):
        self.go_fault("terminal")

    def test_go_skipped_package(self):
        self.go_fault("package")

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
