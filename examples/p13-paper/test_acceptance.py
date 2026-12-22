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
            row.update(synthetic="n/a",reason="由助手候選承擔，沒有可核對的預期")
        items[key] = row
    return dict(final=False,items=items)


class Acceptance(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.repo = Path(tmp.name)
        self.root = self.repo / "examples/p13-paper"
        self.acc = shutil.copytree(ROOT/"acceptance", self.root/"acceptance",
                                   ignore=shutil.ignore_patterns("._*"))
        self.check = module(self.acc/"check.py")
        self.results = self.repo/"results"
        self.results.mkdir()
        self.scope = json.loads((self.acc/"scope.json").read_bytes())
        self.ledger = pending(self.scope)
        self.items = self.ledger['items']
        self.run_gate(results=False)
        self.key = "C17/unbound-direction-word"
        self.tests = self.scope[self.key]["tests"]
        self.probes = list(self.check.PROBES.values())

    def run_gate(self, error=None, results=True, final=False):
        save(self.acc/"p13.json", self.ledger)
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
        save(self.results/"playwright.json", dict(errors=[],stats=dict(unexpected=sum(x["tests"][0]["results"][0]["status"]=="failed" for x in pw)),suites=[dict(specs=pw)]))
        save(self.results/"python.json", py)

    def mark(self):
        self.items[self.key].update(synthetic="pass", evidence=[x["id"] for x in self.tests])

    def combined_error(self,problem):
        self.mark()
        self.streams(self.probes+self.tests)
        self.run_gate()
        go=problem.startswith("package")
        kind="go" if go else "playwright"
        test=next(x for x in self.tests if x["kind"]==kind)
        path=self.results/(kind+".json")
        if go:
            rows=[json.loads(line) for line in path.read_text().splitlines()]
            suite=next(row for row in rows if row["Package"]==test["package"] and "Test" not in row)
            if problem=="package failed":
                suite["Action"]="fail"
            else:
                rows.append(suite)
            path.write_text("".join(json.dumps(x)+"\n" for x in rows))
        else:
            report=json.loads(path.read_bytes())
            specs=report["suites"][0]["specs"]
            spec=next(x for x in specs if x["title"]==test["name"])
            if problem=="no stats":
                del report["stats"]
            elif problem=="no unexpected":
                del report["stats"]["unexpected"]
            else:
                report["stats"]["unexpected"]=1
                if problem=="missing":
                    specs.remove(spec)
                else:
                    specs.append(spec)
            save(path,report)
        message=self.run_gate(self.key)
        self.assertIn(test["name"],message)
        self.assertIn(test["package" if go else "file"],message)
        if not go:
            self.assertIn("stats",message)

    def test_reject_package_duplicate(self):
        self.combined_error("package duplicate")

    def test_reject_package_failed(self):
        self.combined_error("package failed")

    def test_reject_missing_and_stats(self):
        self.combined_error("missing")

    def test_reject_duplicate_and_stats(self):
        self.combined_error("duplicate")

    def test_reject_missing_stats(self):
        self.combined_error("no stats")

    def test_reject_missing_unexpected(self):
        self.combined_error("no unexpected")

    def test_scope(self):
        self.run_gate("final required", results=False, final=True)
        saved=(self.acc/"scope.json").read_bytes()
        broken=copy.deepcopy(self.scope)
        del broken[self.key]
        save(self.acc/"scope.json",broken)
        self.run_gate(self.key,results=False)
        (self.acc/"scope.json").write_bytes(saved)
        self.run_gate(results=False)
        del self.items[self.key]
        self.run_gate(self.key, results=False)
        self.ledger = pending(self.scope)
        self.ledger["items"]["real-paper"].update(synthetic="pass")
        self.run_gate("real-paper", results=False)
        for fault in ("fixture", "e2e", "probe", "shared"):
            with self.subTest(fault=fault):
                scope = copy.deepcopy(self.scope)
                row = scope[self.key]
                if fault in ("fixture","e2e"):
                    row["tests"] = [t for t in row["tests"] if t["type"] not in
                                    (["core","e2e"] if fault=="fixture" else ["e2e"])]
                elif fault=="probe":
                    row["tests"][0].update(self.check.PROBES["go"])
                else:
                    row["tests"][0] = dict(scope["R16.01"]["tests"][0], assertion="")
                with self.assertRaisesRegex(ValueError,self.key):
                    self.check.validate_scope(scope)

    def go_fault(self, fault):
        self.mark()
        self.streams(self.probes+self.tests)
        self.run_gate()
        t=next(t for t in self.tests if t["kind"]=="go")
        path=self.results/"go.json"
        rows=list(map(json.loads,path.read_bytes().splitlines()))
        i=next(i for i,r in enumerate(rows) if r.get("Test")==t["name"])
        if fault=="missing":
            rows.pop(i)
        if fault=="reverse":
            rows[i],rows[i+1]=rows[i+1],rows[i]
        if fault=="skip":
            next(r for r in rows if r["Package"]==t["package"] and not r.get("Test"))["Action"]="skip"
        if fault=="duplicate":
            rows.insert(i+2,rows[i+1])
        if fault=="package_unfinished":
            rows=[r for r in rows if r["Package"]!=t["package"] or r.get("Test")]
        if fault=="unfinished":
            rows.pop(i+1)
        path.write_text("".join(json.dumps(x)+"\n" for x in rows))
        self.assertIn(t["name"],self.run_gate(self.key))
        self.streams(self.probes+self.tests)
        self.run_gate()

    def test_missing_run(self):
        self.go_fault("missing")

    def test_orphan_pass(self):
        self.go_fault("reverse")

    def test_skipped_package(self):
        self.go_fault("skip")

    def test_duplicate_terminal(self):
        self.go_fault("duplicate")

    def test_package_unfinished(self):
        self.go_fault("package_unfinished")

    def test_unfinished(self):
        self.go_fault("unfinished")

    def test_playwright_failure(self):
        self.mark()
        t=next(t for t in self.tests if t["kind"]=="playwright")
        self.streams(self.probes+[dict(x,status="failed") if x==t else x for x in self.tests])
        err=self.run_gate(self.key)
        for token in (t["file"],t["name"],"stats.unexpected"):
            self.assertIn(token,err)


    def test_results(self):
        self.mark()
        full = self.probes+self.tests
        self.streams(full)
        self.run_gate()
        for t in self.tests:
            for state in ("missing","skipped","failed","duplicate","probes"):
                with self.subTest(name=t["name"],state=state):
                    bad = [x for x in full if x!=t]
                    if state=="probes":
                        bad = self.probes
                    elif state=="duplicate":
                        bad = full+[dict(t,status="failed")]
                    elif state!="missing":
                        bad.append(dict(t,status=state))
                    self.streams(bad)
                    error = self.run_gate(self.key)
                    if state!="probes":
                        self.assertIn(t["name"],error)
        self.streams(full)
        self.run_gate()

    def missing_method(self,mutation):
        ci=module(REPO/"ci/checks.py")
        identity=next(t for t in self.tests if t["type"]=="fixture")
        script=Path(identity["file"])
        path=self.repo/script
        name=identity["name"]
        rows=[dict(t,status="passed") for t in self.check.load(self.acc/"fixtures.json")
              if t["name"]!=name]
        header="import unittest\nclass "+identity["class"]+"(unittest.TestCase):\n    def test_other(self): pass\n"
        method="    def "+name+"(self): pass\n"
        for fault in ("normal",mutation,"restored"):
            source={"deleted":"","renamed":method.replace(name,"disabled_"+name),
                    "skipped":"    @unittest.skip('synthetic')\n"+method}.get(fault,method)
            path.write_text(header+source)
            save(self.results/"python.json",rows)
            ci.collect_python(script,self.results,cwd=self.repo)
            proc=subprocess.run([sys.executable,"-I",self.acc/"check.py","--fixtures",self.results/"python.json"],
                                capture_output=True,text=True)
            if fault==mutation:
                self.assertEqual(proc.returncode,1,proc.stdout)
                self.assertIn(name,proc.stderr)
                print(fault,proc.returncode,proc.stderr.strip())
            else:
                self.assertEqual(proc.returncode,0,proc.stderr)

    def test_method_deleted(self):
        self.missing_method("deleted")

    def test_method_renamed(self):
        self.missing_method("renamed")

    def test_method_skipped(self):
        self.missing_method("skipped")

    def test_unpinned_fixture(self):
        t=next(t for t in self.tests if t["type"]=="fixture")
        t["name"]="test_missing_method"
        save(self.acc/"scope.json",self.scope)
        rows=[dict(t,status="passed") for t in self.check.load(self.acc/"fixtures.json")]
        with self.assertRaisesRegex(ValueError,self.key+".*test_missing_method"):
            self.check.verify_fixture(rows)

    def test_missing_fixture(self):
        self.scope[self.key]["tests"]=[x for x in self.tests if x["type"]!="fixture"]
        save(self.acc/"scope.json",self.scope)
        rows=[dict(t,status="passed") for t in self.check.load(self.acc/"fixtures.json")]
        with self.assertRaisesRegex(ValueError,self.key+".*missing fixture"):
            self.check.verify_fixture(rows)

    def test_collection(self):
        ci = module(REPO/"ci/checks.py")
        script = Path("examples/p13-paper/test_paper.py")
        row = {"file":script.as_posix(),"class":"Paper","name":"test_live","status":"passed"}
        verify = self.check.verify_fixture
        expected = self.check.load(self.acc/"fixtures.json")
        ok = [dict(x,status="passed") for x in expected]
        verify(ok)
        other = [x for x in ok if x!=row]
        source = "import unittest\nclass Paper(unittest.TestCase):\n    def test_live(self): pass\n"
        (self.root/"other.py").write_text(source)
        for kind in ("normal","deleted","renamed","imported","empty","skipped","duplicate"):
            with self.subTest(kind=kind):
                path = self.repo/script
                path.write_text(source)
                if kind=="deleted":
                    path.unlink()
                if kind=="renamed":
                    path.write_text(source.replace("test_live","disabled_live"))
                if kind=="imported":
                    path.write_text("import sys, pathlib\nsys.path.insert(0,str(pathlib.Path(__file__).parent))\nfrom other import Paper\n")
                if kind=="skipped":
                    path.write_text(source.replace("def test_live","@unittest.skip('synthetic')\n    def test_live"))
                save(self.results/"python.json",other if kind!="empty" else [])
                if path.exists() and kind!="empty":
                    ci.collect_python(script,self.results,cwd=self.repo)
                rows = self.check.load(self.results/"python.json")
                if kind=="normal":
                    verify(rows)
                else:
                    with self.assertRaisesRegex(ValueError,"test_live" if kind!="empty" else "test_"):
                        verify(rows+([row] if kind=="duplicate" else []))


if __name__=="__main__":
    unittest.main()
