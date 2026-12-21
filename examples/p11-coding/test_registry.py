"""Exercise the same mandatory identity gate used by P11 CI."""
from pathlib import Path
import json
import runpy
import sys
import unittest
from unittest.mock import patch
from subprocess import CompletedProcess
from tempfile import TemporaryDirectory

ROOT=Path(__file__).resolve().parent
sys.dont_write_bytecode=True
sys.path.insert(0,str(ROOT))
from report import tests


class Registry(unittest.TestCase):
    def setUp(self):
        m=runpy.run_path(str(ROOT.parents[1]/"ci/checks.py"))
        self.collect=m['check_p11']
        self.verify=m["verify_p11"]
        self.scope=json.loads((ROOT/"acceptance/scope.json").read_bytes())
        self.rows=[dict(t,status="passed") for t in json.loads((ROOT/"acceptance/mandatory.json").read_bytes())]
        self.key="R06.01"
        self.entry=next(t for t in self.scope[self.key]["tests"] if t["type"]=="fixture")
        self.row=next(t for t in self.rows if all(t[k]==self.entry[k] for k in ("file","class","name")))
        self.verify(self.rows,self.scope)

    def reject(self,name=None):
        with self.assertRaisesRegex(ValueError,name or self.entry["name"]) as caught:
            self.verify(self.rows,self.scope)
        if not name:
            self.assertIn(self.key,str(caught.exception))

    def rerun(self,missing):
        prior={"file":"other/test_other.py","class":"Other","name":"old","status":"passed"}
        stale=next(t for t in self.rows if t["class"]=="Threshold" and t["name"]=="test_pre_filter")
        def run(cmd,**kwargs):
            if "--json" in cmd:
                path=cmd[2].as_posix()
                entries=[dict(name=r["class"]+"."+r["name"],outcome="passed")
                         for r in self.rows if r["file"]==path and not (missing and r==stale)]
                if path.endswith("/check.py"):
                    entries=[dict(name="raw",outcome="passed")]
                cmd[-1].write_text(json.dumps(dict(kind="python",file=path,tests=entries)))
            return CompletedProcess(cmd,0)

        with TemporaryDirectory() as tmp, patch("subprocess.run",side_effect=run):
            results=Path(tmp)
            path=results/"python.json"
            path.write_text(json.dumps([prior,stale]))
            if missing:
                with self.assertRaisesRegex(SystemExit,"R08.16.*Threshold.*test_pre_filter"):
                    self.collect(results)
                self.assertEqual(json.loads(path.read_bytes()),[prior,stale])
            missing=False
            for _ in range(2):
                self.collect(results)
                current=json.loads(path.read_bytes())
                self.assertEqual(current[0],prior)
                self.assertEqual(current.count(stale),1)
                self.assertEqual(len(current),len(self.rows)+2)
                self.verify(current,self.scope)

    def test_reject_stale_pass(self):
        self.rerun(True)

    def test_same_repeated_collection(self):
        self.rerun(False)

    def test_removed(self):
        self.rows.remove(self.row)
        self.reject()

    def test_renamed(self):
        self.row["name"]+="x"
        self.reject()

    def test_skipped(self):
        self.row["status"]="skipped"
        self.reject()

    def test_duplicate(self):
        self.rows.append(self.row)
        self.reject()

    def test_failed(self):
        self.row["status"]="failed"
        self.reject()

    def test_extra(self):
        self.rows.append(dict(self.row,name="test_extra_method"))
        self.reject("test_extra_method")

    def test_unregistered(self):
        self.scope[self.key]["tests"].remove(self.entry)
        self.reject(self.key)

    def test_unknown_fixture(self):
        self.entry["name"]="test_unknown_fixture"
        self.reject()


if __name__=="__main__":
    tests(__file__)
