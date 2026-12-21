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
    def test_live(self):
        import live
        with tempfile.TemporaryDirectory() as tmp:
            live.verify(ROOT, Path(tmp))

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

    def test_counterexamples(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = shutil.copytree(ROOT, Path(tmp)/"synthetic")
            path = root/"expected.json"
            raw = path.read_bytes()
            p = execute(root/"check.py")
            self.assertEqual(p.returncode, 0, p.stdout)
            faults = {
                "impact.sentences":["background","conclusion","condition"],
                "impact.review":["background","condition","conclusion"],
                "impact.unknown":[], "impact.producer":"certain","impact.shared_basis":[],
                "impact.withdraw":["coding"],"T08.states.abstract":"accepted","T08.states.talk":"accepted",
                "T08.forks":["north","south"],"T08.returned":False,"T08.unrelated":"needs_review",
                "preview.entered":[],"preview.formal":"preview_mismatch",
                "rerun.replace.1":"ready","rerun.replace.2":"ready","rerun.undeclared":"ready",
                "rerun.generations.0.C":2,"rerun.generations.1.D":2,"rerun.first":"A2",
                "rerun.failure.1":"done","rerun.comparisons":1,
                "figures.filter":"cosmetic","figures.title":"cosmetic","figures.unit":"cosmetic",
                "figures.font":"undecided","figures.coordinates":"cosmetic","page":"value",
                "align.move.0.decision":"inherited","align.move.0.meaning_changed":False,
                "align.move.1.how":"deleted","align.split.0.source":[0,68],
                "align.merge.0.how":"edited","align.translation.0.how":"deleted",
                "render.same_text":"rendered","render.different":"rendered","render.abandoned":"text_conflict",
                "render.retained":"改寫仍待核對","render.cross_cut":"rendered","render.within":"rendered",
                "render.stale_base":200,"decisions.0.open":[],"decisions.2.open":json.loads(raw)["decisions"][3]["open"],
                "decisions.5.text":"手改仍待核對","V287.frozen":[],"V287.shifted":False,"V287.detached":False,
                "V287.protected":"助手代寫","V287.split":1,"V287.margin_to":2,
                "incoming.conflict":False,"incoming.main_advanced":True,"incoming.missing":[],
                "incoming.renumbered":[],"incoming.locks":["north","south"],
                "card.coefficient":"verified","narrow.a":[],"narrow.b.1.span":[0,13],"narrow.c":[{}],
                "V288.words":[11,15],"V288.states.1":"supported","V288.states.2":"supported",
                "V288.three.2":"supported","V285.scope":False,"V285.unresolved":[],
                "V285.suspended":False,"V285.no_numbers":[],"V285.unsearched":[],
                "V285.causal":[],"V285.chain":[],"V285.alias_conflict":False,"V285.versions":1,
                "V285.se_only":False,"literature.mixed":"supported","literature.independent":3,
                "literature.preprint_uses":1,"literature.level":"supported","literature.subgroup":"full",
                "literature.revisit":[],"numbers.relative":1,"numbers.points":5,"numbers.cell":0,
                "numbers.valid.2":True,"numbers.valid.3":True,"numbers.rounding":[],
                "history.2.role":"confirmatory","history.3.restored":False,"review.reply":"已完成",
                "review.state":"done","review.shared":False,"review.options":1,"review.choose":"ready",
                "review.free.0":True,"review.free.1":True,"export.visible.1":True,"export.visible.2":True,
                "export.copy":True,"export.sent":True,"export.restricted.0":"正向 0.21 相關",
                "export.restricted.1":"正向 0.21 相關","races.lock.visible":True,"races.resume.ready":True,
                "races.check_revoke.ready":True,"races.committed_export.ready":True,
                "Q7779.reminded.1":True,"Q7781.mapped":2,"Q7573.single_sufficient":True,
                "Q7579.1":[],"Q7874.0":False,"Q7881.flag":[0,4],
                "rerun.resolved.missing":"ready","formats.cross_node":False,"old.n":4,"new.n":3,
            }
            sample=json.loads(raw)
            for script,classification in sample["scripts"].items():
                faults["scripts."+script]="value" if classification=="cosmetic" else "cosmetic"
            for case in sample["states"]:
                faults["states."+case+".0"]="supported" if case!="positive" else "missing"
            for table in sample["preview"]["altered"]:
                faults["preview.altered."+table]="verified"
            self.assertEqual(set(sample),{key.split(".")[0] for key in faults})
            for key,value in faults.items():
                with self.subTest(case=key):
                    obj = json.loads(raw)
                    target=obj
                    parts=key.split(".")
                    for part in parts[:-1]:
                        target=target[int(part) if isinstance(target,list) else part]
                    field=int(parts[-1]) if isinstance(target,list) else parts[-1]
                    self.assertNotEqual(target[field],value,key)
                    target[field]=value
                    path.write_text(json.dumps(obj))
                    p = execute(root/"check.py")
                    self.assertNotEqual(p.returncode, 0)
                    self.assertIn("expected.json."+key, p.stdout)
            print("targeted rejections",len(faults))
            path.write_bytes(raw)
            self.assertEqual(execute(root/"check.py").returncode, 0)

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
        from impact import assign, check_pair, sentences
        import check
        self.assertEqual(sentences(check.read(ROOT/"graph.json")),["conclusion","condition"])
        from impact import by_grant
        self.assertEqual(by_grant({"first":"one","second":"two"},"two"),"second")
        old=check.read(ROOT/"old/measurement.json")
        new=check.read(ROOT/"new/measurement.json")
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
        self.assertEqual(compare_cell({"cells":{"A":{"status":"ok","n":5}}},{"table":"cells","key":"A","field":"n"}),5)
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
