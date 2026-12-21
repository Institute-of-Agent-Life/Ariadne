"""Synthetic result streams, deliberately isolated from product evidence."""
import json
import os
from pathlib import Path
import runpy
import shutil
import subprocess
import sys
import tempfile
import unittest

sys.dont_write_bytecode=True
ROOT=Path(__file__).resolve().parent
sys.path.insert(0,str(ROOT))


def save(path,obj):
    path.write_text(json.dumps(obj,ensure_ascii=False))


class Ledger(unittest.TestCase):
    def setUp(self):
        tmp=tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.home=Path(tmp.name)
        self.acc=shutil.copytree(ROOT/"acceptance",self.home/"acceptance",ignore=shutil.ignore_patterns("._*"))
        self.results=self.home/"results"
        self.results.mkdir()
        self.check=runpy.run_path(str(self.acc/"check.py"))
        self.scope=json.loads((self.acc/"scope.json").read_bytes())
        self.doc=json.loads((self.acc/"p15.json").read_bytes())
        self.key="V159/01"
        self.detail=self.key+"#2"
        self.tests=self.scope[self.key]["tests"]
        self.probes=self.check["PROBES"]
        self.rows=[dict(r,status="passed") for r in json.loads((self.acc/"mandatory.json").read_bytes())]
        self.go=[self.probes["go"]]+[t for t in self.tests if t["type"]=="core"]
        self.annotations=[dict(type="case",description=t["annotation"]) for t in self.tests if t["type"]=="e2e"]
        self.doc["items"][self.key].update(synthetic="pass",evidence=[t["id"] for t in self.tests])

    def streams(self):
        go=[]
        for pkg in sorted(set(t["package"] for t in self.go)):
            for t in self.go:
                if t["package"]==pkg:
                    for event in ("run",t.get("status","pass")):
                        go.append(dict(Package=pkg,Test=t["name"],Action=event))
            go.append(dict(Package=pkg,Action="pass"))
        (self.results/"go.json").write_text("".join(json.dumps(e)+"\n" for e in go))
        vit=self.probes["vitest"]
        save(self.results/"vitest.json",dict(success=True,testResults=[dict(name=vit["file"],status="passed",
             assertionResults=[dict(fullName=vit["name"],status="passed")])]))
        specs=[]
        for t in [self.probes["playwright"],self.tests[2]]:
            specs.append(dict(file=t["file"][len("desktop/e2e/"):],title=t["name"],
                         tests=[dict(expectedStatus="passed",results=[dict(status="passed",
                         annotations=self.annotations if t==self.tests[2] else [])])]))
        save(self.results/"playwright.json",dict(suites=[dict(specs=specs)]))
        save(self.results/"python.json",self.rows+[dict(self.probes["python"],status="passed")])

    def run_gate(self,*errors,results=True):
        save(self.acc/"p15.json",self.doc)
        args=[sys.executable,"-I",self.acc/"check.py"]
        if results:
            self.streams()
            args+=["--results",self.results]
        p=subprocess.run(args,text=True,capture_output=True)
        self.assertEqual(p.returncode,int(bool(errors)),p.stderr)
        for e in errors:
            self.assertIn(e,p.stderr)
        if not errors and not results:
            self.assertIn("未驗證執行結果",p.stdout)

    def test_valid_streams(self):
        self.run_gate(results=False)
        self.run_gate()

    def test_failed_case(self):
        self.go[2]["status"]="fail"
        self.run_gate(self.detail,self.go[2]["name"])

    def test_skipped(self):
        self.go[2]["status"]="skip"
        self.run_gate(self.detail,self.go[2]["name"])

    def test_missing(self):
        t=self.go.pop(2)
        self.run_gate(self.detail,t["name"])

    def test_duplicate_failed(self):
        self.go.append(dict(self.go[2],status="fail"))
        self.run_gate(self.detail,self.go[2]["name"])

    def test_probes_only(self):
        self.go=self.go[:1]
        self.run_gate(self.key+"#1",self.tests[1]["name"])

    def test_annotation_missing(self):
        self.annotations.pop(1)
        self.run_gate(self.detail,"annotation")

    def test_annotation_duplicate(self):
        self.annotations.append(self.annotations[1])
        self.run_gate(self.detail,"annotation")

    def test_deferred(self):
        for key,item in self.doc["items"].items():
            if item["scope"]=="deferred":
                item["synthetic"]="pass"
                self.run_gate(key,"deferred",results=False)
                item["synthetic"]="pending"

    def test_scope_faults(self):
        cases=self.scope[self.key]["cases"]
        for what in ["fixture","e2e","probe","assertion","duplicate","missing"]:
            scope=json.loads((self.acc/"scope.json").read_bytes())
            cases=scope[self.key]["cases"]
            tests=cases[1]["tests"]
            if what=="fixture":
                del tests[1:]
            elif what=="e2e":
                tests.pop()
            elif what=="probe":
                tests[1].update(self.probes["go"])
            elif what=="assertion":
                tests[2]["assertion"]=""
            elif what=="duplicate":
                tests[0]["name"]=cases[0]["tests"][0]["name"]
            else:
                del cases[1]
            with self.assertRaisesRegex(ValueError,self.detail):
                self.check["validate_scope"](scope)

    def test_mandatory(self):
        verify=self.check["mandatory"]
        for rows in ([],self.rows[1:],self.rows+[self.rows[0]],[dict(self.rows[0],status="skipped")]+self.rows[1:]):
            with self.assertRaisesRegex(ValueError,self.rows[0]["name"] if rows else "Check action missing"):
                verify(rows)

    def collector(self,mode):
        repo=ROOT.parents[1]
        first=next(r for r in self.rows if r["file"].endswith("/test_fixture.py"))
        path=self.home/first["file"]
        path.parent.mkdir(parents=True)
        code="import unittest\nclass "+first["class"]+"(unittest.TestCase):\n    def "+first["name"]+"(self): pass\n"
        if mode=="foreign":
            (path.parent/"foreign.py").write_text(code)
            path.write_text("import sys,unittest\nsys.path.insert(0,"+repr(str(path.parent))+")\nfrom foreign import Fixture\nif __name__=='__main__': unittest.main()")
            subprocess.run([sys.executable,"-I","-B",path],check=True,capture_output=True)
        elif mode=="rename":
            path.write_text(code.replace("def test_","def hidden_"))
        output=self.results/"python.json"
        save(output,[r for r in self.rows if r!=first])
        for f in path.parent.glob("test_*.py"):
            subprocess.run([sys.executable,"-I",repo/"ci/checks.py","--unittest",f.relative_to(self.home),output],
                           cwd=self.home,check=True,capture_output=True)
        with self.assertRaisesRegex(ValueError,first["name"]):
            self.check["mandatory"](json.loads(output.read_bytes()))

    def test_removed_file(self):
        self.collector("remove")

    def test_renamed_method(self):
        self.collector("rename")

    def test_imported_class(self):
        self.collector("foreign")


if __name__=="__main__":
    import report
    report.run()
