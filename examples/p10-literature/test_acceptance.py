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
        self.root = self.repo / "examples/p10-literature"
        self.acc = shutil.copytree(ROOT/"acceptance", self.root/"acceptance",
                                   ignore=shutil.ignore_patterns("._*"))
        self.check = module(self.acc/"check.py")
        self.results = self.repo/"results"
        self.results.mkdir()
        self.scope = json.loads((self.acc/"scope.json").read_bytes())
        self.items = {}
        for key, plan in self.scope.items():
            row = dict(scope=plan["scope"],synthetic="pending",evidence=[])
            if plan["scope"]=="deferred":
                prefix = {"R04.06/ocr":"依賴後續文字辨識階段","R04.13/manuscript":"依賴後續稿件階段"}
                row.update(synthetic="n/a",reason=prefix.get(key,"追問的措辭建議")+"（"+plan["tests"][0]["assertion"]+"）")
            self.items[key] = row
        self.ledger = dict(final=False,items=self.items)
        self.run_gate(results=False)
        self.key = "R04.07"
        self.tests = self.scope[self.key]["tests"]
        self.probes = list(self.check.PROBES.values())

    def run_gate(self, error=None, results=True, final=False):
        save(self.acc/"p10.json", self.ledger)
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

    def streams(self, tests):
        go, vit, pw, py = [], [], [], []
        for t in tests:
            state = t.get("status", "passed")
            name = t["name"]
            if t["kind"] == "go":
                go.append(dict(Action={"passed":"pass", "skipped":"skip"}[state],
                               Package=t["package"], Test=name))
            elif t["kind"] == "vitest":
                vit.append(dict(name=t["file"], assertionResults=[dict(fullName=name, status=state)]))
            elif t["kind"] == "playwright":
                pw.append(dict(file=t["file"].split("desktop/e2e/")[1], title=name,
                               tests=[dict(expectedStatus="passed", results=[dict(status=state)])]))
            else:
                py.append({"file": t["file"], "class": t["class"], "name": name, "status": state})
        (self.results/"go.json").write_text("".join(json.dumps(x)+"\n" for x in go))
        save(self.results/"vitest.json", dict(testResults=vit))
        save(self.results/"playwright.json", dict(suites=[dict(specs=pw)]))
        save(self.results/"python.json", py)

    def mark(self):
        self.items[self.key].update(synthetic="pass", evidence=[x["id"] for x in self.tests])

    def test_scope_and_real(self):
        self.run_gate(results=False)
        self.run_gate("final", results=False, final=True)
        self.ledger["final"] = True
        self.run_gate("final", results=False)
        self.ledger["final"] = False
        real = self.items["R04.08/real"]
        real["synthetic"] = "pass"
        self.run_gate("R04.08/real", results=False)
        real["synthetic"] = "pending"
        removed = self.items.pop(self.key)
        self.run_gate(self.key, results=False)
        self.items[self.key] = removed
        self.run_gate(results=False)
        self.scope.pop(self.key)
        save(self.acc/"scope.json", self.scope)
        self.run_gate(self.key, results=False)

    def test_minimum(self):
        for why in ("fixture", "e2e", "probe", "shared"):
            s = copy.deepcopy(self.scope)
            row = s[self.key]
            if why == "fixture":
                row["tests"] = [t for t in row["tests"] if t["type"] == "fixture"]
            elif why == "e2e":
                row["tests"] = [t for t in row["tests"] if t["type"] != "e2e"]
            elif why == "probe":
                row["tests"][0].update(self.check.PROBES["go"])
            else:
                t = s["R04.04"]["tests"][0]
                row["tests"][0].update(t, assertion="")
            with self.subTest(why=why), self.assertRaisesRegex(ValueError, "required|probe|assertion"):
                self.check.validate_scope(s)

    def test_final_files(self):
        # Structural file check only. The placeholders never serve as execution evidence.
        self.ledger["final"] = True
        for key,row in self.items.items():
            if row["scope"]!="in_round":
                continue
            tests = self.scope[key]["tests"]
            row.update(synthetic="pass",evidence=[t["id"] for t in tests])
            for t in tests:
                path = (self.repo/t["package"].split(self.check.MODULE)[1]/"fixture_test.go"
                        if t["kind"]=="go" else self.repo/t["file"])
                path.parent.mkdir(parents=True,exist_ok=True)
                path.touch()
        self.run_gate(results=False,final=True)
        self.streams(self.probes + [t for row in self.scope.values() if row["scope"]=="in_round"
                                    for t in row["tests"]])
        self.run_gate(final=True)
        file = self.repo/"desktop/e2e/p10.spec.ts"
        file.unlink()
        self.run_gate("missing file",results=False,final=True)
        file.touch()
        self.run_gate(final=True)
        self.items["T05"]["evidence"].pop()
        self.run_gate("T05 evidence",results=False)

    def test_python_statuses(self):
        ci = module(REPO/"ci/checks.py")
        source = """import unittest
class Status(unittest.TestCase):
    def test_pass(self): pass
    def test_fail(self): self.fail()
    def test_error(self): raise ValueError()
    @unittest.skip("synthetic")
    def test_skip(self): pass
    @unittest.expectedFailure
    def test_expected(self): self.fail()
"""
        (self.repo/"test_status.py").write_text(source)
        p = subprocess.run([sys.executable,"-I",ci.__file__,"--unittest","test_status.py",
                            self.results/"python.json"],cwd=self.repo,capture_output=True)
        self.assertNotEqual(p.returncode,0)
        rows = json.loads((self.results/"python.json").read_bytes())
        self.assertEqual(len(rows),5)
        self.assertEqual({r["name"]:r["status"] for r in rows},
                         dict(test_pass="passed",test_skip="skipped",test_fail="failed",
                              test_error="error",test_expected="expected_failure"))

    def test_results(self):
        self.mark()
        all_tests = self.probes + self.tests
        self.streams(all_tests)
        self.run_gate()
        for i, t in enumerate(all_tests):
            for change in ("absent", "skipped", "other", "duplicate"):
                with self.subTest(kind=t["kind"], change=change):
                    altered = copy.deepcopy(all_tests)
                    if change == "absent":
                        altered.pop(i)
                    elif change == "duplicate":
                        altered.append(t)
                    elif change == "other":
                        altered[i]["package" if "package" in t else "file"] += ".other"
                    else:
                        altered[i]["status"] = change
                    self.streams(altered)
                    self.run_gate(t["kind"] + " ")

    def test_python_binding(self):
        ci = module(REPO/"ci/checks.py")
        self.mark()
        fixture, = [t for t in self.tests if t["type"] == "fixture"]
        file = self.repo/fixture["file"]
        source = (REPO/fixture["file"]).read_text()
        method = "    def "+fixture["name"]+"("
        self.assertIn(method, source)
        for mode in ("pass", "skip", "delete", "move"):
            with self.subTest(mode=mode):
                self.streams(self.probes+[t for t in self.tests if t != fixture])
                path = file if mode != "move" else file.with_name("test_moved.py")
                file.unlink(missing_ok=True)
                path.write_text(source.replace(method, {
                    "skip": '    @unittest.skip("synthetic")\n'+method,
                    "delete": method.replace("test_", "deleted_")
                }.get(mode, method)))
                shutil.copyfile(ROOT/"numbers_check.py", self.root/"numbers_check.py")
                ci.collect_python(path.relative_to(self.repo), self.results, cwd=self.repo)
                rows = json.loads((self.results/"python.json").read_bytes())
                self.assertEqual(len(rows), len({(r["file"], r["class"], r["name"]) for r in rows}))
                self.run_gate(None if mode == "pass" else fixture["name"])

    def test_go_names(self):
        key = "R04.06/page-image"
        self.check.validate_scope(self.scope)
        self.scope[key]["tests"][0]["name"] = "TestP10_R04_06_page-image_Scan"
        with self.assertRaisesRegex(ValueError,key):
            self.check.validate_scope(self.scope)

    def test_go_diagnostics(self):
        import os
        shutil.copyfile(REPO/"go.mod",self.repo/"go.mod")
        for name in ("internal/bounds","examples/p03-bounds"):
            shutil.copytree(REPO/name,self.repo/name,ignore=shutil.ignore_patterns("._*"))
        f = self.repo/"internal/bounds/bounds_test.go"
        original = f.read_text()
        name = "TestLimitAndConstraints"
        signature = "func "+name+"(t *testing.T) {"
        self.assertIn(signature,original)
        code = """
from pathlib import Path
import runpy,sys,tempfile
with tempfile.TemporaryDirectory() as tmp:
    runpy.run_path(sys.argv[1])["check_go"]([Path("go.mod")],Path(tmp))
"""
        for change, message in [("", "internal/bounds"), ('t.Fatal("r7 control")',"r7 control"),
                                ("undefinedR7(t)","undefinedR7"), ("","internal/bounds")]:
            with self.subTest(change=change):
                f.write_text(original.replace(signature,signature+"\n"+change))
                env = dict(os.environ)
                env.pop("ARIADNE_CI_RESULTS",None)
                p = subprocess.run([sys.executable,"-I","-c",code,REPO/"ci/checks.py"],
                                   cwd=self.repo,capture_output=True,text=True,env=env)
                text = p.stdout+p.stderr
                self.assertEqual(p.returncode,int(bool(change)),text)
                self.assertIn("go test",text)
                self.assertIn("internal/bounds",text)
                self.assertIn(message,text)
                if change:
                    self.assertIn("bounds_test.go:",text)
                if change.startswith("t.Fatal"):
                    self.assertIn(name,text)
                    self.assertEqual(text.count("r7 control"),1)

    def test_empty_attempt(self):
        self.streams(self.probes)
        self.run_gate()
        path = self.results/"playwright.json"
        obj = json.loads(path.read_bytes())
        attempts = obj["suites"][0]["specs"][0]["tests"]
        for results in ([],[dict(status="skipped")],[dict(status="passed")]):
            attempts.append(dict(expectedStatus="passed",results=results))
            save(path,obj)
            self.run_gate(self.check.PROBES["playwright"]["name"])
            attempts.pop()
            save(path,obj)
            self.run_gate()
        obj["suites"][0]["specs"].append(dict(file="extra.spec.ts",title="extra",
                                             tests=[dict(expectedStatus="passed",results=[])]))
        save(path,obj)
        self.run_gate("extra.spec.ts")

    def test_nested_desktop(self):
        self.streams(self.probes)
        self.run_gate()
        path = self.results/"vitest.json"
        obj = json.loads(path.read_bytes())
        ci = module(REPO/"ci/checks.py")
        desktop = self.repo/"desktop"
        for nested in (False,True,False):
            actual = desktop/("another/desktop" if nested else ".")/"test/core.test.ts"
            obj["testResults"][0]["name"] = str(actual)
            save(path,obj)
            ci.normalize_vitest(path,desktop)
            self.run_gate(self.check.PROBES["vitest"]["name"] if nested else None)

    def test_reimport(self):
        ci = module(REPO/"ci/checks.py")
        self.mark()
        fixture, = [t for t in self.tests if t["type"]=="fixture"]
        self.streams(self.probes+[t for t in self.tests if t!=fixture])
        file = self.repo/fixture["file"]
        moved = file.with_name("test_moved.py")
        shutil.copyfile(ROOT/"numbers_check.py",self.root/"numbers_check.py")
        shutil.copyfile(REPO/fixture["file"],moved)
        file.write_text("import sys\nfrom pathlib import Path\nsys.path.insert(0,str(Path(__file__).parent))\n"
                        "from test_moved import Numbers\n")
        ci.collect_python(file.relative_to(self.repo),self.results,cwd=self.repo)
        self.run_gate(fixture["name"])
        ci.collect_python(moved.relative_to(self.repo),self.results,cwd=self.repo)
        rows = json.loads((self.results/"python.json").read_bytes())
        self.assertEqual([r["file"] for r in rows if r["name"]==fixture["name"]],
                         [moved.relative_to(self.repo).as_posix()])
        self.run_gate(fixture["name"])


if __name__ == "__main__":
    unittest.main()
