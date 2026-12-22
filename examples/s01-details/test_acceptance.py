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
        save(self.results/"playwright.json", dict(errors=[],stats=dict(unexpected=sum(
            case["tests"][0]["results"][0]["status"]=="failed" for case in pw)),suites=[dict(specs=pw)]))
        save(self.results/"python.json", py)

    def mark(self):
        self.items[self.key].update(synthetic="pass", evidence=[x["id"] for x in self.tests])

    def bad_evidence(self,fn):
        self.mark()
        self.streams(self.probes+self.tests)
        row = self.items[self.key]
        row["evidence"] = fn(row["evidence"])
        self.assertIn("evidence",self.run_gate(self.key))

    def test_object_evidence(self):
        self.bad_evidence(lambda ids:dict.fromkeys(ids,False))

    def test_nonstring_evidence(self):
        self.bad_evidence(lambda ids:[{},*ids[1:]])

    def test_duplicate_evidence(self):
        self.bad_evidence(lambda ids:ids+ids[:1])

    def test_playwright_failure(self):
        self.mark()
        pw = next(t for t in self.tests if t["kind"]=="playwright")
        self.streams(self.probes+[dict(t,status="failed") if t==pw else t for t in self.tests])
        err = self.run_gate(self.key)
        for text in (pw["file"],pw["name"],"stats.unexpected"):
            self.assertIn(text,err)

    def pending_failure(self,unexpected):
        pw=next(t for t in self.tests if t["kind"]=="playwright")
        self.streams(self.probes+[dict(pw,status="failed")])
        path=self.results/"playwright.json"
        report=self.check.load(path)
        report["stats"]["unexpected"]=unexpected
        save(path,report)
        err=self.run_gate(self.key)
        for field in (pw["file"],pw["name"],"stats.unexpected"):
            self.assertIn(field,err)
        if not unexpected:
            self.assertIn("inconsistent",err)

    def test_reject_pending_playwright(self):
        self.pending_failure(1)

    def test_reject_false_zero(self):
        self.pending_failure(0)

    def test_reject_package_skip(self):
        go=next(t for t in self.tests if t["kind"]=="go")
        self.streams(self.probes+[go])
        self.run_gate()
        path=self.results/"go.json"
        events=[json.loads(line) for line in path.read_text().splitlines()]
        for e in events:
            if e["Package"]==go["package"] and "Test" not in e:
                e["Action"]="skip"
        path.write_text("".join(json.dumps(e)+"\n" for e in events))
        err=self.run_gate(self.key)
        for field in (go["package"],go["name"],"skip"):
            self.assertIn(field,err)

    def test_reject_python_name_type(self):
        self.streams(self.probes)
        path=self.results/"python.json"
        probe=self.check.load(path)[0]
        for file,cls,good in (("examples/p11-coding/check.py","",True),
                              ("examples/p11-coding/check.py",None,False),
                              ("examples/s01-details/test_details.py","",False)):
            with self.subTest(file=file,cls=cls):
                save(path,[probe,dict(probe,file=file,name="test_plain",**{"class":cls})])
                self.run_gate(None if good else "python.json.1.class")
        save(path,[dict(probe,name=[])])
        self.run_gate("python.json.0.name")

    def collection(self,mode):
        table = self.acc/"python.json"
        rows = [dict(t,status="passed") for t in self.check.load(table)] if table.exists() else []
        scope = self.scope
        identity = next((t for t in scope[self.key]["tests"] if t["type"]=="fixture"),
                        {"name":"test_pending_details"})
        test = next((r for r in rows if r["name"]==identity["name"]),{})
        if mode in ("remove","empty","absent"):
            for key,plan in scope.items():
                if key==self.key or mode=="empty":
                    if mode=="absent":
                        identity["name"]="test_not_found"
                    else:
                        plan["tests"]=[t for t in plan["tests"] if t["type"]!="fixture"]
            save(self.acc/"scope.json",scope)
            import hashlib
            path = self.acc/"check.py"
            path.write_text(path.read_text().replace(self.check.PIN,hashlib.sha256((self.acc/"scope.json").read_bytes()).hexdigest()))
        elif mode=="delete":
            rows = [r for r in rows if r!=test]
        elif mode=="rename":
            test["name"]="test_renamed"
        elif mode=="extra":
            rows.append(dict(test,name="test_extra"))
        elif mode=="duplicate":
            rows.append(test)
        elif mode!="ok":
            test["status"]=mode
        file = self.results/"python.json"
        save(file,rows)
        p = subprocess.run([sys.executable,"-I",self.acc/"check.py","--python",file],text=True,capture_output=True)
        self.assertEqual(p.returncode,int(mode!="ok"),p.stderr)
        if mode!="ok":
            self.assertIn("test_extra" if mode=="extra" else self.key,p.stderr)
            if mode not in ("empty","remove","extra"):
                self.assertIn(identity["name"],p.stderr)

    def test_deleted(self):
        self.collection("delete")

    def test_renamed(self):
        self.collection("rename")

    def test_skipped(self):
        self.collection("skipped")

    def test_duplicate(self):
        self.collection("duplicate")

    def test_extra(self):
        self.collection("extra")

    def test_failed(self):
        self.collection("failed")

    def test_no_fixture(self):
        self.collection("remove")

    def test_empty_fixtures(self):
        self.collection("empty")

    def test_unknown_fixture(self):
        self.collection("absent")

    def test_complete(self):
        self.collection("ok")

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
