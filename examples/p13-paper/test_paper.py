"""Synthetic P13 integration and counterexamples."""
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent
sys.dont_write_bytecode = True
sys.path.insert(0, str(ROOT))


def execute(path, *args):
    return subprocess.run([sys.executable, "-I", path, *args], text=True,
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT)


def snapshot(root):
    return {p.relative_to(root): hashlib.sha256(p.read_bytes()).digest()
            for p in root.rglob("*") if p.is_file()}


class Paper(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        import live
        tmp=tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.archive=live.verify(ROOT,Path(tmp.name))

    def test_live(self):
        import live
        self.assertEqual(str(live.verify_outputs(self.archive,ROOT/"new.csv",False)),"0.215")

    def archive_error(self,case):
        import records
        with tempfile.TemporaryDirectory() as tmp:
            folder=shutil.copytree(self.archive,Path(tmp)/"probe")
            path=folder/"run.json"
            original=path.read_bytes()
            data=records.loads(original,str(path))
            run=data["run_id"]
            row=data["outputs"][0]
            if case=="run_id":
                data["run_id"]+="X"
            elif case=="sha256":
                row["sha256"]="0"*64
            else:
                output=folder/"outputs"/row["path"]
                raw=output.read_bytes()
                output.write_bytes(raw+b"x")
            path.write_bytes(records.canonical(data))
            with self.assertRaisesRegex(ValueError,"run.json.*"+case):
                records.archive(folder,run,records.sha(path.read_bytes()))
            path.write_bytes(original)
            if case=="bytes":
                output.write_bytes(raw)
            self.assertEqual(records.archive(folder,run,records.sha(original))["run"],run)

    def test_reject_archive_identity(self):
        self.archive_error("run_id")

    def test_reject_archive_output_digest(self):
        self.archive_error("sha256")

    def test_reject_archive_content(self):
        self.archive_error("bytes")

    def corrupt(self,file,old,new,reason):
        import live
        with tempfile.TemporaryDirectory() as tmp:
            run=Path(tmp)
            shutil.copytree(self.archive/"outputs",run/"outputs")
            path=run/"outputs/out"/file
            raw=path.read_bytes()
            self.assertIn(old,raw)
            path.write_bytes(raw.replace(old,new,1))
            with self.assertRaisesRegex(ValueError,reason):
                live.verify_outputs(run,ROOT/"new.csv",False)
            path.write_bytes(raw)
            live.verify_outputs(run,ROOT/"new.csv",False)

    def test_unit_underscore(self):
        self.corrupt("unit.csv",b",0.2\n",b",0.2_0\n","unit.csv.*score")

    def test_report_duplicate(self):
        self.corrupt("report.json",b"{",b'{"n":4,',"report.json.*n.*duplicate")

    def test_report_nonfinite(self):
        self.corrupt("report.json",b"0.215",b"NaN","report.json.*nonfinite")

    def test_report_bool(self):
        self.corrupt("report.json",b'"n": 4',b'"n": true',"report.json.*n")

    def test_regenerate(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = shutil.copytree(ROOT, Path(tmp)/"synthetic")
            before = snapshot(root)
            p = execute(root/"generate.py")
            self.assertEqual(p.returncode, 0, p.stdout)
            self.assertEqual(before, snapshot(root))
            self.assertEqual(execute(root/"check.py").returncode,0)
            for name,content in (("old.csv",b"unit,unit"),("new.csv",b"invalid")):
                path=root/name
                original=path.read_bytes()
                path.write_bytes(content)
                invalid=snapshot(root)
                p=execute(root/"generate.py")
                self.assertNotEqual(p.returncode,0)
                self.assertIn(name,p.stdout)
                self.assertEqual(snapshot(root),invalid)
                path.write_bytes(original)
            bad = root/"new.csv"
            bad.write_bytes(bad.read_bytes().replace(b"0.21,", b"0.22,", 1))
            self.assertNotEqual(before, snapshot(root))
            (root/"expected.json").unlink()
            invalid = snapshot(root)
            p = execute(root/"generate.py")
            self.assertNotEqual(p.returncode, 0)
            self.assertIn("new.csv", p.stdout)
            self.assertEqual(snapshot(root), invalid)

    def test_text(self):
        from revision import norm, sim, align, render, conflicts, span
        self.assertEqual(norm("　Ａｚ０\t\u0085 Z　"), "az0 z")
        self.assertEqual(norm("É！\x1c"), "É！\x1c")
        self.assertNotEqual(norm("e\u0301"), norm("é"))
        self.assertNotEqual(norm("①"), norm("1"))
        self.assertEqual(sim("Ａ", "a"), 1)
        self.assertEqual(sim("1234", "12345"), 0)
        self.assertEqual(sim("12345678", "12345679")*5, 3)
        self.assertEqual(align(["12345678"], ["12345679"])[0]["how"], "edited")
        self.assertEqual(align(["a","b"], ["b","a"])[0]["how"], "same")
        self.assertEqual(span("𠮷−1.50%", [1,7]), "−1.50%")
        for bounds in ([2,7],[1,6],[1,5],[True,7],[1.0,7]):
            with self.assertRaises(ValueError):
                span("𠮷−1.50%", bounds)
        self.assertEqual(render("abcd", [(0,1,"AB")], [2], [1,0], True), ["cdABb"])
        self.assertTrue(conflicts([(0,3,"x"),(2,5,"x")]))
        self.assertTrue(conflicts([(1,1,"x"),(1,1,"y")]))
        self.assertFalse(conflicts([(0,1,"x"),(1,2,"x"),(0,1,"x")]))

    def test_rules(self):
        from impact import propagate, classify, reconcile, resolve, replay
        from claims import access, compare_cell
        from revision import align, rebase
        self.assertEqual(rebase(["long original wording"],["long original wording!"])[0]["id"],"new-0")
        self.assertEqual(rebase(["Ａ"],["a"])[0]["id"],"old-0")
        self.assertEqual(align(["x","old","z"],["x","new","z"])[1]["how"],"rewritten")
        self.assertEqual(resolve({"A":"xyz","B":"xyz"},"xyz"),"possible")
        self.assertEqual(resolve({"A":"xyz"},"xyz"),"certain")
        self.assertEqual(resolve({"A":"xyz"},"abc"),"gap")
        self.assertEqual(replay({"first":{},"second":{"first":["a"]},"other":{}},{"first":"failed"}),
                         {"first":"failed","second":"blocked","other":"waiting"})
        self.assertEqual(access(["full","sealed"],"estimated positive"),"依據已受限")
        self.assertEqual(access(["full"],"estimated positive"),"estimated positive")
        from revision import bookmark, transitions
        self.assertEqual(bookmark("next",["dual","single","dual"],["prev","next"]),"next")
        self.assertEqual(transitions(["rejected","page","caption"],["caption"]),[False,False,True])
        from impact import assign, check_pair, trace
        import check
        self.assertEqual(trace(check.read(ROOT/"graph.json"))["sentences"],["conclusion","condition"])

        old=(ROOT/"old/measurement.json").read_bytes()
        new=(ROOT/"new/measurement.json").read_bytes()
        values=check.changeset(ROOT)
        self.assertEqual(check_pair(values,old,new),"ready")
        self.assertEqual(check_pair(values[:1],old,new),"pair_required")
        for field in ("role","old_sha256","sha256","source"):
            with self.subTest(pair=field):
                bad=json.loads(json.dumps(values))
                bad[0][field]=bad[1][field] if field!="role" else "support"
                self.assertNotEqual(check_pair(bad,old,new),"ready")
        from claims import classify_times
        self.assertEqual(classify_times(None,None,False,False),("post_hoc","exploratory"))
        self.assertEqual(classify_times(1,2,True,True),("restored_after_result","confirmatory"))
        self.assertEqual(assign({"m":"input"},[{"path":"m","role":"input","source":{"pending":{"step":"A","path":"z"}}}],
                                {"A":{"x":"data"}}),"source_missing")
        self.assertEqual(compare_cell({"cells":[{"cell":"A","status":"ok","n":5}]},{"table":"cells","key":"A","field":"n"}),5)
        from claims import state, change
        from decimal import Decimal
        self.assertEqual(change("25","30"), [Decimal(5),Decimal(20)])
        for bad in (" 1","3_4","nan","inf"):
            with self.assertRaises(ValueError):
                change(bad,"5")
        self.assertEqual(state([],False,False),"missing")
        self.assertEqual(state(["C","S"],False,False),"conflict")
        self.assertEqual(classify("py","x='#'","x='!'"),"value")
        self.assertEqual(classify("py","x=3","x=3 # hello"),"cosmetic")
        edge = {"source":"alpha","consumer":"beta","map":"unknown","certainty":"certain"}
        self.assertEqual(propagate([edge],"alpha",["word"])["beta"]["state"],"needs_review")
        edge["certainty"] = "possible"
        self.assertEqual(propagate([edge],"alpha",["word"])["beta"]["state"],"maybe_stale")
        a = dict(membership=[["b"]],unit=[["b"]],sample=[["b"]])
        for key in a:
            with self.subTest(table=key):
                self.assertEqual(reconcile(a,dict(a,**{key:[["c"]]}), "x", "x", 1, True),"preview_mismatch")


if __name__ == "__main__":
    unittest.main()
