"""Synthetic semantic regressions, with outer bindings refreshed in private copies."""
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
import check
from numbers_check import matches


def write(path, obj):
    path.write_text(json.dumps(obj, ensure_ascii=False, indent=2)+"\n")


def bind(root, path):
    """Refresh outer checksums, leaving the field under test untouched."""
    name = path.relative_to(root).as_posix()
    if name=="data/panel.csv":
        graph = check.read(root/"graph.json")
        for measure in graph["measurements"].values():
            if measure["table"]==name:
                measure["file_sha256"] = check.sha(path)
        write(root/"graph.json",graph)
    if path.parent == root/"sources":
        library = check.read(root/"literature.json")
        library["sources"][path.stem]["sha256"] = check.sha(path)
        write(root/"literature.json",library)
    if path.name.endswith(".manifest.json"):
        return
    for manifest in root.glob("[a-z]*.manifest.json"):
        m = check.read(manifest)
        for f in m["files"]:
            if f["path"] == name:
                f["sha256"] = m["reference"]["file_sha256"][name] = check.sha(path)
                write(manifest,m)


class Revision(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = shutil.copytree(ROOT, Path(tmp.name)/"fixture",
                                    ignore=shutil.ignore_patterns("._*", "__pycache__"))

    def verify(self, reason=None):
        p = subprocess.run([sys.executable,"-I",self.root/"check.py"],text=True,capture_output=True)
        self.assertEqual(p.returncode,int(bool(reason)),p.stdout+p.stderr)
        if reason:
            self.assertIn(reason,p.stderr)

    def case(self, name, edit, reason, answer=None):
        with self.subTest(path=name,reason=reason):
            self.verify()
            path = self.root/name
            obj = check.read(path)
            edit(obj)
            try:
                write(path,obj)
                bind(self.root,path)
                if answer:
                    wanted = check.read(self.root/"expected.json")
                    answer(wanted)
                    write(self.root/"expected.json",wanted)
                self.verify(reason)
            finally:
                for p in [path,self.root/"expected.json",*self.root.glob("[a-z]*.manifest.json")]:
                    shutil.copyfile(ROOT/p.name,p)
            self.verify()

    def test_types(self):
        for v in (33.0,True):
            self.case("expected.json",lambda o:o["models"]["inside"].update(after=v),"inside.after")
        self.case("graph.json",lambda o:o["steps"][0]["op"].update(keep_direct=0.0),"keep_direct")
        self.case("story.json",lambda o:o["people"]["author"].update(participates="false"),"participates")
        self.case("literature.json",lambda o:o["stat"].update(value_span=[4.0,9.0]),"stat.value_span.0 required integer")
        self.case("literature.json",lambda o:o["stat"].update(interval=None,interval_span=None),"interval")
        self.case("literature.json",lambda o:[o["stat"].pop(k) for k in ("interval","interval_span")],"interval")

    def test_boundaries(self):
        for lo,hi,values in [(1,0,["0.37","3.45"]),(0,1,["−0.37","3.4"]),
                             (0,0,["-0.37","3.45"]),(0,0,["−0.37","3.45"])]:
            text = "2 −0.37 to 3.45"
            stat = dict(value="2",value_span=[0,1],unit="raw",interval=values,
                        interval_span=[2+lo,len(text)-hi])
            with self.subTest(values=values):
                self.assertEqual(matches(text,stat),values==["−0.37","3.45"])
        text = "2% [−1%, ＋3%]"
        self.assertTrue(matches(text,dict(value="2",unit="percent",value_span=[0,2],
                         interval=["−1","＋3"],interval_span=[3,len(text)])))
        self.assertFalse(matches("2",dict(value="2",unit="raw",value_span=[False,True],interval=None)))
        check.equal(0.5+1e-10,0.5,"out/model.json.inference.se")

    def test_corrections(self):
        self.verify()
        p = self.root/"sources/s4.txt"
        p.write_text(p.read_text().replace("0.24","0.42!"))
        bind(self.root,p)
        try:
            self.verify("coefficient")
        finally:
            shutil.copyfile(ROOT/"sources/s4.txt",p)
            bind(self.root,p)
        self.verify()

    def test_review(self):
        def point_at_coefficient(doc):
            text = doc["quotes"]["coef"]["quote"]
            doc["corrections"][1].update(passages=["coef"],passage_sha256=hashlib.sha256(text.encode()).hexdigest())
        self.case("literature.json",point_at_coefficient,"withdraw")
        self.case("literature.json",lambda o:o["reviews"][1].update(settles=[1]),"settles")
        self.case("literature.json",lambda o:o["reviews"][1].update(keep=["scale"]),"keep affected")
        for k in ("measure","experiment"):
            self.case("expected.json",lambda o:o["literature"]["changes"][1]["impact"].remove(k),"impact")

    def test_declarations(self):
        for file,edit,why in [
            ("t05.lineage",lambda o:o.update(synthetic=False),"synthetic"),
            ("audit",lambda o:o["time"].update(range=["2027-01","2027-02"]),"range"),
            ("audit",lambda o:o["sources"][0].update(key=["month"]),"source key"),
            ("audit",lambda o:o["sources"][0].update(key=["unknown"]),"source key"),
            ("audit",lambda o:o["sources"][0].update(key=["unit","month"]),"source key"),
            ("model",lambda o:o.update(schema="invalid"),"model.schema"),
            ("model",lambda o:o.update(output="out/not.json"),"model.output"),
            ("levers",lambda o:o.update(study="other"),"levers.study"),
            ("levers",lambda o:o.update(step="unknown"),"levers.step"),
            ("model",lambda o:o["variables"]["trust"].update(source="unknown"),"measurement source")]:
            self.case(file+".json",edit,why)

    def test_projection(self):
        doc = check.read(self.root/"reduced.lineage.json")
        self.assertEqual(next(n for n in doc["theory"]["nodes"] if n["id"]=="trust")["kind"],"construct")
        for spec in ("full","reduced","missing"):
            manifest = check.read(self.root/(spec+".manifest.json"))
            path, = [e["path"] for e in manifest["files"] if e["path"].endswith(".lineage.json")]
            flow = check.read(self.root/path)["flow"]
            report = check.read(self.root/"reference"/(spec+".json"))
            self.assertEqual(flow["nodes"][-1]["terms"],report["formula"]["terms"])

    def test_changed_theory(self):
        self.case("reduced.lineage.json",lambda o:o["theory"]["edges"][-1].update(to="resp-warmth"),
                  "match",lambda o:o["match"]["reduced"].update(state="mismatch"))
        self.case("reduced.lineage.json",lambda o:next(n for n in o["theory"]["nodes"]
                  if n["id"]=="trust").update(kind="moderator"),"role")

    def test_wrong_missing(self):
        gen = self.root/"generate.py"
        original = gen.read_text()
        for name in ("speed","urgency"):
            with self.subTest(name=name):
                self.verify()
                changed = original.replace('if t != "trust"',f'if t != "{name}"')
                self.assertNotEqual(changed,original)
                gen.write_text(changed)
                subprocess.run([sys.executable,"-I",gen],check=True,capture_output=True)
                self.assertEqual(check.read(self.root/"expected.json")["match"]["missing"]["missing"],[name])
                self.verify("match missing")
                gen.write_text(original)
                subprocess.run([sys.executable,"-I",gen],check=True,capture_output=True)
                self.verify()

    def test_pending(self):
        self.verify()
        reverse = check.read(self.root/"expected.json")["models"]["reverse"]
        self.assertEqual({m["id"] for m in reverse["pending"]},{"w-trust","w-urgency"})
        self.assertTrue(all(m["target"] is None and m["status"]=="pending" and m["was"]=="speed-resp"
                            for m in reverse["pending"]))
        self.assertFalse(reverse["roles"]["moderator"])
        self.assertFalse(any(":" in t for terms in reverse["equations"].values() for t in terms))
        for edit in [lambda m:m["pending"].pop(),lambda m:m["pending"][0].update(was="resp-intent"),
                     lambda m:m["removed"].append("w-trust")]:
            self.case("expected.json",lambda o:edit(o["models"]["reverse"]),"reverse")

    def test_draft(self):
        for edit,why in [
            (lambda d:d["rule"].update(discriminant="pass"),"discriminant"),
            (lambda d:d["rule"].update(order_evidence="sufficient"),"order_evidence"),
            (lambda d:d["planned_contrasts"][0].update(elements=["missing"]),"contrast element"),
            (lambda d:d.update(order_conditions=[["warmth","bad"],["bad","warmth"]]),"order_conditions"),
            (lambda d:d.update(n=312),"sample.n")]:
            self.case("story.json",lambda o:edit(o["draft"]),why)

    def test_views(self):
        for a,b in [("tree","coefficient"),("coefficient","tree")]:
            self.case("story.json",lambda o:o["events"][a].__setitem__(1,b),"surface")
        self.case("story.json",lambda o:o.update(preview=dict(before=["a"],after=["b"])),"preview")

    def test_search_candidates(self):
        for edit,why in [
            (lambda o:o["searches"][0].update(library="denied"),"denied"),
            (lambda o:o["candidates"][1].update(claim="missing"),"claim"),
            (lambda o:o["candidates"][1].update(claim="mixed"),"association"),
            (lambda o:o["candidates"][0].update(edge="missing"),"candidate edge")]:
            self.case("story.json",edit,why)


    def test_bindings(self):
        for field,value,reason in [("file_sha256",check.sha(self.root/"data/shuffled.csv"),"match"),
                                   ("table","data/shuffled.csv","match"),("column","speed","match"),
                                   ("source","absent","measurement source")]:
            self.case("graph.json",lambda o:o["measurements"]["trust"].update({field:value}),reason)
        def false_description(m):
            m["spec"]["model"] = m["reference"]["spec"]["model"] = "resp ~ speed"
            m["confirmation"]["digest"] = check.canonical({k:m[k] for k in ("target","spec","tolerance","extract")})
        self.case("full.manifest.json",false_description,"spec model")
        self.case("missing.lineage.json",lambda o:o["flow"]["nodes"][-1]["terms"].append("trust"),"flow terms")
        self.case("reduced.lineage.json",lambda o:o["levels"]["record"]["columns"].update(text="absent"),"levels")

    def test_edits(self):
        self.case("story.json",lambda o:o["draft_edits"].pop(0),"draft_edits ordered roles")
        self.case("story.json",lambda o:o["submissions"][-1].update(basis=["made-up"]),"basis")
        self.case("story.json",lambda o:o["submissions"][0].update(by="author"),"rejections")
        self.case("story.json",lambda o:o["draft_edits"][0]["planned_contrasts"][0].update(
                  elements=["absent"]),"contrast element")
        inputs = check.documents(self.root)
        result = check.compute(self.root,inputs)["story"]
        self.assertEqual([len(x["groups"]) for x in result["drafts"]],[2,4,3])
        self.assertEqual(result["drafts"][2]["missing"],["high","interaction"])
        inputs["story"]["draft_edits"][1]["remove_group"] = "slow-low"
        changed = check.derive(self.root,inputs)["story"]["drafts"][-1]
        self.assertEqual(changed["missing"],["low","interaction"])

    def test_link_and_preview(self):
        for field,value in (("run","current"),("edge","resp-warmth")):
            self.case("story.json",lambda o:o["events"]["late"][-1].update({field:value}),"link")
        data = check.documents(self.root)
        check.compute(self.root,data)
        s = data["story"]
        theory = data["t05.lineage"]["theory"]
        p = dict(s["preview"],element="resp-warmth")
        self.assertEqual(check.preview(p,s["draft"],{e["id"] for e in theory["edges"]}),"valid")
        self.case("story.json",lambda o:o.update(preview=p),"preview")
        self.case("story.json",lambda o:o["views"]["coefficient"].update(object="run"),"surface")
        self.case("story.json",lambda o:o["draft"].update(id="other"),"preview")

    def test_request_evidence(self):
        self.case("story.json",lambda o:o["searches"][2]["verification"].update(client_token="q0"),"lookup")
        self.case("story.json",lambda o:o["searches"][2]["verification"].update(state="processing"),"lookup")
        self.case("story.json",lambda o:o["candidates"][1].pop("claim"),"claim")
        data = check.documents(self.root)
        result = check.compute(self.root,data)["story"]
        self.assertEqual(result["candidates"],[[0,2],[3]])
        self.assertEqual(result["clues"],{"1":"association_only","4":"missing_fields"})
        s = data["story"]
        request = dict(s["searches"][0],reply=None,access=[],library="not-granted")
        self.assertEqual(check.search(request,s["libraries"]),"denied")
        self.assertEqual(check.search(s["searches"][3],s["libraries"]),"unverified")


if __name__=="__main__":
    unittest.main()
